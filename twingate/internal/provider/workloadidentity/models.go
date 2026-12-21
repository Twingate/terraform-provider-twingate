// Package workloadidentity holds the Terraform models shared by the workload
// identity federation resources and datasources.
package workloadidentity

import (
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
	tfattr "github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type IssuerModel struct {
	ID            types.String         `tfsdk:"id"`
	Name          types.String         `tfsdk:"name"`
	Type          types.String         `tfsdk:"type"`
	IssuerURL     types.String         `tfsdk:"issuer_url"`
	GitHubActions *IssuerGitHubActions `tfsdk:"github_actions"`
}

type IssuerGitHubActions struct {
	RepositoryOwnerID types.String `tfsdk:"repository_owner_id"`
}

func NewIssuerModel(issuer *model.WorkloadIdentityIssuer) IssuerModel {
	result := IssuerModel{
		ID:        types.StringValue(issuer.ID),
		Name:      types.StringValue(issuer.Name),
		Type:      types.StringValue(issuer.Type),
		IssuerURL: optionalString(issuer.IssuerURL),
	}

	if issuer.GitHubRepositoryOwnerID != "" {
		result.GitHubActions = &IssuerGitHubActions{
			RepositoryOwnerID: types.StringValue(issuer.GitHubRepositoryOwnerID),
		}
	}

	return result
}

func (m IssuerModel) ToModel(audience string) *model.WorkloadIdentityIssuer {
	issuer := &model.WorkloadIdentityIssuer{
		ID:        m.ID.ValueString(),
		Name:      m.Name.ValueString(),
		Type:      m.Type.ValueString(),
		IssuerURL: m.IssuerURL.ValueString(),
		Audience:  audience,
	}

	if m.GitHubActions != nil {
		issuer.GitHubRepositoryOwnerID = m.GitHubActions.RepositoryOwnerID.ValueString()
	}

	return issuer
}

type TrustedWorkloadModel struct {
	ID                        types.String               `tfsdk:"id"`
	Name                      types.String               `tfsdk:"name"`
	IssuerID                  types.String               `tfsdk:"issuer_id"`
	ServiceAccountIDs         types.Set                  `tfsdk:"service_account_ids"`
	GitHubActions             *GitHubActions             `tfsdk:"github_actions"`
	KubernetesServiceAccounts []KubernetesServiceAccount `tfsdk:"kubernetes_service_accounts"`
	CircleCI                  *CircleCI                  `tfsdk:"circleci"`
	AdditionalClaims          []AdditionalClaim          `tfsdk:"additional_claims"`
}

type GitHubActions struct {
	Repositories  types.Set `tfsdk:"repositories"`
	RepositoryIDs types.Set `tfsdk:"repository_ids"`
}

type KubernetesServiceAccount struct {
	Name      types.String `tfsdk:"name"`
	Namespace types.String `tfsdk:"namespace"`
}

type CircleCI struct {
	ProjectID    types.String `tfsdk:"project_id"`
	Repositories types.Set    `tfsdk:"repositories"`
}

type AdditionalClaim struct {
	Path     types.List   `tfsdk:"path"`
	Operator types.String `tfsdk:"operator"`
	Values   types.Set    `tfsdk:"values"`
}

func NewTrustedWorkloadModel(workload *model.TrustedWorkload) TrustedWorkloadModel {
	result := TrustedWorkloadModel{
		ID:                types.StringValue(workload.ID),
		Name:              types.StringValue(workload.Name),
		IssuerID:          types.StringValue(workload.IssuerID),
		ServiceAccountIDs: utils.MakeStringSet(workload.ServiceAccountIDs),
	}

	if github := workload.Claims.GitHubActions; github != nil {
		result.GitHubActions = &GitHubActions{
			Repositories:  optionalSet(github.Repositories),
			RepositoryIDs: optionalSet(github.RepositoryIDs),
		}
	}

	// nil slices are stored as null, unlike the empty ones
	if accounts := workload.Claims.KubernetesServiceAccounts; len(accounts) > 0 {
		result.KubernetesServiceAccounts = utils.Map(accounts, func(account model.KubernetesServiceAccount) KubernetesServiceAccount {
			return KubernetesServiceAccount{
				Name:      types.StringValue(account.Name),
				Namespace: types.StringValue(account.Namespace),
			}
		})
	}

	if circleCI := workload.Claims.CircleCI; circleCI != nil {
		result.CircleCI = &CircleCI{
			ProjectID:    optionalString(circleCI.ProjectID),
			Repositories: optionalSet(circleCI.Repositories),
		}
	}

	if claims := workload.Claims.Additional; len(claims) > 0 {
		result.AdditionalClaims = utils.Map(claims, newAdditionalClaim)
	}

	return result
}

func (m TrustedWorkloadModel) ToModel() *model.TrustedWorkload {
	workload := &model.TrustedWorkload{
		ID:                m.ID.ValueString(),
		Name:              m.Name.ValueString(),
		IssuerID:          m.IssuerID.ValueString(),
		ServiceAccountIDs: stringValues(m.ServiceAccountIDs.Elements()),
		Claims: model.TrustedWorkloadClaims{
			KubernetesServiceAccounts: utils.Map(m.KubernetesServiceAccounts, func(account KubernetesServiceAccount) model.KubernetesServiceAccount {
				return model.KubernetesServiceAccount{
					Name:      account.Name.ValueString(),
					Namespace: account.Namespace.ValueString(),
				}
			}),
			Additional: utils.Map(m.AdditionalClaims, AdditionalClaim.ToModel),
		},
	}

	if m.GitHubActions != nil {
		workload.Claims.GitHubActions = &model.GitHubActionsClaims{
			Repositories:  stringValues(m.GitHubActions.Repositories.Elements()),
			RepositoryIDs: stringValues(m.GitHubActions.RepositoryIDs.Elements()),
		}
	}

	if m.CircleCI != nil {
		workload.Claims.CircleCI = &model.CircleCIClaims{
			ProjectID:    m.CircleCI.ProjectID.ValueString(),
			Repositories: stringValues(m.CircleCI.Repositories.Elements()),
		}
	}

	return workload
}

func newAdditionalClaim(claim model.ClaimRequirement) AdditionalClaim {
	return AdditionalClaim{
		Path: types.ListValueMust(types.StringType, utils.Map(claim.Path, func(item string) tfattr.Value {
			return types.StringValue(item)
		})),
		Operator: types.StringValue(claim.Operator),
		Values:   optionalSet(claim.Values),
	}
}

func (c AdditionalClaim) ToModel() model.ClaimRequirement {
	return model.ClaimRequirement{
		Path:     stringValues(c.Path.Elements()),
		Operator: c.Operator.ValueString(),
		Values:   stringValues(c.Values.Elements()),
	}
}

func optionalString(value string) types.String {
	if value == "" {
		return types.StringNull()
	}

	return types.StringValue(value)
}

func optionalSet(values []string) types.Set {
	if len(values) == 0 {
		return types.SetNull(types.StringType)
	}

	return utils.MakeStringSet(values)
}

func stringValues(elements []tfattr.Value) []string {
	return utils.Map(elements, func(item tfattr.Value) string {
		return item.(types.String).ValueString()
	})
}
