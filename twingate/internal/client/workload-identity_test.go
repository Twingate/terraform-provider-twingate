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

const (
	testIssuerJSON = `{"id":"issuer-id","name":"issuer","type":"GITHUB_ACTIONS","claimRequirements":[
		{"path":["iss"],"operator":"EQUALS","values":["https://issuer"]},
		{"path":["aud"],"operator":"EQUALS","values":["https://network.twingate.com"]},
		{"path":["repository_owner_id"],"operator":"EQUALS","values":["1234"]}]}`

	testWorkloadJSON = `{"id":"workload-id","name":"workload","issuer":{"id":"issuer-id","type":"GITHUB_ACTIONS"},
		"principals":{"edges":[{"node":{"__typename":"ServiceAccount","id":"sa-id"}}]},
		"claimRequirements":[
		{"path":["repository"],"operator":"EQUALS","values":["owner/one"]},
		{"path":["environment"],"operator":"EXISTS","values":[]}]}`
)

func testIssuer() *model.WorkloadIdentityIssuer {
	return &model.WorkloadIdentityIssuer{
		ID:                      "issuer-id",
		Name:                    "issuer",
		Type:                    model.WorkloadIdentityIssuerTypeGitHubActions,
		IssuerURL:               "https://issuer",
		Audience:                "https://network.twingate.com",
		GitHubRepositoryOwnerID: "1234",
	}
}

func testWorkload() *model.TrustedWorkload {
	return &model.TrustedWorkload{
		ID:                "workload-id",
		Name:              "workload",
		IssuerID:          "issuer-id",
		IssuerType:        model.WorkloadIdentityIssuerTypeGitHubActions,
		ServiceAccountIDs: []string{"sa-id"},
		Claims: model.TrustedWorkloadClaims{
			GitHubActions: &model.GitHubActionsClaims{Repositories: []string{"owner/one"}},
			Additional:    []model.ClaimRequirement{{Path: []string{"environment"}, Operator: model.ClaimOperatorExists, Values: []string{}}},
		},
	}
}

type gqlRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// mockedClient answers successive requests with successive responses and records the requests.
func mockedClient(t *testing.T, responses ...string) (*Client, *[]gqlRequest) {
	t.Helper()

	var requests []gqlRequest

	client := newTestClient(t.Context())

	httpmock.ActivateNonDefault(client.HTTPClient)
	t.Cleanup(httpmock.DeactivateAndReset)

	httpmock.RegisterResponder(http.MethodPost, client.GraphqlServerURL, func(req *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}

		var request gqlRequest
		if err := json.Unmarshal(body, &request); err != nil {
			return nil, err
		}

		requests = append(requests, request)
		if len(requests) > len(responses) {
			t.Errorf("unexpected request #%d: %s", len(requests), body)

			return httpmock.NewStringResponse(http.StatusInternalServerError, ""), nil
		}

		return httpmock.NewStringResponse(http.StatusOK, responses[len(requests)-1]), nil
	})

	return client, &requests
}

func TestWorkloadIdentityIssuerCreate(t *testing.T) {
	client, requests := mockedClient(t, `{"data":{"wifIssuerCreate":{"ok":true,"error":null,"entity":`+testIssuerJSON+`}}}`)

	issuer, err := client.CreateWorkloadIdentityIssuer(t.Context(), testIssuer())

	require.NoError(t, err)
	assert.Equal(t, testIssuer(), issuer)

	request := (*requests)[0]
	// names of the GraphQL types are derived from the Go ones
	assert.Contains(t, request.Query, "$type:WIFIssuerType!")
	assert.Contains(t, request.Query, "$claimRequirements:[ClaimRequirementInput!]!")
	assert.Equal(t, map[string]any{
		"name": "issuer",
		"type": "GITHUB_ACTIONS",
		"claimRequirements": []any{
			map[string]any{"path": []any{"iss"}, "operator": "EQUALS", "values": []any{"https://issuer"}},
			map[string]any{"path": []any{"aud"}, "operator": "EQUALS", "values": []any{"https://network.twingate.com"}},
			map[string]any{"path": []any{"repository_owner_id"}, "operator": "EQUALS", "values": []any{"1234"}},
		},
	}, request.Variables)
}

