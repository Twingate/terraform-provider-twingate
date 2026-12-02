package resource

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAccessGroupID           = "R3JvdXA6MQ=="
	testOtherAccessGroupID      = "R3JvdXA6Mg=="
	testSecurityPolicyID        = "U2VjdXJpdHlQb2xpY3k6MQ=="
	testDefaultSecurityPolicyID = "U2VjdXJpdHlQb2xpY3k6MA=="
	testResourceAccessID        = testResourceID + resourceAccessIDSeparator + testAccessGroupID
)

var resourceAccessMutationResponses = []mockRoute{
	{"resourceAccessAdd", `{"data":{"resourceAccessAdd":{"ok":true,"error":null}}}`},
	{"resourceAccessRemove", `{"data":{"resourceAccessRemove":{"ok":true,"error":null}}}`},
}

func newMockedResourceAccess(t *testing.T, readResponse string) (*resourceAccessResource, *[]string) {
	t.Helper()

	apiClient, requests := newRoutedMockedClient(t, readResponse, resourceAccessMutationResponses)

	return &resourceAccessResource{client: apiClient}, requests
}

// newMockedResourceAccessForCreate answers the pre-create existence check with
// beforeWrite and the read after the mutation with afterWrite, so a create can be
// exercised without the existence check seeing the access the create is about to make.
func newMockedResourceAccessForCreate(t *testing.T, beforeWrite, afterWrite string) (*resourceAccessResource, *[]string) {
	t.Helper()

	apiClient, requests := newSequencedMockedClient(t, beforeWrite, resourceAccessMutationResponses[0].response, afterWrite)

	return &resourceAccessResource{client: apiClient}, requests
}

func accessReadResponse(edges ...string) string {
	return fmt.Sprintf(`{"data":{"resource":{"id":%q,"access":{"pageInfo":{"endCursor":"","hasNextPage":false},"edges":[%s]}}}}`,
		testResourceID, strings.Join(edges, ","))
}

func groupEdge(groupID, securityPolicyID, accessPolicy string) string {
	if accessPolicy == "" {
		accessPolicy = `null`
	}

	return fmt.Sprintf(`{"node":{"__typename":"Group","id":%q},"securityPolicy":{"id":%q,"name":"policy"},"approvalMode":"AUTOMATIC","accessPolicy":%s}`,
		groupID, securityPolicyID, accessPolicy)
}

func accessPolicySet(t *testing.T, mode, approvalMode, duration string) types.Set {
	t.Helper()

	value := func(val string) types.String {
		if val == "" {
			return types.StringNull()
		}

		return types.StringValue(val)
	}

	obj, diags := types.ObjectValue(accessPolicyAttributeTypes(), map[string]attr.Value{
		"mode":          value(mode),
		"approval_mode": value(approvalMode),
		"duration":      value(duration),
	})
	require.False(t, diags.HasError(), diags)

	set, diags := makeObjectsSet(t.Context(), obj)
	require.False(t, diags.HasError(), diags)

	return set
}

func nullAccessPolicySet(t *testing.T) types.Set {
	t.Helper()

	return makeObjectsSetNull(t.Context(), accessPolicyAttributeTypes())
}

func testResourceAccessModel(t *testing.T, securityPolicyID types.String, accessPolicy types.Set) resourceAccessModel {
	t.Helper()

	return resourceAccessModel{
		ID:               types.StringUnknown(),
		ResourceID:       types.StringValue(testResourceID),
		GroupID:          types.StringValue(testAccessGroupID),
		SecurityPolicyID: securityPolicyID,
		AccessPolicy:     accessPolicy,
	}
}

func accessInput(t *testing.T, requestBody string) map[string]any {
	t.Helper()

	access, ok := requestVariable(t, requestBody, "access").([]any)
	require.True(t, ok, requestBody)
	require.Len(t, access, 1)

	input, ok := access[0].(map[string]any)
	require.True(t, ok, requestBody)

	return input
}

