package resource

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test/acctests"
	sdk "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccTwingateResourceAccessGroup(t *testing.T) {
	t.Parallel()

	const terraformName = "ra1"
	theAccess := acctests.TerraformResourceAccess(terraformName)
	theResource := acctests.TerraformResource(terraformName)
	remoteNetworkName := test.RandomName()
	resourceName := test.RandomResourceName()
	groupName := test.RandomGroupName()

	_, testPolicy := preparePolicies(t)

	withPolicy := fmt.Sprintf(`
	  security_policy_id = "%s"
	  access_policy {
	    mode          = "AUTO_LOCK"
	    approval_mode = "AUTOMATIC"
	    duration      = "30d"
	  }`, testPolicy)

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateResourceAccessDestroy,
		Steps: []sdk.TestStep{
			{
				Config: terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, ""),
				Check: acctests.ComposeTestCheckFunc(
					sdk.TestCheckNoResourceAttr(theAccess, attr.SecurityPolicyID),
					acctests.CheckResourceGroupsLen(theResource, 1),
				),
			},
			{
				Config: terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, withPolicy),
				ConfigPlanChecks: sdk.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(theAccess, plancheck.ResourceActionUpdate),
					},
				},
				Check: acctests.ComposeTestCheckFunc(
					sdk.TestCheckResourceAttr(theAccess, attr.SecurityPolicyID, testPolicy),
					sdk.TestCheckResourceAttr(theAccess, attr.Path(attr.AccessPolicy, attr.Mode), "AUTO_LOCK"),
					sdk.TestCheckResourceAttr(theAccess, attr.Path(attr.AccessPolicy, attr.Duration), "30d"),
					acctests.CheckTwingateResourceSecurityPolicyOnGroupAccess(theResource, testPolicy),
				),
			},
			{
				ResourceName:      theAccess,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, ""),
				Check: acctests.ComposeTestCheckFunc(
					sdk.TestCheckNoResourceAttr(theAccess, attr.SecurityPolicyID),
					acctests.CheckResourceGroupsLen(theResource, 1),
				),
			},
			{
				Config: terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, ""),
				Check: acctests.ComposeTestCheckFunc(
					acctests.DeleteResourceGroup(theResource, acctests.TerraformGroup(terraformName)),
				),
				ExpectNonEmptyPlan: true,
			},
			{
				Config: terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, ""),
				ConfigPlanChecks: sdk.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(theAccess, plancheck.ResourceActionCreate),
					},
				},
				Check: acctests.CheckResourceGroupsLen(theResource, 1),
			},
			{
				Config: resourceAccessPrerequisites(terraformName, remoteNetworkName, resourceName, groupName),
				Check:  acctests.CheckResourceGroupsLen(theResource, 0),
			},
		},
	})
}

func terraformResourceAccessGroup(terraformName, remoteNetworkName, resourceName, groupName, extra string) string {
	return resourceAccessPrerequisites(terraformName, remoteNetworkName, resourceName, groupName) + fmt.Sprintf(`
	resource "twingate_resource_access" "%[1]s" {
	  resource_id = twingate_resource.%[1]s.id
	  group_id    = twingate_group.%[1]s.id
	  %[2]s
	}
	`, terraformName, extra)
}

func resourceAccessPrerequisites(terraformName, remoteNetworkName, resourceName, groupName string) string {
	return fmt.Sprintf(`
	resource "twingate_remote_network" "%[1]s" {
	  name = "%[2]s"
	}

	resource "twingate_group" "%[1]s" {
	  name = "%[4]s"
	}

	resource "twingate_resource" "%[1]s" {
	  name              = "%[3]s"
	  address           = "acc-test-resource-access.com"
	  remote_network_id = twingate_remote_network.%[1]s.id
	  is_authoritative  = false
	}
	`, terraformName, remoteNetworkName, resourceName, groupName)
}

