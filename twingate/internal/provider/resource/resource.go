package resource

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/customplanmodifier"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/customvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapdefault"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/provider/providerdata"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/utils"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	tfattr "github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

const (
	DefaultSecurityPolicyName       = "Default Policy"
	schemaVersion             int64 = 4
)

var (
	ErrPortsWithPolicyAllowAll            = errors.New(model.PolicyAllowAll + " policy does not allow specifying ports.")
	ErrPortsWithPolicyDenyAll             = errors.New(model.PolicyDenyAll + " policy does not allow specifying ports.")
	ErrPolicyRestrictedWithoutPorts       = errors.New(model.PolicyRestricted + " policy requires specifying ports.")
	ErrInvalidAttributeCombination        = errors.New("invalid attribute combination")
	ErrWildcardAddressWithEnabledShortcut = errors.New("Resources with a CIDR range or wildcard can't have the browser shortcut enabled.")
	ErrWrongGlobalID                      = errors.New("Unable to parse global ID")
	ErrBypassRoutingWithWildcardAddress   = errors.New("Bypass Resources cannot have a wildcard address")
	ErrBypassRoutingWithSecurityPolicy    = errors.New("Bypass Resources cannot have a security policy")
	ErrBypassRoutingWithPortRestriction   = errors.New("Bypass Resources cannot have port restrictions")
	ErrAuthoritativeAccessConflict        = errors.New("is_authoritative is true, so access_group must list every Group with access to the Resource, but some Groups have access and are not listed")
	ErrInlineAccessAlreadyGranted         = errors.New("a twingate_resource_access already grants this Group access to this Resource. Grant it in one place only")
)

// Ensure the implementation satisfies the desired interfaces.
var _ resource.Resource = &twingateResource{}

func NewResourceResource() resource.Resource {
	return &twingateResource{}
}

type twingateResource struct {
	client         *client.Client
	defaultTags    map[string]string
	accessRegistry *providerdata.AccessRegistry
}

type resourceModel struct {
	ID                       types.String `tfsdk:"id"`
	Name                     types.String `tfsdk:"name"`
	Address                  types.String `tfsdk:"address"`
	RemoteNetworkID          types.String `tfsdk:"remote_network_id"`
	IsAuthoritative          types.Bool   `tfsdk:"is_authoritative"`
	Protocols                types.Object `tfsdk:"protocols"`
	AccessPolicy             types.Set    `tfsdk:"access_policy"`
	GroupAccess              types.Set    `tfsdk:"access_group"`
	ServiceAccess            types.Set    `tfsdk:"access_service"`
	IsActive                 types.Bool   `tfsdk:"is_active"`
	IsVisible                types.Bool   `tfsdk:"is_visible"`
	IsBrowserShortcutEnabled types.Bool   `tfsdk:"is_browser_shortcut_enabled"`
	Alias                    types.String `tfsdk:"alias"`
	SecurityPolicyID         types.String `tfsdk:"security_policy_id"`
	RoutingMode              types.String `tfsdk:"routing_mode"`
	Tags                     types.Map    `tfsdk:"tags"`
	TagsAll                  types.Map    `tfsdk:"tags_all"`
}

func (r *twingateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = TwingateResource
}

func (r *twingateResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	providerData, ok := req.ProviderData.(*providerdata.ProviderData)
	if !ok {
		return
	}

	r.client = providerData.Client
	r.defaultTags = providerData.DefaultTags
	r.accessRegistry = providerData.AccessRegistry
}

func (r *twingateResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	planTagsAll(ctx, req, resp, r.defaultTags)

	// Suppress access_policy drift when the config omits the block and state holds only
	// the API default values (mode=MANUAL, approval_mode=MANUAL, no duration).
	// ModifyPlan runs after all attribute-level plan modifiers, so this override is final.
	suppressAccessPolicyDefaultDrift(ctx, req, resp)

	r.declareInlineAccess(ctx, req, resp)
}

// claimInlineAccess takes ownership of the Groups this Resource grants inline, so a
// twingate_resource_access applying in the same run cannot write the same grant. The
// plan-time check already rejects that overlap, but it needs this Resource planned
// first, which only a reference to its id guarantees. Claiming closes the gap when the
// grant's resource_id is a literal or a variable, at the cost of reporting the conflict
// during apply and on whichever of the two happens to write second.
func (r *twingateResource) claimInlineAccess(resourceID string, groups []model.AccessGroup) error {
	for _, access := range groups {
		if !r.accessRegistry.Claim(resourceID, access.GroupID) {
			return fmt.Errorf("%w: Group %s on Resource %s", ErrInlineAccessAlreadyGranted, access.GroupID, resourceID)
		}
	}

	return nil
}

// declareInlineAccess records what a twingate_resource_access planned afterwards needs
// to know about this Resource: every Group it grants through an access_group block, and
// whether it is authoritative, meaning those blocks are the whole access list and any
// other Group is revoked on the Resource's next update. Planning this Resource always
// precedes planning any grant that references its id, so both are recorded by the time
// the grant is planned.
func (r *twingateResource) declareInlineAccess(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Nothing to declare when the Resource is being destroyed.
	if req.Plan.Raw.IsNull() {
		return
	}

	var resourceID types.String

	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attr.ID), &resourceID)...)

	// On create the id is still unknown, so no grant can reference it yet.
	if resourceID.IsNull() || resourceID.IsUnknown() {
		return
	}

	var isAuthoritative types.Bool

	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attr.IsAuthoritative), &isAuthoritative)...)
	r.accessRegistry.DeclareAuthoritative(resourceID.ValueString(), convertAuthoritativeFlag(isAuthoritative))

	var groupAccess types.Set

	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attr.AccessGroup), &groupAccess)...)

	accessGroups, err := getGroupAccessAttribute(groupAccess)
	if err != nil {
		return
	}

	for _, access := range accessGroups {
		r.accessRegistry.DeclareInline(resourceID.ValueString(), access.GroupID)
	}
}

// suppressAccessPolicyDefaultDrift prevents spurious drift after import: Twingate always
// returns a default access_policy (mode=MANUAL, approval_mode=MANUAL), but if the user's
// config has no access_policy block we should treat those defaults as "unmanaged" and keep
// the plan equal to state so no change is shown or applied.
func suppressAccessPolicyDefaultDrift(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// Skip on create (no state yet) or destroy.
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}

	// Only act when the user has not configured access_policy.
	var configAccessPolicy types.Set
	req.Config.GetAttribute(ctx, path.Root(attr.AccessPolicy), &configAccessPolicy)

	if !configAccessPolicy.IsNull() && len(configAccessPolicy.Elements()) > 0 {
		return
	}

	// Get the state's access_policy value.
	var stateAccessPolicy types.Set
	req.State.GetAttribute(ctx, path.Root(attr.AccessPolicy), &stateAccessPolicy)

	if stateAccessPolicy.IsNull() || len(stateAccessPolicy.Elements()) == 0 {
		return
	}

	// Check that every element in state is a default value.
	for _, elem := range stateAccessPolicy.Elements() {
		obj, ok := elem.(types.Object)
		if !ok {
			return
		}

		attrs := obj.Attributes()

		mode, _ := attrs[attr.Mode].(types.String)
		approvalMode, _ := attrs[attr.ApprovalMode].(types.String)
		duration, _ := attrs[attr.Duration].(types.String)

		modeIsDefault := mode.IsNull() || mode.ValueString() == model.AccessPolicyModeManual
		approvalModeIsDefault := approvalMode.IsNull() || approvalMode.ValueString() == model.ApprovalModeManual
		durationIsDefault := duration.IsNull() || duration.ValueString() == ""

		if !modeIsDefault || !approvalModeIsDefault || !durationIsDefault {
			return
		}
	}

	// All state values are defaults and config has no access_policy — keep plan = state
	// so Terraform sees no diff and applies no change.
	resp.Plan.SetAttribute(ctx, path.Root(attr.AccessPolicy), stateAccessPolicy)
}

