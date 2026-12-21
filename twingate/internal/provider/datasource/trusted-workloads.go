//nolint:dupl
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
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure the implementation satisfies the desired interfaces.
var _ datasource.DataSource = &trustedWorkloads{}

func NewTrustedWorkloadsDatasource() datasource.DataSource {
	return &trustedWorkloads{}
}

type trustedWorkloads struct {
	client *client.Client
}

func (d *trustedWorkloads) Metadata(_ context.Context, _ datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = TwingateTrustedWorkloads
}

func (d *trustedWorkloads) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

type trustedWorkloadsModel struct {
	ID               types.String                            `tfsdk:"id"`
	Name             types.String                            `tfsdk:"name"`
	IssuerType       types.String                            `tfsdk:"issuer_type"`
	TrustedWorkloads []workloadidentity.TrustedWorkloadModel `tfsdk:"trusted_workloads"`
}

func (d *trustedWorkloads) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: trustedWorkloadDescription,
		Attributes: map[string]schema.Attribute{
			attr.ID: schema.StringAttribute{
				Computed:    true,
				Description: computedDatasourceIDDescription,
			},
			attr.Name: schema.StringAttribute{
				Optional:    true,
				Description: "Returns only Trusted Workloads that exactly match this name. At least one of `name` or `issuer_type` must be set.",
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
					stringvalidator.AtLeastOneOf(path.MatchRoot(attr.IssuerType)),
				},
			},
			attr.IssuerType: schema.StringAttribute{
				Optional:    true,
				Description: fmt.Sprintf("Returns only Trusted Workloads with this issuer type. Must be one of the following: %s.", utils.DocList(model.WorkloadIdentityIssuerTypes)),
				Validators: []validator.String{
					stringvalidator.OneOf(model.WorkloadIdentityIssuerTypes...),
				},
			},
			attr.TrustedWorkloads: schema.ListNestedAttribute{
				Computed:    true,
				Description: "List of Trusted Workloads",
				NestedObject: schema.NestedAttributeObject{
					Attributes: trustedWorkloadAttributes(),
				},
			},
		},
	}
}

func (d *trustedWorkloads) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data trustedWorkloadsModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	items, err := d.client.ReadTrustedWorkloads(ctx, data.Name.ValueString(), data.IssuerType.ValueString())
	if err != nil {
		addErr(&resp.Diagnostics, err, TwingateTrustedWorkloads)

		return
	}

	data.ID = types.StringValue(fmt.Sprintf("trusted-workloads-by-name-%s-type-%s", data.Name.ValueString(), data.IssuerType.ValueString()))
	data.TrustedWorkloads = utils.Map(items, workloadidentity.NewTrustedWorkloadModel)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