// An authoritative Resource revokes every Group its own access_group blocks do not
// list, so a grant on it must be refused, also when the two are created together and
// the Resource's id is not known while planning.
func TestAccTwingateResourceAccessRejectsNewAuthoritativeResource(t *testing.T) {
	t.Parallel()

	const terraformName = "ra2"
	remoteNetworkName := test.RandomName()
	resourceName := test.RandomResourceName()
	groupName := test.RandomGroupName()

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateResourceAccessDestroy,
		Steps: []sdk.TestStep{
			{
				Config:      resourceAccessWithResource(terraformName, remoteNetworkName, resourceName, groupName, `is_authoritative = true`, true),
				ExpectError: regexp.MustCompile(`Resource is authoritative`),
			},
			{
				// The grant must have been refused before it was written: with it
				// dropped from the configuration there is nothing left to revoke.
				Config: resourceAccessWithResource(terraformName, remoteNetworkName, resourceName, groupName, `is_authoritative = true`, false),
				ConfigPlanChecks: sdk.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
				Check: acctests.CheckResourceGroupsLen(acctests.TerraformResource(terraformName), 0),
			},
		},
	})
}

// The same Group granted by an access_group block and by a twingate_resource_access
// must be refused with an error that names both, also when the two are created
// together.
func TestAccTwingateResourceAccessRejectsNewInlineDuplicate(t *testing.T) {
	t.Parallel()

	const terraformName = "ra3"

	inlineAccess := fmt.Sprintf(`
	  is_authoritative = false
	  access_group {
	    group_id = twingate_group.%s.id
	  }`, terraformName)

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateResourceAccessDestroy,
		Steps: []sdk.TestStep{
			{
				Config: resourceAccessWithResource(terraformName, test.RandomName(), test.RandomResourceName(), test.RandomGroupName(),
					inlineAccess, true),
				ExpectError: regexp.MustCompile(`Group is granted access twice`),
			},
		},
	})
}

// Moving a Group from a twingate_resource_access to an access_group block in one apply
// must leave the Group with access: the grant's revoke must not undo what the Resource
// just assigned.
func TestAccTwingateResourceAccessMoveToInline(t *testing.T) {
	t.Parallel()

	const terraformName = "ra4"
	theResource := acctests.TerraformResource(terraformName)
	remoteNetworkName := test.RandomName()
	resourceName := test.RandomResourceName()
	groupName := test.RandomGroupName()

	inlineAccess := fmt.Sprintf(`
	  is_authoritative = false
	  access_group {
	    group_id = twingate_group.%s.id
	  }`, terraformName)

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		CheckDestroy:             acctests.CheckTwingateResourceAccessDestroy,
		Steps: []sdk.TestStep{
			{
				Config: resourceAccessWithResource(terraformName, remoteNetworkName, resourceName, groupName, `is_authoritative = false`, true),
				Check:  acctests.CheckResourceGroupsLen(theResource, 1),
			},
			{
				Config: resourceAccessWithResource(terraformName, remoteNetworkName, resourceName, groupName, inlineAccess, false),
				Check:  acctests.CheckResourceGroupsLen(theResource, 1),
			},
		},
	})
}

// resourceAccessWithResource renders a Remote Network, a Group and a Resource with
// the given extra arguments, plus a grant of the Group on the Resource when withGrant.
func resourceAccessWithResource(terraformName, remoteNetworkName, resourceName, groupName, resourceExtra string, withGrant bool) string {
	config := fmt.Sprintf(`
	resource "twingate_remote_network" "%[1]s" {
	  name = "%[2]s"
	}

	resource "twingate_group" "%[1]s" {
	  name = "%[4]s"
	}

	resource "twingate_resource" "%[1]s" {
	  name              = "%[3]s"
	  address           = "acc-test-resource-access.com"
	  remote_network_id = twingate_remote_network.%[1]s.id
	  %[5]s
	}
	`, terraformName, remoteNetworkName, resourceName, groupName, resourceExtra)

	if !withGrant {
		return config
	}

	return config + fmt.Sprintf(`
	resource "twingate_resource_access" "%[1]s" {
	  resource_id = twingate_resource.%[1]s.id
	  group_id    = twingate_group.%[1]s.id
	}
	`, terraformName)
}