func (r *twingateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root(attr.ID), req, resp)

	res, err := r.client.ReadResource(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("failed to import state", err.Error())

		return
	}

	resp.State.SetAttribute(ctx, path.Root(attr.SecurityPolicyID), types.StringPointerValue(res.SecurityPolicyID))
	resp.State.SetAttribute(ctx, path.Root(attr.RoutingMode), types.StringPointerValue(res.RoutingMode))
	resp.State.SetAttribute(ctx, path.Root(attr.Alias), types.StringPointerValue(res.Alias))
	resp.State.SetAttribute(ctx, path.Root(attr.IsAuthoritative), types.BoolValue(true))

	accessPolicy, diags := convertAccessPolicyToTerraformForImport(ctx, res.AccessPolicy)
	resp.Diagnostics.Append(diags...)

	if resp.Diagnostics.HasError() {
		return
	}

	resp.State.SetAttribute(ctx, path.Root(attr.AccessPolicy), accessPolicy)

	if res.Protocols != nil {
		protocols, diags := convertProtocolsToTerraform(res.Protocols, nil)
		resp.Diagnostics.Append(diags...)

		if resp.Diagnostics.HasError() {
			return
		}

		resp.State.SetAttribute(ctx, path.Root(attr.Protocols), protocols)
	}

	if len(res.GroupsAccess) > 0 {
		accessGroup, diags := convertGroupsAccessToTerraformForImport(ctx, res.GroupsAccess)
		resp.Diagnostics.Append(diags...)

		if resp.Diagnostics.HasError() {
			return
		}

		resp.State.SetAttribute(ctx, path.Root(attr.AccessGroup), accessGroup)
	}

	if len(res.ServiceAccounts) > 0 {
		accessServiceAccount, diags := convertAccessServiceAccountsToTerraform(ctx, res.ServiceAccounts)
		resp.Diagnostics.Append(diags...)

		if resp.Diagnostics.HasError() {
			return
		}

		resp.State.SetAttribute(ctx, path.Root(attr.AccessService), accessServiceAccount)
	}

	setImportedTags(ctx, &resp.State, res.Tags, r.defaultTags)
}

//nolint:funlen
func (r *twingateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:     schemaVersion,
		Description: "Resources in Twingate represent servers on the private network that clients can connect to. Resources can be defined by IP, CIDR range, FQDN, or DNS zone. For more information, see the Twingate [documentation](https://docs.twingate.com/docs/resources-and-access-nodes).",
		Attributes: map[string]schema.Attribute{
			attr.Name: schema.StringAttribute{
				Required:    true,
				Description: "The name of the Resource",
			},
			attr.Address: schema.StringAttribute{
				Required:    true,
				Description: "The Resource's IP/CIDR or FQDN/DNS zone",
			},
			attr.RemoteNetworkID: schema.StringAttribute{
				Required:    true,
				Description: "Remote Network ID where the Resource lives",
			},
			// optional
			attr.IsActive: schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Set the resource as active or inactive. Default is `true`.",
				Default:     booldefault.StaticBool(true),
			},
			attr.IsAuthoritative: schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Determines whether assignments in the access block will override any existing assignments. Default is `true`. If set to `false`, assignments made outside of Terraform will be ignored.",
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Default:       booldefault.StaticBool(true),
			},
			attr.Alias: schema.StringAttribute{
				Optional:      true,
				Description:   "Set a DNS alias address for the Resource. Must be a DNS-valid name string.",
				PlanModifiers: []planmodifier.String{customplanmodifier.CaseInsensitiveDiff()},
			},
			attr.Protocols: protocols(),
			attr.Tags: schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Description: "A map of key-value pair tags to set on this resource.",
				Default:     mapdefault.StaticValue(types.MapNull(types.StringType)),
			},
			attr.TagsAll: tagsAllAttribute(),
			// computed
			attr.SecurityPolicyID: schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The ID of a `twingate_security_policy` to set as this Resource's Security Policy. Default is 'Null' which points to `Default Policy` on Admin console.",
				PlanModifiers: []planmodifier.String{
					customplanmodifier.UseNullStringWhenValueOmitted(),
				},
			},
			attr.IsVisible: schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				Description:   "Controls whether this Resource will be visible in the main Resource list in the Twingate Client. Default is `true`.",
				Default:       booldefault.StaticBool(true),
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			attr.IsBrowserShortcutEnabled: schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Controls whether an \"Open in Browser\" shortcut will be shown for this Resource in the Twingate Client. Default is `false`.",
				Default:     booldefault.StaticBool(false),
			},
			attr.RoutingMode: schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "Controls whether traffic to this Resource is routed through Twingate or bypassed. Valid values are `" + model.RoutingModeThroughTwingate + "` (default) and `" + model.RoutingModeBypassTwingate + "`. `" + model.RoutingModeBypassTwingate + "` requires a Resource with no security policy, a non-wildcard address and cannot have port restrictions.",
				Default:     stringdefault.StaticString(model.RoutingModeThroughTwingate),
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.String{
					stringvalidator.OneOf(model.RoutingModes...),
				},
			},
			attr.ID: schema.StringAttribute{
				Computed:      true,
				Description:   "Autogenerated ID of the Resource, encoded in base64",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},

		Blocks: map[string]schema.Block{
			attr.AccessGroup:   groupAccessBlock(),
			attr.AccessService: serviceAccessBlock(),
			attr.AccessPolicy:  accessPolicyBlock(),
		},
	}
}

func (r *twingateResource) UpgradeState(ctx context.Context) map[int64]resource.StateUpgrader {
	return map[int64]resource.StateUpgrader{
		// State upgrade implementation from schema v0 to latest
		0: upgradeResourceStateV0(),
		// State upgrade implementation from schema v1 to latest
		1: upgradeResourceStateV1(),
		// State upgrade implementation from schema v2 to latest
		2: upgradeResourceStateV2(),
		// State upgrade implementation from schema v3 to latest
		3: upgradeResourceStateV3(),
	}
}

func protocols(optionalDeprecationMessage ...string) schema.SingleNestedAttribute {
	var deprecationMessage string
	if len(optionalDeprecationMessage) > 0 {
		deprecationMessage = optionalDeprecationMessage[0]
	}

	return schema.SingleNestedAttribute{
		Optional:           true,
		Computed:           true,
		Default:            objectdefault.StaticValue(defaultProtocolsObject()),
		DeprecationMessage: deprecationMessage,
		Attributes: map[string]schema.Attribute{
			attr.AllowIcmp: schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether to allow ICMP (ping) traffic",
			},

			attr.UDP: protocol(),
			attr.TCP: protocol(),
		},
		Description: "Restrict access to certain protocols and ports. By default or when this argument is not defined, there is no restriction, and all protocols and ports are allowed.",
	}
}

