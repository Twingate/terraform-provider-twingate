package query

type DeleteWorkloadIdentityIssuer struct {
	OkError `graphql:"wifIssuerDelete(id: $id)"`
}

func (q DeleteWorkloadIdentityIssuer) IsEmpty() bool {
	return false
}
