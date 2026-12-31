package model

import "slices"

const (
	WorkloadIdentityIssuerTypeGitHubActions = "GITHUB_ACTIONS"
	WorkloadIdentityIssuerTypeCircleCI      = "CIRCLECI"
	WorkloadIdentityIssuerTypeGKE           = "GCP_GKE"
	WorkloadIdentityIssuerTypeEKS           = "AWS_EKS"
	WorkloadIdentityIssuerTypeAKS           = "AZURE_AKS"

	claimIssuer                  = "iss"
	claimAudience                = "aud"
	claimGitHubRepositoryOwnerID = "repository_owner_id"
)

//nolint:gochecknoglobals
var WorkloadIdentityIssuerTypes = []string{
	WorkloadIdentityIssuerTypeGitHubActions,
	WorkloadIdentityIssuerTypeCircleCI,
	WorkloadIdentityIssuerTypeGKE,
	WorkloadIdentityIssuerTypeEKS,
	WorkloadIdentityIssuerTypeAKS,
}

type WorkloadIdentityIssuer struct {
	ID        string
	Name      string
	Type      string
	IssuerURL string
	// Audience is the URL of the Twingate network the tokens are issued for.
	Audience string
	// GitHubRepositoryOwnerID is empty unless Type is GITHUB_ACTIONS.
	GitHubRepositoryOwnerID string
}

func (i WorkloadIdentityIssuer) GetID() string {
	return i.ID
}

func (i WorkloadIdentityIssuer) GetName() string {
	return i.Name
}

// ClaimRequirements converts the issuer fields to the generic form the API works with.
func (i WorkloadIdentityIssuer) ClaimRequirements() []ClaimRequirement {
	claims := []ClaimRequirement{
		equalsClaim(claimIssuer, i.IssuerURL),
		equalsClaim(claimAudience, i.Audience),
	}

	if i.GitHubRepositoryOwnerID != "" {
		claims = append(claims, equalsClaim(claimGitHubRepositoryOwnerID, i.GitHubRepositoryOwnerID))
	}

	return claims
}

// WithClaimRequirements is the reverse of ClaimRequirements, it returns a copy of the issuer.
func (i WorkloadIdentityIssuer) WithClaimRequirements(claims []ClaimRequirement) WorkloadIdentityIssuer {
	i.IssuerURL = singleClaimValue(claims, claimIssuer)
	i.Audience = singleClaimValue(claims, claimAudience)
	i.GitHubRepositoryOwnerID = singleClaimValue(claims, claimGitHubRepositoryOwnerID)

	return i
}

func singleClaimValue(claims []ClaimRequirement, claim string) string {
	idx := slices.IndexFunc(claims, func(item ClaimRequirement) bool {
		return item.IsEquals(claim) && len(item.Values) == 1
	})

	if idx < 0 {
		return ""
	}

	return claims[idx].Values[0]
}
