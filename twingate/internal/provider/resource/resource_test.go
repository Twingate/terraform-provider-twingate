package resource

import (
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testResourceModel(t *testing.T) resourceModel {
	t.Helper()

	return resourceModel{
		baseResourceModel: baseResourceModel{
			accessModel: accessModel{
				IsAuthoritative: types.BoolNull(),
				AccessPolicy:    makeObjectsSetNull(t.Context(), accessPolicyAttributeTypes()),
				GroupAccess:     makeObjectsSetNull(t.Context(), accessGroupAttributeTypes()),
				ServiceAccess:   makeObjectsSetNull(t.Context(), accessServiceAccountAttributeTypes()),
			},
			ID:               types.StringUnknown(),
			Name:             types.StringValue(testResourceName),
			Address:          types.StringValue(testResourceAddress),
			RemoteNetworkID:  types.StringValue(testRemoteNetworkID),
			IsVisible:        types.BoolNull(),
			Alias:            types.StringNull(),
			SecurityPolicyID: types.StringNull(),
			Tags:             types.MapNull(types.StringType),
			TagsAll:          types.MapNull(types.StringType),
		},
		Protocols:                defaultProtocolsObject(),
		IsActive:                 types.BoolValue(true),
		IsBrowserShortcutEnabled: types.BoolNull(),
		RoutingMode:              types.StringNull(),
	}
}

// The API receives tags_all (user tags merged with the provider default_tags),
// never the user-declared tags attribute on its own.
func TestConvertResourceTags(t *testing.T) {
	cases := []struct {
		name     string
		tags     types.Map
		tagsAll  types.Map
		expected map[string]string
	}{
		{
			name:     "no tags - nil",
			tags:     types.MapNull(types.StringType),
			tagsAll:  types.MapNull(types.StringType),
			expected: nil,
		},
		{
			name:     "tags_all not yet known - nil",
			tags:     stringMap(map[string]string{"env": "prod"}),
			tagsAll:  types.MapUnknown(types.StringType),
			expected: nil,
		},
		{
			name:     "tags_all - converted, user tags alone are ignored",
			tags:     stringMap(map[string]string{"env": "prod"}),
			tagsAll:  stringMap(map[string]string{"env": "prod", "owner": "platform"}),
			expected: map[string]string{"env": "prod", "owner": "platform"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			model := testResourceModel(t)
			model.Tags = c.tags
			model.TagsAll = c.tagsAll

			converted, err := convertResource(&model)
			require.NoError(t, err)

			assert.Equal(t, c.expected, converted.Tags)
		})
	}
}

func TestCheckAuthoritativeAccessConflict(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cases := []struct {
		name       string
		configured types.Set
		apiGroups  []model.AccessGroup
		unlisted   []string
	}{
		{
			name:       "every API group is configured",
			configured: makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, "group-1", types.StringNull())),
			apiGroups:  []model.AccessGroup{{GroupID: "group-1"}},
		},
		{
			name:       "no access configured and none returned",
			configured: makeObjectsSetNull(ctx, accessGroupAttributeTypes()),
		},
		{
			name:       "a group granted elsewhere",
			configured: makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, "group-1", types.StringNull())),
			apiGroups:  []model.AccessGroup{{GroupID: "group-1"}, {GroupID: "group-2"}},
			unlisted:   []string{"group-2"},
		},
		{
			name:       "every group granted elsewhere",
			configured: makeObjectsSetNull(ctx, accessGroupAttributeTypes()),
			apiGroups:  []model.AccessGroup{{GroupID: "group-2"}, {GroupID: "group-3"}},
			unlisted:   []string{"group-2", "group-3"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			err := checkAuthoritativeAccessConflict(
				&resourceModel{baseResourceModel: baseResourceModel{accessModel: accessModel{GroupAccess: c.configured}}},
				&model.Resource{BaseResource: model.BaseResource{ID: testResourceID, Name: testResourceName, GroupsAccess: c.apiGroups}},
			)

			if len(c.unlisted) == 0 {
				assert.NoError(t, err)

				return
			}

			assert.ErrorIs(t, err, ErrAuthoritativeAccessConflict)

			for _, groupID := range c.unlisted {
				assert.Contains(t, err.Error(), groupID)
			}

			assert.Contains(t, err.Error(), "set is_authoritative = false")
			assert.Contains(t, err.Error(), testResourceName)
			assert.Contains(t, err.Error(), testResourceID)
		})
	}
}

func TestClaimInlineAccess(t *testing.T) {
	t.Parallel()

	const otherGroupID = "R3JvdXA6OTk="

	cases := []struct {
		name        string
		claimedBy   [2]string
		groups      []model.AccessGroup
		expectError bool
	}{
		{
			name:   "nothing else owns these Groups",
			groups: []model.AccessGroup{{GroupID: testAccessGroupID}, {GroupID: otherGroupID}},
		},
		{
			name:        "a grant already owns one of them",
			claimedBy:   [2]string{testResourceID, otherGroupID},
			groups:      []model.AccessGroup{{GroupID: testAccessGroupID}, {GroupID: otherGroupID}},
			expectError: true,
		},
		{
			name:      "a grant owns the Group on a different Resource",
			claimedBy: [2]string{"other-resource", testAccessGroupID},
			groups:    []model.AccessGroup{{GroupID: testAccessGroupID}},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			registry := providerdata.NewAccessRegistry()
			if c.claimedBy[0] != "" {
				require.True(t, registry.Claim(c.claimedBy[0], c.claimedBy[1]))
			}

			err := (&twingateResource{baseResource: baseResource{accessRegistry: registry}}).claimInlineAccess(testResourceID, c.groups)

			if !c.expectError {
				assert.NoError(t, err)

				return
			}

			assert.ErrorIs(t, err, ErrInlineAccessAlreadyGranted)
			assert.Contains(t, err.Error(), otherGroupID)
			assert.Contains(t, err.Error(), testResourceID)
		})
	}
}

