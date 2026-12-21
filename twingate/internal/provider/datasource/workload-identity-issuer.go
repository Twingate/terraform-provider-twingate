package datasource

import (
	"context"
	"fmt"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/workloadidentity"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
)

// Ensure the implementation satisfies the desired interfaces.
var _ datasource.DataSource = &workloadIdentityIssuer{}

func NewWorkloadIdentityIssuerDatasource() datasource.DataSource {
	return &workloadIdentityIssuer{}
}

type workloadIdentityIssuer struct {
	client *client.Client
}

func (d *workloadIdentityIssuer) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = TwingateWorkloadIdentityIssuer
}

func (d *workloadIdentityIssuer) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	providerData, ok := req.ProviderData.(*providerdata.ProviderData)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *providerdata.ProviderData, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	d.client = providerData.Client
}

const workloadIdentityIssuerDescription = "Workload Identity Issuers are the external OIDC identity providers whose tokens Twingate accepts from workloads, such as CI/CD jobs and Kubernetes pods."

func (d *workloadIdentityIssuer) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := workloadIdentityIssuerAttributes()
	attributes[attr.ID] = schema.StringAttribute{
		Required:    true,
		Description: "The ID of the Workload Identity Issuer.",
	}

	resp.Schema = schema.Schema{
		Description: workloadIdentityIssuerDescription,
		Attributes:  attributes,
	}
}

func workloadIdentityIssuerAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		attr.ID: schema.StringAttribute{
			Computed:    true,
			Description: "The ID of the Workload Identity Issuer.",
		},
		attr.Name: schema.StringAttribute{
			Computed:    true,
			Description: "The display name of the Workload Identity Issuer.",
		},
		attr.Type: schema.StringAttribute{
			Computed:    true,
			Description: fmt.Sprintf("The type of the Workload Identity Issuer. One of %s.", utils.DocList(model.WorkloadIdentityIssuerTypes)),
		},
		attr.IssuerURL: schema.StringAttribute{
			Computed:    true,
			Description: "The URL of the OIDC issuer.",
		},
		attr.GitHubActions: schema.SingleNestedAttribute{
			Computed:    true,
			Description: "GitHub Actions specific settings. Only set if `type` is `GITHUB_ACTIONS`.",
			Attributes: map[string]schema.Attribute{
				attr.RepositoryOwnerID: schema.StringAttribute{
					Computed:    true,
					Description: "The numeric ID of the GitHub user or organization that owns the repositories.",
				},
			},
		},
	}
}

func (d *workloadIdentityIssuer) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data workloadidentity.IssuerModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	issuer, err := d.client.ReadWorkloadIdentityIssuer(ctx, data.ID.ValueString())
	if err != nil {
		addErr(&resp.Diagnostics, err, TwingateWorkloadIdentityIssuer)

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, workloadidentity.NewIssuerModel(issuer))...)
}
