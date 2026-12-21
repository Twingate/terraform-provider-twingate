package query

import "github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"

type CreateWorkloadIdentityIssuer struct {
	WorkloadIdentityIssuerEntityResponse `graphql:"wifIssuerCreate(name: $name, type: $type, claimRequirements: $claimRequirements)"`
}

type WorkloadIdentityIssuerEntityResponse struct {
	Entity *gqlWorkloadIdentityIssuer
	OkError
}

func (r WorkloadIdentityIssuerEntityResponse) IsEmpty() bool {
	return r.Entity == nil
}

func (r WorkloadIdentityIssuerEntityResponse) ToModel() *model.WorkloadIdentityIssuer {
	if r.Entity == nil {
		return nil
	}

	return r.Entity.ToModel()
}
