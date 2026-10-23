locals {
  gateway_port = 8443

  gateway_config = templatefile("${path.module}/config.yaml.tftpl", {
    twingate_network = var.tg_network
    twingate_host    = var.tg_url
    port             = local.gateway_port

    vault_address   = "https://${data.terraform_remote_state.vault.outputs.vault_internal_ip}:8200"
    vault_pki_mount = vault_mount.pki.path
    vault_pki_role  = vault_pki_secret_backend_role.gateway.name
    vault_gcp_mount = vault_auth_backend.gcp.path
    vault_gcp_role  = vault_gcp_auth_backend_role.gateway.role
  })

  gateway_metadata = {
    vault-ca-cert  = data.terraform_remote_state.vault.outputs.vault_tls_cert
    gateway-config = local.gateway_config
  }
}

resource "google_service_account" "gateway" {
  account_id   = "demo-https-vault-gateway"
  display_name = "Demo HTTPS Vault Gateway"
}

resource "google_compute_address" "gateway" {
  name         = "demo-https-vault-gateway-ip"
  subnetwork   = data.terraform_remote_state.vault.outputs.subnetwork_id
  address_type = "INTERNAL"
}

resource "terraform_data" "gateway_metadata" {
  input = local.gateway_metadata
}

resource "google_compute_instance" "gateway" {
  name         = "demo-https-vault-gateway"
  machine_type = "e2-micro"

  boot_disk {
    initialize_params {
      image = "debian-cloud/debian-12"
    }
  }

  network_interface {
    subnetwork = data.terraform_remote_state.vault.outputs.subnetwork_id
    network_ip = google_compute_address.gateway.address
  }

  tags = ["iap-ssh"]

  service_account {
    email  = google_service_account.gateway.email
    scopes = ["cloud-platform"]
  }

  metadata = local.gateway_metadata

  metadata_startup_script = file("${path.module}/scripts/gateway-startup.sh")

  # The Gateway signs certificates through the PKI role, so the root CA must exist first
  depends_on = [vault_pki_secret_backend_root_cert.root]

  lifecycle {
    replace_triggered_by = [terraform_data.gateway_metadata]
  }
}
