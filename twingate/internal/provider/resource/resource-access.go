package resource

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/customplanmodifier"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const resourceAccessIDSeparator = ":"

var (
	ErrInvalidResourceAccessImportID = errors.New("expected import ID in the format <resource_id>" + resourceAccessIDSeparator + "<group_id>")
	ErrResourceAccessNotFound        = errors.New("group does not have access to the resource")
	ErrResourceAccessNotGroupID      = errors.New("group_id must be the ID of a Group")
	ErrResourceAccessAlreadyExists   = errors.New("the Group already has access to the Resource")
	ErrResourceAccessGrantedInline   = errors.New("an access_group block on the twingate_resource already grants this Group access to this Resource. Grant it in one place only")
	ErrResourceAccessDuplicateGrant  = errors.New("more than one twingate_resource_access grants this Group access to this Resource. Grant it in one place only")
)

var (
	_ resource.Resource               = &resourceAccessResource{}
	_ resource.ResourceWithModifyPlan = &resourceAccessResource{}
)

func NewResourceAccessResource() resource.Resource {
	return &resourceAccessResource{}
}

type resourceAccessResource struct {
	client         *client.Client
	accessRegistry *providerdata.AccessRegistry
}

type resourceAccessModel struct {
	ID               types.String `tfsdk:"id"`
	ResourceID       types.String `tfsdk:"resource_id"`
	GroupID          types.String `tfsdk:"group_id"`
	SecurityPolicyID types.String `tfsdk:"security_policy_id"`
	AccessPolicy     types.Set    `tfsdk:"access_policy"`
}

func (r *resourceAccessResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = TwingateResourceAccess
}

func (r *resourceAccessResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	providerData, ok := req.ProviderData.(*providerdata.ProviderData)
	if !ok {
		return
	}

	r.client = providerData.Client
	r.accessRegistry = providerData.AccessRegistry
}

// ModifyPlan fails when the Resource is authoritative, or already grants this Group inline. Both grants
// write the same access, so whichever applies last wins and destroying either one
// revokes access the other still believes it owns.
//
// The check never reports a conflict that is not real: it fires only when the same
// pair is present on both sides of the same plan, and removing either side drops the
// pair from the plan. It can, however, miss one. Detection needs the Resource to be
// planned in the same run, which does not happen when the grant's resource_id comes
// from a data source, a variable or another module's output rather than from a
// twingate_resource in this configuration.
//
// It also suppresses `access_policy` drift when the config omits the block and state
// holds only the API default values, which is what an import leaves behind.
func (r *resourceAccessResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Nothing to check when the grant is being destroyed.
	if req.Plan.Raw.IsNull() {
		return
	}

	suppressAccessPolicyDefaultDrift(ctx, req, resp)

	var plan resourceAccessModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	if plan.ResourceID.IsUnknown() || plan.GroupID.IsUnknown() {
		return
	}

	if authoritative, known := r.accessRegistry.IsAuthoritative(plan.ResourceID.ValueString()); known && authoritative {
		resp.Diagnostics.AddAttributeError(
			path.Root(attr.ResourceID),
			"Resource is authoritative",
			fmt.Sprintf("Resource %s has is_authoritative set to true, so its own access_group blocks are the whole access list and every other Group is revoked on its next update, including the one granted here. Set is_authoritative = false on the Resource to grant access from outside it.",
				plan.ResourceID.ValueString()),
		)

		return
	}

	if !r.accessRegistry.DeclaredInline(plan.ResourceID.ValueString(), plan.GroupID.ValueString()) {
		return
	}

	resp.Diagnostics.AddAttributeError(
		path.Root(attr.GroupID),
		"Group is granted access twice",
		fmt.Sprintf("Group %s is granted access to Resource %s both by this twingate_resource_access and by an access_group block on the twingate_resource itself. Grant it in one place only: either remove that access_group block, or remove this resource.",
			plan.GroupID.ValueString(), plan.ResourceID.ValueString()),
	)
}

