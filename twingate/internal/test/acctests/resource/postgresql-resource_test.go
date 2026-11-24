package resource

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/resource"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/test/acctests"
	sdk "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const (
	pgPasswordAuth = `{ password = { user = "viewer", credential = "prod-viewer" } }`
	pgAWSIAMAuth   = `{ aws_iam = { user = "rds", region = "us-east-1", assume_role_arn = "arn:aws:iam::123456789012:role/gateway-db" } }`
	pgGCPIAMAuth   = `{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com" } }`
)

type postgresqlTestSetup struct {
	prereqs             string
	gatewayTFName       string
	remoteNetworkTFName string
	tfName              string
	theResource         string
	resourceName        string
	resourceAddress     string
}

func newPostgreSQLTestSetup(t *testing.T, gatewayAddress string) postgresqlTestSetup {
	t.Helper()

	remoteNetworkTFName := test.TerraformRandName("test_rn")
	x509TFName := test.TerraformRandName("test_x509")
	gatewayTFName := test.TerraformRandName("test_gw")
	tfName := test.TerraformRandName("test_pg_res")

	return postgresqlTestSetup{
		prereqs: webAppResourcePrerequisites(test.RandomName(), remoteNetworkTFName, x509TFName,
			acctests.GenerateCACertPEM(t), gatewayTFName, gatewayAddress),
		gatewayTFName:       gatewayTFName,
		remoteNetworkTFName: remoteNetworkTFName,
		tfName:              tfName,
		theResource:         acctests.TerraformPostgreSQLResource(tfName),
		resourceName:        test.RandomName(),
		resourceAddress:     "postgresql.prod.int",
	}
}

// config renders the resource with the given auths entries; extra holds any
// other attributes (database, upstream, downstream, tags...).
func (s postgresqlTestSetup) config(extra string, auths ...string) string {
	authsBody := ""
	for _, auth := range auths {
		authsBody += "\n\t    " + auth + ","
	}

	return s.prereqs + fmt.Sprintf(`
	resource "twingate_postgresql_resource" "%s" {
	  name              = "%s"
	  address           = "%s"
	  gateway_id        = twingate_gateway.%s.id
	  remote_network_id = twingate_remote_network.%s.id
	  %s
	  auths = [%s
	  ]
	}
	`, s.tfName, s.resourceName, s.resourceAddress, s.gatewayTFName, s.remoteNetworkTFName, extra, authsBody)
}

func pgUpstream(port int, tlsMode string) string {
	return fmt.Sprintf("upstream = {\n\t    port     = %d\n\t    tls_mode = %q\n\t  }", port, tlsMode)
}

func pgDownstream(port int) string {
	return fmt.Sprintf("downstream = {\n\t    port = %d\n\t  }", port)
}

func pgTestCase(t *testing.T, steps ...sdk.TestStep) sdk.TestCase {
	t.Helper()

	return sdk.TestCase{
		ProtoV6ProviderFactories: acctests.ProviderFactories,
		PreCheck:                 func() { acctests.PreCheck(t) },
		TerraformVersionChecks:   acctests.VersionCheckForWriteOnlyAttributes(),
		CheckDestroy:             acctests.CheckTwingatePostgreSQLResourceDestroy,
		Steps:                    steps,
	}
}

// TestAccTwingatePostgreSQLResourceCreate omits database, upstream and
// downstream, so it also covers their defaults.
func TestAccTwingatePostgreSQLResourceCreate(t *testing.T) {
	t.Parallel()

	setup := newPostgreSQLTestSetup(t, "10.0.4.1:8443")

	sdk.Test(t, pgTestCase(t,
		sdk.TestStep{
			Config: setup.config("", pgPasswordAuth),
			Check: acctests.ComposeTestCheckFunc(
				acctests.CheckTwingateResourceExists(setup.theResource),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Name, setup.resourceName),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Address, setup.resourceAddress),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Database, model.DefaultPostgreSQLDatabase),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Downstream, attr.Port), "5432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.Port), "5432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.TLSMode), model.TLSClientModeVerifyFull),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Len(attr.Auths), "1"),
				sdk.TestCheckTypeSetElemNestedAttrs(setup.theResource, attr.Auths+".*", map[string]string{
					attr.PathAttr(attr.Password, attr.User):       "viewer",
					attr.PathAttr(attr.Password, attr.Credential): "prod-viewer",
				}),
			),
		},
		sdk.TestStep{
			ResourceName:      setup.theResource,
			ImportState:       true,
			ImportStateVerify: true,
		},
	))
}