func TestResourceAccessCreate(t *testing.T) {
	cases := []struct {
		name                     string
		plan                     resourceAccessModel
		apiEdge                  string
		expectedSecurityPolicyID any
		expectedApprovalMode     any
		expectedAccessPolicy     map[string]any
		expectedState            resourceAccessModel
	}{
		{
			name:                     "security policy and access policy are sent",
			plan:                     testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "30d")),
			apiEdge:                  groupEdge(testAccessGroupID, testSecurityPolicyID, `{"mode":"AUTO_LOCK","durationSeconds":2592000}`),
			expectedSecurityPolicyID: testSecurityPolicyID,
			expectedApprovalMode:     "AUTOMATIC",
			expectedAccessPolicy:     map[string]any{"mode": "AUTO_LOCK", "durationSeconds": float64(2592000)},
			expectedState:            testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "30d")),
		},
		{
			name:                     "omitted security policy stays null in state",
			plan:                     testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t)),
			apiEdge:                  groupEdge(testAccessGroupID, testDefaultSecurityPolicyID, `{"mode":"MANUAL","durationSeconds":null}`),
			expectedSecurityPolicyID: nil,
			expectedApprovalMode:     nil,
			expectedAccessPolicy:     map[string]any{"mode": "MANUAL", "durationSeconds": nil},
			expectedState:            testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t)),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, requests := newMockedResourceAccessForCreate(t,
				accessReadResponse(groupEdge(testOtherAccessGroupID, testDefaultSecurityPolicyID, "")),
				accessReadResponse(c.apiEdge, groupEdge(testOtherAccessGroupID, testDefaultSecurityPolicyID, "")),
			)

			resp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, c.plan)}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
			assert.Equal(t, map[string]any{
				"principalId":      testAccessGroupID,
				"securityPolicyId": c.expectedSecurityPolicyID,
				"approvalMode":     c.expectedApprovalMode,
				"accessPolicy":     c.expectedAccessPolicy,
			}, accessInput(t, (*requests)[1]))

			var state resourceAccessModel

			readStateInto(t, resp.State, &state)

			c.expectedState.ID = types.StringValue(testResourceAccessID)
			assert.Equal(t, c.expectedState, state)
		})
	}
}

func TestResourceAccessCreateRejectsInvalidGroupID(t *testing.T) {
	cases := []struct {
		name    string
		groupID string
	}{
		{
			name:    "not a global id",
			groupID: "not-a-global-id",
		},
		{
			name:    "service account id",
			groupID: "U2VydmljZUFjY291bnQ6MQ==",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, requests := newMockedResourceAccess(t, accessReadResponse())

			plan := testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))
			plan.GroupID = types.StringValue(c.groupID)

			resp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessNotGroupID.Error())
			assert.Empty(t, *requests)
		})
	}
}

func TestResourceAccessCreateFailsWhenGroupMissingAfterWrite(t *testing.T) {
	res, requests := newMockedResourceAccess(t, accessReadResponse(
		groupEdge(testOtherAccessGroupID, testDefaultSecurityPolicyID, ""),
	))

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{
		Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
	}, resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessNotFound.Error())
	assert.Len(t, *requests, 3)
}

func TestResourceAccessCreateRejectsExistingAccess(t *testing.T) {
	// the Group can already reach the Resource via an access_group block, another
	// twingate_resource_access, or a grant made outside Terraform; adopting it
	// would overwrite its policies here and revoke it on destroy
	res, requests := newMockedResourceAccess(t, accessReadResponse(
		groupEdge(testAccessGroupID, testDefaultSecurityPolicyID, ""),
	))

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{
		Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
	}, resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessAlreadyExists.Error())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), testResourceAccessID)
	// nothing was written: the existence check is the only request
	assert.Len(t, *requests, 1)
}

func TestResourceAccessUpdate(t *testing.T) {
	cases := []struct {
		name                     string
		state                    resourceAccessModel
		plan                     resourceAccessModel
		apiEdge                  string
		expectedSecurityPolicyID any
		expectedState            resourceAccessModel
	}{
		{
			name:                     "security policy and access policy change in place",
			state:                    testResourceAccessModel(t, types.StringValue(testDefaultSecurityPolicyID), nullAccessPolicySet(t)),
			plan:                     testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "2d")),
			apiEdge:                  groupEdge(testAccessGroupID, testSecurityPolicyID, `{"mode":"AUTO_LOCK","durationSeconds":172800}`),
			expectedSecurityPolicyID: testSecurityPolicyID,
			expectedState:            testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "2d")),
		},
		{
			name:                     "removed security policy is sent as null",
			state:                    testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), nullAccessPolicySet(t)),
			plan:                     testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t)),
			apiEdge:                  groupEdge(testAccessGroupID, testDefaultSecurityPolicyID, ""),
			expectedSecurityPolicyID: nil,
			expectedState:            testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t)),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, requests := newMockedResourceAccess(t, accessReadResponse(c.apiEdge))

			c.state.ID = types.StringValue(testResourceAccessID)
			c.plan.ID = types.StringValue(testResourceAccessID)

			resp := &resource.UpdateResponse{State: stateOf(t, res, c.state)}
			res.Update(t.Context(), resource.UpdateRequest{
				Plan:  planOf(t, res, c.plan),
				State: stateOf(t, res, c.state),
			}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
			assert.Equal(t, testResourceID, requestVariable(t, (*requests)[0], "id"))
			assert.Equal(t, c.expectedSecurityPolicyID, accessInput(t, (*requests)[0])["securityPolicyId"])

			var state resourceAccessModel

			readStateInto(t, resp.State, &state)

			c.expectedState.ID = types.StringValue(testResourceAccessID)
			assert.Equal(t, c.expectedState, state)
		})
	}
}

