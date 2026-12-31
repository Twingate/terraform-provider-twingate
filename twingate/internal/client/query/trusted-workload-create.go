package query

import "github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"

type CreateTrustedWorkload struct {
	TrustedWorkloadEntityResponse `graphql:"trustedWorkloadCreate(name: $name, issuerId: $issuerId, principalIds: $principalIds, claimRequirements: $claimRequirements)"`
}

type TrustedWorkloadEntityResponse struct {
	Entity *gqlTrustedWorkload
	OkError
}

func (r TrustedWorkloadEntityResponse) IsEmpty() bool {
	return r.Entity == nil
}

func (r TrustedWorkloadEntityResponse) ToModel() *model.TrustedWorkload {
	if r.Entity == nil {
		return nil
	}

	return r.Entity.ToModel()
}
