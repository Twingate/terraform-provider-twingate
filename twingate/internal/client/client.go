package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/hashicorp/go-uuid"
	"github.com/hasura/go-graphql-client"
)

const (
	DefaultAgent = "TF"
	EnvPageLimit = "TWINGATE_PAGE_LIMIT"
	EnvAPIToken  = "TWINGATE_API_TOKEN" // #nosec G101
	EnvRateLimit = "TWINGATE_RATE_LIMIT"

	headerAPIKey        = "X-Api-Key" // #nosec G101
	headerAgent         = "User-Agent"
	headerCorrelationID = "X-Correlation-ID"
	headerRequestID     = "X-Twingate-Request-Id"

	defaultPageLimit  = 50
	extendedPageLimit = 100

	defaultRateLimit = 3

	defaultQueryTimeout = time.Second * 10
	defaultQueryRetries = 3
)

var (
	ErrAPITokenNoSet  = errors.New("api_token not set")
	ErrDisallowedHost = errors.New("request to disallowed host")

	// A regular expression to match the error returned by net/http when the
	// TLS certificate name is not match with input. This error isn't typed
	// specifically so we resort to matching on the error string.
	certNameNotMatchMacErrorRe   = regexp.MustCompile(`certificate name does not match input`)
	certNameNotMatchLinuxErrorRe = regexp.MustCompile(`certificate is valid for`)
)

type Client struct {
	GraphqlClient    *graphql.Client
	HTTPClient       *http.Client
	GraphqlServerURL string
	APIServerURL     string
	agent            string
	version          string
	pageLimit        int
	correlationID    string
	ratelimiter      chan struct{}
}

type transport struct {
	underlineRoundTripper http.RoundTripper
	apiToken              string
	version               string
	correlationID         string
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.init(); err != nil {
		return nil, err
	}

	req.Header.Set(headerAPIKey, t.apiToken)
	req.Header.Set(headerAgent, t.version)
	req.Header.Set(headerCorrelationID, t.correlationID)

	return t.underlineRoundTripper.RoundTrip(req) //nolint:wrapcheck
}

func (t *transport) init() error {
	if t.apiToken == "" {
		t.apiToken = os.Getenv(EnvAPIToken)
	}

	if t.apiToken == "" {
		return ErrAPITokenNoSet
	}

	return nil
}

func newTransport(underlineRoundTripper http.RoundTripper, apiToken, agent, version, correlationID string) *transport {
	return &transport{
		underlineRoundTripper: underlineRoundTripper,
		apiToken:              apiToken,
		version:               twingateAgentVersion(agent, version),
		correlationID:         correlationID,
	}
}

func twingateAgentVersion(agent, version string) string {
	return fmt.Sprintf("Twingate%s/%s", agent, version)
}

func (s *serverURL) newGraphqlServerURL() string {
	return s.url + "/api/graphql/"
}

func (s *serverURL) newAPIServerURL() string {
	return s.url + "/api/v4"
}

type serverURL struct {
	url string
}

func newServerURL(url string) serverURL {
	return serverURL{
		url: url,
	}
}

func customRetryPolicy(ctx context.Context, resp *http.Response, err error) (bool, error) {
	reqID := "test_id"
	if resp != nil && resp.Request.Header.Get(headerRequestID) != "" {
		reqID = resp.Request.Header.Get(headerRequestID)
	}

	if err != nil {
		log.Printf("[TWINGATE_LOG] [WARN] [RETRY_POLICY] [id:%s] error: %s", reqID, err.Error())
	}

	if ctx.Err() != nil {
		log.Printf("[TWINGATE_LOG] [WARN] [RETRY_POLICY] [id:%s] context error: %s", reqID, ctx.Err().Error())
	}

	// do not retry if API token not set
	if errors.Is(err, ErrAPITokenNoSet) {
		return false, err
	}

	// do not retry if there is an issue with TLS certificate
	if err != nil {
		if v, ok := err.(*url.Error); ok { //nolint:errorlint
			if certNameNotMatchMacErrorRe.MatchString(v.Error()) ||
				certNameNotMatchLinuxErrorRe.MatchString(v.Error()) {
				return false, v
			}
		}
	}

	shouldRetry, resultErr := retryablehttp.DefaultRetryPolicy(ctx, resp, err)
	if !shouldRetry {
		return false, resultErr //nolint
	}

	if resp != nil {
		log.Printf("[TWINGATE_LOG] [WARN] [RETRY_POLICY] [id:%s] going to retry call %s, status %s", reqID, resp.Request.URL.String(), resp.Status)

		// Bodies can carry credentials (e.g. the connector refresh_token sent to
		// validate_tokens), so they are only ever logged through redactBody.
		if resp.Request.GetBody != nil {
			reqBody, _ := resp.Request.GetBody()
			if reqBody != nil {
				reqBodyBytes, _ := io.ReadAll(reqBody)
				log.Printf("[TWINGATE_LOG] [WARN] [RETRY_POLICY] [id:%s] request: %s", reqID, redactBody(reqBodyBytes))
			}
		}

		if resp.Body != nil {
			body, bodyErr := io.ReadAll(resp.Body)
			if bodyErr == nil {
				resp.Body = io.NopCloser(bytes.NewBuffer(body))
				log.Printf("[TWINGATE_LOG] [WARN] [RETRY_POLICY] [id:%s] response: %s", reqID, redactBody(body))
			}
		}
	}

	return true, nil
}

