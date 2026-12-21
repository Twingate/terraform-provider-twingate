package query

type UpdateTrustedWorkload struct {
	TrustedWorkloadEntityResponse `graphql:"trustedWorkloadUpdate(id: $id, name: $name, principalIds: $principalIds, claimRequirements: $claimRequirements)"`
}
