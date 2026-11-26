provider "twingate" {
  api_token = "1234567890abcdef"
  network   = "mynetwork"
}

resource "twingate_remote_network" "prod" {
  name = "Production Network"
}

resource "twingate_x509_certificate_authority" "tls" {
  name        = "My TLS CA"
  certificate = file("ca.pem")
}

resource "twingate_gateway" "main" {
  remote_network_id = twingate_remote_network.prod.id
  address           = "10.0.0.1:8443"
  x509_ca_id        = twingate_x509_certificate_authority.tls.id
}

# Password
resource "twingate_postgresql_resource" "password" {
  name              = "Prod PostgreSQL DB"
  address           = "postgresql.prod.int"
  gateway_id        = twingate_gateway.main.id
  remote_network_id = twingate_remote_network.prod.id
  database          = "orders"

  downstream = {
    port = 5432
  }
  upstream = {
    port     = 5432
    tls_mode = "NONE"
  }

  auths = [
    { password = { user = "viewer", credential = "prod-viewer" } },
  ]
}

# AWS IAM
resource "twingate_postgresql_resource" "aws" {
  name              = "Prod RDS"
  address           = "orders.abc123.us-east-1.rds.amazonaws.com"
  gateway_id        = twingate_gateway.main.id
  remote_network_id = twingate_remote_network.prod.id

  upstream = {
    port     = 5432
    tls_mode = "VERIFY_FULL"
  }

  auths = [
    {
      aws_iam = {
        user            = "viewer"
        region          = "us-east-1"
        assume_role_arn = "arn:aws:iam::123456789012:role/gateway-db" # optional
      }
    },
  ]
}

# GCP IAM
resource "twingate_postgresql_resource" "gcp" {
  name              = "Prod Cloud SQL"
  address           = "10.20.0.5"
  gateway_id        = twingate_gateway.main.id
  remote_network_id = twingate_remote_network.prod.id

  upstream = {
    port     = 5432
    tls_mode = "VERIFY_FULL"
  }

  auths = [
    {
      gcp_iam = {
        impersonate_service_account = "viewer@proj.iam.gserviceaccount.com"
        project_id                  = "acme-prod" # optional
        instance_id                 = "acme-db-prod"
      }
    },
  ]
}