func protocol() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional: true,
		Computed: true,
		Default:  objectdefault.StaticValue(defaultProtocolObject()),
		Attributes: map[string]schema.Attribute{
			attr.Policy: schema.StringAttribute{
				Optional: true,
				Computed: true,
				Validators: []validator.String{
					stringvalidator.OneOf(model.Policies...),
				},
				Default:     stringdefault.StaticString(model.PolicyAllowAll),
				Description: fmt.Sprintf("Whether to allow or deny all ports, or restrict protocol access within certain port ranges: Can be `%s` (only listed ports are allowed), `%s`, or `%s`", model.PolicyRestricted, model.PolicyAllowAll, model.PolicyDenyAll),
			},
			attr.Ports: schema.SetAttribute{
				Optional:    true,
				Computed:    true,
				ElementType: types.StringType,
				Description: "List of port ranges between 1 and 65535 inclusive, in the format `100-200` for a range, or `8080` for a single port",
				PlanModifiers: []planmodifier.Set{
					PortsDiff(),
				},
				Default: setdefault.StaticValue(defaultEmptyPorts()),
			},
		},
	}
}

func groupAccessBlock() schema.SetNestedBlock {
	return schema.SetNestedBlock{
		Validators: []validator.Set{
			setvalidator.SizeAtLeast(1),
		},
		Description: "Restrict access to certain group",
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				attr.GroupID: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: "Group ID that will have permission to access the Resource.",
					Validators: []validator.String{
						stringvalidator.RegexMatches(regexp.MustCompile(`\w+`), "Group ID can't be empty"),
					},
				},
				attr.SecurityPolicyID: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: "The ID of a `twingate_security_policy` to use as the access policy for the group IDs in the access block. Default is 'Null' which points to `Default Policy` on Admin console.",
					Validators: []validator.String{
						stringvalidator.AlsoRequires(path.MatchRelative().AtParent().AtName(attr.GroupID)),
					},
					PlanModifiers: []planmodifier.String{
						customplanmodifier.UseNullStringWhenValueOmitted(),
					},
				},
			},
			Blocks: map[string]schema.Block{
				attr.AccessPolicy: accessPolicyBlock(),
			},
		},
	}
}

func serviceAccessBlock() schema.SetNestedBlock {
	return schema.SetNestedBlock{
		Validators: []validator.Set{
			setvalidator.SizeAtLeast(1),
		},
		Description: "Restrict access to certain service account",
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				attr.ServiceAccountID: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: "The ID of the service account that should have access to this Resource.",
					Validators: []validator.String{
						stringvalidator.RegexMatches(regexp.MustCompile(`\w+`), "ServiceAccount ID can't be empty"),
					},
				},
			},
		},
	}
}

func accessPolicyBlock() schema.SetNestedBlock {
	return schema.SetNestedBlock{
		Validators: []validator.Set{
			setvalidator.SizeAtMost(1),
		},
		Description: "Restrict access according to JIT access policy",
		NestedObject: schema.NestedBlockObject{
			Attributes: map[string]schema.Attribute{
				attr.Mode: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: fmt.Sprintf("This will set the access_policy mode for the policy. The valid values are `%s`, `%s` and `%s`.", model.AccessPolicyModeManual, model.AccessPolicyModeAutoLock, model.AccessPolicyModeAccessRequest),
					PlanModifiers: []planmodifier.String{
						customplanmodifier.UseNullStringWhenValueOmitted(),
					},
					Validators: []validator.String{
						stringvalidator.OneOf(model.AccessPolicyModeManual, model.AccessPolicyModeAutoLock, model.AccessPolicyModeAccessRequest),
					},
				},

				attr.Duration: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: "This will set the access duration for the policy. Duration must be between 1 hour and 365 days. Examples of valid values include `1h` and `2d`.",
					PlanModifiers: []planmodifier.String{
						customplanmodifier.UseNullStringWhenValueOmitted(),
						customplanmodifier.Duration(),
					},
					Validators: []validator.String{
						customvalidator.Duration(),
					},
				},

				attr.ApprovalMode: schema.StringAttribute{
					Optional:    true,
					Computed:    true,
					Description: fmt.Sprintf("This will set the approval model for the policy. The valid values are `%s` and `%s`.", model.ApprovalModeAutomatic, model.ApprovalModeManual),
					PlanModifiers: []planmodifier.String{
						customplanmodifier.UseNullStringWhenValueOmitted(),
					},
					Validators: []validator.String{
						stringvalidator.OneOf(model.ApprovalModeAutomatic, model.ApprovalModeManual),
					},
				},
			},
		},
	}
}

func PortsDiff() planmodifier.Set {
	return portsDiff{}
}

type portsDiff struct{}

// Description returns a human-readable description of the plan modifier.
func (m portsDiff) Description(_ context.Context) string {
	return "Handles ports difference."
}

// MarkdownDescription returns a markdown description of the plan modifier.
func (m portsDiff) MarkdownDescription(_ context.Context) string {
	return "Handles ports difference."
}

// PlanModifySet implements the plan modification logic.
func (m portsDiff) PlanModifySet(_ context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.StateValue.IsNull() {
		return
	}

	if equalPorts(req.StateValue, req.PlanValue) {
		resp.PlanValue = req.StateValue
	}
}

func equalPorts(one, another types.Set) bool {
	oldPortsRange, err := convertPorts(one)
	if err != nil {
		return false
	}

	newPortsRange, err := convertPorts(another)
	if err != nil {
		return false
	}

	return portRangeEqual(oldPortsRange, newPortsRange)
}

func portRangeEqual(one, another []*model.PortRange) bool {
	oneMap := convertPortsRangeToMap(one)
	anotherMap := convertPortsRangeToMap(another)

	return reflect.DeepEqual(oneMap, anotherMap)
}

func convertPorts(list types.Set) ([]*model.PortRange, error) {
	items := list.Elements()

	var ports = make([]*model.PortRange, 0, len(items))

	for _, port := range items {
		portRange, err := model.NewPortRange(port.(types.String).ValueString())
		if err != nil {
			return nil, err //nolint:wrapcheck
		}

		ports = append(ports, portRange)
	}

	return ports, nil
}

func convertPortsRangeToMap(portsRange []*model.PortRange) map[int]struct{} {
	out := make(map[int]struct{})

	for _, port := range portsRange {
		if port.Start == port.End {
			out[port.Start] = struct{}{}

			continue
		}

		for i := port.Start; i <= port.End; i++ {
			out[i] = struct{}{}
		}
	}

	return out
}

func (r *twingateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan resourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	input, err := convertResource(&plan)
	if err != nil {
		addErr(&resp.Diagnostics, err, operationCreate, TwingateResource)

		return
	}

	resource, err := r.client.CreateResource(ctx, input)
	if err != nil {
		addErr(&resp.Diagnostics, err, operationCreate, TwingateResource)

		return
	}

	// The id is only known now, so this claim cannot be contested: a grant referencing
	// it could not have run first. It is taken so that a grant applying later in this
	// run finds the Group already owned.
	if err := r.claimInlineAccess(resource.ID, resource.GroupsAccess); err != nil {
		addErr(&resp.Diagnostics, err, operationCreate, TwingateResource)

		return
	}

	if err = r.client.AddResourceAccess(ctx, resource.ID, convertResourceAccess(resource.ServiceAccounts, resource.GroupsAccess)); err != nil {
		addErr(&resp.Diagnostics, err, operationCreate, TwingateResource)

		return
	}

	if !input.IsActive {
		if err := r.client.UpdateResourceActiveState(ctx, &model.Resource{
			ID:       resource.ID,
			IsActive: false,
		}); err != nil {
			addErr(&resp.Diagnostics, err, operationCreate, TwingateResource)

			return
		}

		resource.IsActive = false
	}

	r.helper(ctx, resource, &plan, &plan, &resp.State, &resp.Diagnostics, err, operationCreate)
}