func TestWorkloadIdentityIssuerReadUpdateDelete(t *testing.T) {
	client, requests := mockedClient(t,
		`{"data":{"wifIssuer":`+testIssuerJSON+`}}`,
		`{"data":{"wifIssuerUpdate":{"ok":true,"error":null,"entity":`+testIssuerJSON+`}}}`,
		`{"data":{"wifIssuerDelete":{"ok":true,"error":null}}}`,
	)

	issuer, err := client.ReadWorkloadIdentityIssuer(t.Context(), "issuer-id")
	require.NoError(t, err)
	assert.Equal(t, testIssuer(), issuer)

	issuer, err = client.UpdateWorkloadIdentityIssuer(t.Context(), "issuer-id", "issuer")
	require.NoError(t, err)
	assert.Equal(t, testIssuer(), issuer)
	assert.Equal(t, map[string]any{"id": "issuer-id", "name": "issuer"}, (*requests)[1].Variables)

	require.NoError(t, client.DeleteWorkloadIdentityIssuer(t.Context(), "issuer-id"))
	assert.Equal(t, map[string]any{"id": "issuer-id"}, (*requests)[2].Variables)
}

func TestTrustedWorkloadCreate(t *testing.T) {
	client, requests := mockedClient(t, `{"data":{"trustedWorkloadCreate":{"ok":true,"error":null,"entity":`+testWorkloadJSON+`}}}`)

	input := testWorkload()
	input.Claims.Additional[0].Values = nil

	workload, err := client.CreateTrustedWorkload(t.Context(), input)

	require.NoError(t, err)
	assert.Equal(t, testWorkload(), workload)

	request := (*requests)[0]
	assert.Contains(t, request.Query, "$issuerId:ID!")
	assert.Contains(t, request.Query, "$principalIds:[ID!]!")
	assert.Equal(t, map[string]any{
		"name":         "workload",
		"issuerId":     "issuer-id",
		"principalIds": []any{"sa-id"},
		"claimRequirements": []any{
			map[string]any{"path": []any{"repository"}, "operator": "EQUALS", "values": []any{"owner/one"}},
			// values are non-null in the API
			map[string]any{"path": []any{"environment"}, "operator": "EXISTS", "values": []any{}},
		},
	}, request.Variables)
}

func TestTrustedWorkloadReadUpdateDelete(t *testing.T) {
	client, requests := mockedClient(t,
		`{"data":{"trustedWorkload":`+testWorkloadJSON+`}}`,
		`{"data":{"trustedWorkloadUpdate":{"ok":true,"error":null,"entity":`+testWorkloadJSON+`}}}`,
		`{"data":{"trustedWorkloadDelete":{"ok":true,"error":null}}}`,
	)

	workload, err := client.ReadTrustedWorkload(t.Context(), "workload-id")
	require.NoError(t, err)
	assert.Equal(t, testWorkload(), workload)

	workload, err = client.UpdateTrustedWorkload(t.Context(), testWorkload())
	require.NoError(t, err)
	assert.Equal(t, testWorkload(), workload)

	variables := (*requests)[1].Variables
	assert.Equal(t, "workload-id", variables["id"])
	assert.Equal(t, []any{"sa-id"}, variables["principalIds"])
	assert.Len(t, variables["claimRequirements"], 2)

	require.NoError(t, client.DeleteTrustedWorkload(t.Context(), "workload-id"))
	assert.Equal(t, map[string]any{"id": "workload-id"}, (*requests)[2].Variables)
}

