package resource

import (
	"context"
	"fmt"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	tfattr "github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testGCPServiceAccount = "viewer@proj.iam.gserviceaccount.com"

func passwordAuth(user string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{Password: &model.PostgreSQLPasswordAuth{User: user, Credential: "cred-" + user}}
}

func awsIAMAuth(user string, roleARN *string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: user, Region: "us-east-1", AssumeRoleARN: roleARN}}
}

func gcpIAMAuth(serviceAccount string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: serviceAccount}}
}

func authsSet(t *testing.T, auths ...model.PostgreSQLAuth) types.Set {
	t.Helper()

	set, diags := postgresqlAuthsToTerraform(auths)
	require.False(t, diags.HasError(), diags)

	return set
}

// authElement builds one auths entry from raw method objects, so tests can
// express entries the model cannot: no method, several methods, unknowns.
func authElement(t *testing.T, password, awsIAM, gcpIAM types.Object) types.Object {
	t.Helper()

	obj, diags := types.ObjectValue(postgresqlAuthAttributeTypes, map[string]tfattr.Value{
		attr.Password: password,
		attr.AWSIAM:   awsIAM,
		attr.GCPIAM:   gcpIAM,
	})
	require.False(t, diags.HasError(), diags)

	return obj
}

func authsSetOf(t *testing.T, elements ...tfattr.Value) types.Set {
	t.Helper()

	set, diags := types.SetValue(types.ObjectType{AttrTypes: postgresqlAuthAttributeTypes}, elements)
	require.False(t, diags.HasError(), diags)

	return set
}

func passwordObject(user types.String) types.Object {
	return types.ObjectValueMust(postgresqlPasswordAuthAttributeTypes, map[string]tfattr.Value{
		attr.User:       user,
		attr.Credential: types.StringValue("cred"),
	})
}

func nullPassword() types.Object {
	return types.ObjectNull(postgresqlPasswordAuthAttributeTypes)
}

func nullAWSIAM() types.Object {
	return types.ObjectNull(postgresqlAWSIAMAuthAttributeTypes)
}

func nullGCPIAM() types.Object {
	return types.ObjectNull(postgresqlGCPIAMAuthAttributeTypes)
}

func upstreamObject(t *testing.T, port int64, tlsMode types.String) types.Object {
	t.Helper()

	obj, diags := types.ObjectValue(postgresqlUpstreamAttributeTypes, map[string]tfattr.Value{
		attr.Port:    types.Int64Value(port),
		attr.TLSMode: tlsMode,
	})
	require.False(t, diags.HasError(), diags)

	return obj
}

func testPostgreSQLModel(t *testing.T, auths types.Set, upstream types.Object) postgresqlResourceModel {
	t.Helper()

	downstream, diags := postgresqlDownstreamObject(t.Context(), model.PostgreSQLDownstream{Port: model.DefaultPostgreSQLPort})
	require.False(t, diags.HasError(), diags)

	return postgresqlResourceModel{
		ID:               types.StringUnknown(),
		Name:             types.StringValue(testResourceName),
		Address:          types.StringValue(testResourceAddress),
		GatewayID:        types.StringValue(testGatewayID),
		RemoteNetworkID:  types.StringValue(testRemoteNetworkID),
		IsVisible:        types.BoolValue(true),
		Alias:            types.StringNull(),
		SecurityPolicyID: types.StringNull(),
		Tags:             types.MapNull(types.StringType),
		TagsAll:          types.MapNull(types.StringType),
		Database:         types.StringValue("orders"),
		Downstream:       downstream,
		Upstream:         upstream,
		Auths:            auths,
		AccessPolicy:     makeObjectsSetNull(t.Context(), accessPolicyAttributeTypes()),
		GroupAccess:      makeObjectsSetNull(t.Context(), accessGroupAttributeTypes()),
	}
}

func validatePostgreSQLConfig(t *testing.T, config postgresqlResourceModel) []string {
	t.Helper()

	res := &postgresqlResource{}
	plan := planOf(t, res, config)

	resp := &resource.ValidateConfigResponse{}
	res.ValidateConfig(t.Context(), resource.ValidateConfigRequest{
		Config: tfsdk.Config{Schema: plan.Schema, Raw: plan.Raw},
	}, resp)

	summaries := make([]string, 0, len(resp.Diagnostics))
	for _, d := range resp.Diagnostics.Errors() {
		summaries = append(summaries, d.Summary())
	}

	return summaries
}

