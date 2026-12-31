package resource

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/resource"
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

// pamResourceKind describes one of the PAM resources a grant can target.
type pamResourceKind struct {
	// resourceType is the Terraform type, e.g. twingate_ssh_resource.
	resourceType string
	address      string
	// arguments are the ones the kind requires beyond the common ones.
	arguments    string
	checkDestroy sdk.TestCheckFunc
}

func pamResourceKinds() []pamResourceKind {
	return []pamResourceKind{
		{
			resourceType: resource.TwingateKubernetesResource,
			address:      defaultAddress,
			checkDestroy: acctests.CheckTwingateKubernetesResourceDestroy,
		},
		{
			resourceType: resource.TwingateSSHResource,
			address:      "10.0.1.5",
			checkDestroy: acctests.CheckTwingateSSHResourceDestroy,
		},
		{
			resourceType: resource.TwingateWebAppResource,
			address:      "internal.acme.com",
			arguments: fmt.Sprintf("upstream = {\n\t    %s\n\t  }\n\t  downstream = {\n\t    %s\n\t  }",
				webAppStreamBody(8443, model.TLSClientModeVerifyFull), webAppStreamBody(443, model.TLSServerModeTLS13)),
			checkDestroy: acctests.CheckTwingateWebAppResourceDestroy,
		},
		{
			resourceType: resource.TwingatePostgreSQLResource,
			address:      "postgresql.prod.int",
			arguments:    "auths = [\n\t    " + pgPasswordAuth + ",\n\t  ]",
			checkDestroy: acctests.CheckTwingatePostgreSQLResourceDestroy,
		},
	}
}

// pamResourceGrant holds the configuration of a PAM resource with a
// twingate_resource_access granting a Group on it.
type pamResourceGrant struct {
	theAccess   string
	theResource string
	config      string
}

// newPAMResourceGrant renders the grant next to a PAM resource that takes the given
// extra arguments. "GROUP" in them stands for the reference to the Group's id.
func newPAMResourceGrant(t *testing.T, kind pamResourceKind, resourceExtra string) pamResourceGrant {
	t.Helper()

	remoteNetworkTFName := test.TerraformRandName("test_rn")
	gatewayTFName := test.TerraformRandName("test_gw")
	resourceTFName := test.TerraformRandName("test_pam_res")
	groupTFName := test.TerraformRandName("test_group")
	accessTFName := test.TerraformRandName("test_access")

	resourceExtra = strings.ReplaceAll(resourceExtra, "GROUP", "twingate_group."+groupTFName+".id")

	config := sshResourcePrerequisites(test.RandomName(), remoteNetworkTFName, test.TerraformRandName("test_x509"), acctests.GenerateCACertPEM(t),
		test.TerraformRandName("test_ssh_ca"), acctests.GenerateSSHPublicKey(t), gatewayTFName, "10.0.1.5:8080") +
		fmt.Sprintf(`
	resource "twingate_group" "%[1]s" {
	  name = "%[2]s"
	}

	resource "%[9]s" "%[3]s" {
	  name              = "%[4]s"
	  address           = "%[10]s"
	  gateway_id        = twingate_gateway.%[5]s.id
	  remote_network_id = twingate_remote_network.%[6]s.id
	  %[11]s
	  %[8]s
	}

	resource "twingate_resource_access" "%[7]s" {
	  resource_id = %[9]s.%[3]s.id
	  group_id    = twingate_group.%[1]s.id
	}
	`, groupTFName, test.RandomGroupName(), resourceTFName, test.RandomName(), gatewayTFName, remoteNetworkTFName, accessTFName, resourceExtra,
			kind.resourceType, kind.address, kind.arguments)

	return pamResourceGrant{
		theAccess:   acctests.TerraformResourceAccess(accessTFName),
		theResource: acctests.ResourceName(kind.resourceType, resourceTFName),
		config:      config,
	}
}

// A grant targets the PAM resources like it does a twingate_resource: the Group is
// assigned through twingate_resource_access rather than an access_group block. The PAM
// resources share the access registry, so the grant is refused for the same reasons.
func TestAccTwingateResourceAccessOnPAMResource(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name          string
		resourceExtra string
		expectError   string
	}{
		{
			name:          "grants access",
			resourceExtra: `is_authoritative = false`,
		},
		{
			name:          "rejects authoritative resource",
			resourceExtra: `is_authoritative = true`,
			expectError:   `Resource is authoritative`,
		},
		{
			name: "rejects group also granted inline",
			resourceExtra: `is_authoritative = false
	  access_group {
	    group_id = GROUP
	  }`,
			expectError: `Group is granted access twice`,
		},
	}

	for _, kind := range pamResourceKinds() {
		t.Run(kind.resourceType, func(t *testing.T) {
			t.Parallel()

			// The cases of one kind run one after another: every one of them needs
			// its own certificate authorities, and a tenant has a limited number.
			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					grant := newPAMResourceGrant(t, kind, c.resourceExtra)

					step := sdk.TestStep{Config: grant.config}
					if c.expectError != "" {
						step.ExpectError = regexp.MustCompile(c.expectError)
					} else {
						step.Check = acctests.ComposeTestCheckFunc(
							acctests.CheckTwingateResourceExists(grant.theResource),
							sdk.TestCheckResourceAttrSet(grant.theAccess, attr.ID),
						)
					}

					sdk.Test(t, sdk.TestCase{
						ProtoV6ProviderFactories: acctests.ProviderFactories,
						PreCheck:                 func() { acctests.PreCheck(t) },
						TerraformVersionChecks:   acctests.VersionCheckForWriteOnlyAttributes(),
						CheckDestroy:             kind.checkDestroy,
						Steps:                    []sdk.TestStep{step},
					})
				})
			}
		})
	}
}
