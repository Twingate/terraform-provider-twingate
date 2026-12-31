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
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure the implementation satisfies the desired interfaces.
var _ datasource.DataSource = &trustedWorkload{}

func NewTrustedWorkloadDatasource() datasource.DataSource {
	return &trustedWorkload{}
}

type trustedWorkload struct {
	client *client.Client
}

func (d *trustedWorkload) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = TwingateTrustedWorkload
}

func (d *trustedWorkload) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

const trustedWorkloadDescription = "Trusted Workloads allow external workloads, such as CI/CD jobs and Kubernetes pods, to authenticate as a Service Account with a token from a Workload Identity Issuer."

func (d *trustedWorkload) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attributes := trustedWorkloadAttributes()
	attributes[attr.ID] = schema.StringAttribute{
		Required:    true,
		Description: "The ID of the Trusted Workload.",
	}

	resp.Schema = schema.Schema{
		Description: trustedWorkloadDescription,
		Attributes:  attributes,
	}
}

//nolint:funlen
func trustedWorkloadAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		attr.ID: schema.StringAttribute{
			Computed:    true,
			Description: "The ID of the Trusted Workload.",
		},
		attr.Name: schema.StringAttribute{
			Computed:    true,
			Description: "The name of the Trusted Workload.",
		},
		attr.IssuerID: schema.StringAttribute{
			Computed:    true,
			Description: "The ID of the Workload Identity Issuer.",
		},
		attr.ServiceAccountIDs: schema.SetAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: "The IDs of the Service Accounts the Trusted Workload belongs to.",
		},
		attr.GitHubActions: schema.SingleNestedAttribute{
			Computed:    true,
			Description: "The trusted GitHub repositories.",
			Attributes: map[string]schema.Attribute{
				attr.Repositories: schema.SetAttribute{
					Computed:    true,
					ElementType: types.StringType,
					Description: "The names of the repositories in the `owner/name` format.",
				},
				attr.RepositoryIDs: schema.SetAttribute{
					Computed:    true,
					ElementType: types.StringType,
					Description: "The numeric IDs of the repositories.",
				},
			},
		},
		attr.KubernetesServiceAccounts: schema.SetNestedAttribute{
			Computed:    true,
			Description: "The trusted Kubernetes service accounts.",
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					attr.Name: schema.StringAttribute{
						Computed:    true,
						Description: "The name of the Kubernetes service account.",
					},
					attr.Namespace: schema.StringAttribute{
						Computed:    true,
						Description: "The namespace of the Kubernetes service account.",
					},
				},
			},
		},
		attr.CircleCI: schema.SingleNestedAttribute{
			Computed:    true,
			Description: "The trusted CircleCI project.",
			Attributes: map[string]schema.Attribute{
				attr.ProjectID: schema.StringAttribute{
					Computed:    true,
					Description: "The ID of the CircleCI project.",
				},
				attr.Repositories: schema.SetAttribute{
					Computed:    true,
					ElementType: types.StringType,
					Description: "The repositories the jobs are triggered from.",
				},
			},
		},
		attr.AdditionalClaims: schema.SetNestedAttribute{
			Computed:    true,
			Description: "Additional requirements for the claims of the token.",
			NestedObject: schema.NestedAttributeObject{
				Attributes: map[string]schema.Attribute{
					attr.ClaimPath: schema.ListAttribute{
						Computed:    true,
						ElementType: types.StringType,
						Description: "The path to the claim.",
					},
					attr.Operator: schema.StringAttribute{
						Computed:    true,
						Description: fmt.Sprintf("The operator used to match the claim. One of %s.", utils.DocList(model.ClaimOperators)),
					},
					attr.Values: schema.SetAttribute{
						Computed:    true,
						ElementType: types.StringType,
						Description: "The values to match the claim with.",
					},
				},
			},
		},
	}
}

func (d *trustedWorkload) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data workloadidentity.TrustedWorkloadModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	workload, err := d.client.ReadTrustedWorkload(ctx, data.ID.ValueString())
	if err != nil {
		addErr(&resp.Diagnostics, err, TwingateTrustedWorkload)

		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, workloadidentity.NewTrustedWorkloadModel(workload))...)
}
