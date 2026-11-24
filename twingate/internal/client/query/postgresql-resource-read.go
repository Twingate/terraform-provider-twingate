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
	IDName
	Address struct {
		Value string
	}
	RemoteNetwork struct {
		ID graphql.ID
	}
	IsVisible                  bool
	Alias                      string
	SecurityPolicy             *gqlSecurityPolicy
	Tags                       []Tag
	ApprovalMode               string
	AccessPolicy               *AccessPolicy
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

	res := &model.PostgreSQLResource{
		ID:               string(n.ID),
		Name:             n.Name,
		Address:          n.Address.Value,
		GatewayID:        string(fragment.Gateway.ID),
		RemoteNetworkID:  string(n.RemoteNetwork.ID),
		IsVisible:        &n.IsVisible,
		Alias:            optionalString(n.Alias),
		SecurityPolicyID: securityPolicyID(n.SecurityPolicy),
		Tags:             tagsToModel(n.Tags),
		Database:         fragment.Database,
		Downstream:       model.PostgreSQLDownstream{Port: fragment.Downstream.Port},
		Upstream:         model.PostgreSQLUpstream{Port: fragment.Upstream.Port, TLSMode: fragment.Upstream.TLSMode},
		Auths:            postgreSQLAuthsToModel(fragment.Auths),
		AccessPolicy:     accessPolicyToModel(n.AccessPolicy, &n.ApprovalMode),
	}

	for _, access := range n.Access.Edges {
		if access.Node.Type != AccessGroup {
			continue
		}

		groupID := string(access.Node.Group.ID)
		if groupID == "" {
			return nil, ErrMissingAccessGroupID
		}

		var secPolicyID *string
		if access.SecurityPolicy != nil {
			secPolicyID = optionalString(string(access.SecurityPolicy.ID))
		}

		res.GroupsAccess = append(res.GroupsAccess, model.AccessGroup{
			GroupID:          groupID,
			SecurityPolicyID: secPolicyID,
			AccessPolicy:     accessPolicyToModel(access.AccessPolicy, access.ApprovalMode),
		})
	}

	return res, nil
}
