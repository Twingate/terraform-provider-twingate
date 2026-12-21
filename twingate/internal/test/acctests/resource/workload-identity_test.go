package resource

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/resource"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test/acctests"
	"github.com/hashicorp/go-uuid"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	sdk "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func terraformGitHubIssuer(terraformName, name, ownerID string) string {
	return fmt.Sprintf(`
	resource "twingate_workload_identity_issuer" "%s" {
	  name       = "%s"
	  type       = "GITHUB_ACTIONS"
	  issuer_url = "https://token.actions.githubusercontent.com"
	  github_actions = {
	    repository_owner_id = "%s"
	  }
	}
	`, terraformName, name, ownerID)
}

func terraformIssuer(terraformName, name, issuerType, issuerURL string) string {
	return fmt.Sprintf(`
	resource "twingate_workload_identity_issuer" "%s" {
	  name       = "%s"
	  type       = "%s"
	  issuer_url = "%s"
	}
	`, terraformName, name, issuerType, issuerURL)
}

// terraformTrustedWorkload uses the same Terraform name for the workload and its service account.
func terraformTrustedWorkload(terraformName, name, issuerTerraformName, claims string) string {
	return fmt.Sprintf(`
	resource "twingate_service_account" "%[1]s" {
	  name = "%[2]s"
	}

	resource "twingate_trusted_workload" "%[1]s" {
	  name                = "%[2]s"
	  issuer_id           = twingate_workload_identity_issuer.%[3]s.id
	  service_account_ids = [twingate_service_account.%[1]s.id]
	  %[4]s
	}
	`, terraformName, name, issuerTerraformName, claims)
}

func randomOwnerID() string {
	return fmt.Sprint(acctest.RandIntRange(1_000_000_000, 2_000_000_000))
}

func expectAction(address string, action plancheck.ResourceActionType) sdk.ConfigPlanChecks {
	return sdk.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)},
	}
}

func TestAccTwingateWorkloadIdentityIssuerGitHub(t *testing.T) {
	t.Parallel()

	terraformName := test.TerraformRandName("test_issuer")
	theResource := acctests.TerraformWorkloadIdentityIssuer(terraformName)
	name, newName := test.RandomName("issuer"), test.RandomName("issuer")
	ownerID, newOwnerID := randomOwnerID(), randomOwnerID()

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
		Steps: []sdk.TestStep{
			{
				Config: terraformGitHubIssuer(terraformName, name, ownerID),
				Check: acctests.ComposeTestCheckFunc(
					acctests.CheckTwingateResourceExists(theResource),
					sdk.TestCheckResourceAttr(theResource, attr.Name, name),
					sdk.TestCheckResourceAttr(theResource, attr.Type, "GITHUB_ACTIONS"),
					sdk.TestCheckResourceAttr(theResource, attr.PathAttr(attr.GitHubActions, attr.RepositoryOwnerID), ownerID),
				),
			},
			{
				ImportState:       true,
				ResourceName:      theResource,
				ImportStateVerify: true,
			},
			{
				Config:           terraformGitHubIssuer(terraformName, newName, ownerID),
				ConfigPlanChecks: expectAction(theResource, plancheck.ResourceActionUpdate),
				Check:            sdk.TestCheckResourceAttr(theResource, attr.Name, newName),
			},
			{
				Config:           terraformGitHubIssuer(terraformName, newName, newOwnerID),
				ConfigPlanChecks: expectAction(theResource, plancheck.ResourceActionDestroyBeforeCreate),
				Check:            sdk.TestCheckResourceAttr(theResource, attr.PathAttr(attr.GitHubActions, attr.RepositoryOwnerID), newOwnerID),
			},
		},
	})
}

func TestAccTwingateWorkloadIdentityIssuerRecreateAfterDeletion(t *testing.T) {
	t.Parallel()

	terraformName := test.TerraformRandName("test_issuer")
	theResource := acctests.TerraformWorkloadIdentityIssuer(terraformName)
	config := terraformGitHubIssuer(terraformName, test.RandomName("issuer"), randomOwnerID())

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
		Steps: []sdk.TestStep{
			{
				Config: config,
				Check: acctests.ComposeTestCheckFunc(
					acctests.CheckTwingateResourceExists(theResource),
					acctests.DeleteTwingateResource(theResource, resource.TwingateWorkloadIdentityIssuer),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				Config: config,
				Check:  acctests.CheckTwingateResourceExists(theResource),
			},
		},
	})
}

