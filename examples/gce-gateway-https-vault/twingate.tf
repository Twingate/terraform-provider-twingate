# Public root CA certificate for clients to trust. Install it in your OS or browser trust store.
resource "local_file" "x509_ca_cert" {
  content         = vault_pki_secret_backend_root_cert.root.certificate
  filename        = "${path.module}/gce_example_https_vault_ca.crt"
  file_permission = "0644"
}

# --- Twingate Resources ---

resource "twingate_remote_network" "main" {
  name = "demo-gcp-https-vault-network"
}

resource "twingate_x509_certificate_authority" "vault" {
  # CA names must be unique, so the suffix lets the old and new CA coexist during
  # rotation. Since the certificate is write-only, the name change is also what
  # tells Terraform to replace this CA when the certificate changes.
  name        = "demo-gcp-https-vault-x509-ca-${substr(sha256(vault_pki_secret_backend_root_cert.root.certificate), 0, 8)}"
  certificate = vault_pki_secret_backend_root_cert.root.certificate

  # The Gateway references this CA, so the API refuses to delete it while in use.
  # Create the new CA and repoint the Gateway before deleting the old one.
  lifecycle {
    create_before_destroy = true
  }
}

resource "twingate_gateway" "main" {
  remote_network_id = twingate_remote_network.main.id
  address           = "${google_compute_address.gateway.address}:${local.gateway_port}"
  x509_ca_id        = twingate_x509_certificate_authority.vault.id
}

resource "twingate_connector" "main" {
  remote_network_id = twingate_remote_network.main.id
  name              = "demo-gcp-https-vault-connector"
}

resource "twingate_connector_tokens" "main" {
  connector_id = twingate_connector.main.id
}

# Everyone has access so the example works immediately. Replace this with the groups
# that should reach the Resource.
data "twingate_groups" "everyone" {
  name = "Everyone"
}

resource "twingate_web_app_resource" "httpbin" {
  name              = "demo-gcp-vault-httpbin"
  address           = google_compute_instance.httpbin.network_interface[0].network_ip
  remote_network_id = twingate_remote_network.main.id
  gateway_id        = twingate_gateway.main.id
  alias             = var.resource_alias

  downstream = {
    port     = 443
    tls_mode = "TLS13"
  }

  upstream = {
    port = local.httpbin_port
  }

  request_header_rewrites = {
    "X-Twingate-User"    = "{{username}}",
    "X-Twingate-Groups"  = "{{groups}}",
    "X-Twingate-City"    = "{{clientGeoCity}}",
    "X-Twingate-Country" = "{{clientGeoCountry}}",
  }

  access_group {
    group_id = data.twingate_groups.everyone.groups[0].id
  }
}