func TestWorkloadIdentityReadLists(t *testing.T) {
	page := func(field, node, endCursor string, hasNext bool) string {
		raw, err := json.Marshal(map[string]any{"data": map[string]any{field: map[string]any{
			"pageInfo": map[string]any{"endCursor": endCursor, "hasNextPage": hasNext},
			"edges":    []any{map[string]any{"node": json.RawMessage(node)}},
		}}})
		require.NoError(t, err)

		return string(raw)
	}

	cases := map[string]struct {
		field      string
		node       string
		cursor     string
		filterType string
		read       func(client *Client, name, issuerType string) (int, error)
	}{
		"issuers": {
			field: "wifIssuers", node: testIssuerJSON, cursor: "wifIssuersEndCursor", filterType: "$filter:WIFIssuerFilterInput$",
			read: func(client *Client, name, issuerType string) (int, error) {
				items, err := client.ReadWorkloadIdentityIssuers(context.Background(), name, issuerType)

				return len(items), err
			},
		},
		"workloads": {
			field: "trustedWorkloads", node: testWorkloadJSON, cursor: "trustedWorkloadsEndCursor", filterType: "$filter:TrustedWorkloadFilterInput$",
			read: func(client *Client, name, issuerType string) (int, error) {
				items, err := client.ReadTrustedWorkloads(context.Background(), name, issuerType)

				return len(items), err
			},
		},
	}

	for name, c := range cases {
		t.Run(name+" - paginated and filtered", func(t *testing.T) {
			client, requests := mockedClient(t, page(c.field, c.node, "cursor-1", true), page(c.field, c.node, "cursor-2", false))

			count, err := c.read(client, "name", "AWS_EKS")
			require.NoError(t, err)
			assert.Equal(t, 2, count)

			first, second := (*requests)[0], (*requests)[1]
			// no `!` after the type, as the filter is nullable
			assert.Contains(t, first.Query, c.filterType)
			assert.Nil(t, first.Variables[c.cursor])
			assert.Equal(t, "cursor-1", second.Variables[c.cursor])

			filter := first.Variables["filter"].(map[string]any)
			assert.Equal(t, "name", filter["name"].(map[string]any)["eq"])
			assert.Equal(t, map[string]any{"in": []any{"AWS_EKS"}}, filter["issuerType"])
			assert.Equal(t, filter, second.Variables["filter"])
		})

		t.Run(name+" - no filter", func(t *testing.T) {
			client, requests := mockedClient(t, page(c.field, c.node, "", false))

			count, err := c.read(client, "", "")
			require.NoError(t, err)
			assert.Equal(t, 1, count)
			assert.Nil(t, (*requests)[0].Variables["filter"])
		})

		t.Run(name+" - filter by type only", func(t *testing.T) {
			client, requests := mockedClient(t, page(c.field, c.node, "", false))

			_, err := c.read(client, "", "AWS_EKS")
			require.NoError(t, err)
			assert.Nil(t, (*requests)[0].Variables["filter"].(map[string]any)["name"])
		})

		t.Run(name+" - empty", func(t *testing.T) {
			client, _ := mockedClient(t, `{"data":{"`+c.field+`":{"pageInfo":{"endCursor":"","hasNextPage":false},"edges":[]}}}`)

			count, err := c.read(client, "name", "")
			require.NoError(t, err)
			assert.Zero(t, count)
		})

		t.Run(name+" - errors", func(t *testing.T) {
			failure := `{"errors":[{"message":"server error"}]}`

			client, _ := mockedClient(t, failure)
			_, err := c.read(client, "name", "")
			require.ErrorContains(t, err, "server error")

			httpmock.DeactivateAndReset()

			client, _ = mockedClient(t, page(c.field, c.node, "cursor-1", true), failure)
			_, err = c.read(client, "name", "")
			require.ErrorContains(t, err, "server error")
		})
	}
}

