package resource

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testServiceAccountName = "service-account-name"

// importServiceAccount runs what the framework does on import: ImportState into an
// empty state, then Read on the result.
func importServiceAccount(t *testing.T, id, responseBody string) (*resource.ReadResponse, *string) {
	t.Helper()

	apiClient, requestBody := newMockedClient(t, responseBody)
	res := &serviceAccount{client: apiClient}

	importResp := &resource.ImportStateResponse{State: nullStateOf(t, res)}
	res.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, importResp)
	require.False(t, importResp.Diagnostics.HasError(), importResp.Diagnostics)

	readResp := &resource.ReadResponse{State: importResp.State}
	res.Read(t.Context(), resource.ReadRequest{State: importResp.State}, readResp)

	return readResp, requestBody
}

func TestServiceAccountImportState(t *testing.T) {
	id := testServiceAccountID("1")

	resp, requestBody := importServiceAccount(t, id,
		`{"data":{"serviceAccount":{"id":"`+id+`","name":"`+testServiceAccountName+`"}}}`)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	assert.Equal(t, id, requestVariable(t, *requestBody, "id"))

	var state serviceAccountModel

	readStateInto(t, resp.State, &state)
	assert.Equal(t, serviceAccountModel{
		ID:   types.StringValue(id),
		Name: types.StringValue(testServiceAccountName),
	}, state)
}

// An empty state after Read is what makes Terraform report that the imported object
// does not exist.
func TestServiceAccountImportStateNotFound(t *testing.T) {
	resp, _ := importServiceAccount(t, testServiceAccountID("1"), `{"data":{"serviceAccount":null}}`)
	require.False(t, resp.Diagnostics.HasError(), resp.Diagnostics)

	assert.True(t, resp.State.Raw.IsNull())
}