func convertResourceAccess(serviceAccounts []string, groupsAccess []model.AccessGroup) []client.AccessInput {
	access := make([]client.AccessInput, 0, len(serviceAccounts)+len(groupsAccess))
	for _, account := range serviceAccounts {
		access = append(access, client.AccessInput{PrincipalID: account})
	}

	for _, group := range groupsAccess {
		access = append(access, client.AccessInput{
			PrincipalID:      group.GroupID,
			SecurityPolicyID: group.SecurityPolicyID,
			ApprovalMode:     client.NewGroupAccessApprovalMode(group.AccessPolicy),
			AccessPolicy:     client.NewAccessPolicyInput(group.AccessPolicy),
		})
	}

	return access
}

func getGroupAccessAttribute(list types.Set) ([]model.AccessGroup, error) {
	if list.IsNull() || list.IsUnknown() || len(list.Elements()) == 0 {
		return nil, nil
	}

	access := make([]model.AccessGroup, 0, len(list.Elements()))

	for _, item := range list.Elements() {
		obj := item.(types.Object)
		if obj.IsNull() || obj.IsUnknown() {
			continue
		}

		groupVal := obj.Attributes()[attr.GroupID]
		accessGroup := model.AccessGroup{
			GroupID: groupVal.(types.String).ValueString(),
		}

		securityPolicyVal := obj.Attributes()[attr.SecurityPolicyID]
		if securityPolicyVal != nil && !securityPolicyVal.IsNull() && !securityPolicyVal.IsUnknown() {
			accessGroup.SecurityPolicyID = securityPolicyVal.(types.String).ValueStringPointer()
		}

		var (
			err          error
			accessPolicy *model.AccessPolicy
		)

		accessPolicyVal := obj.Attributes()[attr.AccessPolicy]
		if accessPolicyVal != nil && !accessPolicyVal.IsNull() && !accessPolicyVal.IsUnknown() {
			accessPolicyRaw, ok := accessPolicyVal.(types.Set)
			if ok {
				accessPolicy, err = getAccessPolicyAttribute(accessPolicyRaw)
				if err != nil {
					return nil, fmt.Errorf("error parsing access_policy: %w", err)
				}
			}
		}

		accessGroup.AccessPolicy = accessPolicy

		access = append(access, accessGroup)
	}

	return access, nil
}

func getAccessPolicyAttribute(list types.Set) (*model.AccessPolicy, error) {
	if list.IsNull() || list.IsUnknown() || len(list.Elements()) == 0 {
		return nil, nil //nolint:nilnil
	}

	obj := list.Elements()[0].(types.Object)
	if obj.IsNull() || obj.IsUnknown() {
		return nil, nil //nolint:nilnil
	}

	access := &model.AccessPolicy{}

	modeVal := obj.Attributes()[attr.Mode]
	if modeVal != nil && !modeVal.IsNull() && !modeVal.IsUnknown() {
		access.Mode = modeVal.(types.String).ValueStringPointer()
	}

	durationVal := obj.Attributes()[attr.Duration]
	if durationVal != nil && !durationVal.IsNull() && !durationVal.IsUnknown() {
		access.Duration = durationVal.(types.String).ValueStringPointer()
	}

	approvalModeVal := obj.Attributes()[attr.ApprovalMode]
	if approvalModeVal != nil && !approvalModeVal.IsNull() && !approvalModeVal.IsUnknown() {
		access.ApprovalMode = approvalModeVal.(types.String).ValueStringPointer()
	}

	if err := access.Validate(); err != nil {
		return nil, err //nolint:wrapcheck
	}

	return access, nil
}

func getServiceAccountAccessAttribute(list types.Set) []string {
	if list.IsNull() || list.IsUnknown() || len(list.Elements()) == 0 {
		return nil
	}

	serviceAccountIDs := make([]string, 0, len(list.Elements()))

	for _, item := range list.Elements() {
		obj := item.(types.Object)
		if obj.IsNull() || obj.IsUnknown() {
			continue
		}

		val := obj.Attributes()[attr.ServiceAccountID]
		if val == nil || val.IsNull() || val.IsUnknown() {
			continue
		}

		serviceAccountIDs = append(serviceAccountIDs, val.(types.String).ValueString())
	}

	return serviceAccountIDs
}

func convertResource(plan *resourceModel) (*model.Resource, error) {
	protocols, err := convertProtocols(&plan.Protocols)
	if err != nil {
		return nil, err
	}

	accessGroups, err := getGroupAccessAttribute(plan.GroupAccess)
	if err != nil {
		return nil, fmt.Errorf("failed to parse access_group: %w", err)
	}

	serviceAccountIDs := getServiceAccountAccessAttribute(plan.ServiceAccess)

	for _, access := range accessGroups {
		if access.SecurityPolicyID == nil &&
			(access.AccessPolicy == nil || access.AccessPolicy.Duration == nil) &&
			len(strings.TrimSpace(access.GroupID)) == 0 {
			return nil, ErrInvalidAttributeCombination
		}

		if err := checkGlobalID(access.GroupID); err != nil {
			return nil, err
		}
	}

	for _, id := range serviceAccountIDs {
		if err := checkGlobalID(id); err != nil {
			return nil, err
		}
	}

	isBrowserShortcutEnabled := getOptionalBool(plan.IsBrowserShortcutEnabled)

	if err := validateResourceConstraints(plan, accessGroups, protocols, isBrowserShortcutEnabled); err != nil {
		return nil, err
	}

	accessPolicy, err := getAccessPolicyAttribute(plan.AccessPolicy)
	if err != nil {
		return nil, fmt.Errorf("failed to parse access_policy: %w", err)
	}

	return &model.Resource{
		Name:                     plan.Name.ValueString(),
		RemoteNetworkID:          plan.RemoteNetworkID.ValueString(),
		Address:                  plan.Address.ValueString(),
		Protocols:                protocols,
		AccessPolicy:             accessPolicy,
		GroupsAccess:             accessGroups,
		ServiceAccounts:          serviceAccountIDs,
		IsActive:                 plan.IsActive.ValueBool(),
		IsAuthoritative:          convertAuthoritativeFlag(plan.IsAuthoritative),
		Alias:                    getOptionalString(plan.Alias),
		IsVisible:                getOptionalBool(plan.IsVisible),
		IsBrowserShortcutEnabled: isBrowserShortcutEnabled,
		SecurityPolicyID:         plan.SecurityPolicyID.ValueStringPointer(),
		RoutingMode:              plan.RoutingMode.ValueStringPointer(),
		Tags:                     getKeyValueMap(plan.TagsAll),
	}, nil
}

func getKeyValueMap(typesMap types.Map) map[string]string {
	if typesMap.IsNull() || typesMap.IsUnknown() || len(typesMap.Elements()) == 0 {
		return nil
	}

	keyValueMap := make(map[string]string, len(typesMap.Elements()))

	for key, val := range typesMap.Elements() {
		keyValueMap[key] = val.(types.String).ValueString()
	}

	return keyValueMap
}

func checkGlobalID(val string) error {
	name, err := globalIDType(val)
	if err != nil {
		return err
	}

	if name != "Group" && name != "ServiceAccount" {
		return ErrWrongGlobalID
	}

	return nil
}

func globalIDType(val string) (string, error) {
	const expectedTokens = 2

	data, err := base64.StdEncoding.DecodeString(val)
	if err != nil {
		return "", ErrWrongGlobalID
	}

	tokens := strings.Split(string(data), ":")
	if len(tokens) != expectedTokens {
		return "", ErrWrongGlobalID
	}

	return tokens[0], nil
}

func getOptionalBool(val types.Bool) *bool {
	if !val.IsUnknown() {
		return val.ValueBoolPointer()
	}

	return nil
}

