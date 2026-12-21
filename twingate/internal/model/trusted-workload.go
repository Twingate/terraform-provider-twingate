package model

import (
	"strings"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
)

// Claims the typed fields of a trusted workload are stored in. The API only knows
// about generic claim requirements, so this mapping has to match the one used by
// the Admin Console.
const (
	claimGitHubRepository = "repository"

	// The claims below follow the OIDC token format documented by each platform,
	// they were not verified against workloads created in the Admin Console.
	claimGitHubRepositoryID       = "repository_id"
	claimKubernetesServiceAccount = "sub"
	claimCircleCIProjectID        = "oidc.circleci.com/project-id"
	claimCircleCIRepository       = "oidc.circleci.com/vcs-origin"

	kubernetesSubjectPrefix = "system:serviceaccount:"
)

type TrustedWorkload struct {
	ID                string
	Name              string
	IssuerID          string
	IssuerType        string
	ServiceAccountIDs []string
	Claims            TrustedWorkloadClaims
}

func (w TrustedWorkload) GetID() string {
	return w.ID
}

func (w TrustedWorkload) GetName() string {
	return w.Name
}

// TrustedWorkloadClaims is the typed form of the claim requirements of a trusted workload.
type TrustedWorkloadClaims struct {
	GitHubActions             *GitHubActionsClaims
	KubernetesServiceAccounts []KubernetesServiceAccount
	CircleCI                  *CircleCIClaims
	Additional                []ClaimRequirement
}

type GitHubActionsClaims struct {
	Repositories  []string
	RepositoryIDs []string
}

type KubernetesServiceAccount struct {
	Name      string
	Namespace string
}

func (a KubernetesServiceAccount) subject() string {
	return kubernetesSubjectPrefix + a.Namespace + ":" + a.Name
}

func parseKubernetesSubject(subject string) (KubernetesServiceAccount, bool) {
	account, hasPrefix := strings.CutPrefix(subject, kubernetesSubjectPrefix)
	namespace, name, hasName := strings.Cut(account, ":")

	if !hasPrefix || !hasName || namespace == "" || name == "" {
		return KubernetesServiceAccount{}, false
	}

	return KubernetesServiceAccount{Name: name, Namespace: namespace}, true
}

type CircleCIClaims struct {
	ProjectID    string
	Repositories []string
}

// ClaimRequirements converts the typed claims to the generic form the API works with.
func (c *TrustedWorkloadClaims) ClaimRequirements() []ClaimRequirement {
	claims := make([]ClaimRequirement, 0, len(c.Additional)+1)

	if c.GitHubActions != nil {
		if len(c.GitHubActions.Repositories) > 0 {
			claims = append(claims, equalsClaim(claimGitHubRepository, c.GitHubActions.Repositories...))
		}

		if len(c.GitHubActions.RepositoryIDs) > 0 {
			claims = append(claims, equalsClaim(claimGitHubRepositoryID, c.GitHubActions.RepositoryIDs...))
		}
	}

	if len(c.KubernetesServiceAccounts) > 0 {
		claims = append(claims, equalsClaim(claimKubernetesServiceAccount,
			utils.Map(c.KubernetesServiceAccounts, KubernetesServiceAccount.subject)...))
	}

	if c.CircleCI != nil {
		if c.CircleCI.ProjectID != "" {
			claims = append(claims, equalsClaim(claimCircleCIProjectID, c.CircleCI.ProjectID))
		}

		if len(c.CircleCI.Repositories) > 0 {
			claims = append(claims, equalsClaim(claimCircleCIRepository, c.CircleCI.Repositories...))
		}
	}

	return append(claims, c.Additional...)
}

// ParseTrustedWorkloadClaims is the reverse of TrustedWorkloadClaims.ClaimRequirements.
// Claims which can't be represented by the typed fields of the given issuer type are
// returned as additional ones, so no requirement is ever hidden from the user.
func ParseTrustedWorkloadClaims(issuerType string, claims []ClaimRequirement) TrustedWorkloadClaims {
	var result TrustedWorkloadClaims

	for _, claim := range claims {
		if !result.parseTypedClaim(issuerType, claim) {
			result.Additional = append(result.Additional, claim)
		}
	}

	return result
}

// parseTypedClaim returns false if the claim doesn't belong to a typed field, or the field is already set.
func (c *TrustedWorkloadClaims) parseTypedClaim(issuerType string, claim ClaimRequirement) bool {
	if len(claim.Values) == 0 || !IsTypedClaim(issuerType, claim) {
		return false
	}

	switch issuerType {
	case WorkloadIdentityIssuerTypeGitHubActions:
		return c.parseGitHubClaim(claim)
	case WorkloadIdentityIssuerTypeCircleCI:
		return c.parseCircleCIClaim(claim)
	default:
		return c.parseKubernetesClaim(claim)
	}
}

func (c *TrustedWorkloadClaims) parseGitHubClaim(claim ClaimRequirement) bool {
	var github GitHubActionsClaims
	if c.GitHubActions != nil {
		github = *c.GitHubActions
	}

	field := &github.Repositories
	if claim.IsEquals(claimGitHubRepositoryID) {
		field = &github.RepositoryIDs
	}

	if len(*field) > 0 {
		return false
	}

	*field = claim.Values
	c.GitHubActions = &github

	return true
}

func (c *TrustedWorkloadClaims) parseCircleCIClaim(claim ClaimRequirement) bool {
	var circleCI CircleCIClaims
	if c.CircleCI != nil {
		circleCI = *c.CircleCI
	}

	if claim.IsEquals(claimCircleCIProjectID) {
		if circleCI.ProjectID != "" || len(claim.Values) != 1 {
			return false
		}

		circleCI.ProjectID = claim.Values[0]
	} else {
		if len(circleCI.Repositories) > 0 {
			return false
		}

		circleCI.Repositories = claim.Values
	}

	c.CircleCI = &circleCI

	return true
}

func (c *TrustedWorkloadClaims) parseKubernetesClaim(claim ClaimRequirement) bool {
	if len(c.KubernetesServiceAccounts) > 0 {
		return false
	}

	accounts := make([]KubernetesServiceAccount, 0, len(claim.Values))

	for _, value := range claim.Values {
		account, ok := parseKubernetesSubject(value)
		if !ok {
			return false
		}

		accounts = append(accounts, account)
	}

	c.KubernetesServiceAccounts = accounts

	return true
}

// IsTypedClaim reports whether a requirement has to be declared with the typed
// fields of the given issuer type rather than as an additional claim.
// Only EQUALS is covered by the typed fields, other operators are free to use.
func IsTypedClaim(issuerType string, claim ClaimRequirement) bool {
	switch issuerType {
	case WorkloadIdentityIssuerTypeGitHubActions:
		return claim.IsEquals(claimGitHubRepository, claimGitHubRepositoryID)
	case WorkloadIdentityIssuerTypeCircleCI:
		return claim.IsEquals(claimCircleCIProjectID, claimCircleCIRepository)
	case WorkloadIdentityIssuerTypeGKE, WorkloadIdentityIssuerTypeEKS, WorkloadIdentityIssuerTypeAKS:
		return claim.IsEquals(claimKubernetesServiceAccount)
	default:
		return false
	}
}