func TestResourceAccessRead(t *testing.T) {
	cases := []struct {
		name                     string
		response                 string
		expectRemoved            bool
		expectedSecurityPolicyID string
	}{
		{
			name:                     "security policy changed outside terraform",
			response:                 accessReadResponse(groupEdge(testAccessGroupID, testDefaultSecurityPolicyID, "")),
			expectedSecurityPolicyID: testDefaultSecurityPolicyID,
		},
		{
			name:          "group no longer has access",
			response:      accessReadResponse(groupEdge(testOtherAccessGroupID, testSecurityPolicyID, "")),
			expectRemoved: true,
		},
		{
			name:          "resource deleted",
			response:      `{"data":{"resource":null}}`,
			expectRemoved: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, _ := newMockedResourceAccess(t, c.response)

			current := testResourceAccessModel(t, types.StringValue(testSecurityPolicyID), nullAccessPolicySet(t))
			current.ID = types.StringValue(testResourceAccessID)

			resp := &resource.ReadResponse{State: stateOf(t, res, current)}
			res.Read(t.Context(), resource.ReadRequest{State: stateOf(t, res, current)}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

			if c.expectRemoved {
				assert.True(t, resp.State.Raw.IsNull())

				return
			}

			var state resourceAccessModel

			readStateInto(t, resp.State, &state)
			assert.Equal(t, types.StringValue(c.expectedSecurityPolicyID), state.SecurityPolicyID)
		})
	}
}

func TestResourceAccessDelete(t *testing.T) {
	res, requests := newMockedResourceAccess(t, accessReadResponse())

	current := testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))
	current.ID = types.StringValue(testResourceAccessID)

	resp := &resource.DeleteResponse{State: stateOf(t, res, current)}
	res.Delete(t.Context(), resource.DeleteRequest{State: stateOf(t, res, current)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	require.Len(t, *requests, 1)
	assert.Equal(t, testResourceID, requestVariable(t, (*requests)[0], "id"))
	assert.Equal(t, []any{testAccessGroupID}, requestVariable(t, (*requests)[0], "principalIds"))
}

func TestResourceAccessImportState(t *testing.T) {
	cases := []struct {
		name          string
		id            string
		expectError   bool
		expectedState resourceAccessModel
	}{
		{
			name: "group with access",
			id:   testResourceAccessID,
			expectedState: resourceAccessModel{
				ID:               types.StringValue(testResourceAccessID),
				ResourceID:       types.StringValue(testResourceID),
				GroupID:          types.StringValue(testAccessGroupID),
				SecurityPolicyID: types.StringValue(testSecurityPolicyID),
				AccessPolicy:     accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "1h"),
			},
		},
		{
			name:        "group without access",
			id:          testResourceID + resourceAccessIDSeparator + testOtherAccessGroupID,
			expectError: true,
		},
		{
			name:        "missing separator",
			id:          testResourceID,
			expectError: true,
		},
		{
			name:        "missing group id",
			id:          testResourceID + resourceAccessIDSeparator,
			expectError: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, _ := newMockedResourceAccess(t, accessReadResponse(
				groupEdge(testAccessGroupID, testSecurityPolicyID, `{"mode":"AUTO_LOCK","durationSeconds":3600}`),
			))

			resp := &resource.ImportStateResponse{State: nullStateOf(t, res)}
			res.ImportState(t.Context(), resource.ImportStateRequest{ID: c.id}, resp)

			if c.expectError {
				assert.True(t, resp.Diagnostics.HasError())

				return
			}

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

			var state resourceAccessModel

			readStateInto(t, resp.State, &state)
			assert.Equal(t, c.expectedState, state)
		})
	}
}

