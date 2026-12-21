package query

import "github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"

type ReadWorkloadIdentityIssuer struct {
	Issuer *gqlWorkloadIdentityIssuer `graphql:"wifIssuer(id: $id)"`
}

func (q ReadWorkloadIdentityIssuer) IsEmpty() bool {
	return q.Issuer == nil
}

func (q ReadWorkloadIdentityIssuer) ToModel() *model.WorkloadIdentityIssuer {
	if q.Issuer == nil {
		return nil
	}

	return q.Issuer.ToModel()
}

type gqlWorkloadIdentityIssuer struct {
	IDName
	Type              string
	ClaimRequirements []gqlClaimRequirement
}

func (i gqlWorkloadIdentityIssuer) ToModel() *model.WorkloadIdentityIssuer {
	issuer := model.WorkloadIdentityIssuer{
		ID:   string(i.ID),
		Name: i.Name,
		Type: i.Type,
	}.WithClaimRequirements(claimRequirementsToModel(i.ClaimRequirements))

	return &issuer
}
