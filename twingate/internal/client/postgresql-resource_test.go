package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// postgreSQLAuthsJSON covers every member of the PostgreSQLAuth union plus one
// the provider does not know, which must be dropped rather than fail the read.
const postgreSQLAuthsJSON = `[
	{"__typename": "PostgreSQLPasswordAuth", "user": "viewer", "credential": "prod-viewer"},
	{"__typename": "PostgreSQLAWSIAMAuth", "user": "rds", "region": "us-east-1", "assumeRoleArn": "arn:aws:iam::123456789012:role/db"},
	{"__typename": "PostgreSQLAWSIAMAuth", "user": "rds2", "region": "eu-west-1", "assumeRoleArn": ""},
	{"__typename": "PostgreSQLGCPIAMAuth", "impersonateServiceAccount": "sa@proj.iam.gserviceaccount.com", "projectId": "acme-prod", "instanceId": "acme-db-prod"},
	{"__typename": "PostgreSQLGCPIAMAuth", "impersonateServiceAccount": "sa2@proj.iam.gserviceaccount.com", "projectId": null, "instanceId": "acme-db-dev"},
	{"__typename": "PostgreSQLFutureAuth"}
]`

const postgreSQLEntity = `{
	"id": "pg-1",
	"name": "pg-resource",
	"address": {"value": "db.internal"},
	"remoteNetwork": {"id": "rn-1"},
	"gateway": {"id": "gw-1"},
	"isVisible": true,
	"alias": "",
	"securityPolicy": null,
	"tags": [{"key": "env", "value": "prod"}],
	"approvalMode": "",
	"accessPolicy": null,
	"database": "orders",
	"downstream": {"port": 15432},
	"upstream": {"port": 5432, "tlsMode": "VERIFY_CA"},
	"auths": ` + postgreSQLAuthsJSON + `
}`

func expectedPostgreSQLAuths() []model.PostgreSQLAuth {
	roleARN := "arn:aws:iam::123456789012:role/db"

	return []model.PostgreSQLAuth{
		{Password: &model.PostgreSQLPasswordAuth{User: "viewer", Credential: "prod-viewer"}},
		{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: "rds", Region: "us-east-1", AssumeRoleARN: &roleARN}},
		{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: "rds2", Region: "eu-west-1"}},
		{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: "sa@proj.iam.gserviceaccount.com", ProjectID: "acme-prod", InstanceID: "acme-db-prod"}},
		// a null projectId reads as an empty project
		{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: "sa2@proj.iam.gserviceaccount.com", InstanceID: "acme-db-dev"}},
	}
}

func expectedPostgreSQLResource() *model.PostgreSQLResource {
	isVisible := true

	return &model.PostgreSQLResource{
		PAMResource: model.PAMResource{
			BaseResource: model.BaseResource{
				ID:              "pg-1",
				Name:            "pg-resource",
				Address:         "db.internal",
				RemoteNetworkID: "rn-1",
				IsVisible:       &isVisible,
				Tags:            map[string]string{"env": "prod"},
			},
			GatewayID: "gw-1",
		},
		Database:   "orders",
		Downstream: model.PostgreSQLDownstream{Port: 15432},
		Upstream:   model.PostgreSQLUpstream{Port: 5432, TLSMode: model.TLSClientModeVerifyCA},
		Auths:      expectedPostgreSQLAuths(),
	}
}

func postgreSQLInput() *model.PostgreSQLResource {
	roleARN := "arn:aws:iam::123456789012:role/db"

	return &model.PostgreSQLResource{
		PAMResource: model.PAMResource{
			BaseResource: model.BaseResource{
				Name:            "pg-resource",
				Address:         "db.internal",
				RemoteNetworkID: "rn-1",
			},
			GatewayID: "gw-1",
		},
		Database:   "orders",
		Downstream: model.PostgreSQLDownstream{Port: 15432},
		Upstream:   model.PostgreSQLUpstream{Port: 5432, TLSMode: model.TLSClientModeVerifyCA},
		Auths: []model.PostgreSQLAuth{
			{Password: &model.PostgreSQLPasswordAuth{User: "viewer", Credential: "prod-viewer"}},
			{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: "rds", Region: "us-east-1", AssumeRoleARN: &roleARN}},
			{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: "rds2", Region: "eu-west-1"}},
			{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: "sa@proj.iam.gserviceaccount.com", ProjectID: "acme-prod", InstanceID: "acme-db-prod"}},
			{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: "sa2@proj.iam.gserviceaccount.com", ProjectID: "acme-dev", InstanceID: "acme-db-dev"}},
			{}, // no method set - skipped
		},
	}
}

