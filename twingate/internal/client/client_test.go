package client

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestClient(ctx context.Context) *Client {
	return NewClient(ctx,
		"https://test.twindev.com", "xxxx",
		time.Duration(1)*time.Second, 0, DefaultAgent, "test", skipCache,
	)
}

func TestNewClientPayloadMarshalError(t *testing.T) {
	c := newTestClient(t.Context())
	_, err := c.post(context.TODO(), "/hello", make(chan int), nil)

	assert.ErrorContains(t, err, "json")
}

func TestNewClientCancelledContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.TODO())
	cancel()

	c := newTestClient(t.Context())
	_, err := c.post(ctx, "/hello", "hello", nil)

	assert.ErrorContains(t, err, "can't execute http request")
}

func TestNewClientNilContextError(t *testing.T) {
	c := newTestClient(t.Context())
	_, err := c.post(nil, "/hello", "hello", nil)

	assert.ErrorContains(t, err, "net/http: nil Context")
}

type dummyFailingReadCloser struct{}

func (d *dummyFailingReadCloser) Read(p []byte) (n int, err error) {
	return 0, errors.New("bad error")
}

func (d *dummyFailingReadCloser) Close() error {
	return nil
}

func TestClientFailedReadBody(t *testing.T) {
	client := newTestClient(t.Context())
	httpmock.ActivateNonDefault(client.HTTPClient)
	defer httpmock.DeactivateAndReset()

	httpmock.RegisterResponder("POST", client.APIServerURL+"/hello",
		func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				Body: &dummyFailingReadCloser{},
			}, nil
		})

	_, err := client.post(context.TODO(), "/hello", "hello", nil)

	assert.ErrorContains(t, err, "can't read response body")
}

func TestClientAPITokenNotSet(t *testing.T) {
	apiToken := os.Getenv(EnvAPIToken)
	os.Setenv(EnvAPIToken, "")
	defer os.Setenv(EnvAPIToken, apiToken)

	client := NewClient(t.Context(),
		"https://test.twindev.com", "",
		time.Duration(1)*time.Second, 0, DefaultAgent, "test", skipCache,
	)

	_, err := client.post(context.TODO(), "/hello", "hello", nil)

	assert.ErrorContains(t, err, ErrAPITokenNoSet.Error())

	os.Setenv(EnvAPIToken, "xxx")
	_, err = client.post(context.TODO(), "/hello", "hello", nil)

	assert.ErrorContains(t, err, "lookup test.twindev.com")
}

func TestClientInvalidServerAddress(t *testing.T) {
	client := NewClient(t.Context(),
		"https://beamreach.twingate.com", "XXXXX",
		time.Duration(10)*time.Second, 3, DefaultAgent, "test", skipCache,
	)

	internal := client.HTTPClient.Transport.(*retryablehttp.RoundTripper)
	internal.Client.RequestLogHook = func(logger retryablehttp.Logger, req *http.Request, retryNumber int) {
		assert.Less(t, retryNumber, 3)
	}

	_, err := client.post(context.TODO(), "/hello", "hello", nil)

	assert.ErrorContains(t, err, `status 404`)
}

func TestCustomRetryPolicy(t *testing.T) {
	ctx := context.Background()

	// Mock regular expressions used in the function
	certNameNotMatchMacErrorRe = regexp.MustCompile(`certificate name does not match input`)
	certNameNotMatchLinuxErrorRe = regexp.MustCompile(`certificate is valid for`)

	t.Run("No retry on ErrAPITokenNoSet", func(t *testing.T) {
		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
			},
		}

		shouldRetry, err := customRetryPolicy(ctx, resp, ErrAPITokenNoSet)

		assert.False(t, shouldRetry)
		assert.Equal(t, ErrAPITokenNoSet, err)
	})

	t.Run("No retry on TLS certificate error", func(t *testing.T) {
		fakeURLError := &url.Error{Err: errors.New("certificate name does not match input")}
		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
			},
		}

		shouldRetry, err := customRetryPolicy(ctx, resp, fakeURLError)

		assert.False(t, shouldRetry)
		assert.Equal(t, fakeURLError, err)
	})

	t.Run("Retry enabled on other errors", func(t *testing.T) {
		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
				Method: http.MethodGet,
				URL:    &url.URL{Path: "/test/path"},
			},
			Status:     "500 Internal Server Error",
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(bytes.NewBufferString("test")),
		}

		shouldRetry, err := customRetryPolicy(ctx, resp, errors.New("some network error"))

		assert.True(t, shouldRetry)
		assert.Nil(t, err)
	})

	t.Run("No retry when context is canceled", func(t *testing.T) {
		// Create a canceled context
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()

		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
			},
		}

		shouldRetry, err := customRetryPolicy(canceledCtx, resp, nil)

		assert.False(t, shouldRetry)
		assert.Equal(t, context.Canceled, err)
	})

	t.Run("Retry logic from DefaultRetryPolicy", func(t *testing.T) {
		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
				URL: &url.URL{Path: "/test/path"},
			},
			StatusCode: http.StatusTooManyRequests,
		}

		shouldRetry, err := customRetryPolicy(ctx, resp, nil)

		assert.True(t, shouldRetry)
		assert.Nil(t, err)
	})

	t.Run("Retry request logging", func(t *testing.T) {
		reqBody := bytes.NewBufferString(`{"test": "value"}`)
		resp := &http.Response{
			Request: &http.Request{
				Header: http.Header{
					headerRequestID: []string{"test_id"},
				},
				Body:   io.NopCloser(bytes.NewBuffer(reqBody.Bytes())),
				Method: http.MethodGet,
				URL:    &url.URL{Path: "/test/path"},
			},
			StatusCode: http.StatusGatewayTimeout,
			Body:       io.NopCloser(bytes.NewBufferString("test response body")),
		}

		shouldRetry, err := customRetryPolicy(ctx, resp, errors.New("gateway timeout"))

		assert.True(t, shouldRetry)
		assert.Nil(t, err)
	})
}