func TestDeclareInlineAccess(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	cases := []struct {
		name                  string
		destroying            bool
		id                    types.String
		isAuthoritative       types.Bool
		groups                types.Set
		expectedGroups        []string
		expectAuthoritative   bool
		expectAuthoritativeOK bool
	}{
		{
			name:                  "an authoritative Resource with two inline Groups",
			id:                    types.StringValue(testResourceID),
			isAuthoritative:       types.BoolValue(true),
			groups:                makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, testAccessGroupID, types.StringNull()), makeTestAccessGroup(ctx, "R3JvdXA6OTk=", types.StringNull())),
			expectedGroups:        []string{testAccessGroupID, "R3JvdXA6OTk="},
			expectAuthoritative:   true,
			expectAuthoritativeOK: true,
		},
		{
			name:                  "a non-authoritative Resource with no inline Groups",
			id:                    types.StringValue(testResourceID),
			isAuthoritative:       types.BoolValue(false),
			groups:                makeObjectsSetNull(ctx, accessGroupAttributeTypes()),
			expectAuthoritativeOK: true,
		},
		{
			// Optional+Computed with no default, so an omitted value plans as unknown
			name:                  "an unknown is_authoritative is treated as the default",
			id:                    types.StringValue(testResourceID),
			isAuthoritative:       types.BoolUnknown(),
			groups:                makeObjectsSetNull(ctx, accessGroupAttributeTypes()),
			expectAuthoritative:   true,
			expectAuthoritativeOK: true,
		},
		{
			name:            "on create the id is not yet known",
			id:              types.StringUnknown(),
			isAuthoritative: types.BoolValue(true),
			groups:          makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, testAccessGroupID, types.StringNull())),
		},
		{
			name:       "the Resource is being destroyed",
			destroying: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			registry := providerdata.NewAccessRegistry()
			res := &twingateResource{baseResource: baseResource{accessRegistry: registry}}

			plan := tfsdk.Plan{Schema: resourceSchema(t, res)}
			if c.destroying {
				plan.Raw = tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)
			} else {
				model := testResourceModel(t)
				model.ID = c.id
				model.IsAuthoritative = c.isAuthoritative
				model.GroupAccess = c.groups
				plan = planOf(t, res, model)
			}

			resp := &resource.ModifyPlanResponse{}
			res.declareInlineAccess(ctx, resource.ModifyPlanRequest{Plan: plan}, resp)

			assert.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

			for _, groupID := range c.expectedGroups {
				assert.True(t, registry.DeclaredInline(testResourceID, groupID), "expected %s to be declared", groupID)
			}

			assert.False(t, registry.DeclaredInline(testResourceID, "R3JvdXA6bm90LWRlY2xhcmVk"))

			authoritative, known := registry.IsAuthoritative(testResourceID)
			assert.Equal(t, c.expectAuthoritativeOK, known)
			assert.Equal(t, c.expectAuthoritative, authoritative)
		})
	}
}

func TestResourceUpdateRejectsGroupClaimedByAGrant(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	// a twingate_resource_access already owns this grant in this run
	registry := providerdata.NewAccessRegistry()
	require.True(t, registry.Claim(testResourceID, testAccessGroupID))

	// no client: the claim is checked before any request, so none may be made
	res := &twingateResource{baseResource: baseResource{accessRegistry: registry}}

	plan := testResourceModel(t)
	plan.ID = types.StringValue(testResourceID)
	plan.GroupAccess = makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, testAccessGroupID, types.StringNull()))

	state := testResourceModel(t)
	state.ID = types.StringValue(testResourceID)

	resp := &resource.UpdateResponse{State: stateOf(t, res, state)}
	res.Update(ctx, resource.UpdateRequest{
		Plan:  planOf(t, res, plan),
		State: stateOf(t, res, state),
	}, resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrInlineAccessAlreadyGranted.Error())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), testAccessGroupID)
}

func TestResourceHelperReportsAuthoritativeConflict(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	res := &twingateResource{}

	// the configuration lists one Group; the API reports a second one granted elsewhere
	reference := testResourceModel(t)
	reference.GroupAccess = makeTestAccessGroupSet(ctx, makeTestAccessGroup(ctx, testAccessGroupID, types.StringNull()))

	state := testResourceModel(t)
	respState := stateOf(t, res, state)

	apiResource := &model.Resource{
		BaseResource: model.BaseResource{
			ID:              testResourceID,
			Name:            testResourceName,
			Address:         testResourceAddress,
			RemoteNetworkID: testRemoteNetworkID,
			GroupsAccess:    []model.AccessGroup{{GroupID: testAccessGroupID}, {GroupID: "R3JvdXA6OTk="}},
		},
		IsAuthoritative: true,
	}

	var diagnostics diag.Diagnostics

	res.helper(ctx, apiResource, &state, &reference, &respState, &diagnostics, nil, operationUpdate)

	require.True(t, diagnostics.HasError())
	assert.Contains(t, diagnostics.Errors()[0].Detail(), ErrAuthoritativeAccessConflict.Error())
	assert.Contains(t, diagnostics.Errors()[0].Detail(), "R3JvdXA6OTk=")
}