func TestPostgreSQLResourceValidateConfig(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/db"

	cases := []struct {
		name     string
		auths    func(t *testing.T) types.Set
		upstream func(t *testing.T) types.Object
		expected []string
	}{
		{
			name:  "single password auth with TLS NONE - valid",
			auths: func(t *testing.T) types.Set { return authsSet(t, passwordAuth("viewer")) },
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
		{
			name: "one auth of each type with distinct users - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds", &roleARN), gcpIAMAuth(testGCPServiceAccount))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyCA))
			},
		},
		{
			name:  "IAM auth with omitted upstream - default VERIFY_FULL accepted",
			auths: func(t *testing.T) types.Set { return authsSet(t, awsIAMAuth("rds", nil)) },
			upstream: func(_ *testing.T) types.Object {
				return types.ObjectNull(postgresqlUpstreamAttributeTypes)
			},
		},
		{
			name:  "IAM auth with unknown TLS mode - deferred",
			auths: func(t *testing.T) types.Set { return authsSet(t, gcpIAMAuth(testGCPServiceAccount)) },
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringUnknown())
			},
		},
		{
			name:  "AWS IAM auth with TLS NONE - invalid TLS mode",
			auths: func(t *testing.T) types.Set { return authsSet(t, awsIAMAuth("rds", nil)) },
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
			expected: []string{"Invalid upstream TLS mode"},
		},
		{
			name: "GCP IAM auth with TLS INSECURE - invalid TLS mode",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeInsecure))
			},
			expected: []string{"Invalid upstream TLS mode"},
		},
		{
			name:  "password and AWS IAM share a user - duplicate",
			auths: func(t *testing.T) types.Set { return authsSet(t, passwordAuth("viewer"), awsIAMAuth("viewer", nil)) },
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "password user equals GCP IAM database user - duplicate",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer@proj.iam"), gcpIAMAuth(testGCPServiceAccount))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "entry with no method - invalid entry",
			auths: func(t *testing.T) types.Set {
				return authsSetOf(t, authElement(t, nullPassword(), nullAWSIAM(), nullGCPIAM()))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Invalid auths entry"},
		},
		{
			name: "entry with two methods - invalid entry",
			auths: func(t *testing.T) types.Set {
				gcp := types.ObjectValueMust(postgresqlGCPIAMAuthAttributeTypes, map[string]tfattr.Value{
					attr.ImpersonateServiceAccount: types.StringValue(testGCPServiceAccount),
				})

				return authsSetOf(t, authElement(t, passwordObject(types.StringValue("viewer")), nullAWSIAM(), gcp))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Invalid auths entry"},
		},
		{
			name: "unknown method or user - deferred",
			auths: func(t *testing.T) types.Set {
				return authsSetOf(t,
					authElement(t, types.ObjectUnknown(postgresqlPasswordAuthAttributeTypes), nullAWSIAM(), nullGCPIAM()),
					authElement(t, passwordObject(types.StringUnknown()), nullAWSIAM(), nullGCPIAM()),
					authElement(t, passwordObject(types.StringValue("viewer")), nullAWSIAM(), nullGCPIAM()),
				)
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
		{
			name: "unknown auths - skipped",
			auths: func(_ *testing.T) types.Set {
				return types.SetUnknown(types.ObjectType{AttrTypes: postgresqlAuthAttributeTypes})
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			actual := validatePostgreSQLConfig(t, testPostgreSQLModel(t, c.auths(t), c.upstream(t)))

			if len(c.expected) == 0 {
				assert.Empty(t, actual)
			} else {
				assert.Equal(t, c.expected, actual)
			}
		})
	}
}

func TestPostgreSQLAuthsRoundTrip(t *testing.T) {
	roleARN := "arn:aws:iam::123456789012:role/db"
	auths := []model.PostgreSQLAuth{
		passwordAuth("viewer"),
		awsIAMAuth("rds", &roleARN),
		awsIAMAuth("rds2", nil),
		gcpIAMAuth(testGCPServiceAccount),
	}

	var diagnostics diag.Diagnostics

	actual := postgresqlAuthsFromTerraform(t.Context(), authsSet(t, auths...), &diagnostics)

	require.False(t, diagnostics.HasError(), diagnostics)
	assert.ElementsMatch(t, auths, actual)
}

func TestPostgreSQLStreamsFallBackToDefaults(t *testing.T) {
	ctx := context.Background()
	var diagnostics diag.Diagnostics

	assert.Equal(t, model.PostgreSQLDownstream{Port: model.DefaultPostgreSQLPort},
		postgresqlDownstreamFromTerraform(ctx, types.ObjectNull(postgresqlDownstreamAttributeTypes), &diagnostics))
	assert.Equal(t, model.PostgreSQLUpstream{Port: model.DefaultPostgreSQLPort, TLSMode: model.TLSClientModeVerifyFull},
		postgresqlUpstreamFromTerraform(ctx, types.ObjectUnknown(postgresqlUpstreamAttributeTypes), &diagnostics))
	assert.Equal(t, model.PostgreSQLUpstream{Port: 6432, TLSMode: model.TLSClientModeVerifyFull},
		postgresqlUpstreamFromTerraform(ctx, upstreamObject(t, 6432, types.StringNull()), &diagnostics))
	assert.False(t, diagnostics.HasError(), diagnostics)
}

func postgreSQLEntityResponse(mutation, tlsMode string) string {
	return fmt.Sprintf(`{"data":{%q:{"ok":true,"error":null,"entity":{"id":%q,"name":%q,"address":{"value":%q},`+
		`"remoteNetwork":{"id":%q},"gateway":{"id":%q},"isVisible":true,"alias":"","securityPolicy":null,`+
		`"tags":[],"approvalMode":"","accessPolicy":null,"database":"orders","downstream":{"port":5432},`+
		`"upstream":{"port":5432,"tlsMode":%q},"auths":[`+
		`{"__typename":"PostgreSQLPasswordAuth","user":"viewer","credential":"cred-viewer"},`+
		`{"__typename":"PostgreSQLGCPIAMAuth","impersonateServiceAccount":%q}]}}}}`,
		mutation, testResourceID, testResourceName, testResourceAddress, testRemoteNetworkID, testGatewayID, tlsMode, testGCPServiceAccount)
}

func expectedAuthsVariable() []any {
	return []any{
		map[string]any{"password": map[string]any{"user": "viewer", "credential": "cred-viewer"}},
		map[string]any{"gcpIam": map[string]any{"impersonateServiceAccount": testGCPServiceAccount}},
	}
}

func TestPostgreSQLResourceCreate(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceCreate", model.TLSClientModeVerifyFull))
	res := &postgresqlResource{client: apiClient}

	auths := authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))
	plan := testPostgreSQLModel(t, auths, upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull)))

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.Equal(t, "orders", requestVariable(t, *requestBody, "database"))
	assert.Equal(t, map[string]any{"port": float64(5432)}, requestVariable(t, *requestBody, "downstream"))
	assert.Equal(t, map[string]any{"port": float64(5432), "tlsMode": model.TLSClientModeVerifyFull}, requestVariable(t, *requestBody, "upstream"))
	assert.ElementsMatch(t, expectedAuthsVariable(), requestVariable(t, *requestBody, "auths"))

	var state postgresqlResourceModel

	readStateInto(t, resp.State, &state)
	assert.Equal(t, types.StringValue(testResourceID), state.ID)
	assert.Equal(t, types.StringValue("orders"), state.Database)
	assert.True(t, auths.Equal(state.Auths), "auths in state: %s", state.Auths)
}

