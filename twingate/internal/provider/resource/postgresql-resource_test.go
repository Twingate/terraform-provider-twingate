package resource

import (
	"context"
	"fmt"
	"strings"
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

const (
	testGCPServiceAccount = "viewer@proj.iam.gserviceaccount.com"
	testGCPInstanceID     = "acme-db-prod"
)

func passwordAuth(user string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{Password: &model.PostgreSQLPasswordAuth{User: user, Credential: "cred-" + user}}
}

func awsIAMAuth(user string, roleARN *string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: user, Region: "us-east-1", AssumeRoleARN: roleARN}}
}

// gcpIAMAuth leaves the project unset: the Gateway then uses its own project.
func gcpIAMAuth(serviceAccount string) model.PostgreSQLAuth {
	return model.PostgreSQLAuth{GCPIAM: &model.PostgreSQLGCPIAMAuth{ImpersonateServiceAccount: serviceAccount, InstanceID: testGCPInstanceID}}
}

func gcpIAMAuthInProject(serviceAccount, projectID string) model.PostgreSQLAuth {
	auth := gcpIAMAuth(serviceAccount)
	auth.GCPIAM.ProjectID = &projectID

	return auth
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
		pamResourceModel: pamResourceModel{
			baseResourceModel: baseResourceModel{
				accessModel: accessModel{
					AccessPolicy:  makeObjectsSetNull(t.Context(), accessPolicyAttributeTypes()),
					GroupAccess:   makeObjectsSetNull(t.Context(), accessGroupAttributeTypes()),
					ServiceAccess: makeObjectsSetNull(t.Context(), accessServiceAccountAttributeTypes()),
				},
				ID:               types.StringUnknown(),
				Name:             types.StringValue(testResourceName),
				Address:          types.StringValue(testResourceAddress),
				RemoteNetworkID:  types.StringValue(testRemoteNetworkID),
				IsVisible:        types.BoolValue(true),
				Alias:            types.StringNull(),
				SecurityPolicyID: types.StringNull(),
				Tags:             types.MapNull(types.StringType),
				TagsAll:          types.MapNull(types.StringType),
			},
			GatewayID: types.StringValue(testGatewayID),
		},
		Database:   types.StringValue("orders"),
		Downstream: downstream,
		Upstream:   upstream,
		Auths:      auths,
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

func TestGCPInstanceIDRegexp(t *testing.T) {
	valid := []string{"a", "acme-db-prod", "Acme-DB-1", "123", strings.Repeat("a", 98)}
	invalid := []string{"", "test:cluster", "proj:region:instance", "acme_db", "acme db", "acme.db", strings.Repeat("a", 99)}

	for _, id := range valid {
		assert.True(t, gcpInstanceIDRegexp.MatchString(id), "expected %q to be valid", id)
	}

	for _, id := range invalid {
		assert.False(t, gcpInstanceIDRegexp.MatchString(id), "expected %q to be invalid", id)
	}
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
			// the TLS mode is ignored when no entry uses a password
			name:  "AWS IAM auth with TLS NONE - valid",
			auths: func(t *testing.T) types.Set { return authsSet(t, awsIAMAuth("rds", nil)) },
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
		{
			name: "password and GCP IAM auths with TLS INSECURE - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeInsecure))
			},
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
			name: "several password auths with distinct users and TLS NONE - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), passwordAuth("editor"), passwordAuth("admin"))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
		{
			name: "several AWS IAM auths with distinct users - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, awsIAMAuth("rds", &roleARN), awsIAMAuth("rds2", nil))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
		},
		{
			name: "several GCP IAM auths with distinct service accounts - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, gcpIAMAuth(testGCPServiceAccount), gcpIAMAuth("editor@proj.iam.gserviceaccount.com"))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyCA))
			},
		},
		{
			name: "two password auths share a user with different credentials - duplicate",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"),
					model.PostgreSQLAuth{Password: &model.PostgreSQLPasswordAuth{User: "viewer", Credential: "other"}})
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "two AWS IAM auths share a user in different regions - duplicate",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, awsIAMAuth("rds", nil),
					model.PostgreSQLAuth{AWSIAM: &model.PostgreSQLAWSIAMAuth{User: "rds", Region: "eu-west-1"}})
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "AWS IAM user equals GCP IAM database user - duplicate",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, awsIAMAuth("viewer@proj.iam", nil), gcpIAMAuth(testGCPServiceAccount))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "three auths share a user - every repeat reported",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), awsIAMAuth("viewer", nil), awsIAMAuth("viewer", &roleARN), passwordAuth("editor"))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: []string{"Duplicate database user", "Duplicate database user"},
		},
		{
			name: "password and AWS IAM auths with TLS NONE - valid",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), passwordAuth("editor"), awsIAMAuth("rds", nil))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
		},
		{
			name: "duplicate user and IAM auth over unverified TLS - duplicate",
			auths: func(t *testing.T) types.Set {
				return authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount), awsIAMAuth("viewer", nil))
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeInsecure))
			},
			expected: []string{"Duplicate database user"},
		},
		{
			name: "invalid entry next to valid ones - the others are still checked",
			auths: func(t *testing.T) types.Set {
				aws := types.ObjectValueMust(postgresqlAWSIAMAuthAttributeTypes, map[string]tfattr.Value{
					attr.User:          types.StringValue("rds"),
					attr.Region:        types.StringValue("us-east-1"),
					attr.AssumeRoleARN: types.StringNull(),
				})

				return authsSetOf(t,
					authElement(t, nullPassword(), nullAWSIAM(), nullGCPIAM()),
					authElement(t, passwordObject(types.StringValue("viewer")), nullAWSIAM(), nullGCPIAM()),
					authElement(t, nullPassword(), aws, nullGCPIAM()),
				)
			},
			upstream: func(t *testing.T) types.Object {
				return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone))
			},
			expected: []string{"Invalid auths entry"},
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
					attr.ProjectID:                 types.StringNull(),
					attr.InstanceID:                types.StringValue(testGCPInstanceID),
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
		gcpIAMAuthInProject("editor@proj.iam.gserviceaccount.com", "acme-prod"),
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
	return postgreSQLEntityResponseWithProject(mutation, tlsMode, "null")
}

