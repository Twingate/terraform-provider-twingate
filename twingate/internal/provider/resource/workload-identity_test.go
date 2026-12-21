package resource

import (
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/workloadidentity"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	issuerEntityJSON = `{"id":"issuer-id","name":"issuer","type":"GITHUB_ACTIONS","claimRequirements":[
		{"path":["iss"],"operator":"EQUALS","values":["https://issuer"]},
		{"path":["aud"],"operator":"EQUALS","values":["https://network.twingate.com"]},
		{"path":["repository_owner_id"],"operator":"EQUALS","values":["1234"]}]}`

	workloadEntityJSON = `{"id":"workload-id","name":"workload","issuer":{"id":"issuer-id","type":"GITHUB_ACTIONS"},
		"principals":{"edges":[{"node":{"__typename":"ServiceAccount","id":"sa-id"}}]},
		"claimRequirements":[{"path":["repository"],"operator":"EQUALS","values":["owner/one"]}]}`

	issuerReadJSON = `{"data":{"wifIssuer":` + issuerEntityJSON + `}}`
	serverErrJSON  = `{"errors":[{"message":"server error"}]}`
)

func mutationJSON(name, entity string) string {
	return `{"data":{"` + name + `":{"ok":true,"error":null,"entity":` + entity + `}}}`
}

func issuerModel() workloadidentity.IssuerModel {
	return workloadidentity.IssuerModel{
		ID:            types.StringValue("issuer-id"),
		Name:          types.StringValue("issuer"),
		Type:          types.StringValue(model.WorkloadIdentityIssuerTypeGitHubActions),
		IssuerURL:     types.StringValue("https://issuer"),
		GitHubActions: &workloadidentity.IssuerGitHubActions{RepositoryOwnerID: types.StringValue("1234")},
	}
}

func workloadModel() workloadidentity.TrustedWorkloadModel {
	return workloadidentity.TrustedWorkloadModel{
		ID:                types.StringValue("workload-id"),
		Name:              types.StringValue("workload"),
		IssuerID:          types.StringValue("issuer-id"),
		ServiceAccountIDs: utils.MakeStringSet([]string{"sa-id"}),
		GitHubActions: &workloadidentity.GitHubActions{
			Repositories:  utils.MakeStringSet([]string{"owner/one"}),
			RepositoryIDs: types.SetNull(types.StringType),
		},
	}
}

func configuredIssuer(t *testing.T, responses ...string) (*workloadIdentityIssuer, *[]string) {
	t.Helper()

	apiClient, requests := newSequencedMockedClient(t, responses...)
	res := &workloadIdentityIssuer{}
	resp := &resource.ConfigureResponse{}
	res.Configure(t.Context(), resource.ConfigureRequest{ProviderData: &providerdata.ProviderData{
		Client: apiClient,
		Config: providerdata.Config{Network: "network", URL: "twingate.com", RegionalURL: "https://network.us2.twingate.com"},
	}}, resp)
	require.False(t, resp.Diagnostics.HasError())

	return res, requests
}

func configuredWorkload(t *testing.T, responses ...string) (*trustedWorkload, *[]string) {
	t.Helper()

	apiClient, requests := newSequencedMockedClient(t, responses...)
	res := &trustedWorkload{}
	res.Configure(t.Context(), resource.ConfigureRequest{ProviderData: &providerdata.ProviderData{Client: apiClient}}, &resource.ConfigureResponse{})

	return res, requests
}

func TestWorkloadIdentityIssuerCreate(t *testing.T) {
	res, requests := configuredIssuer(t, mutationJSON("wifIssuerCreate", issuerEntityJSON))

	plan := issuerModel()
	plan.ID = types.StringUnknown()

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	var state workloadidentity.IssuerModel
	readStateInto(t, resp.State, &state)
	assert.Equal(t, issuerModel(), state)

	// the audience is the URL of the network, not the regional one
	claims := requestVariable(t, (*requests)[0], "claimRequirements").([]any)
	assert.Contains(t, claims, map[string]any{"path": []any{"aud"}, "operator": "EQUALS", "values": []any{"https://network.twingate.com"}})
}

func TestWorkloadIdentityIssuerReadUpdateDelete(t *testing.T) {
	t.Run("read", func(t *testing.T) {
		res, _ := configuredIssuer(t, issuerReadJSON)
		state := stateOf(t, res, issuerModel())
		resp := &resource.ReadResponse{State: state}
		res.Read(t.Context(), resource.ReadRequest{State: state}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

		var result workloadidentity.IssuerModel
		readStateInto(t, resp.State, &result)
		assert.Equal(t, issuerModel(), result)
	})

	t.Run("read removes missing issuer from state", func(t *testing.T) {
		res, _ := configuredIssuer(t, `{"data":{"wifIssuer":null}}`)
		state := stateOf(t, res, issuerModel())
		resp := &resource.ReadResponse{State: state}
		res.Read(t.Context(), resource.ReadRequest{State: state}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.True(t, resp.State.Raw.IsNull())
	})

	t.Run("update sends only the name", func(t *testing.T) {
		res, requests := configuredIssuer(t, mutationJSON("wifIssuerUpdate", issuerEntityJSON))
		resp := &resource.UpdateResponse{State: stateOf(t, res, issuerModel())}
		res.Update(t.Context(), resource.UpdateRequest{Plan: planOf(t, res, issuerModel())}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Equal(t, "issuer", requestVariable(t, (*requests)[0], "name"))
		assert.NotContains(t, (*requests)[0], `"claimRequirements":`)
	})

	t.Run("delete", func(t *testing.T) {
		res, requests := configuredIssuer(t, `{"data":{"wifIssuerDelete":{"ok":true,"error":null}}}`)
		resp := &resource.DeleteResponse{}
		res.Delete(t.Context(), resource.DeleteRequest{State: stateOf(t, res, issuerModel())}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Equal(t, "issuer-id", requestVariable(t, (*requests)[0], "id"))
	})
}

func TestTrustedWorkloadCreate(t *testing.T) {
	res, requests := configuredWorkload(t, issuerReadJSON, mutationJSON("trustedWorkloadCreate", workloadEntityJSON))

	plan := workloadModel()
	plan.ID = types.StringUnknown()

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	var state workloadidentity.TrustedWorkloadModel
	readStateInto(t, resp.State, &state)
	assert.Equal(t, workloadModel(), state)
	assert.Equal(t, []any{"sa-id"}, requestVariable(t, (*requests)[1], "principalIds"))
}

func TestTrustedWorkloadIssuerTypeMismatch(t *testing.T) {
	kubernetes := workloadModel()
	kubernetes.GitHubActions = nil
	kubernetes.KubernetesServiceAccounts = []workloadidentity.KubernetesServiceAccount{{Name: types.StringValue("app"), Namespace: types.StringValue("prod")}}

	circleCI := workloadModel()
	circleCI.GitHubActions = nil
	circleCI.CircleCI = &workloadidentity.CircleCI{ProjectID: types.StringValue("project"), Repositories: types.SetNull(types.StringType)}

	for name, plan := range map[string]workloadidentity.TrustedWorkloadModel{"kubernetes_service_accounts": kubernetes, "circleci": circleCI} {
		t.Run(name, func(t *testing.T) {
			// any request besides reading the issuer fails the test
			res, _ := configuredWorkload(t, issuerReadJSON)
			createResp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, createResp)
			require.True(t, createResp.Diagnostics.HasError())
			assert.Contains(t, createResp.Diagnostics[0].Detail(), name)
			assert.Contains(t, createResp.Diagnostics[0].Detail(), "GITHUB_ACTIONS")

			res, _ = configuredWorkload(t, issuerReadJSON)
			updateResp := &resource.UpdateResponse{State: stateOf(t, res, workloadModel())}
			res.Update(t.Context(), resource.UpdateRequest{Plan: planOf(t, res, plan)}, updateResp)
			require.True(t, updateResp.Diagnostics.HasError())
		})
	}
}

func TestTrustedWorkloadReadUpdateDelete(t *testing.T) {
	readJSON := `{"data":{"trustedWorkload":` + workloadEntityJSON + `}}`

	t.Run("read", func(t *testing.T) {
		res, _ := configuredWorkload(t, readJSON)
		state := stateOf(t, res, workloadModel())
		resp := &resource.ReadResponse{State: state}
		res.Read(t.Context(), resource.ReadRequest{State: state}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

		var result workloadidentity.TrustedWorkloadModel
		readStateInto(t, resp.State, &result)
		assert.Equal(t, workloadModel(), result)
	})

	t.Run("read keeps declared empty additional claims", func(t *testing.T) {
		res, _ := configuredWorkload(t, readJSON)
		prior := workloadModel()
		prior.AdditionalClaims = []workloadidentity.AdditionalClaim{}
		state := stateOf(t, res, prior)
		resp := &resource.ReadResponse{State: state}
		res.Read(t.Context(), resource.ReadRequest{State: state}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

		var result workloadidentity.TrustedWorkloadModel
		readStateInto(t, resp.State, &result)
		assert.Equal(t, prior, result)
	})

	t.Run("read removes missing workload from state", func(t *testing.T) {
		res, _ := configuredWorkload(t, `{"data":{"trustedWorkload":null}}`)
		state := stateOf(t, res, workloadModel())
		resp := &resource.ReadResponse{State: state}
		res.Read(t.Context(), resource.ReadRequest{State: state}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.True(t, resp.State.Raw.IsNull())
	})

	t.Run("update", func(t *testing.T) {
		res, requests := configuredWorkload(t, issuerReadJSON, mutationJSON("trustedWorkloadUpdate", workloadEntityJSON))
		resp := &resource.UpdateResponse{State: stateOf(t, res, workloadModel())}
		res.Update(t.Context(), resource.UpdateRequest{Plan: planOf(t, res, workloadModel())}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Equal(t, "workload-id", requestVariable(t, (*requests)[1], "id"))
	})

	t.Run("delete", func(t *testing.T) {
		res, requests := configuredWorkload(t, `{"data":{"trustedWorkloadDelete":{"ok":true,"error":null}}}`)
		resp := &resource.DeleteResponse{}
		res.Delete(t.Context(), resource.DeleteRequest{State: stateOf(t, res, workloadModel())}, resp)
		require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		assert.Equal(t, "workload-id", requestVariable(t, (*requests)[0], "id"))
	})
}

func TestWorkloadIdentityAPIErrors(t *testing.T) {
	t.Run("issuer", func(t *testing.T) {
		res, _ := configuredIssuer(t, serverErrJSON)
		resp := &resource.CreateResponse{State: nullStateOf(t, res)}
		res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, issuerModel())}, resp)
		require.True(t, resp.Diagnostics.HasError())
	})

	t.Run("missing issuer of a workload", func(t *testing.T) {
		res, _ := configuredWorkload(t, `{"data":{"wifIssuer":null}}`)
		resp := &resource.CreateResponse{State: nullStateOf(t, res)}
		res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, workloadModel())}, resp)
		require.True(t, resp.Diagnostics.HasError())
		assert.Contains(t, resp.Diagnostics[0].Detail(), "issuer-id")
	})

	t.Run("workload", func(t *testing.T) {
		res, _ := configuredWorkload(t, issuerReadJSON, serverErrJSON)
		resp := &resource.CreateResponse{State: nullStateOf(t, res)}
		res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, workloadModel())}, resp)
		require.True(t, resp.Diagnostics.HasError())
	})
}

// Values coming from other resources are unknown during validation and must not be rejected.
func TestWorkloadIdentityValidateConfigWithUnknowns(t *testing.T) {
	issuer := issuerModel()
	issuer.Type = types.StringUnknown()

	issuerRes := &workloadIdentityIssuer{}
	resp := &resource.ValidateConfigResponse{}
	issuerRes.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: configOf(t, issuerRes, issuer)}, resp)
	assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	path := types.ListValueMust(types.StringType, []attr.Value{types.StringValue("repository")})
	claims := map[string]workloadidentity.AdditionalClaim{
		"operator": {Path: path, Operator: types.StringUnknown(), Values: types.SetNull(types.StringType)},
		"path":     {Path: types.ListUnknown(types.StringType), Operator: types.StringValue("EQUALS"), Values: utils.MakeStringSet([]string{"a"})},
		"path element": {
			Path:     types.ListValueMust(types.StringType, []attr.Value{types.StringUnknown()}),
			Operator: types.StringValue("EQUALS"),
			Values:   utils.MakeStringSet([]string{"a"}),
		},
		"values": {
			Path:     types.ListValueMust(types.StringType, []attr.Value{types.StringValue("ref")}),
			Operator: types.StringValue("EQUALS"),
			Values:   types.SetUnknown(types.StringType),
		},
	}

	for name, claim := range claims {
		t.Run(name, func(t *testing.T) {
			workload := workloadModel()
			workload.AdditionalClaims = []workloadidentity.AdditionalClaim{claim}

			res := &trustedWorkload{}
			resp := &resource.ValidateConfigResponse{}
			res.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: configOf(t, res, workload)}, resp)
			assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
		})
	}
}

func configOf(t *testing.T, res resource.Resource, model any) tfsdk.Config {
	t.Helper()

	plan := planOf(t, res, model)

	return tfsdk.Config{Schema: plan.Schema, Raw: plan.Raw}
}
