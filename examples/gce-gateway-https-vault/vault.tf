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

# Cap leaf certificates at the root CA's expiry instead of rejecting them, so the
# Gateway certificate can be reissued at any point in the CA's lifetime.
resource "vault_pki_secret_backend_issuer" "root" {
  backend                 = vault_mount.pki.path
  issuer_ref              = vault_pki_secret_backend_root_cert.root.issuer_id
  leaf_not_after_behavior = "truncate"

  # Track the new issuer when the root CA is replaced
  lifecycle {
    replace_triggered_by = [vault_pki_secret_backend_root_cert.root]
  }
}

# Pinned to the current root: during rotation both roots exist briefly, and Vault
# keeps the old one as the default issuer.
resource "vault_pki_secret_backend_role" "gateway" {
  backend        = vault_mount.pki.path
  name           = "gateway"
  issuer_ref     = vault_pki_secret_backend_issuer.root.issuer_id
  allow_any_name = true
  key_usage      = ["DigitalSignature", "KeyEncipherment"]
  ext_key_usage  = ["ServerAuth"]
  generate_lease = true
}
