package datasource

import (
	"fmt"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test/acctests"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	sdk "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccDatasourceTwingateWorkloadIdentity(t *testing.T) {
	t.Parallel()

	issuerName := test.RandomName("issuer")
	workloadName := test.RandomName("workload")

	config := fmt.Sprintf(`
	resource "twingate_workload_identity_issuer" "test" {
	  name       = "%[1]s"
	  type       = "AWS_EKS"
	  issuer_url = "https://oidc.eks.us-east-1.amazonaws.com/id/%[3]s"
	}

	resource "twingate_service_account" "test" {
	  name = "%[2]s"
	}

	resource "twingate_trusted_workload" "test" {
	  name                = "%[2]s"
	  issuer_id           = twingate_workload_identity_issuer.test.id
	  service_account_ids = [twingate_service_account.test.id]
	  kubernetes_service_accounts = [{ name = "backend", namespace = "production" }]
	}

	data "twingate_workload_identity_issuer" "one" {
	  id = twingate_workload_identity_issuer.test.id
	}

	data "twingate_workload_identity_issuers" "many" {
	  name        = twingate_workload_identity_issuer.test.name
	  issuer_type = "AWS_EKS"
	}

	data "twingate_workload_identity_issuers" "none" {
	  name        = twingate_workload_identity_issuer.test.name
	  issuer_type = "CIRCLECI"
	}

	data "twingate_trusted_workload" "one" {
	  id = twingate_trusted_workload.test.id
	}

	data "twingate_trusted_workloads" "many" {
	  name        = twingate_trusted_workload.test.name
	  issuer_type = "AWS_EKS"
	}

	data "twingate_trusted_workloads" "none" {
	  name        = twingate_trusted_workload.test.name
	  issuer_type = "CIRCLECI"
	}
	`, issuerName, workloadName, acctest.RandString(10))

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
		Steps: []sdk.TestStep{
			{
				Config: config,
				Check: acctests.ComposeTestCheckFunc(
					sdk.TestCheckResourceAttr("data.twingate_workload_identity_issuer.one", attr.Name, issuerName),
					sdk.TestCheckResourceAttr("data.twingate_workload_identity_issuer.one", attr.Type, "AWS_EKS"),
					sdk.TestCheckResourceAttr("data.twingate_workload_identity_issuers.many", attr.LenAttr(attr.WorkloadIdentityIssuers), "1"),
					sdk.TestCheckResourceAttr("data.twingate_workload_identity_issuers.none", attr.LenAttr(attr.WorkloadIdentityIssuers), "0"),
					sdk.TestCheckResourceAttr("data.twingate_trusted_workload.one", attr.Name, workloadName),
					sdk.TestCheckResourceAttr("data.twingate_trusted_workload.one", attr.LenAttr(attr.KubernetesServiceAccounts), "1"),
					sdk.TestCheckResourceAttr("data.twingate_trusted_workloads.many", attr.LenAttr(attr.TrustedWorkloads), "1"),
					sdk.TestCheckResourceAttr("data.twingate_trusted_workloads.none", attr.LenAttr(attr.TrustedWorkloads), "0"),
				),
			},
		},
	})
}