func getOptionalString(val types.String) *string {
	if !val.IsUnknown() && !val.IsNull() {
		return val.ValueStringPointer()
	}

	return nil
}

func convertIDs(list types.Set) []string {
	return utils.Map(list.Elements(), func(item tfattr.Value) string {
		return item.(types.String).ValueString()
	})
}

func equalProtocolsState(objA, objB *types.Object) bool {
	if objA.IsNull() != objB.IsNull() || objA.IsUnknown() != objB.IsUnknown() {
		return false
	}

	protocolsA, err := convertProtocols(objA)
	if err != nil {
		return false
	}

	protocolsB, err := convertProtocols(objB)
	if err != nil {
		return false
	}

	return equalProtocols(protocolsA, protocolsB)
}

func equalProtocols(one, another *model.Protocols) bool {
	return one.AllowIcmp == another.AllowIcmp && equalProtocol(one.TCP, another.TCP) && equalProtocol(one.UDP, another.UDP)
}

func equalProtocol(one, another *model.Protocol) bool {
	return one.Policy == another.Policy && portRangeEqual(one.Ports, another.Ports)
}

func convertProtocols(protocols *types.Object) (*model.Protocols, error) {
	if protocols == nil || protocols.IsNull() || protocols.IsUnknown() {
		return model.DefaultProtocols(), nil
	}

	udp, err := convertProtocol(protocols.Attributes()[attr.UDP])
	if err != nil {
		return nil, err
	}

	tcp, err := convertProtocol(protocols.Attributes()[attr.TCP])
	if err != nil {
		return nil, err
	}

	return &model.Protocols{
		AllowIcmp: protocols.Attributes()[attr.AllowIcmp].(types.Bool).ValueBool(),
		UDP:       udp,
		TCP:       tcp,
	}, nil
}

func convertProtocol(protocol tfattr.Value) (*model.Protocol, error) {
	obj := convertProtocolObj(protocol)
	if obj.IsNull() {
		return nil, nil //nolint:nilnil
	}

	ports, err := decodePorts(obj)
	if err != nil {
		return nil, err
	}

	policy := obj.Attributes()[attr.Policy].(types.String).ValueString()
	if err := isValidPolicy(policy, ports); err != nil {
		return nil, err
	}

	if policy == model.PolicyDenyAll {
		policy = model.PolicyRestricted
	}

	return model.NewProtocol(policy, ports), nil
}

func convertProtocolObj(protocol tfattr.Value) types.Object {
	if protocol == nil || protocol.IsNull() {
		return types.ObjectNull(nil)
	}

	obj, ok := protocol.(types.Object)
	if !ok || obj.IsNull() {
		return types.ObjectNull(nil)
	}

	return obj
}

func decodePorts(obj types.Object) ([]*model.PortRange, error) {
	portsVal := obj.Attributes()[attr.Ports]
	if portsVal == nil || portsVal.IsNull() {
		return nil, nil
	}

	portsList, ok := portsVal.(types.Set)
	if !ok {
		return nil, nil
	}

	return convertPorts(portsList)
}

func isValidPolicy(policy string, ports []*model.PortRange) error {
	switch policy {
	case model.PolicyAllowAll:
		if len(ports) > 0 {
			return ErrPortsWithPolicyAllowAll
		}

	case model.PolicyDenyAll:
		if len(ports) > 0 {
			return ErrPortsWithPolicyDenyAll
		}

	case model.PolicyRestricted:
		if len(ports) == 0 {
			return ErrPolicyRestrictedWithoutPorts
		}
	}

	return nil
}

func (r *twingateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state resourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	resource, err := r.client.ReadResource(ctx, state.ID.ValueString())
	if resource != nil {
		resource.IsAuthoritative = convertAuthoritativeFlag(state.IsAuthoritative)

		if resource.SecurityPolicyID == nil && !state.SecurityPolicyID.IsNull() && state.SecurityPolicyID.ValueString() == "" {
			emptyString := ""
			resource.SecurityPolicyID = &emptyString
		}
	}

	r.helper(ctx, resource, &state, &state, &resp.State, &resp.Diagnostics, err, operationRead)
}

func (r *twingateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state resourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	input, err := convertResource(&plan)
	if err != nil {
		addErr(&resp.Diagnostics, err, operationUpdate, TwingateResource)

		return
	}

	if err := r.claimInlineAccess(plan.ID.ValueString(), input.GroupsAccess); err != nil {
		addErr(&resp.Diagnostics, err, operationUpdate, TwingateResource)

		return
	}

	planSecurityPolicy := input.SecurityPolicyID
	input.ID = state.ID.ValueString()

	if !plan.GroupAccess.Equal(state.GroupAccess) || !plan.ServiceAccess.Equal(state.ServiceAccess) {
		if err := r.updateResourceAccess(ctx, &plan, &state, input); err != nil {
			addErr(&resp.Diagnostics, err, operationUpdate, TwingateResource)

			return
		}
	}

	var resource *model.Resource

	if isResourceChanged(&plan, &state) {
		resource, err = r.client.UpdateResource(ctx, input)
	} else {
		resource, err = r.client.ReadResource(ctx, input.ID)
	}

	if resource != nil {
		resource.IsAuthoritative = input.IsAuthoritative

		if resource.SecurityPolicyID == nil && planSecurityPolicy != nil && *planSecurityPolicy == "" {
			resource.SecurityPolicyID = planSecurityPolicy
		}
	}

	r.helper(ctx, resource, &state, &plan, &resp.State, &resp.Diagnostics, err, operationUpdate)
}

func isResourceChanged(plan, state *resourceModel) bool {
	return !plan.RemoteNetworkID.Equal(state.RemoteNetworkID) ||
		!plan.Name.Equal(state.Name) ||
		!plan.Address.Equal(state.Address) ||
		!equalProtocolsState(&plan.Protocols, &state.Protocols) ||
		!plan.IsActive.Equal(state.IsActive) ||
		!plan.IsVisible.Equal(state.IsVisible) ||
		!plan.IsBrowserShortcutEnabled.Equal(state.IsBrowserShortcutEnabled) ||
		!plan.Alias.Equal(state.Alias) ||
		!plan.SecurityPolicyID.Equal(state.SecurityPolicyID) ||
		!plan.RoutingMode.Equal(state.RoutingMode) ||
		!plan.Tags.Equal(state.Tags) || !plan.TagsAll.Equal(state.TagsAll) ||
		!plan.AccessPolicy.Equal(state.AccessPolicy)
}

func (r *twingateResource) updateResourceAccess(ctx context.Context, plan, state *resourceModel, input *model.Resource) error {
	idsToDelete, serviceAccountsToAdd, groupsToAdd, err := r.getChangedAccessIDs(ctx, plan, state, input)
	if err != nil {
		return fmt.Errorf("failed to update resource access: %w", err)
	}

	if err := r.client.RemoveResourceAccess(ctx, input.ID, idsToDelete); err != nil {
		return fmt.Errorf("failed to update resource access: %w", err)
	}

	if err := r.client.AddResourceAccess(ctx, input.ID, convertResourceAccess(serviceAccountsToAdd, groupsToAdd)); err != nil {
		return fmt.Errorf("failed to update resource access: %w", err)
	}

	return nil
}

