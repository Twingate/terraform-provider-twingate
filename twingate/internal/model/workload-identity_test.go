package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestWorkloadIdentityIssuerClaimRequirements(t *testing.T) {
	cases := map[string]struct {
		issuer   WorkloadIdentityIssuer
		expected []ClaimRequirement
	}{
		// matches the claims created by the Admin Console
		"github actions": {
			issuer: WorkloadIdentityIssuer{
				IssuerURL:               "https://token.actions.githubusercontent.com",
				Audience:                "https://network.twingate.com",
				GitHubRepositoryOwnerID: "1234",
			},
			expected: []ClaimRequirement{
				{Path: []string{"iss"}, Operator: "EQUALS", Values: []string{"https://token.actions.githubusercontent.com"}},
				{Path: []string{"aud"}, Operator: "EQUALS", Values: []string{"https://network.twingate.com"}},
				{Path: []string{"repository_owner_id"}, Operator: "EQUALS", Values: []string{"1234"}},
			},
		},
		"circleci": {
			issuer: WorkloadIdentityIssuer{
				IssuerURL: "https://oidc.circleci.com/org/org-id",
				Audience:  "https://network.twingate.com",
			},
			expected: []ClaimRequirement{
				{Path: []string{"iss"}, Operator: "EQUALS", Values: []string{"https://oidc.circleci.com/org/org-id"}},
				{Path: []string{"aud"}, Operator: "EQUALS", Values: []string{"https://network.twingate.com"}},
			},
		},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, c.expected, c.issuer.ClaimRequirements())

			assert.Equal(t, c.issuer, WorkloadIdentityIssuer{}.WithClaimRequirements(c.expected))
		})
	}
}

func TestWorkloadIdentityIssuerIgnoresUnknownClaims(t *testing.T) {
	issuer := WorkloadIdentityIssuer{}.WithClaimRequirements([]ClaimRequirement{
		{Path: []string{"iss"}, Operator: ClaimOperatorStartsWith, Values: []string{"https://"}},
		{Path: []string{"aud"}, Operator: ClaimOperatorEquals, Values: []string{"a", "b"}},
		{Path: []string{"nested", "repository_owner_id"}, Operator: ClaimOperatorEquals, Values: []string{"1"}},
	})

	assert.Equal(t, WorkloadIdentityIssuer{}, issuer)
}

func TestTrustedWorkloadClaimsRoundTrip(t *testing.T) {
	additional := ClaimRequirement{Path: []string{"ref"}, Operator: ClaimOperatorEquals, Values: []string{"refs/heads/main"}}

	cases := map[string]struct {
		issuerTypes []string
		claims      TrustedWorkloadClaims
		expected    []ClaimRequirement
	}{
		"github repositories": {
			issuerTypes: []string{WorkloadIdentityIssuerTypeGitHubActions},
			claims: TrustedWorkloadClaims{
				GitHubActions: &GitHubActionsClaims{Repositories: []string{"owner/one", "owner/two"}},
				Additional:    []ClaimRequirement{additional},
			},
			expected: []ClaimRequirement{
				{Path: []string{"repository"}, Operator: "EQUALS", Values: []string{"owner/one", "owner/two"}},
				additional,
			},
		},
		"github repositories and ids": {
			issuerTypes: []string{WorkloadIdentityIssuerTypeGitHubActions},
			claims: TrustedWorkloadClaims{
				GitHubActions: &GitHubActionsClaims{Repositories: []string{"owner/one"}, RepositoryIDs: []string{"1", "2"}},
			},
			expected: []ClaimRequirement{
				{Path: []string{"repository"}, Operator: "EQUALS", Values: []string{"owner/one"}},
				{Path: []string{"repository_id"}, Operator: "EQUALS", Values: []string{"1", "2"}},
			},
		},
		"kubernetes": {
			issuerTypes: []string{WorkloadIdentityIssuerTypeGKE, WorkloadIdentityIssuerTypeEKS, WorkloadIdentityIssuerTypeAKS},
			claims: TrustedWorkloadClaims{
				KubernetesServiceAccounts: []KubernetesServiceAccount{{Name: "app", Namespace: "prod"}, {Name: "job", Namespace: "dev"}},
			},
			expected: []ClaimRequirement{
				{Path: []string{"sub"}, Operator: "EQUALS", Values: []string{"system:serviceaccount:prod:app", "system:serviceaccount:dev:job"}},
			},
		},
		"circleci": {
			issuerTypes: []string{WorkloadIdentityIssuerTypeCircleCI},
			claims: TrustedWorkloadClaims{
				CircleCI: &CircleCIClaims{ProjectID: "project", Repositories: []string{"github.com/owner/one"}},
			},
			expected: []ClaimRequirement{
				{Path: []string{"oidc.circleci.com/project-id"}, Operator: "EQUALS", Values: []string{"project"}},
				{Path: []string{"oidc.circleci.com/vcs-origin"}, Operator: "EQUALS", Values: []string{"github.com/owner/one"}},
			},
		},
	}

	for name, c := range cases {
		for _, issuerType := range c.issuerTypes {
			t.Run(name+" "+issuerType, func(t *testing.T) {
				assert.Equal(t, c.expected, c.claims.ClaimRequirements())
				assert.Equal(t, c.claims, ParseTrustedWorkloadClaims(issuerType, c.expected))
			})
		}
	}
}

