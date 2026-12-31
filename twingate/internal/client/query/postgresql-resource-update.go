package query

import "github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"

//nolint:lll
type UpdatePostgreSQLResource struct {
	PostgreSQLResourceEntityResponse `graphql:"postgresqlResourceUpdate(id: $id, name: $name, address: $address, gatewayId: $gatewayId, remoteNetworkId: $remoteNetworkId, isVisible: $isVisible, alias: $alias, securityPolicyId: $securityPolicyId, tags: $tags, database: $database, downstream: $downstream, upstream: $upstream, auths: $auths, accessPolicy: $accessPolicy, approvalMode: $approvalMode)"`
}

func (q UpdatePostgreSQLResource) IsEmpty() bool {
	return q.Entity == nil
}

func (q UpdatePostgreSQLResource) ToModel() *model.PostgreSQLResource {
	if q.Entity == nil {
		return nil
	}

	return q.Entity.ToModel()
}