// TestAccTwingatePostgreSQLResourceIAMAuths sets every attribute with each IAM
// auth type and imports it, so `ImportStateVerify` catches anything dropped.
// Password auth import is covered by TestAccTwingatePostgreSQLResourceCreate.
// Each resource holds one auth, as the schema caps `auths` at one entry.
func TestAccTwingatePostgreSQLResourceIAMAuths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		gatewayAddress string
		auth           string
		expected       map[string]string
	}{
		{
			name:           "aws_iam",
			gatewayAddress: "10.0.4.2:8443",
			auth:           pgAWSIAMAuth,
			expected: map[string]string{
				attr.PathAttr(attr.AWSIAM, attr.User):          "rds",
				attr.PathAttr(attr.AWSIAM, attr.Region):        "us-east-1",
				attr.PathAttr(attr.AWSIAM, attr.AssumeRoleARN): "arn:aws:iam::123456789012:role/gateway-db",
			},
		},
		{
			name:           "gcp_iam",
			gatewayAddress: "10.0.4.7:8443",
			auth:           pgGCPIAMAuth,
			expected: map[string]string{
				attr.PathAttr(attr.GCPIAM, attr.ImpersonateServiceAccount): "viewer@proj.iam.gserviceaccount.com",
			},
		},
	}

	extra := `database = "orders"
	  is_visible = false
	  tags = {
	    env = "prod"
	  }
	  ` + pgDownstream(15432) + "\n\t  " + pgUpstream(6432, model.TLSClientModeVerifyCA)

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup := newPostgreSQLTestSetup(t, c.gatewayAddress)

			sdk.Test(t, pgTestCase(t,
				sdk.TestStep{
					Config: setup.config(extra, c.auth),
					Check: acctests.ComposeTestCheckFunc(
						acctests.CheckTwingateResourceExists(setup.theResource),
						sdk.TestCheckResourceAttr(setup.theResource, attr.Database, "orders"),
						sdk.TestCheckResourceAttr(setup.theResource, attr.IsVisible, "false"),
						sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Downstream, attr.Port), "15432"),
						sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.Port), "6432"),
						sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.TLSMode), model.TLSClientModeVerifyCA),
						sdk.TestCheckResourceAttr(setup.theResource, attr.Len(attr.Auths), "1"),
						sdk.TestCheckTypeSetElemNestedAttrs(setup.theResource, attr.Auths+".*", c.expected),
					),
				},
				sdk.TestStep{
					ResourceName:      setup.theResource,
					ImportState:       true,
					ImportStateVerify: true,
				},
			))
		})
	}
}

func TestAccTwingatePostgreSQLResourceUpdate(t *testing.T) {
	t.Parallel()

	setup := newPostgreSQLTestSetup(t, "10.0.4.3:8443")

	sdk.Test(t, pgTestCase(t,
		sdk.TestStep{
			Config: setup.config(pgUpstream(5432, model.TLSClientModeNone), pgPasswordAuth),
			Check: acctests.ComposeTestCheckFunc(
				acctests.CheckTwingateResourceExists(setup.theResource),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.TLSMode), model.TLSClientModeNone),
			),
		},
		sdk.TestStep{
			// Switching to IAM requires a verified TLS mode; updated in place.
			Config: setup.config(`database = "analytics"`+"\n\t  "+pgDownstream(15432)+"\n\t  "+
				pgUpstream(6432, model.TLSClientModeVerifyFull), pgAWSIAMAuth),
			ConfigPlanChecks: sdk.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(setup.theResource, plancheck.ResourceActionUpdate),
				},
			},
			Check: acctests.ComposeTestCheckFunc(
				sdk.TestCheckResourceAttr(setup.theResource, attr.Database, "analytics"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Downstream, attr.Port), "15432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.Port), "6432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.TLSMode), model.TLSClientModeVerifyFull),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Len(attr.Auths), "1"),
				sdk.TestCheckTypeSetElemNestedAttrs(setup.theResource, attr.Auths+".*", map[string]string{
					attr.PathAttr(attr.AWSIAM, attr.User): "rds",
				}),
			),
		},
		sdk.TestStep{
			// Dropping the optional blocks returns them to their defaults.
			Config: setup.config("", pgGCPIAMAuth),
			Check: acctests.ComposeTestCheckFunc(
				sdk.TestCheckResourceAttr(setup.theResource, attr.Database, model.DefaultPostgreSQLDatabase),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Downstream, attr.Port), "5432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.Port), "5432"),
				sdk.TestCheckResourceAttr(setup.theResource, attr.Len(attr.Auths), "1"),
				sdk.TestCheckTypeSetElemNestedAttrs(setup.theResource, attr.Auths+".*", map[string]string{
					attr.PathAttr(attr.GCPIAM, attr.ImpersonateServiceAccount): "viewer@proj.iam.gserviceaccount.com",
				}),
			),
		},
	))
}