// Every claim that doesn't fit the typed fields must stay visible as an additional one.
func TestParseTrustedWorkloadClaimsKeepsUnsupportedClaims(t *testing.T) {
	equals := func(claim string, values ...string) ClaimRequirement {
		return ClaimRequirement{Path: []string{claim}, Operator: ClaimOperatorEquals, Values: values}
	}

	cases := map[string]struct {
		issuerType string
		claim      ClaimRequirement
	}{
		"other operator": {
			issuerType: WorkloadIdentityIssuerTypeGitHubActions,
			claim:      ClaimRequirement{Path: []string{"repository"}, Operator: ClaimOperatorStartsWith, Values: []string{"owner/"}},
		},
		"nested claim": {
			issuerType: WorkloadIdentityIssuerTypeGitHubActions,
			claim:      ClaimRequirement{Path: []string{"nested", "repository"}, Operator: ClaimOperatorEquals, Values: []string{"owner/one"}},
		},
		"claim of another issuer type": {
			issuerType: WorkloadIdentityIssuerTypeGitHubActions,
			claim:      equals("sub", "system:serviceaccount:prod:app"),
		},
		"unknown issuer type":            {issuerType: "NEW_TYPE", claim: equals("repository", "owner/one")},
		"no values":                      {issuerType: WorkloadIdentityIssuerTypeGitHubActions, claim: equals("repository")},
		"multiple circleci projects":     {issuerType: WorkloadIdentityIssuerTypeCircleCI, claim: equals("oidc.circleci.com/project-id", "a", "b")},
		"kubernetes subject of a user":   {issuerType: WorkloadIdentityIssuerTypeEKS, claim: equals("sub", "system:node:one")},
		"kubernetes subject without sa":  {issuerType: WorkloadIdentityIssuerTypeEKS, claim: equals("sub", "system:serviceaccount:prod")},
		"one invalid kubernetes subject": {issuerType: WorkloadIdentityIssuerTypeEKS, claim: equals("sub", "system:serviceaccount:prod:app", "other")},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t,
				TrustedWorkloadClaims{Additional: []ClaimRequirement{c.claim}},
				ParseTrustedWorkloadClaims(c.issuerType, []ClaimRequirement{c.claim}))
		})
	}

	repeated := map[string]ClaimRequirement{
		WorkloadIdentityIssuerTypeGitHubActions: equals("repository", "owner/one"),
		WorkloadIdentityIssuerTypeCircleCI:      equals("oidc.circleci.com/vcs-origin", "github.com/owner/one"),
		WorkloadIdentityIssuerTypeGKE:           equals("sub", "system:serviceaccount:prod:app"),
	}

	for issuerType, claim := range repeated {
		t.Run("repeated claim "+issuerType, func(t *testing.T) {
			parsed := ParseTrustedWorkloadClaims(issuerType, []ClaimRequirement{claim, claim})
			assert.Equal(t, []ClaimRequirement{claim}, parsed.Additional)
			assert.Equal(t, []ClaimRequirement{claim, claim}, parsed.ClaimRequirements())
		})
	}
}

func TestWorkloadIdentityModels(t *testing.T) {
	assert.Equal(t, "id", WorkloadIdentityIssuer{ID: "id"}.GetID())
	assert.Equal(t, "name", WorkloadIdentityIssuer{Name: "name"}.GetName())
	assert.Equal(t, "id", TrustedWorkload{ID: "id"}.GetID())
	assert.Equal(t, "name", TrustedWorkload{Name: "name"}.GetName())
}
