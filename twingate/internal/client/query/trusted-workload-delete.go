package query

type DeleteTrustedWorkload struct {
	OkError `graphql:"trustedWorkloadDelete(id: $id)"`
}

func (q DeleteTrustedWorkload) IsEmpty() bool {
	return false
}
