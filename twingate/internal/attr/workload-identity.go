package attr

const (
	IssuerURL  = "issuer_url"
	IssuerID   = "issuer_id"
	IssuerType = "issuer_type"

	GitHubActions     = "github_actions"
	RepositoryOwnerID = "repository_owner_id"
	Repositories      = "repositories"
	RepositoryIDs     = "repository_ids"

	KubernetesServiceAccounts = "kubernetes_service_accounts"
	Namespace                 = "namespace"

	CircleCI  = "circleci"
	ProjectID = "project_id"

	AdditionalClaims = "additional_claims"
	ClaimPath        = "path"
	Operator         = "operator"
	Values           = "values"

	WorkloadIdentityIssuers = "workload_identity_issuers"
	TrustedWorkloads        = "trusted_workloads"
)
