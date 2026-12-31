package query

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
)

type gqlClaimRequirement struct {
	Path     []string
	Operator string
	Values   []string
}

func claimRequirementsToModel(claims []gqlClaimRequirement) []model.ClaimRequirement {
	return utils.Map(claims, func(claim gqlClaimRequirement) model.ClaimRequirement {
		return model.ClaimRequirement(claim)
	})
}

type ClaimRequirementInput struct {
	Path     []string `json:"path"`
	Operator string   `json:"operator"`
	Values   []string `json:"values"`
}

func NewClaimRequirementInputs(claims []model.ClaimRequirement) []ClaimRequirementInput {
	return utils.Map(claims, func(claim model.ClaimRequirement) ClaimRequirementInput {
		input := ClaimRequirementInput(claim)

		// values are required by the API, even when the operator doesn't need them
		if input.Values == nil {
			input.Values = []string{}
		}

		return input
	})
}
