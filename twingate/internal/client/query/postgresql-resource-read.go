package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/hasura/go-graphql-client"
)

type ReadPostgreSQLResource struct {
	Resource *gqlPostgreSQLResourceNode `graphql:"resource(id: $id)"`
}

func (q ReadPostgreSQLResource) IsEmpty() bool {
	return q.Resource == nil
}

func (q ReadPostgreSQLResource) ToModel() (*model.PostgreSQLResource, error) {
	if q.Resource == nil {
		return nil, nil //nolint:nilnil
	}

	return q.Resource.ToModel()
}

type gqlPostgreSQLResourceNode struct {
	gqlBaseResource

	Access                     Access `graphql:"access(after: $accessEndCursor, first: $pageLimit)"`
	PostgreSQLResourceFragment struct {
		Gateway struct {
			ID graphql.ID
		}
		Database   string
		Downstream PostgreSQLDownstream
		Upstream   PostgreSQLUpstream
		Auths      []PostgreSQLAuth
	} `graphql:"... on PostgreSQLResource"`
}

func (n gqlPostgreSQLResourceNode) ToModel() (*model.PostgreSQLResource, error) {
	fragment := n.PostgreSQLResourceFragment

	pam := gqlPAMResource{gqlBaseResource: n.gqlBaseResource, Gateway: fragment.Gateway}.ToModel()

	if err := setAccess(&pam.BaseResource, n.Access); err != nil {
		return nil, err
	}

	return &model.PostgreSQLResource{
		PAMResource: pam,
		Database:    fragment.Database,
		Downstream:  model.PostgreSQLDownstream{Port: fragment.Downstream.Port},
		Upstream:    model.PostgreSQLUpstream{Port: fragment.Upstream.Port, TLSMode: fragment.Upstream.TLSMode},
		Auths:       postgreSQLAuthsToModel(fragment.Auths),
	}, nil
}