// expectedPostgreSQLAuthVariables is the `auths` variable the API receives for
// postgreSQLInput: one key per entry, and a null assumeRoleArn when unset.
func expectedPostgreSQLAuthVariables() []any {
	return []any{
		map[string]any{"password": map[string]any{"user": "viewer", "credential": "prod-viewer"}},
		map[string]any{"awsIam": map[string]any{"user": "rds", "region": "us-east-1", "assumeRoleArn": "arn:aws:iam::123456789012:role/db"}},
		map[string]any{"awsIam": map[string]any{"user": "rds2", "region": "eu-west-1", "assumeRoleArn": nil}},
		map[string]any{"gcpIam": map[string]any{"impersonateServiceAccount": "sa@proj.iam.gserviceaccount.com", "projectId": "acme-prod", "instanceId": "acme-db-prod"}},
		map[string]any{"gcpIam": map[string]any{"impersonateServiceAccount": "sa2@proj.iam.gserviceaccount.com", "projectId": "acme-dev", "instanceId": "acme-db-dev"}},
	}
}

// mockPostgreSQLClient serves every request with responseBody and returns a
// pointer to the variables of the last request.
func mockPostgreSQLClient(t *testing.T, responseBody string) (*Client, *map[string]any) {
	t.Helper()

	client := newTestClient(t.Context())
	httpmock.ActivateNonDefault(client.HTTPClient)
	t.Cleanup(httpmock.DeactivateAndReset)

	var variables map[string]any

	httpmock.RegisterResponder(http.MethodPost, client.GraphqlServerURL, func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}

		var body struct {
			Variables map[string]any `json:"variables"`
		}

		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, err
		}

		variables = body.Variables

		return httpmock.NewStringResponse(http.StatusOK, responseBody), nil
	})

	return client, &variables
}

func TestReadPostgreSQLResources(t *testing.T) {
	cases := []struct {
		name         string
		responseBody string
		expected     []*model.PostgreSQLResource
		expectedErr  bool
	}{
		{
			name:         "empty edges - returns empty, no error",
			responseBody: `{"data":{"resources":{"pageInfo":{"endCursor":"","hasNextPage":false},"edges":[]}}}`,
			expected:     []*model.PostgreSQLResource{},
		},
		{
			name: "mixed types - only PostgreSQL resources returned",
			responseBody: `{"data":{"resources":{"pageInfo":{"endCursor":"","hasNextPage":false},"edges":[
				{"node":{"__typename":"PostgreSQLResource","id":"pg-1","name":"pg-resource-1"}},
				{"node":{"__typename":"WebAppResource","id":"web-1","name":"web-resource-1"}},
				{"node":{"__typename":"PostgreSQLResource","id":"pg-2","name":"pg-resource-2"}}
			]}}}`,
			expected: []*model.PostgreSQLResource{
				{PAMResource: model.PAMResource{BaseResource: model.BaseResource{ID: "pg-1", Name: "pg-resource-1"}}},
				{PAMResource: model.PAMResource{BaseResource: model.BaseResource{ID: "pg-2", Name: "pg-resource-2"}}},
			},
		},
		{
			name:         "graphql error - error propagated",
			responseBody: `{"errors":[{"message":"server error","locations":[{"line":1,"column":1}]}]}`,
			expectedErr:  true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, _ := mockPostgreSQLClient(t, c.responseBody)

			resources, err := client.ReadPostgreSQLResources(context.Background())

			if c.expectedErr {
				assert.Error(t, err)
				assert.Nil(t, resources)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, c.expected, resources)
			}
		})
	}
}

func TestReadPostgreSQLResource(t *testing.T) {
	const accessJSON = `"access": {"pageInfo": {"endCursor": "", "hasNextPage": false}, "edges": [
		{"node": {"__typename": "Group", "id": "g-1"}, "securityPolicy": {"id": "sp-2", "name": "p"}, "approvalMode": null, "accessPolicy": null},
		{"node": {"__typename": "ServiceAccount", "id": "sa-1"}, "securityPolicy": null, "approvalMode": null, "accessPolicy": null}
	]}`

	resourceNode := postgreSQLEntity[:len(postgreSQLEntity)-1] + "," + accessJSON + "}"

	expected := expectedPostgreSQLResource()
	securityPolicyID := "sp-2"
	expected.GroupsAccess = []model.AccessGroup{{GroupID: "g-1", SecurityPolicyID: &securityPolicyID}}
	expected.ServiceAccounts = []string{"sa-1"}

	cases := []struct {
		name         string
		resourceID   string
		responseBody string
		expected     *model.PostgreSQLResource
		expectedErr  bool
	}{
		{
			name:         "resource found - mapped to model",
			resourceID:   "pg-1",
			responseBody: `{"data":{"resource":` + resourceNode + `}}`,
			expected:     expected,
		},
		{
			name:        "empty id - error before request",
			resourceID:  "",
			expectedErr: true,
		},
		{
			name:         "resource missing - error",
			resourceID:   "pg-1",
			responseBody: `{"data":{"resource":null}}`,
			expectedErr:  true,
		},
		{
			name:       "group access without id - error",
			resourceID: "pg-1",
			responseBody: `{"data":{"resource":` + postgreSQLEntity[:len(postgreSQLEntity)-1] +
				`,"access": {"pageInfo": {"endCursor": "", "hasNextPage": false}, "edges": [{"node": {"__typename": "Group", "id": ""}}]}}}}`,
			expectedErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, _ := mockPostgreSQLClient(t, c.responseBody)

			resource, err := client.ReadPostgreSQLResource(context.Background(), c.resourceID)

			if c.expectedErr {
				assert.Error(t, err)
				assert.Nil(t, resource)
			} else {
				assert.NoError(t, err)
				assert.Equal(t, c.expected, resource)
			}
		})
	}
}

