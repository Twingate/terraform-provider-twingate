package resource

import (
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useAccessRegistry hands the registry to a resource of any kind.
func useAccessRegistry(t *testing.T, res resource.Resource, registry *providerdata.AccessRegistry) {
	t.Helper()

	switch typed := res.(type) {
	case *twingateResource:
		typed.accessRegistry = registry
	case *kubernetesResource:
		typed.accessRegistry = registry
	case *sshResource:
		typed.accessRegistry = registry
	case *webAppResource:
		typed.accessRegistry = registry
	case *postgresqlResource:
		typed.accessRegistry = registry
	default:
		require.FailNow(t, "resource has no access registry", "%T", res)
	}
}

// assertCreatedAccessRegistered checks what a grant planned after the create has to
// find: whether the resource is authoritative, its inline Groups, and the claim.
func assertCreatedAccessRegistered(t *testing.T, registry *providerdata.AccessRegistry, group string) {
	t.Helper()

	authoritative, known := registry.IsAuthoritative(testResourceID)
	assert.True(t, known, "the created resource must declare whether it is authoritative")
	assert.True(t, authoritative)
	assert.True(t, registry.DeclaredInline(testResourceID, group))
	assert.False(t, registry.Claim(testResourceID, group), "the created resource must own its inline Group")
}

// A resource has no id while it is planned, so it registers its access once created.
func TestResourceCreateRegistersAccess(t *testing.T) {
	group := testGroupID("1")
	registry := providerdata.NewAccessRegistry()

	apiClient, _ := newSequencedMockedClient(t, resourceMutationResponse(t, "resourceCreate", nil, nil), accessAddResponse)
	res := &twingateResource{baseResource: baseResource{client: apiClient, accessRegistry: registry}}

	plan := testResourceModelWithAccess(t, types.StringUnknown(), true, []string{group}, nil)

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
	assertCreatedAccessRegistered(t, registry, group)
}

func TestPAMResourceCreateRegistersAccess(t *testing.T) {
	group := testGroupID("1")

	for _, c := range pamResourceCases() {
		t.Run(c.name, func(t *testing.T) {
			registry := providerdata.NewAccessRegistry()

			apiClient, _ := newSequencedMockedClient(t, c.entityResponse(t, true), accessAddResponse)
			res := c.newResource(apiClient)
			useAccessRegistry(t, res, registry)

			plan := c.model(t, types.StringUnknown(), types.BoolValue(true), []string{group}, nil)

			resp := &resource.CreateResponse{State: nullStateOf(t, res)}
			res.Create(t.Context(), resource.CreateRequest{Plan: planOf(t, res, plan)}, resp)

			require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)
			assertCreatedAccessRegistered(t, registry, group)
		})
	}
}

// A Group a twingate_resource_access already owns is refused before anything is sent.
func TestPAMResourceUpdateRejectsClaimedGroup(t *testing.T) {
	group := testGroupID("1")

	for _, c := range pamResourceCases() {
		t.Run(c.name, func(t *testing.T) {
			registry := providerdata.NewAccessRegistry()
			require.True(t, registry.Claim(testResourceID, group))

			apiClient, requests := newSequencedMockedClient(t)
			res := c.newResource(apiClient)
			useAccessRegistry(t, res, registry)

			stateModel := c.model(t, types.StringValue(testResourceID), types.BoolValue(false), nil, nil)
			planModel := c.model(t, types.StringValue(testResourceID), types.BoolValue(false), []string{group}, nil)

			resp := &resource.UpdateResponse{State: stateOf(t, res, stateModel)}
			res.Update(t.Context(), resource.UpdateRequest{
				Plan:  planOf(t, res, planModel),
				State: stateOf(t, res, stateModel),
			}, resp)

			require.True(t, resp.Diagnostics.HasError())
			assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrInlineAccessAlreadyGranted.Error())
			assert.Empty(t, *requests)
		})
	}
}

// When the claim is lost to an access_group block, the error names that block rather
// than a second twingate_resource_access.
func TestResourceAccessCreateNamesInlineHolder(t *testing.T) {
	registry := providerdata.NewAccessRegistry()
	registry.DeclareInline(testResourceID, testAccessGroupID)
	require.True(t, registry.Claim(testResourceID, testAccessGroupID))

	res, requests := newMockedResourceAccess(t, accessReadResponse())
	res.accessRegistry = registry

	resp := &resource.CreateResponse{State: nullStateOf(t, res)}
	res.Create(t.Context(), resource.CreateRequest{
		Plan: planOf(t, res, testResourceAccessModel(t, types.StringNull(), nullAccessPolicySet(t))),
	}, resp)

	require.True(t, resp.Diagnostics.HasError())
	assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessGrantedInline.Error())
	assert.NotContains(t, resp.Diagnostics.Errors()[0].Detail(), ErrResourceAccessDuplicateGrant.Error())
	assert.Empty(t, *requests)
}
