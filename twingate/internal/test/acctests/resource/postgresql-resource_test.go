package resource

import (
	"fmt"
	"regexp"
	"strconv"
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
	pgGCPIAMAuth   = `{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com", project_id = "acme-prod", instance_id = "acme-db-prod" } }`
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
		pgImportStep(setup.theResource),
	))
}

// TestAccTwingatePostgreSQLResourceIAMAuths sets every attribute with each IAM
// auth type and imports it, so `ImportStateVerify` catches anything dropped.
// Password auth import is covered by TestAccTwingatePostgreSQLResourceCreate.
// Several auths on one resource are covered by TestAccTwingatePostgreSQLResourceMultipleAuths.
func TestAccTwingatePostgreSQLResourceIAMAuths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		gatewayAddress string
		auth           string
		expected       map[string]string
		importIgnore   []string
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
				attr.PathAttr(attr.GCPIAM, attr.ProjectID):                 "acme-prod",
				attr.PathAttr(attr.GCPIAM, attr.InstanceID):                "acme-db-prod",
			},
		},
		{
			// an empty project_id means the same as an omitted one and stays "" in state
			name:           "gcp_iam with empty project",
			gatewayAddress: "10.0.4.13:8443",
			auth:           `{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com", project_id = "", instance_id = "acme-db-prod" } }`,
			expected: map[string]string{
				attr.PathAttr(attr.GCPIAM, attr.ImpersonateServiceAccount): "viewer@proj.iam.gserviceaccount.com",
				attr.PathAttr(attr.GCPIAM, attr.ProjectID):                 "",
				attr.PathAttr(attr.GCPIAM, attr.InstanceID):                "acme-db-prod",
			},
			// the API holds no project, so an import reads null where the config says ""
			importIgnore: []string{attr.PathAttr(attr.Auths, "0", attr.GCPIAM, attr.ProjectID)},
		},
		{
			// project_id is optional: the Gateway falls back to the project it runs in
			name:           "gcp_iam without project",
			gatewayAddress: "10.0.4.12:8443",
			auth:           `{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com", instance_id = "acme-db-prod" } }`,
			expected: map[string]string{
				attr.PathAttr(attr.GCPIAM, attr.ImpersonateServiceAccount): "viewer@proj.iam.gserviceaccount.com",
				attr.PathAttr(attr.GCPIAM, attr.InstanceID):                "acme-db-prod",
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
				pgImportStep(setup.theResource, c.importIgnore...),
			))
		})
	}
}

// pgImportStep imports the resource and compares it with the applied state.
// The extra attributes are left out of the comparison.
func pgImportStep(theResource string, ignore ...string) sdk.TestStep {
	return sdk.TestStep{
		ResourceName:      theResource,
		ImportState:       true,
		ImportStateVerify: true,
		// import brings in the API default access_policy, which the config does not declare
		ImportStateVerifyIgnore: append([]string{attr.AccessPolicy}, ignore...),
	}
}

// skipUntilMultipleAuthsSupported skips a test that holds more than one auths
// entry on a resource. The provider accepts several entries, but the API still
// rejects them with "Limit of 1 auth entries has been exceeded".
// Remove the calls once the API lifts the limit.
func skipUntilMultipleAuthsSupported(t *testing.T) {
	t.Helper()

	t.Skip("the API does not accept more than one auths entry yet")
}

// pgAuthsLen checks the number of auths entries in state.
func pgAuthsLen(theResource string, count int) sdk.TestCheckFunc {
	return sdk.TestCheckResourceAttr(theResource, attr.Len(attr.Auths), strconv.Itoa(count))
}

func pgHasPasswordAuth(theResource, user, credential string) sdk.TestCheckFunc {
	return sdk.TestCheckTypeSetElemNestedAttrs(theResource, attr.Auths+".*", map[string]string{
		attr.PathAttr(attr.Password, attr.User):       user,
		attr.PathAttr(attr.Password, attr.Credential): credential,
	})
}

