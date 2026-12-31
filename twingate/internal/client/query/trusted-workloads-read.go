package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
)

const CursorTrustedWorkloads = "trustedWorkloadsEndCursor"

type ReadTrustedWorkloads struct {
	TrustedWorkloads `graphql:"trustedWorkloads(filter: $filter, after: $trustedWorkloadsEndCursor, first: $pageLimit)"`
}

func (q ReadTrustedWorkloads) IsEmpty() bool {
	return len(q.Edges) == 0
}

type TrustedWorkloads struct {
	PaginatedResource[*TrustedWorkloadEdge]
}

func (w TrustedWorkloads) ToModel() []*model.TrustedWorkload {
	return utils.Map(w.Edges, func(edge *TrustedWorkloadEdge) *model.TrustedWorkload {
		return edge.Node.ToModel()
	})
}

type TrustedWorkloadEdge struct {
	Node *gqlTrustedWorkload
}

// TrustedWorkloadFilterInput name must match the GraphQL type.
type TrustedWorkloadFilterInput struct {
	Name       *StringFilterOperationInput       `json:"name"`
	IssuerType *WIFIssuerTypeFilterOperatorInput `json:"issuerType"`
}

// NewTrustedWorkloadFilterInput returns nil if there is nothing to filter by.
func NewTrustedWorkloadFilterInput(name, issuerType string) *TrustedWorkloadFilterInput {
	if name == "" && issuerType == "" {
		return nil
	}

	return &TrustedWorkloadFilterInput{
		Name:       NewStringFilterOperationInput(name, ""),
		IssuerType: newIssuerTypeFilter(issuerType),
	}
}