func TestResourceAccessMetadata(t *testing.T) {
	t.Parallel()

	res := NewResourceAccessResource()

	metadataResp := &resource.MetadataResponse{}
	res.Metadata(t.Context(), resource.MetadataRequest{}, metadataResp)
	assert.Equal(t, TwingateResourceAccess, metadataResp.TypeName)

	accessResource, ok := res.(*resourceAccessResource)
	require.True(t, ok)

	// no provider data yet: Configure must leave the resource untouched rather than panic
	accessResource.Configure(t.Context(), resource.ConfigureRequest{}, &resource.ConfigureResponse{})
	assert.Nil(t, accessResource.client)

	// provider data of an unexpected type is ignored for the same reason
	accessResource.Configure(t.Context(), resource.ConfigureRequest{ProviderData: "not provider data"}, &resource.ConfigureResponse{})
	assert.Nil(t, accessResource.client)

	apiClient, _ := newMockedClient(t, accessReadResponse())
	accessResource.Configure(t.Context(), resource.ConfigureRequest{
		ProviderData: &providerdata.ProviderData{Client: apiClient},
	}, &resource.ConfigureResponse{})
	assert.Same(t, apiClient, accessResource.client)
}

func TestResourceAccessCreateReportsFailures(t *testing.T) {
	t.Parallel()

	const apiFailure = `{"errors":[{"message":"internal server error"}]}`

	cases := []struct {
		name            string
		defaultResponse string
		routes          []mockRoute
	}{
		{
			// the existence check cannot tell whether access exists, so it must not guess
			name:            "the existence check fails",
			defaultResponse: apiFailure,
		},
		{
			name:            "the grant itself fails",
			defaultResponse: accessReadResponse(),
			routes:          []mockRoute{{operation: "resourceAccessAdd", response: apiFailure}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			apiClient, _ := newRoutedMockedClient(t, c.defaultResponse, c.routes)
			res := &resourceAccessResource{client: apiClient}

			resp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{
				Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
			}, resp)

			require.True(t, resp.Diagnostics.HasError())
			assert.True(t, resp.State.Raw.IsNull(), "nothing was granted, so nothing may be recorded")
		})
	}
}

func TestResourceAccessImportStateRejectsWhatItCannotImport(t *testing.T) {
	cases := []struct {
		name     string
		importID string
		response string
		wantErr  error
	}{
		{
			name:     "no separator",
			importID: testResourceID,
			wantErr:  ErrInvalidResourceAccessImportID,
		},
		{
			name:     "an empty resource id",
			importID: resourceAccessIDSeparator + testAccessGroupID,
			wantErr:  ErrInvalidResourceAccessImportID,
		},
		{
			name:     "an empty group id",
			importID: testResourceID + resourceAccessIDSeparator,
			wantErr:  ErrInvalidResourceAccessImportID,
		},
		{
			name:     "the Group does not have access",
			importID: testResourceAccessID,
			response: accessReadResponse(),
			wantErr:  ErrResourceAccessNotFound,
		},
		{
			name:     "the Resource cannot be read",
			importID: testResourceAccessID,
			response: `{"errors":[{"message":"internal server error"}]}`,
			wantErr:  errors.New("internal server error"),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := c.response
			if response == "" {
				response = accessReadResponse()
			}

			res, _ := newMockedResourceAccess(t, response)

			resp := &resource.ImportStateResponse{State: nullStateOf(t, res)}
			res.ImportState(t.Context(), resource.ImportStateRequest{ID: c.importID}, resp)

			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), c.wantErr.Error())
			assert.True(t, resp.State.Raw.IsNull())
		})
	}
}

func TestConvertResourceAccessInputRejectsBadInput(t *testing.T) {
	t.Parallel()

	t.Run("group_id is not a Group", func(t *testing.T) {
		t.Parallel()

		plan := testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))
		plan.GroupID = types.StringValue(testResourceID)

		_, err := convertResourceAccessInput(&plan)
		assert.ErrorIs(t, err, ErrResourceAccessNotGroupID)
	})

	t.Run("the access policy cannot be parsed", func(t *testing.T) {
		t.Parallel()

		plan := testResourceAccessModel(t, types.StringNull(),
			accessPolicySet(t, "AUTO_LOCK", "MANUAL", "not a duration"))

		_, err := convertResourceAccessInput(&plan)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "access_policy")
	})
}

