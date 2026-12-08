# GCE Gateway + HTTPS Resource (Vault-Backed Certificates)

This example deploys a Twingate Gateway, Connector, and [httpbin](https://github.com/mccutchen/go-httpbin)
test Web App on GCE, using HashiCorp Vault's PKI secrets engine to issue the Gateway's
X.509 TLS certificate.

> **Warning:** The Vault root token and the Gateway's private key are stored unencrypted
> in the Terraform state. Use a
> [remote backend with encryption](https://developer.hashicorp.com/terraform/language/settings/backends/configuration)
> to protect sensitive state data.

## Prerequisites

- Terraform >= 1.11
- A Twingate account with an [API token](https://docs.twingate.com/docs/api-overview)
- A GCP project with the Compute Engine API enabled
- `gcloud` CLI authenticated, with Application Default Credentials for Terraform:

  ```bash
  gcloud auth login
  gcloud auth application-default login
  gcloud config set project "your-gcp-project" # Match project_id in terraform.tfvars
  ```

## Usage

This example is a two-step deploy: first the Vault infrastructure, then the root
module.

### 1. Deploy the Vault infrastructure

The Vault server in this demo is kept minimal and is not hardened for production:

- File storage backend on a GCE persistent disk (single node, no replication)
- A single unseal key (`key-shares=1, key-threshold=1`)
- Auto-init and auto-unseal from a plaintext key file stored on the VM itself

> **Production considerations:** A production Vault deployment would need:
>
> - KMS-based auto-unseal (e.g., GCP Cloud KMS) instead of a plaintext key file on disk
> - Multiple key shares with a higher threshold (e.g., 5 shares, 3 threshold)
> - Raft integrated storage or a Consul backend for HA and replication
> - Unseal keys stored off-VM in a separate, secure system

```bash
cd vault
cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars

terraform init
terraform apply
```

After Vault starts (~60 s), SSH in to get the root token:

```bash
gcloud compute ssh demo-https-vault-server --zone us-central1-a --tunnel-through-iap -- \
  "sudo cat /opt/vault/persist/init-output.json" | jq -r .root_token
```

### 2. Deploy the root module

In a separate terminal, start an IAP tunnel to Vault:

```bash
gcloud compute start-iap-tunnel demo-https-vault-server 8200 \
  --local-host-port=localhost:8200 --zone=us-central1-a
```

Then deploy:

```bash
cd ..   # back to gce-gateway-https-vault/
cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars (add vault_token from step 1)

terraform init
terraform apply
```

See `variables.tf` for the full list of inputs.

## Access control

The Twingate Resource grants access to the `Everyone` group so the example works out of
the box. After you've confirmed it works, replace `data.twingate_groups.everyone` in
`twingate.tf` with the groups that should have access.

## Trust the CA certificate

The Gateway serves a certificate signed by the Vault root CA. `terraform apply` writes
the CA certificate to `gce_example_https_vault_ca.crt` in this directory. Add it to your
machine's trust store, or your browser will show certificate warnings for the Resource.

macOS:

```bash
sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_vault_ca.crt
```

Debian/Ubuntu:

```bash
sudo cp gce_example_https_vault_ca.crt /usr/local/share/ca-certificates/twingate-gateway-vault-ca.crt
sudo update-ca-certificates
```

## Accessing httpbin

With the Twingate Client connected, open:

```text
https://gce-vault-http-bin.demo.int/headers
```

Or test from the command line:

```bash
curl https://gce-vault-http-bin.demo.int/headers
```

httpbin echoes back the request headers it receives. Check the response for the headers
set in `webApp.requestHeaders` (`config.yaml.tftpl`) and in
`twingate_web_app_resource.request_header_rewrites` (`twingate.tf`).

To reach the Resource at a different hostname, set `resource_alias` in
`terraform.tfvars`. The default is `gce-vault-http-bin.demo.int`, and any name in the
`host.domain.tld` form works:

```hcl
resource_alias = "httpbin.example.int"
```

The alias becomes the Resource alias in the Twingate Client and the only DNS SAN on the
Gateway's TLS certificate, so changing it reissues the certificate and replaces the
Gateway VM. To cover several aliases without reissuing, use a wildcard SAN; the
comment in the `vault_pki_secret_backend_cert` block in `gateway.tf` shows how.

## CA rotation

The Vault root CA certificate is valid for one year (`ttl` in `vault.tf`).
To rotate it before it expires, or if its private key is compromised:

1. With the IAP tunnel to Vault running, replace the root CA. Vault generates a new
   root CA, Terraform reissues the Gateway certificate, updates the Twingate X.509 CA,
   replaces the Gateway VM, and overwrites `gce_example_https_vault_ca.crt`:

   ```bash
   terraform apply -replace=vault_pki_secret_backend_root_cert.root
   ```

2. Remove the old CA certificate from your trust store, then add the new one.

   macOS:

   ```bash
   sudo security delete-certificate -c "GCE HTTPS Vault Example Root CA" /Library/Keychains/System.keychain
   sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_vault_ca.crt
   ```

   Debian/Ubuntu:

   ```bash
   sudo cp gce_example_https_vault_ca.crt /usr/local/share/ca-certificates/twingate-gateway-vault-ca.crt
   sudo update-ca-certificates --fresh
   ```

3. Redistribute the new `gce_example_https_vault_ca.crt` to every other client that trusts
   the old CA. Until a client trusts the new CA, it will see certificate warnings.

## Troubleshooting

The VMs (`demo-https-vault-gateway`, `demo-https-vault-connector`, `demo-https-vault-httpbin`)
have no external IP, but each is tagged `iap-ssh`, so you can SSH in through IAP:

```bash
gcloud compute ssh demo-https-vault-gateway --zone us-central1-a --tunnel-through-iap
```

On the Gateway, view the logs:

```bash
sudo journalctl -u gateway -f -o cat | jq -rR 'fromjson? // empty'
```

On httpbin, check that the container is running:

```bash
sudo docker ps --filter name=httpbin
```

## Clean up

Terraform needs Vault to destroy the root module, so the IAP tunnel must be running. If
you closed it, start it again in a separate terminal:

```bash
gcloud compute start-iap-tunnel demo-https-vault-server 8200 \
  --local-host-port=localhost:8200 --zone=us-central1-a
```

Then destroy the root module first, followed by the Vault infrastructure:

```bash
terraform destroy
cd vault && terraform destroy
```

Then remove the CA certificate from your trust store.

macOS:

```bash
sudo security delete-certificate -c "GCE HTTPS Vault Example Root CA" /Library/Keychains/System.keychain
```

Debian/Ubuntu:

```bash
sudo rm /usr/local/share/ca-certificates/twingate-gateway-vault-ca.crt
sudo update-ca-certificates --fresh
```
