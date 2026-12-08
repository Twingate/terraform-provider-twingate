# --- Google Cloud Certificate Authority Service ---

resource "google_project_service" "privateca" {
  service = "privateca.googleapis.com"
  # Leave the API enabled on destroy; other workloads in the project may use it
  disable_on_destroy = false
}

# The DEVOPS tier suits short-lived certificates issued at high volume: it does not
# store issued certificates or publish CRLs.
resource "google_privateca_ca_pool" "gateway" {
  name     = "demo-https-pca-pool"
  location = var.region
  tier     = "DEVOPS"

  publishing_options {
    publish_ca_cert = true
    publish_crl     = false # not supported by the DEVOPS tier
  }

  issuance_policy {
    # The Gateway requests 24h certificates (tls.automation.certificate.ttl)
    maximum_lifetime = "604800s" # 7 days

    allowed_issuance_modes {
      allow_csr_based_issuance    = true
      allow_config_based_issuance = false
    }

    # The Gateway sends a CSR with the commonName from its config and the SNI as a
    # DNS SAN, and rejects an issued certificate whose SANs differ from the CSR.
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
        non_ca = true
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

# CA IDs can't be reused after deletion, so a random suffix lets the CA be
# replaced or the example be re-applied after a destroy.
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
        is_ca = true
        # Only issue leaf certificates, no subordinate CAs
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

  # Keep an enabled CA in the pool while it's replaced during rotation
  lifecycle {
    create_before_destroy = true
  }
}

# The Gateway VM authenticates to CA Service with its attached service account
# through Application Default Credentials.
resource "google_service_account" "gateway" {
  account_id   = "demo-https-pca-gateway"
  display_name = "Twingate Gateway (GCE HTTPS Private CA example)"
}

resource "google_privateca_ca_pool_iam_member" "gateway_certificate_requester" {
  ca_pool = google_privateca_ca_pool.gateway.id
  role    = "roles/privateca.certificateRequester"
  member  = "serviceAccount:${google_service_account.gateway.email}"
}