func (r *resourceAccessResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Grants a Group access to a Twingate Resource: a `twingate_resource`, `twingate_kubernetes_resource`, `twingate_postgresql_resource`, `twingate_ssh_resource` or `twingate_web_app_resource`. The Resource should set `is_authoritative = false` and must not also declare the same Group in its own `access_group` block.",
		Attributes: map[string]schema.Attribute{
			attr.ResourceID: schema.StringAttribute{
				Required:      true,
				Description:   "The ID of the Resource to grant access to. Changing it replaces the access.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attr.GroupID: schema.StringAttribute{
				Required:      true,
				Description:   "The ID of the Group that will have access to the Resource. Changing it replaces the access.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			attr.SecurityPolicyID: schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of a `twingate_security_policy` to apply to this access. Defaults to 'Null', which points to the `Default Policy` in the Admin console.",
				PlanModifiers: []planmodifier.String{
					customplanmodifier.UseNullStringWhenValueOmitted(),
				},
			},
			attr.ID: schema.StringAttribute{
				Computed:      true,
				Description:   "The ID of this access, in the format `<resource_id>" + resourceAccessIDSeparator + "<group_id>`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			attr.AccessPolicy: accessPolicyBlock(),
		},
	}
}

func (r *resourceAccessResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resourceID, groupID, found := strings.Cut(req.ID, resourceAccessIDSeparator)
	if !found || resourceID == "" || groupID == "" {
		resp.Diagnostics.AddError("failed to import state", ErrInvalidResourceAccessImportID.Error())

		return
	}

	res, err := r.client.ReadResource(ctx, resourceID)
	if err != nil {
		resp.Diagnostics.AddError("failed to import state", err.Error())

		return
	}

	group := findAccessGroup(res.GroupsAccess, groupID)
	if group == nil {
		resp.Diagnostics.AddError("failed to import state", ErrResourceAccessNotFound.Error())

		return
	}

	accessPolicy, diags := convertAccessPolicyToTerraformForImport(ctx, group.AccessPolicy)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &resourceAccessModel{
		ID:               types.StringValue(req.ID),
		ResourceID:       types.StringValue(resourceID),
		GroupID:          types.StringValue(groupID),
		SecurityPolicyID: types.StringPointerValue(group.SecurityPolicyID),
		AccessPolicy:     accessPolicy,
	})...)
}

func (r *resourceAccessResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceAccessModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = types.StringValue(plan.ResourceID.ValueString() + resourceAccessIDSeparator + plan.GroupID.ValueString())

	if err := validateGroupID(plan.GroupID.ValueString()); err != nil {
		addErr(&resp.Diagnostics, err, operationCreate, TwingateResourceAccess)

		return
	}

	// Claim before reading. Grants have no dependency on one another, so Terraform
	// applies them in parallel; without the claim two grants for the same pair can
	// both read the API before either writes, both see no access, and both succeed.
	if !r.accessRegistry.Claim(plan.ResourceID.ValueString(), plan.GroupID.ValueString()) {
		// The claim is shared with twingate_resource, which takes it for the Groups
		// of its access_group blocks; name whichever of the two holds it.
		conflict := ErrResourceAccessDuplicateGrant
		if r.accessRegistry.DeclaredInline(plan.ResourceID.ValueString(), plan.GroupID.ValueString()) {
			conflict = ErrResourceAccessGrantedInline
		}

		addErr(&resp.Diagnostics, fmt.Errorf("%w: %s", conflict, plan.ID.ValueString()),
			operationCreate, TwingateResourceAccess)

		return
	}

	if r.accessAlreadyExists(ctx, &plan, &resp.Diagnostics) {
		return
	}

	r.upsert(ctx, &plan, &resp.State, &resp.Diagnostics, operationCreate)
}

// accessAlreadyExists reports whether the Group can already reach the Resource, by
// an access_group block on the twingate_resource, another twingate_resource_access,
// or a grant made outside Terraform. The underlying mutation is idempotent, so
// without this check Create would silently adopt that access, overwrite its policies
// with this configuration's, and revoke it on destroy. The check is advisory: it
// cannot close the window between this read and the mutation that follows.
func (r *resourceAccessResource) accessAlreadyExists(ctx context.Context, plan *resourceAccessModel, diagnostics *diag.Diagnostics) bool {
	res, err := r.client.ReadResourceFromAPI(ctx, plan.ResourceID.ValueString())
	if err != nil {
		if errors.Is(err, client.ErrGraphqlResultIsEmpty) {
			return false
		}

		addErr(diagnostics, err, operationCreate, TwingateResourceAccess)

		return true
	}

	if findAccessGroup(res.GroupsAccess, plan.GroupID.ValueString()) == nil {
		return false
	}

	diagnostics.AddError(
		"failed to create "+TwingateResourceAccess,
		fmt.Sprintf("%s. Import it instead:\n\n  terraform import <address> %q",
			ErrResourceAccessAlreadyExists, plan.ID.ValueString()),
	)

	return true
}