func TestWorkloadIdentityErrors(t *testing.T) {
	calls := map[string]struct {
		field string
		call  func(client *Client) error
	}{
		"create issuer": {"wifIssuerCreate", func(client *Client) error {
			_, err := client.CreateWorkloadIdentityIssuer(context.Background(), testIssuer())

			return err
		}},
		"read issuer": {"wifIssuer", func(client *Client) error {
			_, err := client.ReadWorkloadIdentityIssuer(context.Background(), "id")

			return err
		}},
		"update issuer": {"wifIssuerUpdate", func(client *Client) error {
			_, err := client.UpdateWorkloadIdentityIssuer(context.Background(), "id", "name")

			return err
		}},
		"create workload": {"trustedWorkloadCreate", func(client *Client) error {
			_, err := client.CreateTrustedWorkload(context.Background(), testWorkload())

			return err
		}},
		"read workload": {"trustedWorkload", func(client *Client) error {
			_, err := client.ReadTrustedWorkload(context.Background(), "id")

			return err
		}},
		"update workload": {"trustedWorkloadUpdate", func(client *Client) error {
			_, err := client.UpdateTrustedWorkload(context.Background(), testWorkload())

			return err
		}},
	}

	for name, c := range calls {
		t.Run(name, func(t *testing.T) {
			client, _ := mockedClient(t, `{"errors":[{"message":"server error"}]}`)
			require.ErrorContains(t, c.call(client), "server error")

			httpmock.DeactivateAndReset()

			empty := `{"data":{"` + c.field + `":{"ok":true,"error":null,"entity":null}}}`
			if c.field == "wifIssuer" || c.field == "trustedWorkload" {
				empty = `{"data":{"` + c.field + `":null}}`
			}

			client, _ = mockedClient(t, empty)
			require.ErrorIs(t, c.call(client), ErrGraphqlResultIsEmpty)
		})
	}

	t.Run("mutation is rejected", func(t *testing.T) {
		client, _ := mockedClient(t, `{"data":{"wifIssuerDelete":{"ok":false,"error":"issuer is in use"}}}`)
		require.ErrorContains(t, client.DeleteWorkloadIdentityIssuer(t.Context(), "id"), "issuer is in use")
	})
}

func TestWorkloadIdentityRequiredArguments(t *testing.T) {
	client, _ := mockedClient(t)
	ctx := t.Context()

	_, err := client.CreateWorkloadIdentityIssuer(ctx, nil)
	require.ErrorIs(t, err, ErrGraphqlNameIsEmpty)
	_, err = client.ReadWorkloadIdentityIssuer(ctx, "")
	require.ErrorIs(t, err, ErrGraphqlIDIsEmpty)
	_, err = client.UpdateWorkloadIdentityIssuer(ctx, "", "name")
	require.ErrorIs(t, err, ErrGraphqlIDIsEmpty)
	_, err = client.UpdateWorkloadIdentityIssuer(ctx, "id", "")
	require.ErrorIs(t, err, ErrGraphqlNameIsEmpty)
	require.ErrorIs(t, client.DeleteWorkloadIdentityIssuer(ctx, ""), ErrGraphqlIDIsEmpty)

	_, err = client.CreateTrustedWorkload(ctx, nil)
	require.ErrorIs(t, err, ErrGraphqlNameIsEmpty)
	_, err = client.ReadTrustedWorkload(ctx, "")
	require.ErrorIs(t, err, ErrGraphqlIDIsEmpty)
	_, err = client.UpdateTrustedWorkload(ctx, nil)
	require.ErrorIs(t, err, ErrGraphqlIDIsEmpty)
	_, err = client.UpdateTrustedWorkload(ctx, &model.TrustedWorkload{ID: "id"})
	require.ErrorIs(t, err, ErrGraphqlNameIsEmpty)
	require.ErrorIs(t, client.DeleteTrustedWorkload(ctx, ""), ErrGraphqlIDIsEmpty)
}