// postgreSQLEntityResponseWithProject takes the GCP IAM auth's projectId as raw JSON.
func postgreSQLEntityResponseWithProject(mutation, tlsMode, projectJSON string) string {
	return fmt.Sprintf(`{"data":{%q:{"ok":true,"error":null,"entity":{"id":%q,"name":%q,"address":{"value":%q},`+
		`"remoteNetwork":{"id":%q},"gateway":{"id":%q},"isVisible":true,"alias":"","securityPolicy":null,`+
		`"tags":[],"approvalMode":"","accessPolicy":null,"database":"orders","downstream":{"port":5432},`+
		`"upstream":{"port":5432,"tlsMode":%q},"auths":[`+
		`{"__typename":"PostgreSQLPasswordAuth","user":"viewer","credential":"cred-viewer"},`+
		`{"__typename":"PostgreSQLGCPIAMAuth","impersonateServiceAccount":%q,"projectId":%s,"instanceId":%q}]}}}}`,
		mutation, testResourceID, testResourceName, testResourceAddress, testRemoteNetworkID, testGatewayID, tlsMode, testGCPServiceAccount, projectJSON, testGCPInstanceID)
}

func expectedAuthsVariable() []any {
	return []any{
		map[string]any{"password": map[string]any{"user": "viewer", "credential": "cred-viewer"}},
		map[string]any{"gcpIam": map[string]any{"impersonateServiceAccount": testGCPServiceAccount, "projectId": nil, "instanceId": testGCPInstanceID}},
	}
}

func TestPostgreSQLResourceCreate(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceCreate", model.TLSClientModeVerifyFull))
	res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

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

// An empty project_id means the same as an omitted one: the API receives null,
// and the state keeps the configured "" rather than the null the API returns.
func TestPostgreSQLResourceCreateEmptyProjectID(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceCreate", model.TLSClientModeVerifyFull))
	res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

	auths := authsSet(t, passwordAuth("viewer"), gcpIAMAuthInProject(testGCPServiceAccount, ""))
	plan := testPostgreSQLModel(t, auths, upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull)))

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.ElementsMatch(t, expectedAuthsVariable(), requestVariable(t, *requestBody, "auths"))

	var state postgresqlResourceModel

	readStateInto(t, resp.State, &state)
	assert.True(t, auths.Equal(state.Auths), "auths in state: %s", state.Auths)
	assert.False(t, authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount)).Equal(state.Auths), "empty project_id became null")
}

