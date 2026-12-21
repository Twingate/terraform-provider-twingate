package query

type UpdateWorkloadIdentityIssuer struct {
	WorkloadIdentityIssuerEntityResponse `graphql:"wifIssuerUpdate(id: $id, name: $name)"`
}
