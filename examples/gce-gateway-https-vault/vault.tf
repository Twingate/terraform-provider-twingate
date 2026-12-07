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

resource "vault_pki_secret_backend_role" "gateway" {
  backend        = vault_mount.pki.path
  name           = "gateway"
  allow_any_name = true
  key_usage      = ["DigitalSignature", "KeyEncipherment"]
  ext_key_usage  = ["ServerAuth"]
  generate_lease = true
}
