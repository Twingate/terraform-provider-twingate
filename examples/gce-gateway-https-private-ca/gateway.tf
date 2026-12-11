locals {
  gateway_port = 8443

  gateway_config = templatefile("${path.module}/config.yaml.tftpl", {
    twingate_network = var.tg_network
    twingate_host    = var.tg_url
    port             = local.gateway_port
    common_name      = "Twingate Gateway"
    project          = var.project_id
    location         = google_privateca_ca_pool.gateway.location
    ca_pool_id       = google_privateca_ca_pool.gateway.name
    ca_id            = google_privateca_certificate_authority.gateway.certificate_authority_id
  })

  gateway_metadata = {
    gateway-config = local.gateway_config
  }
}

resource "google_compute_address" "gateway" {
  name         = "demo-https-pca-gateway-ip"
  subnetwork   = google_compute_subnetwork.main.id
  address_type = "INTERNAL"
}

resource "terraform_data" "gateway_metadata" {
  input = local.gateway_metadata
}

resource "google_compute_instance" "gateway" {
  name         = "demo-https-pca-gateway"
  machine_type = "e2-micro"

  boot_disk {
    initialize_params {
      image = "debian-cloud/debian-12"
    }
  }

  network_interface {
    subnetwork = google_compute_subnetwork.main.id
    network_ip = google_compute_address.gateway.address
  }

  tags = ["iap-ssh"]

  metadata = local.gateway_metadata

  metadata_startup_script = file("${path.module}/scripts/gateway-startup.sh")

  service_account {
    email  = google_service_account.gateway.email
    scopes = ["cloud-platform"]
  }

  depends_on = [
    # The startup script downloads the Gateway binary, so NAT must exist before boot
    google_compute_router_nat.main,
    # The Gateway requests certificates as soon as clients connect
    google_privateca_ca_pool_iam_member.gateway_certificate_requester,
  ]

  lifecycle {
    replace_triggered_by = [terraform_data.gateway_metadata]
  }
}