func (r *twingateResource) getChangedAccessIDs(ctx context.Context, plan, state *resourceModel, resource *model.Resource) ([]string, []string, []model.AccessGroup, error) {
	remote, err := r.client.ReadResource(ctx, resource.ID)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("failed to get changedIDs: %w", err)
	}

	var (
		oldServiceAccounts []string
		oldGroups          []model.AccessGroup
	)

	if resource.IsAuthoritative {
		oldGroups, oldServiceAccounts = remote.GroupsAccess, remote.ServiceAccounts
	} else {
		oldGroups, err = getOldIDsNonAuthoritativeGroupAccess(plan, state)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to parse access_group: %w", err)
		}

		oldServiceAccounts = getOldIDsNonAuthoritativeServiceAccountAccess(plan, state)
	}

	// ids to delete
	groupsToDelete := setDifferenceGroups(oldGroups, resource.GroupsAccess)
	serviceAccountsToDelete := setDifference(oldServiceAccounts, resource.ServiceAccounts)

	// ids to add
	groupsToAdd := setDifferenceGroupAccess(resource.GroupsAccess, remote.GroupsAccess)
	serviceAccountsToAdd := setDifference(resource.ServiceAccounts, remote.ServiceAccounts)

	return append(groupsToDelete, serviceAccountsToDelete...), serviceAccountsToAdd, groupsToAdd, nil
}

func getOldIDsNonAuthoritativeServiceAccountAccess(plan, state *resourceModel) []string {
	if !plan.ServiceAccess.Equal(state.ServiceAccess) {
		return getServiceAccountAccessAttribute(state.ServiceAccess)
	}

	return nil
}

func getOldIDsNonAuthoritativeGroupAccess(plan, state *resourceModel) ([]model.AccessGroup, error) {
	if !plan.GroupAccess.Equal(state.GroupAccess) {
		return getGroupAccessAttribute(state.GroupAccess)
	}

	return nil, nil
}

func (r *twingateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state resourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteResource(ctx, state.ID.ValueString())
	addErr(&resp.Diagnostics, err, operationDelete, TwingateResource)
}

func (r *twingateResource) helper(ctx context.Context, resource *model.Resource, state, reference *resourceModel, respState *tfsdk.State, diagnostics *diag.Diagnostics, err error, operation string) {
	if err != nil {
		if errors.Is(err, client.ErrGraphqlResultIsEmpty) {
			// clear state
			respState.RemoveResource(ctx)

			return
		}

		addErr(diagnostics, err, operation, TwingateResource)

		return
	}

	if resource.Protocols == nil {
		resource.Protocols = model.DefaultProtocols()
	}

	if !resource.IsAuthoritative {
		refGroupAccess, err := getGroupAccessAttribute(reference.GroupAccess)
		if err != nil {
			addErr(diagnostics, fmt.Errorf("failed to parse access_group: %w", err), operation, TwingateResource)

			return
		}

		resource.GroupsAccess = setIntersectionGroupAccess(refGroupAccess, resource.GroupsAccess)
		resource.ServiceAccounts = setIntersection(getServiceAccountAccessAttribute(reference.ServiceAccess), resource.ServiceAccounts)

		serviceAccessIDs := utils.MakeLookupMap(getServiceAccountAccessAttribute(reference.ServiceAccess))

		var filteredServiceAccess []string

		for _, serviceAccessID := range resource.ServiceAccounts {
			if serviceAccessIDs[serviceAccessID] {
				filteredServiceAccess = append(filteredServiceAccess, serviceAccessID)
			}
		}

		resource.ServiceAccounts = filteredServiceAccess
	}

	if resource.IsAuthoritative && operation != operationRead {
		if err := checkAuthoritativeAccessConflict(reference, resource); err != nil {
			addErr(diagnostics, err, operation, TwingateResource)

			return
		}
	}

	setState(ctx, state, reference, resource, diagnostics)

	if diagnostics.HasError() {
		return
	}

	// Set refreshed state
	diagnostics.Append(respState.Set(ctx, state)...)
}

// checkAuthoritativeAccessConflict reports Groups the API returned that the
// configuration does not list. With is_authoritative = true the access_group blocks
// are the whole access list, so an extra Group means something else granted it: a
// twingate_resource_access resource pointing at this Resource, or a change made
// outside Terraform. Writing it into state would make the new state disagree with the
// plan, which the framework reports as "Provider produced inconsistent result after
// apply" and blames on the provider, so fail here with the actual cause instead.
func checkAuthoritativeAccessConflict(reference *resourceModel, resource *model.Resource) error {
	configured, err := getGroupAccessAttribute(reference.GroupAccess)
	if err != nil {
		return fmt.Errorf("failed to parse access_group: %w", err)
	}

	listed := make(map[string]bool, len(configured))

	for _, access := range configured {
		listed[access.GroupID] = true
	}

	var unlisted []string

	for _, access := range resource.GroupsAccess {
		if !listed[access.GroupID] {
			unlisted = append(unlisted, access.GroupID)
		}
	}

	if len(unlisted) == 0 {
		return nil
	}

	return fmt.Errorf("%w. Resource %q (%s) does not list these Groups: %s. If a twingate_resource_access resource grants them, set is_authoritative = false on this Resource",
		ErrAuthoritativeAccessConflict, resource.Name, resource.ID, strings.Join(unlisted, ", "))
}

func setState(ctx context.Context, state, reference *resourceModel, resource *model.Resource, diagnostics *diag.Diagnostics) {
	state.ID = types.StringValue(resource.ID)
	state.Name = types.StringValue(resource.Name)
	state.RemoteNetworkID = types.StringValue(resource.RemoteNetworkID)
	state.Address = types.StringValue(resource.Address)
	state.IsActive = types.BoolValue(resource.IsActive)
	state.IsAuthoritative = types.BoolValue(resource.IsAuthoritative)
	state.SecurityPolicyID = types.StringPointerValue(resource.SecurityPolicyID)
	state.Alias = types.StringPointerValue(resource.Alias)
	state.RoutingMode = types.StringPointerValue(resource.RoutingMode)

	if !state.IsVisible.IsNull() || !reference.IsVisible.IsUnknown() {
		state.IsVisible = types.BoolPointerValue(resource.IsVisible)
	}

	if !state.IsBrowserShortcutEnabled.IsNull() || !reference.IsBrowserShortcutEnabled.IsUnknown() {
		state.IsBrowserShortcutEnabled = types.BoolPointerValue(resource.IsBrowserShortcutEnabled)
	}

	if !state.Protocols.IsNull() || !reference.Protocols.IsUnknown() {
		protocols, diags := convertProtocolsToTerraform(resource.Protocols, &reference.Protocols)
		diagnostics.Append(diags...)

		if diagnostics.HasError() {
			return
		}

		if !equalProtocolsState(&state.Protocols, &protocols) {
			state.Protocols = protocols
		}
	}

	referenceAccessPolicy, err := getAccessPolicyAttribute(reference.AccessPolicy)
	if err != nil {
		diagnostics.AddAttributeError(
			path.Root(attr.AccessPolicy),
			"failed to parse access_policy attribute",
			err.Error(),
		)

		return
	}

	accessPolicy, diags := convertAccessPolicyToTerraform(ctx, resource.AccessPolicy, referenceAccessPolicy)
	state.AccessPolicy = accessPolicy

	diagnostics.Append(diags...)

	groupAccess, diags := convertGroupsAccessToTerraform(ctx, resource.GroupsAccess, reference.GroupAccess)
	diagnostics.Append(diags...)
	serviceAccess, diags := convertServiceAccessToTerraform(ctx, resource.ServiceAccounts)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return
	}

	state.GroupAccess = groupAccess
	state.ServiceAccess = serviceAccess
	state.TagsAll = utils.ConvertMapValue(resource.Tags)
	state.Tags = reference.Tags
}