// sshResourceGrant holds the configuration of a twingate_ssh_resource with a
// twingate_resource_access granting a Group on it.
type sshResourceGrant struct {
	theAccess   string
	theResource string
	config      string
}

// newSSHResourceGrant renders the grant next to an SSH resource that takes the given
// extra arguments. "GROUP" in them stands for the reference to the Group's id.
func newSSHResourceGrant(t *testing.T, resourceExtra string) sshResourceGrant {
	t.Helper()

	remoteNetworkTFName := test.TerraformRandName("test_rn")
	gatewayTFName := test.TerraformRandName("test_gw")
	sshResTFName := test.TerraformRandName("test_ssh_res")
	groupTFName := test.TerraformRandName("test_group")
	accessTFName := test.TerraformRandName("test_access")

	resourceExtra = strings.ReplaceAll(resourceExtra, "GROUP", "twingate_group."+groupTFName+".id")

	config := sshResourcePrerequisites(test.RandomName(), remoteNetworkTFName, test.TerraformRandName("test_x509"), acctests.GenerateCACertPEM(t),
		test.TerraformRandName("test_ssh_ca"), acctests.GenerateSSHPublicKey(t), gatewayTFName, "10.0.1.5:8080") +
		fmt.Sprintf(`
	resource "twingate_group" "%[1]s" {
	  name = "%[2]s"
	}

	resource "twingate_ssh_resource" "%[3]s" {
	  name              = "%[4]s"
	  address           = "10.0.1.5"
	  gateway_id        = twingate_gateway.%[5]s.id
	  remote_network_id = twingate_remote_network.%[6]s.id
	  %[8]s
	}

	resource "twingate_resource_access" "%[7]s" {
	  resource_id = twingate_ssh_resource.%[3]s.id
	  group_id    = twingate_group.%[1]s.id
	}
	`, groupTFName, test.RandomGroupName(), sshResTFName, test.RandomName(), gatewayTFName, remoteNetworkTFName, accessTFName, resourceExtra)

	return sshResourceGrant{
		theAccess:   acctests.TerraformResourceAccess(accessTFName),
		theResource: acctests.TerraformSSHResource(sshResTFName),
		config:      config,
	}
}

// A grant on a PAM resource: the Group is assigned through twingate_resource_access
// rather than through an access_group block on the twingate_ssh_resource.
func TestAccTwingateResourceAccessOnSSHResource(t *testing.T) {
	t.Parallel()

	grant := newSSHResourceGrant(t, `is_authoritative = false`)

	sdk.Test(t, sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		TerraformVersionChecks:   acctests.VersionCheckForWriteOnlyAttributes(),
		CheckDestroy:             acctests.CheckTwingateSSHResourceDestroy,
		Steps: []sdk.TestStep{
			{
				Config: grant.config,
				Check: acctests.ComposeTestCheckFunc(
					acctests.CheckTwingateResourceExists(grant.theResource),
					sdk.TestCheckResourceAttrSet(grant.theAccess, attr.ID),
				),
			},
		},
	})
}

// The PAM resources share the access registry with twingate_resource, so a grant on
// one of them is refused for the same reasons.
func TestAccTwingateResourceAccessOnSSHResourceRejectsConflicts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		resourceExtra string
		expectError   string
	}{
		{
			name:          "authoritative resource",
			resourceExtra: `is_authoritative = true`,
			expectError:   `Resource is authoritative`,
		},
		{
			name: "group also granted inline",
			resourceExtra: `is_authoritative = false
	  access_group {
	    group_id = GROUP
	  }`,
			expectError: `Group is granted access twice`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			sdk.Test(t, sdk.TestCase{
				ProtoV6ProviderFactories: acctests.ProviderFactories,
				PreCheck:                 func() { acctests.PreCheck(t) },
				TerraformVersionChecks:   acctests.VersionCheckForWriteOnlyAttributes(),
				CheckDestroy:             acctests.CheckTwingateSSHResourceDestroy,
				Steps: []sdk.TestStep{
					{
						Config:      newSSHResourceGrant(t, c.resourceExtra).config,
						ExpectError: regexp.MustCompile(c.expectError),
					},
				},
			})
		})
	}
}