func pgHasAWSIAMAuth(theResource, user, region string) sdk.TestCheckFunc {
	return sdk.TestCheckTypeSetElemNestedAttrs(theResource, attr.Auths+".*", map[string]string{
		attr.PathAttr(attr.AWSIAM, attr.User):   user,
		attr.PathAttr(attr.AWSIAM, attr.Region): region,
	})
}

func pgHasGCPIAMAuth(theResource, serviceAccount string) sdk.TestCheckFunc {
	return sdk.TestCheckTypeSetElemNestedAttrs(theResource, attr.Auths+".*", map[string]string{
		attr.PathAttr(attr.GCPIAM, attr.ImpersonateServiceAccount): serviceAccount,
	})
}

func pgExpectUpdate(theResource string) sdk.ConfigPlanChecks {
	return sdk.ConfigPlanChecks{
		PreApply: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(theResource, plancheck.ResourceActionUpdate),
		},
	}
}

// TestAccTwingatePostgreSQLResourceMultipleAuths holds one auth of each type,
// each with its own database user, and imports the resource.
func TestAccTwingatePostgreSQLResourceMultipleAuths(t *testing.T) {
	skipUntilMultipleAuthsSupported(t)
	t.Parallel()

	setup := newPostgreSQLTestSetup(t, "10.0.4.8:8443")
	upstream := pgUpstream(5432, model.TLSClientModeVerifyFull)

	sdk.Test(t, pgTestCase(t,
		sdk.TestStep{
			Config: setup.config(upstream, pgPasswordAuth, pgAWSIAMAuth, pgGCPIAMAuth),
			Check: acctests.ComposeTestCheckFunc(
				acctests.CheckTwingateResourceExists(setup.theResource),
				pgAuthsLen(setup.theResource, 3),
				pgHasPasswordAuth(setup.theResource, "viewer", "prod-viewer"),
				pgHasAWSIAMAuth(setup.theResource, "rds", "us-east-1"),
				pgHasGCPIAMAuth(setup.theResource, "viewer@proj.iam.gserviceaccount.com"),
			),
		},
		pgImportStep(setup.theResource),
		sdk.TestStep{
			// The same entries in another order are the same set.
			Config: setup.config(upstream, pgGCPIAMAuth, pgPasswordAuth, pgAWSIAMAuth),
			ConfigPlanChecks: sdk.ConfigPlanChecks{
				PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
		},
	))
}

// TestAccTwingatePostgreSQLResourceUpdateAuths adds, replaces and removes
// auths entries; every change updates the resource in place.
func TestAccTwingatePostgreSQLResourceUpdateAuths(t *testing.T) {
	skipUntilMultipleAuthsSupported(t)
	t.Parallel()

	const (
		editorPasswordAuth = `{ password = { user = "editor", credential = "prod-editor" } }`
		// the `rds` user of pgAWSIAMAuth, authenticated with a password instead
		rdsPasswordAuth = `{ password = { user = "rds", credential = "prod-rds" } }`
		// the `viewer` user of pgPasswordAuth with another credential
		viewerRotatedAuth = `{ password = { user = "viewer", credential = "prod-viewer-2" } }`
	)

	setup := newPostgreSQLTestSetup(t, "10.0.4.9:8443")
	upstream := pgUpstream(5432, model.TLSClientModeVerifyFull)

	sdk.Test(t, pgTestCase(t,
		sdk.TestStep{
			Config: setup.config(upstream, pgPasswordAuth),
			Check: acctests.ComposeTestCheckFunc(
				acctests.CheckTwingateResourceExists(setup.theResource),
				pgAuthsLen(setup.theResource, 1),
				pgHasPasswordAuth(setup.theResource, "viewer", "prod-viewer"),
			),
		},
		sdk.TestStep{
			// Add entries of the same and of other types.
			Config:           setup.config(upstream, pgPasswordAuth, editorPasswordAuth, pgAWSIAMAuth, pgGCPIAMAuth),
			ConfigPlanChecks: pgExpectUpdate(setup.theResource),
			Check: acctests.ComposeTestCheckFunc(
				pgAuthsLen(setup.theResource, 4),
				pgHasPasswordAuth(setup.theResource, "viewer", "prod-viewer"),
				pgHasPasswordAuth(setup.theResource, "editor", "prod-editor"),
				pgHasAWSIAMAuth(setup.theResource, "rds", "us-east-1"),
				pgHasGCPIAMAuth(setup.theResource, "viewer@proj.iam.gserviceaccount.com"),
			),
		},
		sdk.TestStep{
			// Change one entry in place and switch the method of another user.
			Config:           setup.config(upstream, viewerRotatedAuth, editorPasswordAuth, rdsPasswordAuth, pgGCPIAMAuth),
			ConfigPlanChecks: pgExpectUpdate(setup.theResource),
			Check: acctests.ComposeTestCheckFunc(
				pgAuthsLen(setup.theResource, 4),
				pgHasPasswordAuth(setup.theResource, "viewer", "prod-viewer-2"),
				pgHasPasswordAuth(setup.theResource, "editor", "prod-editor"),
				pgHasPasswordAuth(setup.theResource, "rds", "prod-rds"),
				pgHasGCPIAMAuth(setup.theResource, "viewer@proj.iam.gserviceaccount.com"),
			),
		},
		sdk.TestStep{
			// Remove some entries.
			Config:           setup.config(upstream, editorPasswordAuth, pgGCPIAMAuth),
			ConfigPlanChecks: pgExpectUpdate(setup.theResource),
			Check: acctests.ComposeTestCheckFunc(
				pgAuthsLen(setup.theResource, 2),
				pgHasPasswordAuth(setup.theResource, "editor", "prod-editor"),
				pgHasGCPIAMAuth(setup.theResource, "viewer@proj.iam.gserviceaccount.com"),
			),
		},
		sdk.TestStep{
			// Switch to password auths only, over an unverified TLS mode.
			Config:           setup.config(pgUpstream(5432, model.TLSClientModeNone), editorPasswordAuth, pgPasswordAuth),
			ConfigPlanChecks: pgExpectUpdate(setup.theResource),
			Check: acctests.ComposeTestCheckFunc(
				sdk.TestCheckResourceAttr(setup.theResource, attr.PathAttr(attr.Upstream, attr.TLSMode), model.TLSClientModeNone),
				pgAuthsLen(setup.theResource, 2),
				pgHasPasswordAuth(setup.theResource, "editor", "prod-editor"),
				pgHasPasswordAuth(setup.theResource, "viewer", "prod-viewer"),
			),
		},
		pgImportStep(setup.theResource),
	))
}

// TestAccTwingatePostgreSQLResourceSameTypeAuths holds several entries of one
// IAM type, each with its own database user.
func TestAccTwingatePostgreSQLResourceSameTypeAuths(t *testing.T) {
	skipUntilMultipleAuthsSupported(t)
	t.Parallel()

	cases := []struct {
		name           string
		gatewayAddress string
		auths          []string
		check          func(theResource string) sdk.TestCheckFunc
	}{
		{
			name:           "aws_iam",
			gatewayAddress: "10.0.4.10:8443",
			auths: []string{
				pgAWSIAMAuth,
				// same region and role, another user
				`{ aws_iam = { user = "rds2", region = "us-east-1", assume_role_arn = "arn:aws:iam::123456789012:role/gateway-db" } }`,
				// no role to assume
				`{ aws_iam = { user = "rds3", region = "eu-west-1" } }`,
			},
			check: func(theResource string) sdk.TestCheckFunc {
				return acctests.ComposeTestCheckFunc(
					pgHasAWSIAMAuth(theResource, "rds", "us-east-1"),
					pgHasAWSIAMAuth(theResource, "rds2", "us-east-1"),
					pgHasAWSIAMAuth(theResource, "rds3", "eu-west-1"),
				)
			},
		},
		{
			name:           "gcp_iam",
			gatewayAddress: "10.0.4.11:8443",
			auths: []string{
				pgGCPIAMAuth,
				`{ gcp_iam = { impersonate_service_account = "editor@proj.iam.gserviceaccount.com", instance_id = "acme-db-prod" } }`,
				`{ gcp_iam = { impersonate_service_account = "viewer@other.iam.gserviceaccount.com", project_id = "acme-other", instance_id = "acme-db-other" } }`,
			},
			check: func(theResource string) sdk.TestCheckFunc {
				return acctests.ComposeTestCheckFunc(
					pgHasGCPIAMAuth(theResource, "viewer@proj.iam.gserviceaccount.com"),
					pgHasGCPIAMAuth(theResource, "editor@proj.iam.gserviceaccount.com"),
					pgHasGCPIAMAuth(theResource, "viewer@other.iam.gserviceaccount.com"),
				)
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setup := newPostgreSQLTestSetup(t, c.gatewayAddress)

			sdk.Test(t, pgTestCase(t,
				sdk.TestStep{
					Config: setup.config(pgUpstream(5432, model.TLSClientModeVerifyCA), c.auths...),
					Check: acctests.ComposeTestCheckFunc(
						acctests.CheckTwingateResourceExists(setup.theResource),
						pgAuthsLen(setup.theResource, len(c.auths)),
						c.check(setup.theResource),
					),
				},
				pgImportStep(setup.theResource),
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
					attr.PathAttr(attr.GCPIAM, attr.ProjectID):                 "acme-prod",
					attr.PathAttr(attr.GCPIAM, attr.InstanceID):                "acme-db-prod",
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
			name:        "entry with no method",
			auths:       []string{`{}`},
			expectedErr: regexp.MustCompile(`Invalid auths entry`),
		},
		{
			name:        "entry with no method next to a valid one",
			auths:       []string{pgPasswordAuth, `{}`},
			expectedErr: regexp.MustCompile(`Invalid auths entry`),
		},
		{
			name:        "duplicate user across methods",
			auths:       []string{pgPasswordAuth, `{ aws_iam = { user = "viewer", region = "us-east-1" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			name:        "duplicate user in two password auths",
			auths:       []string{pgPasswordAuth, `{ password = { user = "viewer", credential = "other" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			name:        "duplicate user in two AWS IAM auths",
			auths:       []string{pgAWSIAMAuth, `{ aws_iam = { user = "rds", region = "eu-west-1" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			// the database user of a GCP IAM auth is the email without `.gserviceaccount.com`
			name:        "password user equals GCP IAM database user",
			auths:       []string{pgGCPIAMAuth, `{ password = { user = "viewer@proj.iam", credential = "prod-viewer" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			name:        "duplicate user among several valid entries",
			auths:       []string{pgPasswordAuth, pgAWSIAMAuth, pgGCPIAMAuth, `{ password = { user = "rds", credential = "prod-rds" } }`},
			expectedErr: regexp.MustCompile(`Duplicate database user`),
		},
		{
			name:        "GCP service account without suffix",
			auths:       []string{`{ gcp_iam = { impersonate_service_account = "viewer@example.com", instance_id = "acme-db-prod" } }`},
			expectedErr: regexp.MustCompile(`must end in`),
		},
		{
			name:        "GCP instance ID with a colon",
			auths:       []string{`{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com", instance_id = "test:cluster" } }`},
			expectedErr: regexp.MustCompile(`alphanumeric characters or hyphens`),
		},
		{
			name:        "empty GCP instance ID",
			auths:       []string{`{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com", instance_id = "" } }`},
			expectedErr: regexp.MustCompile(`alphanumeric characters or hyphens`),
		},
		{
			name:        "GCP IAM auth without instance",
			auths:       []string{`{ gcp_iam = { impersonate_service_account = "viewer@proj.iam.gserviceaccount.com" } }`},
			expectedErr: regexp.MustCompile(`"instance_id" is required`),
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