func TestCustomRetryPolicy_LogsRedactedBodies(t *testing.T) {
	ctx := context.Background()

	requestBody := `{"refresh_token":"secret-refresh-token"}`
	responseBody := `{"data":{"result":{"accessToken":"secret-access-token","refreshToken":"secret-response-value"}},"status":"unavailable"}`
	mockRequest := &http.Request{
		Method: "POST",
		URL:    &url.URL{Path: "/test/path"},
		Header: http.Header{},
		Body:   io.NopCloser(bytes.NewBufferString(requestBody)),
		GetBody: func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewBufferString(requestBody)), nil
		},
	}

	mockResponse := &http.Response{
		Request:    mockRequest,
		Status:     "503 Service Unavailable",
		StatusCode: http.StatusServiceUnavailable,
		Body:       io.NopCloser(bytes.NewBufferString(responseBody)),
	}

	// Capture logs using a bytes buffer to verify log output
	var logBuffer bytes.Buffer
	log.SetOutput(&logBuffer)
	defer log.SetOutput(io.Discard) // Reset the logger after the test

	shouldRetry, err := customRetryPolicy(ctx, mockResponse, nil)
	assert.True(t, shouldRetry)
	assert.NoError(t, err)

	// Validate logs
	logOutput := logBuffer.String()
	assert.Contains(t, logOutput, "[WARN] [RETRY_POLICY] [id:test_id] going to retry call /test/path, status 503 Service Unavailable")
	assert.Contains(t, logOutput, `[WARN] [RETRY_POLICY] [id:test_id] request: {"refresh_token":"[REDACTED]"}`)
	assert.Contains(t, logOutput, `[WARN] [RETRY_POLICY] [id:test_id] response: {"data":{"result":{"accessToken":"[REDACTED]","refreshToken":"[REDACTED]"}},"status":"unavailable"}`)
	assert.NotContains(t, logOutput, "secret-refresh-token")
	assert.NotContains(t, logOutput, "secret-access-token")
	assert.NotContains(t, logOutput, "secret-response-value")

	// The response body must still be readable by the caller after logging.
	remaining, readErr := io.ReadAll(mockResponse.Body)
	assert.NoError(t, readErr)
	assert.Equal(t, responseBody, string(remaining))
}

func TestVerifyConnectorTokens_RetryDoesNotLogTokens(t *testing.T) {
	const (
		refreshToken = "test-refresh-token-value"
		accessToken  = "test-access-token-value"
	)

	var calls atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limited"}`))

			return
		}

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client := NewClient(t.Context(), "https://test.twindev.com", "xxxx",
		5*time.Second, 2, DefaultAgent, "test", skipCache)
	client.APIServerURL = server.URL

	var logBuffer bytes.Buffer
	log.SetOutput(&logBuffer)
	defer log.SetOutput(io.Discard)

	err := client.VerifyConnectorTokens(t.Context(), refreshToken, accessToken)
	assert.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load(), "expected one retry after the 429")

	logOutput := logBuffer.String()
	assert.Contains(t, logOutput, "status 429 Too Many Requests")
	assert.Contains(t, logOutput, `request: {"refresh_token":"[REDACTED]"}`)
	assert.Contains(t, logOutput, `response: {"error":"rate limited"}`)
	assert.NotContains(t, logOutput, refreshToken)
	assert.NotContains(t, logOutput, accessToken)
}

func TestHTTPError_RedactsBody(t *testing.T) {
	body := []byte(`{"error":"invalid token","refresh_token":"echoed-secret"}`)
	err := NewHTTPError("https://test.twindev.com/api/v1/connector/validate_tokens", http.StatusBadRequest, body)

	assert.Equal(t,
		`request https://test.twindev.com/api/v1/connector/validate_tokens failed, status 400, body {"error":"invalid token","refresh_token":"[REDACTED]"}`,
		err.Error())
	assert.Equal(t, body, err.Body, "Body keeps the raw bytes")
}

func TestVerifyConnectorTokens_ErrorDoesNotIncludeTokens(t *testing.T) {
	const (
		refreshToken = "test-refresh-token-value"
		accessToken  = "test-access-token-value"
	)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestBody, _ := io.ReadAll(r.Body)

		// Echo the request back, as an error response might.
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid tokens","request":` + string(requestBody) + `}`))
	}))
	defer server.Close()

	client := NewClient(t.Context(), "https://test.twindev.com", "xxxx",
		5*time.Second, 2, DefaultAgent, "test", skipCache)
	client.APIServerURL = server.URL

	err := client.VerifyConnectorTokens(t.Context(), refreshToken, accessToken)

	var httpErr *HTTPError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusBadRequest, httpErr.StatusCode)
	assert.Contains(t, err.Error(), `"refresh_token":"[REDACTED]"`)
	assert.NotContains(t, err.Error(), refreshToken)
	assert.NotContains(t, err.Error(), accessToken)
}