func TestResourceAccessModifyPlanSuppressesDefaultAccessPolicyDrift(t *testing.T) {
	res := &resourceAccessResource{}

	defaultPolicy := accessPolicySet(t, "MANUAL", "MANUAL", "")
	customPolicy := accessPolicySet(t, "AUTO_LOCK", "AUTOMATIC", "30d")
	nullPolicy := nullAccessPolicySet(t)

	cases := []struct {
		name     string
		state    types.Set
		expected types.Set
	}{
		{name: "default policy in state is kept", state: defaultPolicy, expected: defaultPolicy},
		{name: "custom policy in state is removed", state: customPolicy, expected: nullPolicy},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			planModel := testResourceAccessModel(t, types.StringNull(), nullPolicy)
			planModel.ID = types.StringValue(testResourceAccessID)

			stateModel := planModel
			stateModel.AccessPolicy = c.state

			plan := planOf(t, res, planModel)
			resp := &resource.ModifyPlanResponse{Plan: plan}

			res.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
				Config: tfsdk.Config{Schema: plan.Schema, Raw: plan.Raw},
				Plan:   plan,
				State:  stateOf(t, res, stateModel),
			}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

			var planned resourceAccessModel

			require.False(t, resp.Plan.Get(t.Context(), &planned).HasError())
			assert.True(t, c.expected.Equal(planned.AccessPolicy), "planned access_policy: %s", planned.AccessPolicy)
		})
	}
}

func TestResourceAccessModifyPlanRejectsInlineDuplicate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		declare     [2]string
		expectError bool
	}{
		{
			name:        "the Resource grants the same Group inline",
			declare:     [2]string{testResourceID, testAccessGroupID},
			expectError: true,
		},
		{
			name:    "the Resource grants a different Group inline",
			declare: [2]string{testResourceID, "R3JvdXA6OTk="},
		},
		{
			name:    "the same Group is granted inline on a different Resource",
			declare: [2]string{"other-resource", testAccessGroupID},
		},
		{
			name: "no inline grants at all",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			registry := providerdata.NewAccessRegistry()
			registry.DeclareInline(c.declare[0], c.declare[1])

			res := &resourceAccessResource{accessRegistry: registry}

			resp := &resource.ModifyPlanResponse{}
			res.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
				Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
			}, resp)

			if !c.expectError {
				assert.Empty(t, resp.Diagnostics, resp.Diagnostics)

				return
			}

			require.Len(t, resp.Diagnostics.Errors(), 1)
			failure := resp.Diagnostics.Errors()[0]
			assert.Equal(t, "Group is granted access twice", failure.Summary())
			assert.Contains(t, failure.Detail(), testAccessGroupID)
			assert.Contains(t, failure.Detail(), testResourceID)
			assert.Contains(t, failure.Detail(), "Grant it in one place only")
		})
	}
}

func TestAccessRegistryIgnoresUnusableInput(t *testing.T) {
	t.Parallel()

	registry := providerdata.NewAccessRegistry()

	// an empty id identifies nothing, so it must never be recorded or matched
	registry.DeclareInline("", testAccessGroupID)
	registry.DeclareInline(testResourceID, "")
	registry.DeclareAuthoritative("", true)

	assert.False(t, registry.DeclaredInline("", testAccessGroupID))
	assert.False(t, registry.DeclaredInline(testResourceID, ""))
	assert.False(t, registry.DeclaredInline(testResourceID, testAccessGroupID))
	assert.True(t, registry.Claim("", testAccessGroupID), "an unusable claim cannot block anything")
	assert.True(t, registry.Claim(testResourceID, ""))

	authoritative, known := registry.IsAuthoritative("")
	assert.False(t, known)
	assert.False(t, authoritative)

	authoritative, known = registry.IsAuthoritative(testResourceID)
	assert.False(t, known, "declaring an empty id must not record anything")
	assert.False(t, authoritative)

	// a resource configured without provider data holds no registry at all
	var absent *providerdata.AccessRegistry

	absent.DeclareInline(testResourceID, testAccessGroupID)
	absent.DeclareAuthoritative(testResourceID, true)
	assert.False(t, absent.DeclaredInline(testResourceID, testAccessGroupID))
	assert.True(t, absent.Claim(testResourceID, testAccessGroupID))

	authoritative, known = absent.IsAuthoritative(testResourceID)
	assert.False(t, known)
	assert.False(t, authoritative)
}