func NewCustomRetryableClient(httpTimeout time.Duration, httpRetryMax int, apiToken, agent, version, correlationID string) *http.Client {
	retryableClient := retryablehttp.NewClient()
	retryableClient.Logger = nil
	retryableClient.CheckRetry = customRetryPolicy
	retryableClient.RetryMax = httpRetryMax
	retryableClient.RequestLogHook = func(logger retryablehttp.Logger, req *http.Request, retryNumber int) {
		reqID, _ := uuid.GenerateUUID()
		req.Header.Set(headerRequestID, reqID)

		if retryNumber > 0 {
			log.Printf("[TWINGATE_LOG] [WARN] [id:%s] Failed to call %s (retry %d)", reqID, SafeURL(req.URL.String()), retryNumber) // #nosec G706
		}
	}
	retryableClient.HTTPClient.Timeout = httpTimeout
	retryableClient.HTTPClient.Transport = newTransport(retryableClient.HTTPClient.Transport, apiToken, agent, version, correlationID)

	return retryableClient.StandardClient()
}

func SafeURL(url string) string {
	return strings.NewReplacer("\n", "", "\r", "").Replace(url)
}

func NewClient(ctx context.Context, regionalURL, apiToken string, httpTimeout time.Duration, httpRetryMax int, agent, version string, opts CacheOptions) *Client {
	correlationID, _ := uuid.GenerateUUID()

	sURL := newServerURL(regionalURL)
	httpClient := NewCustomRetryableClient(httpTimeout, httpRetryMax, apiToken, agent, version, correlationID)

	client := Client{
		HTTPClient:       httpClient,
		GraphqlServerURL: sURL.newGraphqlServerURL(),
		APIServerURL:     sURL.newAPIServerURL(),
		GraphqlClient: graphql.NewClient(sURL.newGraphqlServerURL(), httpClient).WithRequestModifier(func(request *http.Request) {
			request.Header.Set(headerCorrelationID, correlationID)
		}),
		agent:         agent,
		version:       version,
		pageLimit:     getPageLimit(),
		correlationID: correlationID,
		ratelimiter:   make(chan struct{}, getRateLimit()),
	}

	log.Printf("[TWINGATE_LOG] [INFO] Using Server URL %s", sURL.newGraphqlServerURL())

	if opts.GroupsEnabled || opts.ResourceEnabled {
		cache.setClient(ctx, &client, opts)
	}

	return &client
}

func getPageLimit() int {
	str := os.Getenv(EnvPageLimit)

	val, err := strconv.Atoi(str)
	if err != nil {
		return defaultPageLimit
	}

	return val
}

func getRateLimit() int {
	str := os.Getenv(EnvRateLimit)

	val, err := strconv.Atoi(str)
	if err != nil {
		return defaultRateLimit
	}

	return val
}

func (client *Client) post(ctx context.Context, url string, payload any, headers map[string]string) ([]byte, error) {
	var body io.Reader

	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, err //nolint:wrapcheck
		}

		body = bytes.NewBuffer(data)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		client.APIServerURL+url,
		body,
	)
	if err != nil {
		return nil, err //nolint:wrapcheck
	}

	for key, val := range headers {
		req.Header.Set(key, val)
	}

	return client.doRequest(req)
}

