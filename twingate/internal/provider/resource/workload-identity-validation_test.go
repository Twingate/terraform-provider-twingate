package resource_test

import (
	"testing"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Runs the configs through the provider server, so that schema validators are applied as well.
func TestWorkloadIdentityConfigValidation(t *testing.T) {
	const (
		issuer   = "twingate_workload_identity_issuer"
		workload = "twingate_trusted_workload"
		base     = `"name":"n","issuer_id":"i","service_account_ids":["s"]`
		github   = base + `,"github_actions":{"repositories":["owner/one"]}`
	)

	claim := func(claim string) string {
		return `{` + github + `,"additional_claims":[` + claim + `]}`
	}

	cases := map[string]struct {
		typeName string
		config   string
		valid    bool
	}{
		"github issuer":                         {issuer, `{"name":"n","type":"GITHUB_ACTIONS","issuer_url":"u","github_actions":{"repository_owner_id":"1"}}`, true},
		"eks issuer":                            {issuer, `{"name":"n","type":"AWS_EKS","issuer_url":"u"}`, true},
		"unknown issuer type":                   {issuer, `{"name":"n","type":"GITLAB","issuer_url":"u"}`, false},
		"github issuer without github_actions":  {issuer, `{"name":"n","type":"GITHUB_ACTIONS","issuer_url":"u"}`, false},
		"circleci issuer with github_actions":   {issuer, `{"name":"n","type":"CIRCLECI","issuer_url":"u","github_actions":{"repository_owner_id":"1"}}`, false},
		"github repositories":                   {workload, `{` + github + `}`, true},
		"github repository ids":                 {workload, `{` + base + `,"github_actions":{"repository_ids":["1"]}}`, true},
		"github both":                           {workload, `{` + base + `,"github_actions":{"repositories":["o/n"],"repository_ids":["1"]}}`, true},
		"github neither":                        {workload, `{` + base + `,"github_actions":{}}`, false},
		"github empty repositories":             {workload, `{` + base + `,"github_actions":{"repositories":[]}}`, false},
		"kubernetes":                            {workload, `{` + base + `,"kubernetes_service_accounts":[{"name":"a","namespace":"b"}]}`, true},
		"kubernetes empty":                      {workload, `{` + base + `,"kubernetes_service_accounts":[]}`, false},
		"circleci project":                      {workload, `{` + base + `,"circleci":{"project_id":"p"}}`, true},
		"circleci repositories":                 {workload, `{` + base + `,"circleci":{"repositories":["r"]}}`, true},
		"circleci neither":                      {workload, `{` + base + `,"circleci":{}}`, false},
		"no typed attribute":                    {workload, `{` + base + `}`, false},
		"two typed attributes":                  {workload, `{` + github + `,"circleci":{"project_id":"p"}}`, false},
		"two service accounts":                  {workload, `{"name":"n","issuer_id":"i","service_account_ids":["a","b"],"github_actions":{"repositories":["o/n"]}}`, false},
		"no service accounts":                   {workload, `{"name":"n","issuer_id":"i","service_account_ids":[],"github_actions":{"repositories":["o/n"]}}`, false},
		"claim equals":                          {workload, claim(`{"path":["ref"],"operator":"EQUALS","values":["main"]}`), true},
		"claim exists":                          {workload, claim(`{"path":["a","b"],"operator":"EXISTS"}`), true},
		"claim exists with values":              {workload, claim(`{"path":["ref"],"operator":"EXISTS","values":["a"]}`), false},
		"claim without values":                  {workload, claim(`{"path":["ref"],"operator":"CONTAINS"}`), false},
		"claim equals without values":           {workload, claim(`{"path":["ref"],"operator":"EQUALS"}`), false},
		"claim equals with two values":          {workload, claim(`{"path":["ref"],"operator":"EQUALS","values":["a","b"]}`), true},
		"claim starts with two values":          {workload, claim(`{"path":["ref"],"operator":"STARTS_WITH","values":["a","b"]}`), false},
		"claim ends with two values":            {workload, claim(`{"path":["ref"],"operator":"ENDS_WITH","values":["a","b"]}`), false},
		"claim contains two values":             {workload, claim(`{"path":["ref"],"operator":"CONTAINS","values":["a","b"]}`), false},
		"claim with empty values":               {workload, claim(`{"path":["ref"],"operator":"EQUALS","values":[]}`), false},
		"claim with empty path":                 {workload, claim(`{"path":[],"operator":"EXISTS"}`), false},
		"claim with unknown operator":           {workload, claim(`{"path":["ref"],"operator":"MATCHES","values":["a"]}`), false},
		"claim duplicates typed attribute":      {workload, claim(`{"path":["repository_id"],"operator":"EQUALS","values":["1"]}`), false},
		"claim of typed attribute, other match": {workload, claim(`{"path":["repository"],"operator":"STARTS_WITH","values":["owner/"]}`), true},
		"claim duplicates kubernetes attribute": {
			workload, `{` + base + `,"kubernetes_service_accounts":[{"name":"a","namespace":"b"}],"additional_claims":[{"path":["sub"],"operator":"EQUALS","values":["x"]}]}`, false,
		},
		"claim duplicates circleci attribute": {
			workload, `{` + base + `,"circleci":{"project_id":"p"},"additional_claims":[{"path":["oidc.circleci.com/vcs-origin"],"operator":"EQUALS","values":["x"]}]}`, false,
		},
	}

	server, err := providerserver.NewProtocol6WithError(twingate.New(client.DefaultAgent, "test")())()
	require.NoError(t, err)

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			resp, err := server.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName: c.typeName,
				Config:   &tfprotov6.DynamicValue{JSON: []byte(c.config)},
			})
			require.NoError(t, err)

			var errs []string
			for _, diagnostic := range resp.Diagnostics {
				errs = append(errs, diagnostic.Summary+": "+diagnostic.Detail)
			}

			if c.valid {
				assert.Empty(t, errs)
			} else {
				assert.NotEmpty(t, errs)
				t.Log(errs)
			}
		})
	}
}

func TestWorkloadIdentityDatasourceConfigValidation(t *testing.T) {
	server, err := providerserver.NewProtocol6WithError(twingate.New(client.DefaultAgent, "test")())()
	require.NoError(t, err)

	configs := map[string]bool{
		`{}`:                                   false,
		`{"name":"n"}`:                         true,
		`{"issuer_type":"AWS_EKS"}`:            true,
		`{"name":"n","issuer_type":"AWS_EKS"}`: true,
		`{"issuer_type":"GITLAB"}`:             false,
		`{"name":""}`:                          false,
	}

	for _, typeName := range []string{"twingate_workload_identity_issuers", "twingate_trusted_workloads"} {
		for config, valid := range configs {
			t.Run(typeName+config, func(t *testing.T) {
				resp, err := server.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{
					TypeName: typeName,
					Config:   &tfprotov6.DynamicValue{JSON: []byte(config)},
				})
				require.NoError(t, err)
				assert.Equal(t, valid, len(resp.Diagnostics) == 0, resp.Diagnostics)
			})
		}
	}
}