func TestResourceAccessCreateRejectsDuplicateGrant(t *testing.T) {
	t.Parallel()

	// the first grant claims the pair; a second one for the same pair must fail
	// before it reaches the API, however the two are interleaved
	registry := providerdata.NewAccessRegistry()
	require.True(t, registry.Claim(testResourceID, testAccessGroupID))

	res, requests := newMockedResourceAccess(t, accessReadResponse())
	res.accessRegistry = registry

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{
		Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
	}, resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessDuplicateGrant.Error())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), testResourceAccessID)
	// the claim is checked before any request, so nothing was read or written
	assert.Empty(t, *requests)
}

func TestAccessRegistryClaimIsExclusive(t *testing.T) {
	t.Parallel()

	registry := providerdata.NewAccessRegistry()

	assert.True(t, registry.Claim(testResourceID, testAccessGroupID))
	assert.False(t, registry.Claim(testResourceID, testAccessGroupID), "the same pair must not be claimed twice")
	assert.True(t, registry.Claim(testResourceID, "R3JvdXA6OTk="), "a different Group is a different claim")
	assert.True(t, registry.Claim("other-resource", testAccessGroupID), "a different Resource is a different claim")
}

func TestResourceAccessModifyPlanRejectsAuthoritativeResource(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		declare       bool
		authoritative bool
		expectError   bool
	}{
		{
			name:          "the Resource revokes everything it does not list",
			declare:       true,
			authoritative: true,
			expectError:   true,
		},
		{
			name:          "the Resource leaves access granted elsewhere alone",
			declare:       true,
			authoritative: false,
		},
		{
			name: "the Resource is not managed by this configuration",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			registry := providerdata.NewAccessRegistry()
			if c.declare {
				registry.DeclareAuthoritative(testResourceID, c.authoritative)
			}

			res := &resourceAccessResource{accessRegistry: registry}

			resp := &resource.ModifyPlanResponse{}
			res.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
				Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
			}, resp)

			if !c.expectError {
				assert.Empty(t, resp.Diagnostics, resp.Diagnostics)

				return
			}

			require.Len(t, resp.Diagnostics.Errors(), 1)
			failure := resp.Diagnostics.Errors()[0]
			assert.Equal(t, "Resource is authoritative", failure.Summary())
			assert.Contains(t, failure.Detail(), testResourceID)
			assert.Contains(t, failure.Detail(), "is_authoritative = false")
		})
	}
}

func TestResourceAccessCreateKeepsStateWhenReadBackFails(t *testing.T) {
	// Not parallel: httpmock routes every mocked client through one global
	// transport keyed by URL, so a responder registered by a parallel test
	// answers this one's requests too.

	// The grant mutation succeeds and the confirming read then does not show the
	// Group, so the create reports a failure. The grant exists in Twingate either
	// way, so state must record it rather than leave it untracked: the next apply
	// would otherwise refuse to create it again and demand a manual import.
	res, _ := newMockedResourceAccess(t, accessReadResponse())

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{
		Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
	}, resp)

	require.True(t, resp.Diagnostics.HasError(), "the failed confirmation must still be reported")
	require.False(t, resp.State.Raw.IsNull(), "the grant must be recorded despite the error")

	var state resourceAccessModel
	readStateInto(t, resp.State, &state)
	assert.Equal(t, testResourceAccessID, state.ID.ValueString())
	assert.Equal(t, testAccessGroupID, state.GroupID.ValueString())
}

func TestResourceAccessModifyPlanSkipsWhatItCannotJudge(t *testing.T) {
	t.Parallel()

	registry := providerdata.NewAccessRegistry()
	registry.DeclareAuthoritative(testResourceID, true)
	registry.DeclareInline(testResourceID, testAccessGroupID)

	res := &resourceAccessResource{accessRegistry: registry}
	schema := resourceSchema(t, res)

	t.Run("the grant is being destroyed", func(t *testing.T) {
		t.Parallel()

		resp := &resource.ModifyPlanResponse{}
		res.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
			Plan: tfsdk.Plan{
				Schema: schema,
				Raw:    tftypes.NewValue(schema.Type().TerraformType(t.Context()), nil),
			},
		}, resp)

		assert.Empty(t, resp.Diagnostics, "a grant on its way out conflicts with nothing")
	})

	t.Run("the ids are not known yet", func(t *testing.T) {
		t.Parallel()

		plan := testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))
		plan.ResourceID = types.StringUnknown()
		plan.GroupID = types.StringUnknown()

		resp := &resource.ModifyPlanResponse{}
		res.ModifyPlan(t.Context(), resource.ModifyPlanRequest{Plan: planOf(t, res, plan)}, resp)

		assert.Empty(t, resp.Diagnostics, "nothing can be judged before the ids resolve")
	})
}