func TestAccTwingateTrustedWorkloadGitHub(t *testing.T) {
	t.Parallel()

	issuerName := test.TerraformRandName("test_issuer")
	terraformName := test.TerraformRandName("test_workload")
	theResource := acctests.TerraformTrustedWorkload(terraformName)
	name := test.RandomName("workload")
	issuer := terraformGitHubIssuer(issuerName, test.RandomName("issuer"), randomOwnerID())

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
		Steps: []sdk.TestStep{
			{
				Config: issuer + terraformTrustedWorkload(terraformName, name, issuerName, `
				  github_actions = {
				    repositories = ["owner/two", "owner/one"]
				  }
				  additional_claims = [
				    { path = ["ref"], operator = "STARTS_WITH", values = ["refs/heads/"] },
				    { path = ["environment"], operator = "EXISTS" },
				  ]`),
				Check: acctests.ComposeTestCheckFunc(
					acctests.CheckTwingateResourceExists(theResource),
					sdk.TestCheckResourceAttr(theResource, attr.Name, name),
					sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.ServiceAccountIDs), "1"),
					sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.GitHubActions, attr.Repositories), "2"),
					sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.AdditionalClaims), "2"),
				),
			},
			{
				ImportState:       true,
				ResourceName:      theResource,
				ImportStateVerify: true,
			},
			{
				Config: issuer + terraformTrustedWorkload(terraformName, name+"-new", issuerName, `
				  github_actions = {
				    repository_ids = ["1", "2"]
				  }`),
				ConfigPlanChecks: expectAction(theResource, plancheck.ResourceActionUpdate),
				Check: acctests.ComposeTestCheckFunc(
					sdk.TestCheckResourceAttr(theResource, attr.Name, name+"-new"),
					sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.GitHubActions, attr.RepositoryIDs), "2"),
					sdk.TestCheckNoResourceAttr(theResource, attr.LenAttr(attr.GitHubActions, attr.Repositories)),
					sdk.TestCheckNoResourceAttr(theResource, attr.LenAttr(attr.AdditionalClaims)),
				),
			},
			{
				Config: issuer + terraformTrustedWorkload(terraformName, name, issuerName, `
				  circleci = {
				    project_id = "project"
				  }`),
				ExpectError: regexp.MustCompile(`match\s+the\s+type\s+of\s+its\s+issuer`),
			},
		},
	})
}

func TestAccTwingateTrustedWorkloadCircleCI(t *testing.T) {
	t.Parallel()

	issuerName := test.TerraformRandName("test_issuer")
	terraformName := test.TerraformRandName("test_workload")
	theResource := acctests.TerraformTrustedWorkload(terraformName)

	orgID, err := uuid.GenerateUUID()
	if err != nil {
		t.Fatal(err)
	}

	config := terraformIssuer(issuerName, test.RandomName("issuer"), "CIRCLECI", "https://oidc.circleci.com/org/"+orgID) +
		terraformTrustedWorkload(terraformName, test.RandomName("workload"), issuerName, `
		  circleci = {
		    project_id   = "2d1c2e3a-0000-4000-8000-000000000000"
		    repositories = ["github.com/owner/one", "github.com/owner/two"]
		  }`)

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
		Steps: []sdk.TestStep{
			{
				Config: config,
				Check: acctests.ComposeTestCheckFunc(
					acctests.CheckTwingateResourceExists(theResource),
					sdk.TestCheckResourceAttrSet(theResource, attr.PathAttr(attr.CircleCI, attr.ProjectID)),
					sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.CircleCI, attr.Repositories), "2"),
				),
			},
			{
				ImportState:       true,
				ResourceName:      theResource,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccTwingateTrustedWorkloadKubernetes(t *testing.T) {
	t.Parallel()

	issuers := map[string]string{
		"AWS_EKS":   "https://oidc.eks.us-east-1.amazonaws.com/id/%s",
		"AZURE_AKS": "https://eastus.oic.prod-aks.azure.com/%s/",
		"GCP_GKE":   "https://container.googleapis.com/v1/projects/%s/locations/us-east1/clusters/test",
	}

	for issuerType, issuerURL := range issuers {
		t.Run(issuerType, func(t *testing.T) {
			t.Parallel()

			issuerName := test.TerraformRandName("test_issuer")
			terraformName := test.TerraformRandName("test_workload")
			theResource := acctests.TerraformTrustedWorkload(terraformName)

			config := terraformIssuer(issuerName, test.RandomName("issuer"), issuerType, fmt.Sprintf(issuerURL, acctest.RandString(10))) +
				terraformTrustedWorkload(terraformName, test.RandomName("workload"), issuerName, `
				  kubernetes_service_accounts = [
				    { name = "backend", namespace = "production" },
				    { name = "worker", namespace = "staging" },
				  ]`)

			sdk.Test(t, sdk.TestCase{
				ProtoV6ProviderFactories: acctests.ProviderFactories,
				PreCheck:                 func() { acctests.PreCheck(t) },
				CheckDestroy:             acctests.CheckTwingateWorkloadIdentityDestroy,
				Steps: []sdk.TestStep{
					{
						Config: config,
						Check: acctests.ComposeTestCheckFunc(
							acctests.CheckTwingateResourceExists(theResource),
							sdk.TestCheckResourceAttr(theResource, attr.LenAttr(attr.KubernetesServiceAccounts), "2"),
							sdk.TestCheckTypeSetElemNestedAttrs(theResource, attr.KubernetesServiceAccounts+".*", map[string]string{
								attr.Name:      "backend",
								attr.Namespace: "production",
							}),
						),
					},
					{
						ImportState:       true,
						ResourceName:      theResource,
						ImportStateVerify: true,
					},
				},
			})
		})
	}
}
