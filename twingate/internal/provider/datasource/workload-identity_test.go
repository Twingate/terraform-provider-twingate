package datasource

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/workloadidentity"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/jarcoal/httpmock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	issuerJSON = `{"id":"issuer-id","name":"issuer","type":"CIRCLECI","claimRequirements":[
		{"path":["iss"],"operator":"EQUALS","values":["https://issuer"]}]}`

	// the claims are created by the Admin Console
	consoleWorkloadJSON = `{"id":"workload-id","name":"workload","issuer":{"id":"issuer-id","type":"GITHUB_ACTIONS"},
		"principals":{"edges":[{"node":{"__typename":"ServiceAccount","id":"sa-id"}}]},
		"claimRequirements":[
		{"path":["repository"],"operator":"EQUALS","values":["owner/one"]},
		{"path":["ref"],"operator":"EQUALS","values":["refs/heads/main"]},
		{"path":["ref_protected"],"operator":"EQUALS","values":["true"]},
		{"path":["environment"],"operator":"EQUALS","values":["PROD"]},
		{"path":["runner_environment"],"operator":"EQUALS","values":["github-hosted"]}]}`

	kubernetesWorkloadJSON = `{"id":"workload-id","name":"workload","issuer":{"id":"issuer-id","type":"AWS_EKS"},
		"principals":{"edges":[]},
		"claimRequirements":[{"path":["sub"],"operator":"EQUALS","values":["system:serviceaccount:prod:app"]}]}`

	circleCIWorkloadJSON = `{"id":"workload-id","name":"workload","issuer":{"id":"issuer-id","type":"CIRCLECI"},
		"principals":{"edges":[]},
		"claimRequirements":[{"path":["oidc.circleci.com/project-id"],"operator":"EQUALS","values":["project"]}]}`
)

func listJSON(field, node string) string {
	return `{"data":{"` + field + `":{"pageInfo":{"endCursor":"","hasNextPage":false},"edges":[` + node + `]}}}`
}

// readDatasource reads the datasource with the given config and response of the API into result.
func readDatasource(t *testing.T, source datasource.DataSourceWithConfigure, config any, response string, result any) (*datasource.ReadResponse, string) {
	t.Helper()

	apiClient := client.NewClient(t.Context(), "https://test.twindev.com", "xxxx",
		time.Second, 0, client.DefaultAgent, "test", client.CacheOptions{})

	httpmock.ActivateNonDefault(apiClient.HTTPClient)
	t.Cleanup(httpmock.DeactivateAndReset)

	var request string

	httpmock.RegisterResponder(http.MethodPost, apiClient.GraphqlServerURL, func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		request = string(raw)

		return httpmock.NewStringResponse(http.StatusOK, response), err
	})

	configureResp := &datasource.ConfigureResponse{}
	source.Configure(t.Context(), datasource.ConfigureRequest{ProviderData: &providerdata.ProviderData{Client: apiClient}}, configureResp)
	require.False(t, configureResp.Diagnostics.HasError())

	sourceSchema := datasourceSchema(t, source)
	state := tfsdk.State{Schema: sourceSchema}
	diags := state.Set(t.Context(), config)
	require.False(t, diags.HasError(), diags)

	resp := &datasource.ReadResponse{State: tfsdk.State{Schema: sourceSchema}}
	source.Read(t.Context(), datasource.ReadRequest{Config: tfsdk.Config{Schema: sourceSchema, Raw: state.Raw}}, resp)

	if !resp.Diagnostics.HasError() {
		diags := resp.State.Get(t.Context(), result)
		require.False(t, diags.HasError(), diags)
	}

	return resp, request
}

func datasourceSchema(t *testing.T, source datasource.DataSource) schema.Schema {
	t.Helper()

	resp := &datasource.SchemaResponse{}
	source.Schema(t.Context(), datasource.SchemaRequest{}, resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	return resp.Schema
}

func TestWorkloadIdentityIssuerDatasources(t *testing.T) {
	expected := workloadidentity.IssuerModel{
		ID:        types.StringValue("issuer-id"),
		Name:      types.StringValue("issuer"),
		Type:      types.StringValue("CIRCLECI"),
		IssuerURL: types.StringValue("https://issuer"),
	}

	var issuer workloadidentity.IssuerModel

	resp, _ := readDatasource(t, &workloadIdentityIssuer{}, workloadidentity.IssuerModel{ID: types.StringValue("issuer-id")},
		`{"data":{"wifIssuer":`+issuerJSON+`}}`, &issuer)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.Equal(t, expected, issuer)

	var issuers workloadIdentityIssuersModel

	config := workloadIdentityIssuersModel{Name: types.StringValue("issuer"), IssuerType: types.StringValue("CIRCLECI")}
	resp, request := readDatasource(t, &workloadIdentityIssuers{}, config, listJSON("wifIssuers", `{"node":`+issuerJSON+`}`), &issuers)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.Equal(t, []workloadidentity.IssuerModel{expected}, issuers.WorkloadIdentityIssuers)
	assert.Contains(t, request, `"in":["CIRCLECI"]`)
}

func TestTrustedWorkloadDatasources(t *testing.T) {
	read := func(t *testing.T, response string) workloadidentity.TrustedWorkloadModel {
		t.Helper()

		var workload workloadidentity.TrustedWorkloadModel

		config := workloadidentity.TrustedWorkloadModel{ID: types.StringValue("workload-id"), ServiceAccountIDs: types.SetNull(types.StringType)}
		resp, _ := readDatasource(t, &trustedWorkload{}, config, `{"data":{"trustedWorkload":`+response+`}}`, &workload)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

		return workload
	}

	t.Run("workload created by the console", func(t *testing.T) {
		workload := read(t, consoleWorkloadJSON)
		assert.Len(t, workload.ServiceAccountIDs.Elements(), 1)
		assert.Equal(t, `["owner/one"]`, workload.GitHubActions.Repositories.String())
		assert.True(t, workload.GitHubActions.RepositoryIDs.IsNull())
		assert.Len(t, workload.AdditionalClaims, 4)
	})

	t.Run("kubernetes", func(t *testing.T) {
		workload := read(t, kubernetesWorkloadJSON)
		assert.Equal(t, []workloadidentity.KubernetesServiceAccount{{
			Name: types.StringValue("app"), Namespace: types.StringValue("prod"),
		}}, workload.KubernetesServiceAccounts)
		assert.Nil(t, workload.GitHubActions)
		assert.Nil(t, workload.AdditionalClaims)
	})

	t.Run("circleci", func(t *testing.T) {
		workload := read(t, circleCIWorkloadJSON)
		assert.Equal(t, "project", workload.CircleCI.ProjectID.ValueString())
		assert.True(t, workload.CircleCI.Repositories.IsNull())
	})

	t.Run("list", func(t *testing.T) {
		var workloads trustedWorkloadsModel

		resp, _ := readDatasource(t, &trustedWorkloads{}, trustedWorkloadsModel{Name: types.StringValue("workload")},
			listJSON("trustedWorkloads", `{"node":`+consoleWorkloadJSON+`},{"node":`+kubernetesWorkloadJSON+`}`), &workloads)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Len(t, workloads.TrustedWorkloads, 2)
	})

	t.Run("empty list", func(t *testing.T) {
		var workloads trustedWorkloadsModel

		resp, _ := readDatasource(t, &trustedWorkloads{}, trustedWorkloadsModel{Name: types.StringValue("workload")},
			listJSON("trustedWorkloads", ""), &workloads)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Empty(t, workloads.TrustedWorkloads)
	})
}

func TestWorkloadIdentityDatasourceErrors(t *testing.T) {
	id := types.StringValue("id")

	cases := map[string]struct {
		source datasource.DataSourceWithConfigure
		config any
	}{
		"issuer":    {&workloadIdentityIssuer{}, workloadidentity.IssuerModel{ID: id}},
		"issuers":   {&workloadIdentityIssuers{}, workloadIdentityIssuersModel{Name: id}},
		"workload":  {&trustedWorkload{}, workloadidentity.TrustedWorkloadModel{ID: id, ServiceAccountIDs: types.SetNull(types.StringType)}},
		"workloads": {&trustedWorkloads{}, trustedWorkloadsModel{Name: id}},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			resp, _ := readDatasource(t, c.source, c.config, `{"errors":[{"message":"server error"}]}`, nil)
			require.True(t, resp.Diagnostics.HasError())

			configureResp := &datasource.ConfigureResponse{}
			c.source.Configure(t.Context(), datasource.ConfigureRequest{}, configureResp)
			assert.False(t, configureResp.Diagnostics.HasError())

			c.source.Configure(t.Context(), datasource.ConfigureRequest{ProviderData: "invalid"}, configureResp)
			assert.True(t, configureResp.Diagnostics.HasError())
		})
	}
}