func convertProtocolsToTerraform(protocols *model.Protocols, reference *types.Object) (types.Object, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	if protocols == nil || reference != nil && (reference.IsUnknown() || reference.IsNull()) {
		return defaultProtocolsModelToTerraform()
	}

	var referenceTCP, referenceUDP tfattr.Value
	if reference != nil {
		referenceTCP = reference.Attributes()[attr.TCP]
		referenceUDP = reference.Attributes()[attr.UDP]
	}

	tcp, diags := convertProtocolModelToTerraform(protocols.TCP, referenceTCP)
	diagnostics.Append(diags...)

	udp, diags := convertProtocolModelToTerraform(protocols.UDP, referenceUDP)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return types.ObjectNull(protocolsAttributeTypes()), diagnostics
	}

	attributes := map[string]tfattr.Value{
		attr.AllowIcmp: types.BoolValue(protocols.AllowIcmp),
		attr.TCP:       tcp,
		attr.UDP:       udp,
	}

	obj := types.ObjectValueMust(protocolsAttributeTypes(), attributes)

	return obj, diagnostics
}

func convertPortsToTerraform(ports []*model.PortRange) types.Set {
	if len(ports) == 0 {
		return defaultEmptyPorts()
	}

	elements := make([]tfattr.Value, 0, len(ports))
	for _, port := range ports {
		elements = append(elements, types.StringValue(port.String()))
	}

	return types.SetValueMust(types.StringType, elements)
}

func convertProtocolModelToTerraform(protocol *model.Protocol, reference tfattr.Value) (types.Object, diag.Diagnostics) {
	if protocol == nil {
		return types.ObjectNull(protocolAttributeTypes()), nil
	}

	refProtocol, err := convertProtocol(reference)
	if err != nil {
		var diags diag.Diagnostics

		diags.AddError("failed to convert protocol", err.Error())

		return types.ObjectNull(protocolAttributeTypes()), diags
	}

	var ports types.Set
	if refProtocol != nil && portRangeEqual(protocol.Ports, refProtocol.Ports) {
		ports = convertPortsToTerraform(refProtocol.Ports)
	} else {
		ports = convertPortsToTerraform(protocol.Ports)
	}

	policy := protocol.Policy
	if policy == model.PolicyRestricted && len(ports.Elements()) == 0 {
		policy = model.PolicyDenyAll
	}

	attributes := map[string]tfattr.Value{
		attr.Policy: types.StringValue(policy),
		attr.Ports:  ports,
	}

	return types.ObjectValue(protocolAttributeTypes(), attributes)
}

func defaultProtocolsModelToTerraform() (types.Object, diag.Diagnostics) {
	attributeTypes := protocolsAttributeTypes()

	var diagnostics diag.Diagnostics

	defaultPorts, diags := defaultProtocolModelToTerraform()
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeNullObject(attributeTypes), diagnostics
	}

	attributes := map[string]tfattr.Value{
		attr.AllowIcmp: types.BoolValue(true),
		attr.TCP:       defaultPorts,
		attr.UDP:       defaultPorts,
	}

	obj, diags := types.ObjectValue(attributeTypes, attributes)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeNullObject(attributeTypes), diagnostics
	}

	return obj, diagnostics
}

func defaultProtocolsObject() types.Object {
	attributeTypes := protocolsAttributeTypes()

	var diagnostics diag.Diagnostics

	defaultPorts, diags := defaultProtocolModelToTerraform()
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeNullObject(attributeTypes)
	}

	attributes := map[string]tfattr.Value{
		attr.AllowIcmp: types.BoolValue(true),
		attr.TCP:       defaultPorts,
		attr.UDP:       defaultPorts,
	}

	obj, diags := types.ObjectValue(attributeTypes, attributes)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeNullObject(attributeTypes)
	}

	return obj
}

func defaultEmptyPorts() types.Set {
	return types.SetValueMust(types.StringType, []tfattr.Value{})
}

func defaultProtocolModelToTerraform() (basetypes.ObjectValue, diag.Diagnostics) {
	attributes := map[string]tfattr.Value{
		attr.Policy: types.StringValue(model.PolicyAllowAll),
		attr.Ports:  defaultEmptyPorts(),
	}

	return types.ObjectValue(protocolAttributeTypes(), attributes)
}

func defaultProtocolObject() basetypes.ObjectValue {
	obj, _ := defaultProtocolModelToTerraform()

	return obj
}

func protocolsAttributeTypes() map[string]tfattr.Type {
	return map[string]tfattr.Type{
		attr.AllowIcmp: types.BoolType,
		attr.TCP: types.ObjectType{
			AttrTypes: protocolAttributeTypes(),
		},
		attr.UDP: types.ObjectType{
			AttrTypes: protocolAttributeTypes(),
		},
	}
}

func protocolAttributeTypes() map[string]tfattr.Type {
	return map[string]tfattr.Type{
		attr.Policy: types.StringType,
		attr.Ports: types.SetType{
			ElemType: types.StringType,
		},
	}
}

func convertAccessPolicyToTerraform(ctx context.Context, accessPolicy, referenceAccessPolicy *model.AccessPolicy) (types.Set, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	if accessPolicy == nil || referenceAccessPolicy == nil {
		return makeObjectsSetNull(ctx, accessPolicyAttributeTypes()), diagnostics
	}

	attributes := map[string]tfattr.Value{
		attr.Mode:         types.StringPointerValue(accessPolicy.Mode),
		attr.Duration:     types.StringPointerValue(accessPolicy.Duration),
		attr.ApprovalMode: types.StringPointerValue(accessPolicy.ApprovalMode),
	}

	if referenceAccessPolicy.ApprovalMode == nil || *referenceAccessPolicy.ApprovalMode == "" {
		attributes[attr.ApprovalMode] = types.StringNull()
	}

	if referenceAccessPolicy.Duration == nil || *referenceAccessPolicy.Duration == "" {
		attributes[attr.Duration] = types.StringNull()
	}

	if referenceAccessPolicy.Duration != nil && accessPolicy.Duration != nil {
		referenceDuration, _ := utils.ParseDurationWithDays(*referenceAccessPolicy.Duration)
		duration, _ := utils.ParseDurationWithDays(*accessPolicy.Duration)

		if duration == referenceDuration {
			attributes[attr.Duration] = types.StringPointerValue(referenceAccessPolicy.Duration)
		}
	}

	// restore duration and approvalMode when mode=MANUAL
	if accessPolicy.Mode != nil && *accessPolicy.Mode == model.AccessPolicyModeManual {
		attributes[attr.ApprovalMode] = types.StringPointerValue(referenceAccessPolicy.ApprovalMode)
		attributes[attr.Duration] = types.StringPointerValue(referenceAccessPolicy.Duration)
	}

	obj, diags := types.ObjectValue(accessPolicyAttributeTypes(), attributes)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeObjectsSetNull(ctx, accessPolicyAttributeTypes()), diagnostics
	}

	return makeObjectsSet(ctx, obj)
}

func convertAccessPolicyToTerraformForImport(ctx context.Context, accessPolicy *model.AccessPolicy) (types.Set, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	if accessPolicy == nil {
		return makeObjectsSetNull(ctx, accessPolicyAttributeTypes()), diagnostics
	}

	attributes := map[string]tfattr.Value{
		attr.Mode:         types.StringPointerValue(accessPolicy.Mode),
		attr.Duration:     types.StringPointerValue(accessPolicy.Duration),
		attr.ApprovalMode: types.StringPointerValue(accessPolicy.ApprovalMode),
	}

	obj, diags := types.ObjectValue(accessPolicyAttributeTypes(), attributes)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return makeObjectsSetNull(ctx, accessPolicyAttributeTypes()), diagnostics
	}

	return makeObjectsSet(ctx, obj)
}

