data "twingate_trusted_workloads" "example" {
  name        = "<your workload's name>"
  issuer_type = "GITHUB_ACTIONS"
}