func TestPostgreSQLResourceUpdate(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceUpdate", model.TLSClientModeVerifyCA))
	res := &postgresqlResource{client: apiClient}

	stateModel := testPostgreSQLModel(t, authsSet(t, passwordAuth("old")), upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone)))
	stateModel.ID = types.StringValue(testResourceID)

	auths := authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))
	planModel := testPostgreSQLModel(t, auths, upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyCA)))
	planModel.ID = types.StringValue(testResourceID)

	resp := &resource.UpdateResponse{State: stateOf(t, res, stateModel)}
	res.Update(t.Context(), resource.UpdateRequest{
		Plan:  planOf(t, res, planModel),
		State: stateOf(t, res, stateModel),
	}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.Equal(t, testResourceID, requestVariable(t, *requestBody, "id"))
	assert.Equal(t, map[string]any{"port": float64(5432), "tlsMode": model.TLSClientModeVerifyCA}, requestVariable(t, *requestBody, "upstream"))
	assert.ElementsMatch(t, expectedAuthsVariable(), requestVariable(t, *requestBody, "auths"))

	var state postgresqlResourceModel

	readStateInto(t, resp.State, &state)
	assert.True(t, auths.Equal(state.Auths), "auths in state: %s", state.Auths)
	assert.True(t, planModel.Upstream.Equal(state.Upstream), "upstream in state: %s", state.Upstream)
}

func TestPostgreSQLResourceReadRemovesMissing(t *testing.T) {
	apiClient, _ := newMockedClient(t, `{"data":{"resource":null}}`)
	res := &postgresqlResource{client: apiClient}

	stateModel := testPostgreSQLModel(t, authsSet(t, passwordAuth("viewer")), upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone)))
	stateModel.ID = types.StringValue(testResourceID)

	resp := &resource.ReadResponse{State: stateOf(t, res, stateModel)}
	res.Read(t.Context(), resource.ReadRequest{State: stateOf(t, res, stateModel)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}