func convertServiceAccessToTerraform(ctx context.Context, serviceAccounts []string) (types.Set, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	if len(serviceAccounts) == 0 {
		return makeObjectsSetNull(ctx, accessServiceAccountAttributeTypes()), diagnostics
	}

	objects := make([]types.Object, 0, len(serviceAccounts))

	for _, account := range serviceAccounts {
		attributes := map[string]tfattr.Value{
			attr.ServiceAccountID: types.StringValue(account),
		}

		obj, diags := types.ObjectValue(accessServiceAccountAttributeTypes(), attributes)
		diagnostics.Append(diags...)

		objects = append(objects, obj)
	}

	if diagnostics.HasError() {
		return makeObjectsSetNull(ctx, accessServiceAccountAttributeTypes()), diagnostics
	}

	return makeObjectsSet(ctx, objects...)
}

func convertGroupsAccessToTerraform(ctx context.Context, groupAccess []model.AccessGroup, referenceGroupAccess types.Set) (types.Set, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	reference, err := getGroupAccessAttribute(referenceGroupAccess)
	if err != nil {
		diagnostics.AddAttributeError(
			path.Root(attr.AccessGroup),
			"failed to parse access_group attribute",
			err.Error(),
		)

		return makeObjectsSetNull(ctx, accessGroupAttributeTypes()), diagnostics
	}

	referenceLookup := make(map[string]model.AccessGroup)

	for _, access := range reference {
		referenceLookup[access.GroupID] = access
	}

	if len(groupAccess) == 0 {
		return makeObjectsSetNull(ctx, accessGroupAttributeTypes()), diagnostics
	}

	objects := make([]types.Object, 0, len(groupAccess))

	for _, access := range groupAccess {
		attributes := map[string]tfattr.Value{
			attr.GroupID:          types.StringValue(access.GroupID),
			attr.SecurityPolicyID: types.StringPointerValue(access.SecurityPolicyID),
		}

		var referenceAccessPolicy *model.AccessPolicy

		referenceGroup, exists := referenceLookup[access.GroupID]
		if exists {
			referenceAccessPolicy = referenceGroup.AccessPolicy

			// restore security_policy_id when it's not set in the reference, the API returns the effective policy
			if referenceGroup.SecurityPolicyID == nil || *referenceGroup.SecurityPolicyID == "" {
				attributes[attr.SecurityPolicyID] = types.StringPointerValue(referenceGroup.SecurityPolicyID)
			}
		}

		accessPolicy, diags := convertAccessPolicyToTerraform(ctx, access.AccessPolicy, referenceAccessPolicy)
		diagnostics.Append(diags...)

		attributes[attr.AccessPolicy] = accessPolicy

		obj, diags := types.ObjectValue(accessGroupAttributeTypes(), attributes)
		diagnostics.Append(diags...)

		objects = append(objects, obj)
	}

	if diagnostics.HasError() {
		return makeObjectsSetNull(ctx, accessGroupAttributeTypes()), diagnostics
	}

	return makeObjectsSet(ctx, objects...)
}

func convertGroupsAccessToTerraformForImport(ctx context.Context, groupAccess []model.AccessGroup) (types.Set, diag.Diagnostics) {
	var diagnostics diag.Diagnostics

	if len(groupAccess) == 0 {
		return makeObjectsSetNull(ctx, accessGroupAttributeTypes()), diagnostics
	}

	objects := make([]types.Object, 0, len(groupAccess))

	for _, access := range groupAccess {
		attributes := map[string]tfattr.Value{
			attr.GroupID:          types.StringValue(access.GroupID),
			attr.SecurityPolicyID: types.StringPointerValue(access.SecurityPolicyID),
		}

		accessPolicy, diags := convertAccessPolicyToTerraformForImport(ctx, access.AccessPolicy)
		diagnostics.Append(diags...)

		attributes[attr.AccessPolicy] = accessPolicy

		obj, diags := types.ObjectValue(accessGroupAttributeTypes(), attributes)
		diagnostics.Append(diags...)

		objects = append(objects, obj)
	}

	if diagnostics.HasError() {
		return makeObjectsSetNull(ctx, accessGroupAttributeTypes()), diagnostics
	}

	return makeObjectsSet(ctx, objects...)
}

var cidrRgxp = regexp.MustCompile(`(\d{1,3}\.){3}\d{1,3}(/\d+)`)

func isWildcardAddress(address string) bool {
	return strings.ContainsAny(address, "*?") || cidrRgxp.MatchString(address)
}

// validateResourceConstraints runs the apply-time cross-attribute checks that the
// schema alone can't express (browser-shortcut vs. wildcard, and the BYPASS_TWINGATE
// routing-mode constraints).
func validateResourceConstraints(plan *resourceModel, accessGroups []model.AccessGroup, protocols *model.Protocols, isBrowserShortcutEnabled *bool) error {
	if isBrowserShortcutEnabled != nil && *isBrowserShortcutEnabled && isWildcardAddress(plan.Address.ValueString()) {
		return ErrWildcardAddressWithEnabledShortcut
	}

	return validateBypassRoutingMode(plan.RoutingMode.ValueStringPointer(), plan.Address.ValueString(), plan.SecurityPolicyID, accessGroups, protocols)
}

func validateBypassRoutingMode(routingMode *string, address string, securityPolicyID types.String, accessGroups []model.AccessGroup, protocols *model.Protocols) error {
	if routingMode == nil || *routingMode != model.RoutingModeBypassTwingate {
		return nil
	}

	if strings.ContainsAny(address, "*?") {
		return ErrBypassRoutingWithWildcardAddress
	}

	if !securityPolicyID.IsNull() && !securityPolicyID.IsUnknown() && securityPolicyID.ValueString() != "" {
		return ErrBypassRoutingWithSecurityPolicy
	}

	for _, group := range accessGroups {
		if group.SecurityPolicyID != nil && *group.SecurityPolicyID != "" {
			return ErrBypassRoutingWithSecurityPolicy
		}
	}

	if hasPortRestriction(protocols) {
		return ErrBypassRoutingWithPortRestriction
	}

	return nil
}

// hasPortRestriction reports whether the resource restricts ports on any protocol.
// BYPASS_TWINGATE routes traffic outside Twingate, so port-level policies (anything
// other than ALLOW_ALL — i.e. RESTRICTED or DENY_ALL) can't be enforced and are rejected.
func hasPortRestriction(protocols *model.Protocols) bool {
	if protocols == nil {
		return false
	}

	return protocolRestricted(protocols.TCP) || protocolRestricted(protocols.UDP)
}

func protocolRestricted(protocol *model.Protocol) bool {
	return protocol != nil && protocol.Policy != "" && protocol.Policy != model.PolicyAllowAll
}

func accessGroupAttributeTypes() map[string]tfattr.Type {
	return map[string]tfattr.Type{
		attr.GroupID:          types.StringType,
		attr.SecurityPolicyID: types.StringType,
		attr.AccessPolicy: types.SetType{
			ElemType: types.ObjectType{
				AttrTypes: accessPolicyAttributeTypes(),
			},
		},
	}
}

func accessServiceAccountAttributeTypes() map[string]tfattr.Type {
	return map[string]tfattr.Type{
		attr.ServiceAccountID: types.StringType,
	}
}

func accessPolicyAttributeTypes() map[string]tfattr.Type {
	return map[string]tfattr.Type{
		attr.Mode:         types.StringType,
		attr.Duration:     types.StringType,
		attr.ApprovalMode: types.StringType,
	}
}