func (r *resourceAccessResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceAccessModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	res, err := r.client.ReadResource(ctx, state.ResourceID.ValueString())

	r.helper(ctx, res, &state, &resp.State, &resp.Diagnostics, err, operationRead)
}

func (r *resourceAccessResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan resourceAccessModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	r.upsert(ctx, &plan, &resp.State, &resp.Diagnostics, operationUpdate)
}

func (r *resourceAccessResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceAccessModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.RemoveResourceAccess(ctx, state.ResourceID.ValueString(), []string{state.GroupID.ValueString()})
	addErr(&resp.Diagnostics, err, operationDelete, TwingateResourceAccess)
}

func (r *resourceAccessResource) upsert(ctx context.Context, plan *resourceAccessModel, respState *tfsdk.State, diagnostics *diag.Diagnostics, operation string) {
	input, err := convertResourceAccessInput(plan)
	if err != nil {
		addErr(diagnostics, err, operation, TwingateResourceAccess)

		return
	}

	if err := r.client.AddResourceAccess(ctx, plan.ResourceID.ValueString(), input); err != nil {
		addErr(diagnostics, err, operation, TwingateResourceAccess)

		return
	}

	// Record the grant before confirming it. The mutation has already happened, so if
	// the read below fails, returning without a state would leave Terraform with no
	// record of a grant that exists, and the next apply would refuse to create it
	// again and demand a manual import. Writing the plan first means a failed
	// confirmation marks the resource tainted and the next apply replaces it.
	diagnostics.Append(respState.Set(ctx, plan)...)

	if diagnostics.HasError() {
		return
	}

	// Read our own write back, bypassing the cache: a sibling grant on the same
	// Resource can otherwise leave a pre-mutation snapshot cached, and this read
	// would then miss the group and fail an apply that in fact succeeded.
	res, err := r.client.ReadResourceFromAPI(ctx, plan.ResourceID.ValueString())

	r.helper(ctx, res, plan, respState, diagnostics, err, operation)
}

// validateGroupID rejects anything that is not a Group ID before any request is
// made, so a malformed configuration costs no API calls.
func validateGroupID(groupID string) error {
	if name, err := globalIDType(groupID); err != nil || name != "Group" {
		return ErrResourceAccessNotGroupID
	}

	return nil
}

func convertResourceAccessInput(plan *resourceAccessModel) ([]client.AccessInput, error) {
	if err := validateGroupID(plan.GroupID.ValueString()); err != nil {
		return nil, err
	}

	accessPolicy, err := getAccessPolicyAttribute(plan.AccessPolicy)
	if err != nil {
		return nil, fmt.Errorf("failed to parse access_policy: %w", err)
	}

	return client.NewAccessInputs(nil, []model.AccessGroup{{
		GroupID:          plan.GroupID.ValueString(),
		SecurityPolicyID: getOptionalString(plan.SecurityPolicyID),
		AccessPolicy:     accessPolicy,
	}}), nil
}

func (r *resourceAccessResource) helper(ctx context.Context, res *model.Resource, state *resourceAccessModel, respState *tfsdk.State, diagnostics *diag.Diagnostics, err error, operation string) {
	var group *model.AccessGroup

	if err == nil {
		group = findAccessGroup(res.GroupsAccess, state.GroupID.ValueString())
		if group == nil {
			err = ErrResourceAccessNotFound
		}
	}

	if err != nil {
		if operation == operationRead && (errors.Is(err, client.ErrGraphqlResultIsEmpty) || errors.Is(err, ErrResourceAccessNotFound)) {
			respState.RemoveResource(ctx)

			return
		}

		addErr(diagnostics, err, operation, TwingateResourceAccess)

		return
	}

	referenceAccessPolicy, err := getAccessPolicyAttribute(state.AccessPolicy)
	if err != nil {
		diagnostics.AddAttributeError(path.Root(attr.AccessPolicy), "failed to parse access_policy attribute", err.Error())

		return
	}

	if state.SecurityPolicyID.ValueString() != "" {
		state.SecurityPolicyID = types.StringPointerValue(group.SecurityPolicyID)
	}

	accessPolicy, diags := convertAccessPolicyToTerraform(ctx, group.AccessPolicy, referenceAccessPolicy)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return
	}

	state.AccessPolicy = accessPolicy

	diagnostics.Append(respState.Set(ctx, state)...)
}

func findAccessGroup(groups []model.AccessGroup, groupID string) *model.AccessGroup {
	for i := range groups {
		if groups[i].GroupID == groupID {
			return &groups[i]
		}
	}

	return nil
}
