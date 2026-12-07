resource "vault_pki_secret_backend_cert" "gateway" {
  backend = vault_mount.pki.path
  name    = vault_pki_secret_backend_role.gateway.name

  common_name = "demo-gateway"
  # Replace this with a wildcard to cover multiple aliases
  # For example: ["*.example.com"]
  alt_names = [var.resource_alias]
  ttl       = "8736h" # ~364 days (must fit within the 1-year root CA)

  # Reissue the certificate whenever the root CA is replaced
  lifecycle {
    replace_triggered_by = [vault_pki_secret_backend_root_cert.root]
  }
}

locals {
  gateway_port = 8443

  gateway_config = templatefile("${path.module}/config.yaml.tftpl", {
    twingate_network = var.tg_network
    twingate_host    = var.tg_url
    port             = local.gateway_port
  })

  gateway_metadata = {
    tls-cert       = vault_pki_secret_backend_cert.gateway.certificate
    tls-key        = vault_pki_secret_backend_cert.gateway.private_key
    gateway-config = local.gateway_config
  }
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

  metadata = local.gateway_metadata

  metadata_startup_script = file("${path.module}/scripts/gateway-startup.sh")

  lifecycle {
    replace_triggered_by = [terraform_data.gateway_metadata]
  }
}
