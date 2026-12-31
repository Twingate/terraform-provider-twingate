provider "twingate" {
  api_token = "1234567890abcdef"
  network   = "mynetwork"
}

resource "twingate_workload_identity_issuer" "github" {
  name       = "GitHub Actions"
  type       = "GITHUB_ACTIONS"
  issuer_url = "https://token.actions.githubusercontent.com"

  github_actions = {
    repository_owner_id = "1234567"
  }
}

resource "twingate_workload_identity_issuer" "circleci" {
  name       = "CircleCI"
  type       = "CIRCLECI"
  issuer_url = "https://oidc.circleci.com/org/<your organization's id>"
}

resource "twingate_workload_identity_issuer" "eks" {
  name       = "Production EKS cluster"
  type       = "AWS_EKS"
  issuer_url = "https://oidc.eks.us-east-1.amazonaws.com/id/<your cluster's OIDC id>"
}
