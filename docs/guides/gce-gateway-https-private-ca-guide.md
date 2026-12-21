---
subcategory: "gcp"
page_title: "Gateway for HTTPS on GCE with Google Cloud Private CA"
description: "Deploy a Twingate Gateway for an HTTPS Web App on Google Compute Engine, with TLS certificates issued on demand by Google Cloud Certificate Authority Service."
---

# Gateway for HTTPS on GCE with Google Cloud Private CA

This guide walks through deploying a Twingate Gateway on Google Compute Engine (GCE) in front of a private Web App. The Gateway terminates TLS for the Resource using certificates issued on demand by [Google Cloud Certificate Authority Service](https://cloud.google.com/certificate-authority-service/docs) (CA Service), then forwards each request to the upstream app with identity headers injected. The example uses [httpbin](https://github.com/mccutchen/go-httpbin) as the Web App so you can see the injected headers.

This guide highlights the key sections. A complete, runnable example with full Terraform configurations, startup scripts, and usage instructions is available in the [`examples/gce-gateway-https-private-ca`](https://github.com/Twingate/terraform-provider-twingate/tree/main/examples/gce-gateway-https-private-ca) directory.

~> **Warning:** CA Service bills each CA monthly, even when it issues no certificates. See [CA Service pricing](https://cloud.google.com/certificate-authority-service/pricing), and run `terraform destroy` when you're done.

## Architecture

```
                                 ┌──────────────── Private VPC ──────────────────────┐
                                 │                                                   │
Browser ─► Twingate Client ════════► Connector ─► Gateway (:8443) ─► httpbin (:8080) │
                                 │                   │                               │
                                 └───────────────────┼───────────────────────────────┘
                                                     ▼
                                           CA Service (CA pool)
```

The browser opens an HTTPS connection to the Gateway, using the Resource alias as the hostname. The Gateway terminates TLS using a certificate for that hostname, adds request headers, and forwards the request to httpbin over HTTP.

The Gateway calls CA Service at runtime. The first time a client connects to a hostname, the Gateway requests a short-lived certificate for it from the CA pool, authenticating as the VM's service account, and caches it. Terraform never issues a certificate, so the Terraform state holds no private keys, and the CA's private key stays in CA Service.

The setup deploys three GCE VMs:

- The **Connector VM** bridges the private VPC to the Twingate Client through a secure tunnel.
- The **Gateway VM** runs the [Twingate Gateway](https://github.com/Twingate/gateway) binary, requests TLS certificates from CA Service, and proxies requests to the Web App.
- The **httpbin VM** runs httpbin in Docker. httpbin echoes back the request headers it receives.

## Before you begin

- A [Twingate](https://www.twingate.com) account with an [API key](https://docs.twingate.com/docs/api-overview) that has Read, Write, and Provision permissions.
- A GCP project with the Compute Engine API enabled. Terraform enables the CA Service API.
- Permission to create service accounts and CA Service resources in the project, and to set the IAM policy on a CA pool.
- The `gcloud` CLI, authenticated with Application Default Credentials so the Google provider can reach GCP:

  ```bash
  gcloud auth login
  gcloud auth application-default login
  ```

-> **Note:** The example provisions its own VPC, private subnet, and [Cloud NAT](https://cloud.google.com/nat/docs/overview) so VMs can download binaries and container images from the internet.

## Setting up the providers

The `random` provider generates the CA ID suffix, and the `local` provider writes the CA certificate to disk so you can add it to your trust store.

```terraform
terraform {
  required_providers {
    twingate = {
      source  = "Twingate/twingate"
      version = "~> 5.2"
    }
    google = {
      source  = "hashicorp/google"
      version = "~> 5.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.0"
    }
    local = {
      source  = "hashicorp/local"
      version = "~> 2.0"
    }
  }
}

provider "twingate" {
  api_token = var.tg_api_token
  network   = var.tg_network
  url       = var.tg_url
}

provider "google" {
  project = var.project_id
  region  = var.region
  zone    = var.zone
}
```

~> For sensitive values like the API token, we recommend using [environment variables](https://www.terraform.io/language/values/variables#environment-variables).

## Creating the certificate authority

The example creates a DevOps-tier CA pool. The DevOps tier is built for short-lived certificates issued at high volume: it doesn't store the certificates it issues or publish CRLs. The issuance policy accepts certificate signing requests (CSRs) only, passes the requested subject and DNS SANs through, and marks every certificate as a non-CA server certificate:

```terraform
resource "google_project_service" "privateca" {
  service            = "privateca.googleapis.com"
  disable_on_destroy = false
}

resource "google_privateca_ca_pool" "gateway" {
  name     = "demo-https-pca-pool"
  location = var.region
  tier     = "DEVOPS"

  publishing_options {
    publish_ca_cert = true
    publish_crl     = false # not supported by the DEVOPS tier
  }

  issuance_policy {
    maximum_lifetime = "604800s" # 7 days

    allowed_issuance_modes {
      allow_csr_based_issuance    = true
      allow_config_based_issuance = false
    }

    identity_constraints {
      allow_subject_passthrough           = true
      allow_subject_alt_names_passthrough = true

      # Only DNS SANs are issued. Tighten this to your alias domains, for example
      # san.value.endsWith(".demo.int")
      cel_expression {
        title      = "DNS SANs only"
        expression = "subject_alt_names.all(san, san.type == DNS)"
      }
    }

    baseline_values {
      ca_options {
        is_ca = false
      }
      key_usage {
        base_key_usage {
          digital_signature = true
          key_encipherment  = true
        }
        extended_key_usage {
          server_auth = true
        }
      }
    }
  }

  depends_on = [google_project_service.privateca]
}
```

The pool holds a self-signed root CA. CA Service never lets you reuse a CA ID, even after the CA is deleted, so a random suffix lets you replace the CA or apply the example again after a destroy:

```terraform
resource "random_id" "ca" {
  byte_length = 4
}

resource "google_privateca_certificate_authority" "gateway" {
  pool                     = google_privateca_ca_pool.gateway.name
  certificate_authority_id = "demo-https-pca-ca-${random_id.ca.hex}"
  location                 = var.region
  type                     = "SELF_SIGNED"

  config {
    subject_config {
      subject {
        organization = "Twingate Demo"
        common_name  = "GCE HTTPS Private CA Example Twingate Gateway CA"
      }
    }
    x509_config {
      ca_options {
        is_ca                       = true
        zero_max_issuer_path_length = true
      }
      key_usage {
        base_key_usage {
          cert_sign = true
          crl_sign  = true
        }
        extended_key_usage {}
      }
    }
  }

  key_spec {
    algorithm = "EC_P384_SHA384"
  }

  lifetime = "31536000s" # 1 year

  # Let `terraform destroy` remove the CA immediately. In production, keep deletion
  # protection on and the 30-day grace period.
  deletion_protection                    = false
  skip_grace_period                      = true
  ignore_active_certificates_on_deletion = true

  lifecycle {
    create_before_destroy = true
  }
}
```

The Gateway VM runs as a dedicated service account, which gets `roles/privateca.certificateRequester` on the pool only:

```terraform
resource "google_service_account" "gateway" {
  account_id   = "demo-https-pca-gateway"
  display_name = "Twingate Gateway (GCE HTTPS Private CA example)"
}

resource "google_privateca_ca_pool_iam_member" "gateway_certificate_requester" {
  ca_pool = google_privateca_ca_pool.gateway.id
  role    = "roles/privateca.certificateRequester"
  member  = "serviceAccount:${google_service_account.gateway.email}"
}
```

## Creating the Twingate Resources

Register the CA certificate with Twingate and create the Remote Network, Gateway, Connector, and Web App Resource. The example also writes the CA certificate to disk:

```terraform
locals {
  ca_cert_pem = google_privateca_certificate_authority.gateway.pem_ca_certificates[0]
}

resource "local_file" "x509_ca_cert" {
  content         = local.ca_cert_pem
  filename        = "${path.module}/gce_example_https_private_ca.crt"
  file_permission = "0644"
}

resource "twingate_remote_network" "main" {
  name = "demo-gcp-https-pca-network"
}

resource "twingate_x509_certificate_authority" "private_ca" {
  # CA names must be unique, so the suffix lets the old and new CA coexist during
  # rotation. Since the certificate is write-only, the name change is also what
  # tells Terraform to replace this CA when the certificate changes.
  name        = "demo-gcp-https-pca-x509-ca-${substr(sha256(local.ca_cert_pem), 0, 8)}"
  certificate = local.ca_cert_pem

  # The Gateway references this CA, so the API refuses to delete it while in use.
  # Create the new CA and repoint the Gateway before deleting the old one.
  lifecycle {
    create_before_destroy = true
  }
}

resource "twingate_gateway" "main" {
  remote_network_id = twingate_remote_network.main.id
  address           = "${google_compute_address.gateway.address}:${local.gateway_port}"
  x509_ca_id        = twingate_x509_certificate_authority.private_ca.id
}

resource "twingate_connector" "main" {
  remote_network_id = twingate_remote_network.main.id
  name              = "demo-gcp-https-pca-connector"
}

resource "twingate_connector_tokens" "main" {
  connector_id = twingate_connector.main.id
}

data "twingate_groups" "everyone" {
  name = "Everyone"
}

resource "twingate_web_app_resource" "httpbin" {
  name              = "demo-gcp-pca-httpbin"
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
```

`downstream` is the side the Twingate Client connects to: HTTPS on port 443 at the Resource alias. `upstream` is the port the Gateway forwards to on the httpbin VM. `request_header_rewrites` adds headers to every request for this Resource. The example injects a Twingate-signed JWT at the Gateway level and adds user details for the httpbin Resource only.

The `Everyone` group gives all users access so the example works immediately. Replace it with the groups that should reach the Resource.

## Configuring the Gateway

The Gateway reads its settings from a YAML configuration file. There is no static certificate. `tls.automation` configures the `gcpPrivateCA` issuer, which requires a `commonName`:

```yaml
twingate:
  network: ${twingate_network}
  host: ${twingate_host}

port: ${port}
metricsPort: 9090

tls:
  automation:
    certificate:
      commonName: ${common_name}
      ttl: 24h
    issuer:
      gcpPrivateCA:
        project: ${project}
        location: ${location}
        caPoolID: ${ca_pool_id}
        issuingCertificateAuthorityID: ${ca_id}

webApp:
  requestHeaders:
    # Injects into every request
    Authorization: "Bearer {{jwt}}"
```

The Gateway keeps serving cached certificates until they're close to expiry, even after the CA changes. Setting `issuingCertificateAuthorityID` ties the config to the current CA, so rotating the CA changes the config and replaces the Gateway VM, which clears the cache.

`webApp.requestHeaders` adds headers to every Web App request the Gateway handles, in addition to the per-Resource `request_header_rewrites`. Here it forwards a JWT the upstream app can verify.

`templatefile()` fills in the network, port, and CA details, and the result goes to the instance metadata:

```terraform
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
}
```

## Deploying the GCE instances

The example deploys the three VMs on a dedicated VPC, with Cloud NAT for internet access. Each VM depends on the NAT so its startup script can reach the internet on first boot:

- The **Connector VM** reads its Connector tokens from metadata and runs the Twingate Connector setup script.
- The **Gateway VM** downloads the Gateway binary, writes its config from instance metadata, and starts a systemd service.
- The **httpbin VM** installs Docker and runs httpbin:

```bash
#!/bin/bash
set -eo pipefail

PORT=$(curl -sf -H "Metadata-Flavor: Google" \
  http://metadata.google.internal/computeMetadata/v1/instance/attributes/httpbin-port)

# Install Docker from the Debian repositories
apt-get update
apt-get install -y docker.io

# The startup script runs on every boot, so only create the container once.
# --restart always brings it back after a reboot.
if ! docker inspect httpbin >/dev/null 2>&1; then
  docker run -d --name httpbin --restart always -p "$PORT:8080" mccutchen/go-httpbin
fi
```

The Gateway VM uses a reserved internal IP, so its address stays stable and can be registered with Twingate. It runs as the Gateway service account with the `cloud-platform` scope, so the Gateway can call CA Service through Application Default Credentials. The VM also depends on the pool IAM binding, so the Gateway can request certificates as soon as it starts:

```terraform
resource "google_compute_instance" "gateway" {
  # ...

  service_account {
    email  = google_service_account.gateway.email
    scopes = ["cloud-platform"]
  }

  depends_on = [
    google_compute_router_nat.main,
    google_privateca_ca_pool_iam_member.gateway_certificate_requester,
  ]

  lifecycle {
    replace_triggered_by = [terraform_data.gateway_metadata]
  }
}
```

The config arrives through GCE instance metadata. When it changes, `replace_triggered_by` replaces the VM so the startup script runs again with the new values.

## Trusting the CA and testing

`terraform apply` writes the CA certificate to `gce_example_https_private_ca.crt`. Add it to your trust store. On macOS:

```bash
sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_private_ca.crt
```

With the Twingate Client connected, request the `/headers` endpoint:

```bash
curl https://gce-pca-http-bin.demo.int/headers
```

The first request to a hostname takes slightly longer while the Gateway requests its certificate. httpbin returns the request headers it received, including `Authorization` and the `X-Twingate-*` headers added by the Gateway.

Connect through the Resource alias, not its IP address. The Gateway picks the certificate by the hostname the client sends, and a connection to an IP address doesn't send one.

See the [example README](https://github.com/Twingate/terraform-provider-twingate/tree/main/examples/gce-gateway-https-private-ca) for Linux trust store commands, CA rotation, and troubleshooting.
