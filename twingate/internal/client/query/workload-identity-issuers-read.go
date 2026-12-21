package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
)

const CursorWorkloadIdentityIssuers = "wifIssuersEndCursor"

type ReadWorkloadIdentityIssuers struct {
	WorkloadIdentityIssuers `graphql:"wifIssuers(filter: $filter, after: $wifIssuersEndCursor, first: $pageLimit)"`
}

func (q ReadWorkloadIdentityIssuers) IsEmpty() bool {
	return len(q.Edges) == 0
}

type WorkloadIdentityIssuers struct {
	PaginatedResource[*WorkloadIdentityIssuerEdge]
}

func (i WorkloadIdentityIssuers) ToModel() []*model.WorkloadIdentityIssuer {
	return utils.Map(i.Edges, func(edge *WorkloadIdentityIssuerEdge) *model.WorkloadIdentityIssuer {
		return edge.Node.ToModel()
	})
}

type WorkloadIdentityIssuerEdge struct {
	Node *gqlWorkloadIdentityIssuer
}

// WIFIssuerType name must match the GraphQL type.
type WIFIssuerType string

type WIFIssuerTypeFilterOperatorInput struct {
	In []WIFIssuerType `json:"in"`
}

// WIFIssuerFilterInput name must match the GraphQL type.
type WIFIssuerFilterInput struct {
	Name       *StringFilterOperationInput       `json:"name"`
	IssuerType *WIFIssuerTypeFilterOperatorInput `json:"issuerType"`
}

// NewWIFIssuerFilterInput returns nil if there is nothing to filter by.
func NewWIFIssuerFilterInput(name, issuerType string) *WIFIssuerFilterInput {
	if name == "" && issuerType == "" {
		return nil
	}

	return &WIFIssuerFilterInput{
		Name:       NewStringFilterOperationInput(name, ""),
		IssuerType: newIssuerTypeFilter(issuerType),
	}
}

func newIssuerTypeFilter(issuerType string) *WIFIssuerTypeFilterOperatorInput {
	if issuerType == "" {
		return nil
	}

	return &WIFIssuerTypeFilterOperatorInput{In: []WIFIssuerType{WIFIssuerType(issuerType)}}
}
