package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
	"github.com/hasura/go-graphql-client"
)

const principalTypeServiceAccount = "ServiceAccount"

type ReadTrustedWorkload struct {
	TrustedWorkload *gqlTrustedWorkload `graphql:"trustedWorkload(id: $id)"`
}

func (q ReadTrustedWorkload) IsEmpty() bool {
	return q.TrustedWorkload == nil
}

func (q ReadTrustedWorkload) ToModel() *model.TrustedWorkload {
	if q.TrustedWorkload == nil {
		return nil
	}

	return q.TrustedWorkload.ToModel()
}

type gqlTrustedWorkload struct {
	IDName
	Issuer struct {
		ID   graphql.ID
		Type string
	}
	// Not paginated: a trusted workload is limited to a single principal for now.
	Principals struct {
		Edges []gqlPrincipalEdge
	}
	ClaimRequirements []gqlClaimRequirement
}

type gqlPrincipalEdge struct {
	Node gqlPrincipal
}

type gqlPrincipal struct {
	Type           string `graphql:"__typename"`
	ServiceAccount struct {
		ID graphql.ID
	} `graphql:"... on ServiceAccount"`
}

func (w gqlTrustedWorkload) ToModel() *model.TrustedWorkload {
	return &model.TrustedWorkload{
		ID:         string(w.ID),
		Name:       w.Name,
		IssuerID:   string(w.Issuer.ID),
		IssuerType: w.Issuer.Type,
		ServiceAccountIDs: utils.FilterMap(w.Principals.Edges,
			func(edge gqlPrincipalEdge) bool {
				return edge.Node.Type == principalTypeServiceAccount
			},
			func(edge gqlPrincipalEdge) string {
				return string(edge.Node.ServiceAccount.ID)
			}),
		Claims: model.ParseTrustedWorkloadClaims(w.Issuer.Type, claimRequirementsToModel(w.ClaimRequirements)),
	}
}