func TestCreatePostgreSQLResource(t *testing.T) {
	cases := []struct {
		name         string
		responseBody string
		expected     *model.PostgreSQLResource
		expectedErr  bool
	}{
		{
			name:         "entity returned - mapped to model",
			responseBody: `{"data":{"postgresqlResourceCreate":{"ok":true,"error":null,"entity":` + postgreSQLEntity + `}}}`,
			expected:     expectedPostgreSQLResource(),
		},
		{
			name:         "mutation not ok - error",
			responseBody: `{"data":{"postgresqlResourceCreate":{"ok":false,"error":"duplicate user","entity":null}}}`,
			expectedErr:  true,
		},
		{
			name:         "empty entity - error",
			responseBody: `{"data":{"postgresqlResourceCreate":{"ok":true,"error":null,"entity":null}}}`,
			expectedErr:  true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, variables := mockPostgreSQLClient(t, c.responseBody)

			resource, err := client.CreatePostgreSQLResource(context.Background(), postgreSQLInput())

			if c.expectedErr {
				assert.Error(t, err)
				assert.Nil(t, resource)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, c.expected, resource)

			assert.Equal(t, "orders", (*variables)["database"])
			assert.Equal(t, map[string]any{"port": float64(15432)}, (*variables)["downstream"])
			assert.Equal(t, map[string]any{"port": float64(5432), "tlsMode": model.TLSClientModeVerifyCA}, (*variables)["upstream"])
			assert.Equal(t, expectedPostgreSQLAuthVariables(), (*variables)["auths"])
		})
	}
}

func TestCreatePostgreSQLResourceWithGroupAccess(t *testing.T) {
	client := newTestClient(t.Context())
	httpmock.ActivateNonDefault(client.HTTPClient)
	t.Cleanup(httpmock.DeactivateAndReset)

	httpmock.RegisterResponder(http.MethodPost, client.GraphqlServerURL, httpmock.ResponderFromMultipleResponses([]*http.Response{
		httpmock.NewStringResponse(http.StatusOK, `{"data":{"postgresqlResourceCreate":{"ok":true,"error":null,"entity":`+postgreSQLEntity+`}}}`),
		httpmock.NewStringResponse(http.StatusOK, `{"data":{"resourceAccessAdd":{"ok":false,"error":"group not found"}}}`),
	}))

	input := postgreSQLInput()
	input.GroupsAccess = []model.AccessGroup{{GroupID: "g-1"}}

	resource, err := client.CreatePostgreSQLResource(context.Background(), input)

	assert.Error(t, err)
	assert.Nil(t, resource)
}

func TestUpdatePostgreSQLResource(t *testing.T) {
	cases := []struct {
		name         string
		resourceID   string
		responseBody string
		expected     *model.PostgreSQLResource
		expectedErr  bool
	}{
		{
			name:         "entity returned - mapped to model",
			resourceID:   "pg-1",
			responseBody: `{"data":{"postgresqlResourceUpdate":{"ok":true,"error":null,"entity":` + postgreSQLEntity + `}}}`,
			expected:     expectedPostgreSQLResource(),
		},
		{
			name:        "empty id - error before request",
			resourceID:  "",
			expectedErr: true,
		},
		{
			name:         "mutation not ok - error",
			resourceID:   "pg-1",
			responseBody: `{"data":{"postgresqlResourceUpdate":{"ok":false,"error":"gateway not found","entity":null}}}`,
			expectedErr:  true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, variables := mockPostgreSQLClient(t, c.responseBody)

			input := postgreSQLInput()
			input.ID = c.resourceID

			resource, err := client.UpdatePostgreSQLResource(context.Background(), input)

			if c.expectedErr {
				assert.Error(t, err)
				assert.Nil(t, resource)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, c.expected, resource)
			assert.Equal(t, c.resourceID, (*variables)["id"])
			assert.Equal(t, expectedPostgreSQLAuthVariables(), (*variables)["auths"])
		})
	}
}

func TestDeletePostgreSQLResource(t *testing.T) {
	cases := []struct {
		name         string
		resourceID   string
		responseBody string
		expectedErr  bool
	}{
		{
			name:         "ok - no error",
			resourceID:   "pg-1",
			responseBody: `{"data":{"resourceDelete":{"ok":true,"error":null}}}`,
		},
		{
			name:        "empty id - error before request",
			resourceID:  "",
			expectedErr: true,
		},
		{
			name:         "mutation not ok - error",
			resourceID:   "pg-1",
			responseBody: `{"data":{"resourceDelete":{"ok":false,"error":"resource not found"}}}`,
			expectedErr:  true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			client, _ := mockPostgreSQLClient(t, c.responseBody)

			err := client.DeletePostgreSQLResource(context.Background(), c.resourceID)

			if c.expectedErr {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}
