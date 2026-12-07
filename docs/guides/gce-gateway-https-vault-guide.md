---
subcategory: "gcp"
page_title: "Gateway for HTTPS on GCE with Vault PKI"
description: "Deploy a Twingate Gateway for an HTTPS Web App on Google Compute Engine using HashiCorp Vault's PKI secrets engine as the X.509 CA."
---

# Gateway for HTTPS on GCE with Vault PKI

This guide walks through deploying a Twingate Gateway on Google Compute Engine (GCE) in front of a private Web App. The Gateway terminates TLS for the Resource using a certificate issued by HashiCorp Vault's PKI secrets engine, then forwards each request to the upstream app with identity headers injected. The example uses [httpbin](https://github.com/mccutchen/go-httpbin) as the Web App so you can see the injected headers.

The setup requires a running Vault instance with the PKI secrets engine available. The included `vault/` subdirectory provides a sample Vault deployment on GCE for convenience, but you can use any Vault instance, including self-hosted Vault and [HCP Vault](https://cloud.hashicorp.com/products/vault).

This guide highlights the key sections. A complete, runnable example with full Terraform configurations, startup scripts, and usage instructions is available in the [`examples/gce-gateway-https-vault`](https://github.com/Twingate/terraform-provider-twingate/tree/main/examples/gce-gateway-https-vault) directory.

~> **Warning:** The Vault root token and the Gateway's private key are stored unencrypted in the Terraform state. Use a [remote backend with encryption](https://developer.hashicorp.com/terraform/language/settings/backends/configuration) to protect sensitive state data.

## Architecture

```
                                 ┌──────────────── Private VPC ──────────────────────┐
                                 │                                                   │
Browser ─► Twingate Client ════════► Connector ─► Gateway (:8443) ─► httpbin (:8080) │
                                 │                                                   │
Terraform ─► IAP tunnel ═══════════► Vault (:8200)                                   │
                                 │                                                   │
                                 └───────────────────────────────────────────────────┘
```

The browser opens an HTTPS connection to the Gateway, using the Resource alias as the hostname. The Gateway terminates TLS using its server certificate, adds request headers, and forwards the request to httpbin over HTTP.

Vault is only used at apply time. Terraform reaches it through an IAP tunnel, creates the CA, and issues the Gateway's certificate. The Gateway reads that certificate from instance metadata and never contacts Vault.

The setup deploys four GCE VMs:

- The **Vault VM** runs [HashiCorp Vault](https://www.vaultproject.io/) with the PKI secrets engine. It is deployed in a separate Terraform step so it is running before the root module configures it.
- The **Connector VM** bridges the private VPC to the Twingate Client through a secure tunnel.
- The **Gateway VM** runs the [Twingate Gateway](https://github.com/Twingate/gateway) binary, terminates TLS, and proxies requests to the Web App.
- The **httpbin VM** runs httpbin in Docker. httpbin echoes back the request headers it receives.

## Before you begin

- A [Twingate](https://www.twingate.com) account with an [API key](https://docs.twingate.com/docs/api-overview) that has Read, Write, and Provision permissions.
- A GCP project with the Compute Engine API enabled.
- The `gcloud` CLI, authenticated with Application Default Credentials so the Google provider can reach GCP:

  ```bash
  gcloud auth login
  gcloud auth application-default login
  ```

-> **Note:** This is a two-step deploy. The `vault/` subdirectory provisions the VPC, private subnet, [Cloud NAT](https://cloud.google.com/nat/docs/overview), and Vault server. The root module reads those outputs via `terraform_remote_state` and requires an IAP tunnel to Vault while Terraform runs.

## Setting up the providers

The root module uses four providers. The Vault provider connects through an IAP tunnel to the Vault VM, and the `local` provider writes the CA certificate to disk so you can add it to your trust store.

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
    vault = {
      source  = "hashicorp/vault"
      version = "~> 5.0"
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

provider "vault" {
  address = var.vault_addr
  token   = var.vault_token
  # Running Terraform from a local machine; skip TLS verification to avoid adding the self-signed CA
  skip_tls_verify = true
}
```

~> We recommend using [environment variables](https://www.terraform.io/language/values/variables#environment-variables) for sensitive values like the API token and Vault token.

## Creating the certificate authority

The Gateway serves a TLS certificate for the Resource alias. Browsers only accept it if they trust the CA that signed it, so the example enables Vault's PKI secrets engine, generates a root CA inside Vault, and writes the CA certificate to disk. The CA's private key never leaves Vault:

```terraform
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

resource "local_file" "x509_ca_cert" {
  content         = vault_pki_secret_backend_root_cert.root.certificate
  filename        = "${path.module}/gce_example_https_vault_ca.crt"
  file_permission = "0644"
}
```

A role defines which certificates Vault can issue from this CA. The issuer configuration caps leaf certificates at the root CA's expiry, so the Gateway certificate can be reissued at any point in the CA's lifetime. Pinning the role to that issuer keeps new certificates on the current root during CA rotation, when Vault briefly holds both roots and keeps the old one as its default:

```terraform
resource "vault_pki_secret_backend_issuer" "root" {
  backend                 = vault_mount.pki.path
  issuer_ref              = vault_pki_secret_backend_root_cert.root.issuer_id
  leaf_not_after_behavior = "truncate"

  lifecycle {
    replace_triggered_by = [vault_pki_secret_backend_root_cert.root]
  }
}

resource "vault_pki_secret_backend_role" "gateway" {
  backend        = vault_mount.pki.path
  name           = "gateway"
  issuer_ref     = vault_pki_secret_backend_issuer.root.issuer_id
  allow_any_name = true
  key_usage      = ["DigitalSignature", "KeyEncipherment"]
  ext_key_usage  = ["ServerAuth"]
  generate_lease = true
}
```

Terraform issues the Gateway's server certificate through that role. The certificate uses the Resource alias as its only DNS SAN. Use a wildcard such as `*.example.com` to cover multiple aliases without reissuing the certificate:

```terraform
resource "vault_pki_secret_backend_cert" "gateway" {
  backend = vault_mount.pki.path
  name    = vault_pki_secret_backend_role.gateway.name

  common_name = "demo-gateway"
  alt_names   = [var.resource_alias]
  ttl         = "8760h" # 1 year, truncated to the root CA's expiry

  # Reissue the certificate whenever the root CA is replaced
  lifecycle {
    replace_triggered_by = [vault_pki_secret_backend_root_cert.root]
  }
}
```

## Creating the Twingate Resources

Register the Vault root CA with Twingate and create the Remote Network, Gateway, Connector, and Web App Resource:

```terraform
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
```

`downstream` is the side the Twingate Client connects to: HTTPS on port 443 at the Resource alias. `upstream` is the port the Gateway forwards to on the httpbin VM. `request_header_rewrites` adds headers to every request for this Resource. The example injects a Twingate-signed JWT at the Gateway level and adds user details for the httpbin Resource only.

The `Everyone` group gives all users access so the example works immediately. Replace it with the groups that should reach the Resource.

## Configuring the Gateway

The Gateway reads its settings from a YAML configuration file. The TLS paths are hardcoded and must match where the startup script writes those files:

```yaml
twingate:
  network: ${twingate_network}
  host: ${twingate_host}

port: ${port}
metricsPort: 9090

tls:
  certificates:
    files:
      - certificateFile: /etc/gateway/tls.crt
        privateKeyFile: /etc/gateway/tls.key

webApp:
  requestHeaders:
    # Injects into every request
    Authorization: "Bearer {{jwt}}"
```

`webApp.requestHeaders` adds headers to every Web App request the Gateway handles, in addition to the per-Resource `request_header_rewrites`. Here it forwards a JWT the upstream app can verify.

`templatefile()` fills in the network and port. The result goes to the instance metadata, along with the Vault-issued certificate and private key:

```terraform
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
```

## Deploying the GCE instances

The Vault VM is deployed first in the `vault/` subdirectory, together with the VPC and Cloud NAT, so the remaining three VMs can reach the internet on first boot:

- The **Connector VM** reads its Connector tokens from metadata and runs the Twingate Connector setup script.
- The **Gateway VM** downloads the Gateway binary, writes its TLS files and config from instance metadata, and starts a systemd service.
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

The Gateway VM uses a reserved internal IP, so its address stays stable and can be registered with Twingate. Its TLS files and config arrive through GCE instance metadata. When any of them change, `replace_triggered_by` replaces the VM so the startup script runs again with the new values.

## Trusting the CA and testing

`terraform apply` writes the CA certificate to `gce_example_https_vault_ca.crt`. Add it to your trust store. On macOS:

```bash
sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_vault_ca.crt
```

With the Twingate Client connected, request the `/headers` endpoint:

```bash
curl https://gce-vault-http-bin.demo.int/headers
```

httpbin returns the request headers it received, including `Authorization` and the `X-Twingate-*` headers added by the Gateway.

See the [example README](https://github.com/Twingate/terraform-provider-twingate/tree/main/examples/gce-gateway-https-vault) for the Vault deployment steps, Linux trust store commands, CA rotation, and troubleshooting.
