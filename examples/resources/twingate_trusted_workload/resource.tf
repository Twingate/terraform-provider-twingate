provider "twingate" {
  api_token = "1234567890abcdef"
  network   = "mynetwork"
}

resource "twingate_service_account" "ci" {
  name = "CI/CD"
}

resource "twingate_workload_identity_issuer" "github" {
  name       = "GitHub Actions"
  type       = "GITHUB_ACTIONS"
  issuer_url = "https://token.actions.githubusercontent.com"

  github_actions = {
    repository_owner_id = "1234567"
  }
}

# GitHub Actions workflows running on the main branch of a repository
resource "twingate_trusted_workload" "github" {
  name                = "Deploy from main"
  issuer_id           = twingate_workload_identity_issuer.github.id
  service_account_ids = [twingate_service_account.ci.id]

  github_actions = {
    repositories = ["my-org/my-repo"]
    # repository_ids = ["7654321"]
  }

  additional_claims = [
    {
      path     = ["ref"]
      operator = "EQUALS"
      values   = ["refs/heads/main"]
    },
    {
      path     = ["environment"]
      operator = "EXISTS"
    },
  ]
}

resource "twingate_workload_identity_issuer" "circleci" {
  name       = "CircleCI"
  type       = "CIRCLECI"
  issuer_url = "https://oidc.circleci.com/org/<your organization's id>"
}

# Jobs of a CircleCI project
resource "twingate_trusted_workload" "circleci" {
  name                = "CircleCI project"
  issuer_id           = twingate_workload_identity_issuer.circleci.id
  service_account_ids = [twingate_service_account.ci.id]

  circleci = {
    project_id = "<your project's id>"
    # repositories = ["github.com/my-org/my-repo"]
  }
}

resource "twingate_workload_identity_issuer" "eks" {
  name       = "Production EKS cluster"
  type       = "AWS_EKS"
  issuer_url = "https://oidc.eks.us-east-1.amazonaws.com/id/<your cluster's OIDC id>"
}

# Pods of an EKS, AKS or GKE cluster
resource "twingate_trusted_workload" "eks" {
  name                = "Backend pods"
  issuer_id           = twingate_workload_identity_issuer.eks.id
  service_account_ids = [twingate_service_account.ci.id]

  kubernetes_service_accounts = [
    {
      name      = "backend"
      namespace = "production"
    },
  ]
}
