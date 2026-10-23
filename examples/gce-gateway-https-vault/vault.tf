# --- Vault authentication ---

resource "vault_auth_backend" "gcp" {
  type = "gcp"
}

resource "vault_gcp_auth_backend_role" "gateway" {
  backend                = vault_auth_backend.gcp.path
  role                   = "gateway-role"
  type                   = "gce"
  token_policies         = [vault_policy.gateway.name]
  token_ttl              = 86400 # 24 hours
  token_max_ttl          = 86400 # 24 hours
  bound_projects         = [var.project_id]
  bound_zones            = [var.zone]
  bound_service_accounts = [google_service_account.gateway.email]
}

# --- Vault PKI backend (X.509 / TLS certs) ---

resource "vault_mount" "pki" {
  path                      = "pki"
  type                      = "pki"
  description               = "PKI backend for X.509 certificates"
  default_lease_ttl_seconds = 3600     # 1 hour
  max_lease_ttl_seconds     = 31536000 # 1 year
}

resource "vault_pki_secret_backend_root_cert" "root" {
  backend     = vault_mount.pki.path
  type        = "internal"
  common_name = "GCE HTTPS Vault Example Root CA"
  ttl         = "8760h" # 1 year
}

# The Gateway signs its own CSRs through pki/sign/gateway as clients connect
resource "vault_pki_secret_backend_role" "gateway" {
  backend        = vault_mount.pki.path
  name           = "gateway"
  allow_any_name = true
  # The Gateway's CSRs carry the hostname as a SAN and leave the common name empty
  require_cn = false
  # The Gateway generates ECDSA keys by default; Vault's default role key_type is "rsa"
  key_type      = "any"
  key_usage     = ["DigitalSignature", "KeyEncipherment"]
  ext_key_usage = ["ServerAuth"]
}

resource "vault_policy" "gateway" {
  name = "gateway-tls-signing"

  policy = <<-EOT
    path "${vault_mount.pki.path}/sign/${vault_pki_secret_backend_role.gateway.name}" {
      capabilities = ["create", "update"]
    }
  EOT
}
