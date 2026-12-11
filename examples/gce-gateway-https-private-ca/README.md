# GCE Gateway + HTTPS Resource (Google Cloud Private CA)

This example deploys a Twingate Gateway, Connector, and [httpbin](https://github.com/mccutchen/go-httpbin)
test Web App on GCE, using [Google Cloud Certificate Authority Service](https://cloud.google.com/certificate-authority-service/docs)
(CA Service) to issue the Gateway's TLS certificates.

Terraform doesn't issue a certificate for the Gateway. The Gateway requests a short-lived
certificate from the CA pool for each new hostname during the TLS handshake, authenticating
as the VM's service account. No private key is written to the Terraform state, and the CA's
private key never leaves CA Service.

> **Warning:** CA Service bills each CA monthly, even when it issues no certificates.
> See [CA Service pricing](https://cloud.google.com/certificate-authority-service/pricing),
> and run `terraform destroy` when you're done.

## Prerequisites

- Terraform >= 1.11
- A Twingate account with an [API token](https://docs.twingate.com/docs/api-overview)
- A GCP project with the Compute Engine API enabled. Terraform enables the CA Service API.
- Permission to create service accounts and CA Service resources in the project
- `gcloud` CLI authenticated, with Application Default Credentials for Terraform:

  ```bash
  gcloud auth login
  gcloud auth application-default login
  ```

## Usage

```bash
cp terraform.tfvars.example terraform.tfvars
# edit terraform.tfvars

terraform init
terraform apply
```

See `variables.tf` for the full list of inputs.

## Access control

The Twingate Resource grants access to the `Everyone` group so the example works out of
the box. After you've confirmed it works, replace `data.twingate_groups.everyone` in
`twingate.tf` with the groups that should have access.

## Certificate authority

`private-ca.tf` creates a DevOps-tier CA pool with a self-signed root CA. The pool accepts
certificate signing requests (CSRs) only, passes the requested subject and DNS SANs through,
and marks every certificate as a non-CA server certificate. To limit which hostnames the pool
will sign, tighten the CEL expression in its issuance policy to your alias domains.

The Gateway VM runs as a dedicated service account with `roles/privateca.certificateRequester`
on the pool. `config.yaml.tftpl` points the Gateway's `gcpPrivateCA` issuer at the pool, and
the example registers the CA certificate with Twingate as the Gateway's X.509 CA.

## Trust the CA certificate

The Gateway serves certificates signed by the CA Service CA in this example.
`terraform apply` writes the CA certificate to `gce_example_https_private_ca.crt` in this
directory. Add it to your machine's trust store so your browser accepts the Gateway's
certificates. Without it, you will continue to see unsafe connection warnings even when
accessing the Resource over HTTPS.

macOS:

```bash
sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_private_ca.crt
```

Debian/Ubuntu:

```bash
sudo cp gce_example_https_private_ca.crt /usr/local/share/ca-certificates/twingate-gateway-private-ca.crt
sudo update-ca-certificates
```

You can also fetch the certificate from the pool:

```bash
gcloud privateca pools get-ca-certs demo-https-pca-pool --location us-central1
```

## Accessing httpbin

With the Twingate Client connected, open:

```text
https://gce-pca-http-bin.demo.int/headers
```

Or test from the command line:

```bash
curl https://gce-pca-http-bin.demo.int/headers
```

httpbin echoes back the request headers it receives, so you can confirm the
headers configured under `webApp.requestHeaders` in `config.yaml.tftpl` and in `twingate.tf` under `twingate_web_app_resource.request_header_rewrites` are injected by the Gateway.

The first request to a hostname takes slightly longer while the Gateway requests its
certificate. Access the Resource by its alias, not its IP address: the Gateway picks the
certificate by the hostname the client sends, and a connection by IP address sends none.

Changing the `resource_alias` variable in the `terraform.tfvars` file allows you to define what hostname you would like to access the Resource from. This example uses `gce-pca-http-bin.demo.int` but any hostname following the `host.domain.tld` pattern will work. Another example would be the following:

```hcl
resource_alias = "httpbin.example.int"
```

Because certificates are issued on demand, changing the alias or adding more Resources
to the Gateway doesn't reissue anything or replace the Gateway VM.

## CA rotation

The CA certificate is valid for one year (`lifetime` in `private-ca.tf`). To rotate it
before it expires:

1. Replace the CA. Terraform creates a new CA in the pool, updates the Twingate X.509 CA,
   replaces the Gateway VM (its config pins the new CA), deletes the old CA, and
   overwrites `gce_example_https_private_ca.crt`:

   ```bash
   terraform apply -replace=random_id.ca
   ```

2. Remove the old CA certificate from your trust store, then add the new one.

   macOS:

   ```bash
   sudo security delete-certificate -c "GCE HTTPS Private CA Example Twingate Gateway CA" /Library/Keychains/System.keychain
   sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain gce_example_https_private_ca.crt
   ```

   Debian/Ubuntu:

   ```bash
   sudo cp gce_example_https_private_ca.crt /usr/local/share/ca-certificates/twingate-gateway-private-ca.crt
   sudo update-ca-certificates --fresh
   ```

3. Redistribute the new `gce_example_https_private_ca.crt` to every other client that trusts
   the old CA. Until a client trusts the new CA, it will see certificate warnings.

## Troubleshooting

Every VM (`demo-https-pca-gateway`, `demo-https-pca-connector`, `demo-https-pca-httpbin`) is tagged `iap-ssh` and reachable via IAP, even though the VMs do not have an external IP:

```bash
gcloud compute ssh demo-https-pca-gateway --tunnel-through-iap
```

On the gateway, view the logs:

```bash
sudo journalctl -u gateway -f -o cat | jq -rR 'fromjson? // empty'
```

A `PERMISSION_DENIED` error when issuing a certificate usually means the IAM binding on
the pool hasn't propagated yet. It can take a few minutes after the first apply.

On httpbin, check that the container is running:

```bash
sudo docker ps --filter name=httpbin
```

## Clean up

```bash
terraform destroy
```

The example skips CA Service's 30-day deletion grace period for the CA, so `terraform destroy`
removes the pool in the same run. It leaves the CA Service API enabled.

Then remove the CA certificate from your trust store.

macOS:

```bash
sudo security delete-certificate -c "GCE HTTPS Private CA Example Twingate Gateway CA" /Library/Keychains/System.keychain
```

Debian/Ubuntu:

```bash
sudo rm /usr/local/share/ca-certificates/twingate-gateway-private-ca.crt
sudo update-ca-certificates --fresh
```