func TestAccTwingatePostgreSQLResource_InvalidConfig(t *testing.T) {
	t.Parallel()

	// Keep these patterns short: Terraform hard-wraps diagnostic bodies, so a
	// phrase long enough to span the wrap will never match.
	cases := []struct {
		name        string
		extra       string
		auths       []string
		expectedErr *regexp.Regexp
	}{
		{
			name:        "no auths",
			expectedErr: regexp.MustCompile(`at least 1 elements`),
		},
		{
			name:        "empty database",
			extra:       `database = ""`,
			auths:       []string{pgPasswordAuth},
			expectedErr: regexp.MustCompile(`string length must be at least 1`),
		},
		{
			name:        "entry with two methods",
			auths:       []string{`{ password = { user = "a", credential = "b" }, aws_iam = { user = "c", region = "us-east-1" } }`},
			expectedErr: regexp.MustCompile(`Invalid auths entry`),
		},
		{
			name:        "more than one auth",
			auths:       []string{pgPasswordAuth, pgGCPIAMAuth},
			expectedErr: regexp.MustCompile(`at most 1 elements`),
		},
		{
			name:        "duplicate user",
			auths:       []string{pgPasswordAuth, `{ aws_iam = { user = "viewer", region = "us-east-1" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			name:        "IAM auth over unverified TLS",
			extra:       pgUpstream(5432, model.TLSClientModeInsecure),
			auths:       []string{pgGCPIAMAuth},
			expectedErr: regexp.MustCompile(`Invalid upstream TLS mode`),
		},
		{
			name:        "GCP service account without suffix",
			auths:       []string{`{ gcp_iam = { impersonate_service_account = "viewer@example.com" } }`},
			expectedErr: regexp.MustCompile(`must end in`),
		},
		{
			name:        "port out of range",
			extra:       pgDownstream(70000),
			auths:       []string{pgPasswordAuth},
			expectedErr: regexp.MustCompile(`must be between 1 and 65535`),
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup := newPostgreSQLTestSetup(t, "10.0.4.4:8443")

			sdk.Test(t, pgTestCase(t, sdk.TestStep{
				Config:      setup.config(c.extra, c.auths...),
				ExpectError: c.expectedErr,
			}))
		})
	}
}

func TestAccTwingatePostgreSQLResourceDeleteNonExisting(t *testing.T) {
	t.Parallel()

	setup := newPostgreSQLTestSetup(t, "10.0.4.5:8443")

	sdk.Test(t, pgTestCase(t, sdk.TestStep{
		Config: setup.config("", pgPasswordAuth),
		Check: acctests.ComposeTestCheckFunc(
			acctests.CheckTwingateResourceExists(setup.theResource),
			acctests.DeleteTwingateResource(setup.theResource, resource.TwingatePostgreSQLResource),
		),
		ExpectNonEmptyPlan: true,
	}))
}

func TestAccTwingatePostgreSQLResourceDefaultTags(t *testing.T) {
	t.Parallel()

	setup := newPostgreSQLTestSetup(t, "10.0.4.6:8443")

	userTags := map[string]string{"owner": "example_team", "application": "custom_application"}
	defaultTags := map[string]string{"env": "stage", "application": "default_application"}

	config := setup.config(acctests.TerraformTagsBlock(userTags), pgPasswordAuth)

	sdk.Test(t, pgTestCase(t, defaultTagsSteps(setup.theResource, config, defaultTags)...))
}