// project_id is computed: when the config omits it, the plan holds an unknown
// value and the state takes whatever the API reports, null or a resolved project.
func TestPostgreSQLResourceCreateComputedProjectID(t *testing.T) {
	unknownProject := types.ObjectValueMust(postgresqlGCPIAMAuthAttributeTypes, map[string]tfattr.Value{
		attr.ImpersonateServiceAccount: types.StringValue(testGCPServiceAccount),
		attr.ProjectID:                 types.StringUnknown(),
		attr.InstanceID:                types.StringValue(testGCPInstanceID),
	})

	cases := []struct {
		name     string
		project  string
		expected model.PostgreSQLAuth
	}{
		{name: "API reports no project", project: "null", expected: gcpIAMAuth(testGCPServiceAccount)},
		{name: "API reports the resolved project", project: `"gateway-project"`, expected: gcpIAMAuthInProject(testGCPServiceAccount, "gateway-project")},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponseWithProject("postgresqlResourceCreate", model.TLSClientModeVerifyFull, c.project))
			res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

			password, diags := postgresqlAuthObject(passwordAuth("viewer"))
			require.False(t, diags.HasError(), diags)

			auths := authsSetOf(t, password, authElement(t, nullPassword(), nullAWSIAM(), unknownProject))
			plan := testPostgreSQLModel(t, auths, upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull)))

			resp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
			assert.ElementsMatch(t, expectedAuthsVariable(), requestVariable(t, *requestBody, "auths"))

			var state postgresqlResourceModel

			readStateInto(t, resp.State, &state)

			expected := authsSet(t, passwordAuth("viewer"), c.expected)
			assert.True(t, expected.Equal(state.Auths), "auths in state: %s", state.Auths)
		})
	}
}

// An explicitly empty project_id stays "" in state whatever the API reports,
// while entries that did not set it empty take the remote value.
func TestKeepEmptyProjects(t *testing.T) {
	remote := []model.PostgreSQLAuth{
		passwordAuth("viewer"),
		gcpIAMAuthInProject(testGCPServiceAccount, "gateway-project"),
		gcpIAMAuthInProject("editor@proj.iam.gserviceaccount.com", "gateway-project"),
	}

	prior := authsSet(t,
		passwordAuth("viewer"),
		gcpIAMAuthInProject(testGCPServiceAccount, ""),
		gcpIAMAuth("editor@proj.iam.gserviceaccount.com"),
	)

	expected := []model.PostgreSQLAuth{
		passwordAuth("viewer"),
		gcpIAMAuthInProject(testGCPServiceAccount, ""),
		gcpIAMAuthInProject("editor@proj.iam.gserviceaccount.com", "gateway-project"),
	}

	assert.Equal(t, expected, keepEmptyProjects(t.Context(), prior, remote))
	assert.Equal(t, remote, keepEmptyProjects(t.Context(), types.SetNull(prior.ElementType(t.Context())), remote))
	assert.Equal(t, "gateway-project", *remote[1].GCPIAM.ProjectID, "the remote auths are not modified")
}

func TestPostgreSQLResourceUpdate(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceUpdate", model.TLSClientModeVerifyCA))
	res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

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
	res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

	stateModel := testPostgreSQLModel(t, authsSet(t, passwordAuth("viewer")), upstreamObject(t, 5432, types.StringValue(model.TLSClientModeNone)))
	stateModel.ID = types.StringValue(testResourceID)

	resp := &resource.ReadResponse{State: stateOf(t, res, stateModel)}
	res.Read(t.Context(), resource.ReadRequest{State: stateOf(t, res, stateModel)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.True(t, resp.State.Raw.IsNull())
}

func TestIsPostgreSQLResourceChanged(t *testing.T) {
	verifyFull := func(t *testing.T) types.Object {
		t.Helper()

		return upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))
	}

	base := func(t *testing.T) postgresqlResourceModel {
		t.Helper()

		return testPostgreSQLModel(t, authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds", nil)), verifyFull(t))
	}

	cases := []struct {
		name     string
		change   func(t *testing.T, plan *postgresqlResourceModel)
		expected bool
	}{
		{
			name:   "same values - unchanged",
			change: func(_ *testing.T, _ *postgresqlResourceModel) {},
		},
		{
			name: "same auths in another order - unchanged",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Auths = authsSet(t, awsIAMAuth("rds", nil), passwordAuth("viewer"))
			},
		},
		{
			name: "auth added - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Auths = authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds", nil), gcpIAMAuth(testGCPServiceAccount))
			},
			expected: true,
		},
		{
			name: "auth removed - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Auths = authsSet(t, passwordAuth("viewer"))
			},
			expected: true,
		},
		{
			name: "auth replaced - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Auths = authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds2", nil))
			},
			expected: true,
		},
		{
			name: "auth method switched for the same user - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Auths = authsSet(t, passwordAuth("viewer"), passwordAuth("rds"))
			},
			expected: true,
		},
		{
			name: "database - changed",
			change: func(_ *testing.T, plan *postgresqlResourceModel) {
				plan.Database = types.StringValue("analytics")
			},
			expected: true,
		},
		{
			name: "upstream - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				plan.Upstream = upstreamObject(t, 6432, types.StringValue(model.TLSClientModeVerifyFull))
			},
			expected: true,
		},
		{
			name: "downstream - changed",
			change: func(t *testing.T, plan *postgresqlResourceModel) {
				downstream, diags := postgresqlDownstreamObject(t.Context(), model.PostgreSQLDownstream{Port: 15432})
				require.False(t, diags.HasError(), diags)

				plan.Downstream = downstream
			},
			expected: true,
		},
		{
			name: "gateway - changed",
			change: func(_ *testing.T, plan *postgresqlResourceModel) {
				plan.GatewayID = types.StringValue("new-gateway")
			},
			expected: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			state, plan := base(t), base(t)
			c.change(t, &plan)

			assert.Equal(t, c.expected, isPostgreSQLResourceChanged(&plan, &state))
		})
	}
}

