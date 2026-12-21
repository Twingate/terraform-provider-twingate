data "twingate_workload_identity_issuers" "example" {
  name        = "<your issuer's name>"
  issuer_type = "GITHUB_ACTIONS"
}