func (client *Client) doRequest(req *http.Request) ([]byte, error) {
	allowedURL, err := url.Parse(client.APIServerURL)
	if err != nil || req.URL.Host != allowedURL.Host {
		return nil, fmt.Errorf("%w: %q", ErrDisallowedHost, req.URL.Host)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(headerAgent, twingateAgentVersion(client.agent, client.version))
	req.Header.Set(headerCorrelationID, client.correlationID)

	res, err := client.HTTPClient.Do(req) // #nosec G704
	if err != nil {
		return nil, fmt.Errorf("can't execute http request: %w", err)
	}

	defer func(closer io.Closer) {
		if err := closer.Close(); err != nil {
			log.Printf("[TWINGATE_LOG] [ERR] Error Closing: %s", err)
		}
	}(res.Body)

	body, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("can't read response body: %w", err)
	}

	if res.StatusCode != http.StatusOK {
		return nil, NewHTTPError(req.URL.String(), res.StatusCode, body)
	}

	return body, nil
}

type MutationResponse interface {
	OK() bool
	ErrorStr() string
	ResponseWithPayload
}

func (client *Client) release() {
	<-client.ratelimiter
}

func (client *Client) lock() {
	client.ratelimiter <- struct{}{}
}

func (client *Client) mutate(ctx context.Context, resp MutationResponse, variables map[string]any, opr operation, attrs ...attr) error {
	client.lock()
	defer client.release()

	caller := getCallerFromCtx(ctx)
	parentOpr := getOperationFromCtx(ctx)

	err := client.GraphqlClient.Mutate(ctx, resp, variables, graphql.OperationName(concatOperations(caller, parentOpr, opr.String())))
	if err != nil {
		return opr.apiError(err, attrs...)
	}

	if !resp.OK() {
		return opr.apiError(NewMutationError(resp.ErrorStr()), attrs...)
	}

	if resp.IsEmpty() {
		return opr.apiError(ErrGraphqlResultIsEmpty, attrs...)
	}

	return nil
}

func (client *Client) mutateWithTimeout(ctx context.Context, resp MutationResponse, variables map[string]any, opr operation, attrs ...attr) error {
	var err error

	for i := 0; i == 0 || err != nil && (strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline")) && i < defaultQueryRetries; i++ {
		timeoutCtx, cancel := context.WithTimeout(ctx, defaultQueryTimeout)
		err = client.mutate(timeoutCtx, resp, variables, opr, attrs...)

		cancel()
	}

	return err
}

type ResponseWithPayload interface {
	IsEmpty() bool
}

func (client *Client) queryWithTimeout(ctx context.Context, resp ResponseWithPayload, variables map[string]any, opr operation, attrs ...attr) error {
	var err error

	for i := 0; i == 0 || err != nil && (strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline")) && i < defaultQueryRetries; i++ {
		timeoutCtx, cancel := context.WithTimeout(ctx, defaultQueryTimeout)
		err = client.query(timeoutCtx, resp, variables, opr, attrs...)

		cancel()
	}

	return err
}

func (client *Client) query(ctx context.Context, resp ResponseWithPayload, variables map[string]any, opr operation, attrs ...attr) error {
	client.lock()
	defer client.release()

	caller := getCallerFromCtx(ctx)
	parentOpr := getOperationFromCtx(ctx)

	err := client.GraphqlClient.Query(ctx, resp, variables, graphql.OperationName(concatOperations(caller, parentOpr, opr.String())))
	if err != nil {
		return opr.apiError(err, attrs...)
	}

	if resp.IsEmpty() {
		return opr.apiError(ErrGraphqlResultIsEmpty, attrs...)
	}

	return nil
}

type ctxOperationKeyType string

const ctxOperationKey ctxOperationKeyType = "ctx_operation_key"

func withOperationCtx(ctx context.Context, opr operation) context.Context {
	return context.WithValue(ctx, ctxOperationKey, opr.String())
}

func getOperationFromCtx(ctx context.Context) string {
	val, ok := ctx.Value(ctxOperationKey).(string)
	if !ok {
		return ""
	}

	return val
}

func concatOperations(ops ...string) string {
	operations := make([]string, 0, len(ops))

	for _, op := range ops {
		if op != "" {
			operations = append(operations, op)
		}
	}

	return strings.Join(operations, "_")
}

type ctxCallerKeyType string

const ctxCallerKey ctxCallerKeyType = "ctx_caller_key"

func WithCallerCtx(ctx context.Context, caller string) context.Context {
	return context.WithValue(ctx, ctxCallerKey, caller)
}

func getCallerFromCtx(ctx context.Context) string {
	val, ok := ctx.Value(ctxCallerKey).(string)
	if !ok {
		return ""
	}

	return val
}