func postgreSQLCase(t *testing.T) pamResourceCase {
	t.Helper()

	for _, c := range pamResourceCases() {
		if c.name == TwingatePostgreSQLResource {
			return c
		}
	}

	require.FailNow(t, "no PostgreSQL case")

	return pamResourceCase{}
}

// Read mirrors the auths the API returns, so entries added or removed outside
// of Terraform show up as drift.
func TestPostgreSQLResourceReadAuthsDrift(t *testing.T) {
	remote := authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))

	cases := []struct {
		name  string
		state types.Set
	}{
		{name: "entry added remotely", state: authsSet(t, passwordAuth("viewer"))},
		{name: "entry removed remotely", state: authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount), awsIAMAuth("rds", nil))},
		{name: "entry replaced remotely", state: authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds", nil))},
		{name: "no drift", state: remote},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			apiClient, _ := newMockedClient(t, postgreSQLCase(t).readResponse(t, nil, nil))
			res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

			stateModel := testPostgreSQLModel(t, c.state, upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull)))
			stateModel.ID = types.StringValue(testResourceID)

			resp := &resource.ReadResponse{State: stateOf(t, res, stateModel)}
			res.Read(t.Context(), resource.ReadRequest{State: stateOf(t, res, stateModel)}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

			var state postgresqlResourceModel

			readStateInto(t, resp.State, &state)
			assert.True(t, remote.Equal(state.Auths), "auths in state: %s", state.Auths)
		})
	}
}

// The update mutation replaces the whole list: it carries every planned entry,
// kept and added alike, and none of the removed ones.
func TestPostgreSQLResourceUpdateSendsEveryAuth(t *testing.T) {
	apiClient, requestBody := newMockedClient(t, postgreSQLEntityResponse("postgresqlResourceUpdate", model.TLSClientModeVerifyFull))
	res := &postgresqlResource{baseResource: baseResource{client: apiClient}}

	upstream := upstreamObject(t, 5432, types.StringValue(model.TLSClientModeVerifyFull))

	stateModel := testPostgreSQLModel(t, authsSet(t, passwordAuth("viewer"), awsIAMAuth("rds", nil), passwordAuth("editor")), upstream)
	stateModel.ID = types.StringValue(testResourceID)

	// one entry kept, two removed and one added
	auths := authsSet(t, passwordAuth("viewer"), gcpIAMAuth(testGCPServiceAccount))
	planModel := testPostgreSQLModel(t, auths, upstream)
	planModel.ID = types.StringValue(testResourceID)

	resp := &resource.UpdateResponse{State: stateOf(t, res, stateModel)}
	res.Update(t.Context(), resource.UpdateRequest{
		Plan:  planOf(t, res, planModel),
		State: stateOf(t, res, stateModel),
	}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assert.ElementsMatch(t, expectedAuthsVariable(), requestVariable(t, *requestBody, "auths"))

	var state postgresqlResourceModel

	readStateInto(t, resp.State, &state)
	assert.True(t, auths.Equal(state.Auths), "auths in state: %s", state.Auths)
}
