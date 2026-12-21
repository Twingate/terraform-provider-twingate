package resource

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/attr"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/client"
	"github.com/Twingate/terraform-provider-twingate/v5/twingate/internal/model"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	tfattr "github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
)

var (
	_ resource.Resource                   = &postgresqlResource{}
	_ resource.ResourceWithModifyPlan     = &postgresqlResource{}
	_ resource.ResourceWithValidateConfig = &postgresqlResource{}
	_ resource.ResourceWithImportState    = &postgresqlResource{}
)

var gcpServiceAccountRegexp = regexp.MustCompile(`^.+` + regexp.QuoteMeta(model.GCPServiceAccountSuffix) + `$`)

func NewPostgreSQLResourceResource() resource.Resource {
	return &postgresqlResource{}
}

type postgresqlResource struct {
	baseResource
}

type postgresqlResourceModel struct {
	pamResourceModel

	Database   types.String `tfsdk:"database"`
	Downstream types.Object `tfsdk:"downstream"`
	Upstream   types.Object `tfsdk:"upstream"`
	Auths      types.Set    `tfsdk:"auths"`
}

type postgresqlDownstreamModel struct {
	Port types.Int64 `tfsdk:"port"`
}

type postgresqlUpstreamModel struct {
	Port    types.Int64  `tfsdk:"port"`
	TLSMode types.String `tfsdk:"tls_mode"`
}

type postgresqlAuthModel struct {
	Password types.Object `tfsdk:"password"`
	AWSIAM   types.Object `tfsdk:"aws_iam"`
	GCPIAM   types.Object `tfsdk:"gcp_iam"`
}

type postgresqlPasswordAuthModel struct {
	User       types.String `tfsdk:"user"`
	Credential types.String `tfsdk:"credential"`
}

type postgresqlAWSIAMAuthModel struct {
	User          types.String `tfsdk:"user"`
	Region        types.String `tfsdk:"region"`
	AssumeRoleARN types.String `tfsdk:"assume_role_arn"`
}

type postgresqlGCPIAMAuthModel struct {
	ImpersonateServiceAccount types.String `tfsdk:"impersonate_service_account"`
	ProjectID                 types.String `tfsdk:"project_id"`
	InstanceID                types.String `tfsdk:"instance_id"`
}

var postgresqlDownstreamAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.Port: types.Int64Type,
}

var postgresqlUpstreamAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.Port:    types.Int64Type,
	attr.TLSMode: types.StringType,
}

var postgresqlPasswordAuthAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.User:       types.StringType,
	attr.Credential: types.StringType,
}

var postgresqlAWSIAMAuthAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.User:          types.StringType,
	attr.Region:        types.StringType,
	attr.AssumeRoleARN: types.StringType,
}

var postgresqlGCPIAMAuthAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.ImpersonateServiceAccount: types.StringType,
	attr.ProjectID:                 types.StringType,
	attr.InstanceID:                types.StringType,
}

var postgresqlAuthAttributeTypes = map[string]tfattr.Type{ //nolint:gochecknoglobals
	attr.Password: types.ObjectType{AttrTypes: postgresqlPasswordAuthAttributeTypes},
	attr.AWSIAM:   types.ObjectType{AttrTypes: postgresqlAWSIAMAuthAttributeTypes},
	attr.GCPIAM:   types.ObjectType{AttrTypes: postgresqlGCPIAMAuthAttributeTypes},
}

func (r *postgresqlResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = TwingatePostgreSQLResource
}

func (r *postgresqlResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root(attr.ID), req, resp)

	res, err := r.client.ReadPostgreSQLResource(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("failed to import state", err.Error())

		return
	}

	setImportedBaseResource(ctx, &resp.State, &resp.Diagnostics, res.BaseResource, r.defaultTags)
}

func (r *postgresqlResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "PostgreSQL Resources are Twingate resources that give access to a PostgreSQL database through a Gateway.",
		Attributes: withBaseAttributes(map[string]schema.Attribute{
			attr.ID: schema.StringAttribute{
				Computed:    true,
				Description: "Autogenerated ID of the PostgreSQL Resource.",
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			attr.Name: schema.StringAttribute{
				Required:    true,
				Description: "The name of the PostgreSQL Resource.",
			},
			attr.Address: schema.StringAttribute{
				Required:    true,
				Description: "The address of the PostgreSQL database (IP or FQDN).",
			},
			attr.GatewayID: schema.StringAttribute{
				Required:    true,
				Description: "The ID of the Gateway used to access this PostgreSQL Resource.",
			},
			attr.RemoteNetworkID: schema.StringAttribute{
				Required:    true,
				Description: "The ID of the Remote Network the PostgreSQL Resource belongs to.",
			},
			attr.Database: schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: fmt.Sprintf("The default database in the connection string. Defaults to `%s`.", model.DefaultPostgreSQLDatabase),
				Default:     stringdefault.StaticString(model.DefaultPostgreSQLDatabase),
				Validators: []validator.String{
					stringvalidator.LengthAtLeast(1),
				},
			},
			attr.Downstream: postgresqlDownstream(),
			attr.Upstream:   postgresqlUpstream(),
			attr.Auths:      postgresqlAuths(),
		}),
		Blocks: accessBlocks(),
	}
}

func postgresqlPortAttribute() schema.Int64Attribute {
	return schema.Int64Attribute{
		Optional: true,
		Computed: true,
		Default:  int64default.StaticInt64(model.DefaultPostgreSQLPort),
		Description: fmt.Sprintf("The port number. Must be between %d and %d inclusive. Defaults to `%d`.",
			model.MinPortValue, model.MaxPortValue, model.DefaultPostgreSQLPort),
		Validators: []validator.Int64{
			int64validator.Between(model.MinPortValue, model.MaxPortValue),
		},
	}
}

// The object defaults cover an omitted block, since nested attribute defaults
// apply only when the parent object is configured.
func postgresqlDownstream() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional:    true,
		Computed:    true,
		Description: "The downstream configuration. The connection between the PostgreSQL client and the Gateway.",
		Default: objectdefault.StaticValue(types.ObjectValueMust(postgresqlDownstreamAttributeTypes, map[string]tfattr.Value{
			attr.Port: types.Int64Value(model.DefaultPostgreSQLPort),
		})),
		Attributes: map[string]schema.Attribute{
			attr.Port: postgresqlPortAttribute(),
		},
	}
}

func postgresqlUpstream() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional:    true,
		Computed:    true,
		Description: "The upstream configuration. The connection between the Gateway and the PostgreSQL database.",
		Default: objectdefault.StaticValue(types.ObjectValueMust(postgresqlUpstreamAttributeTypes, map[string]tfattr.Value{
			attr.Port:    types.Int64Value(model.DefaultPostgreSQLPort),
			attr.TLSMode: types.StringValue(model.TLSClientModeVerifyFull),
		})),
		Attributes: map[string]schema.Attribute{
			attr.Port: postgresqlPortAttribute(),
			attr.TLSMode: schema.StringAttribute{
				Optional: true,
				Computed: true,
				Description: `How the Gateway verifies TLS on the upstream connection. One of "VERIFY_FULL", "VERIFY_CA", "INSECURE" or "NONE". ` +
					`Defaults to "VERIFY_FULL". It must be "VERIFY_FULL" when every auth uses ` + "`aws_iam` or `gcp_iam`.",
				Default: stringdefault.StaticString(model.TLSClientModeVerifyFull),
				Validators: []validator.String{
					stringvalidator.OneOf(model.TLSClientModes...),
				},
			},
		},
	}
}

func requiredNonEmptyString(description string) schema.StringAttribute {
	return schema.StringAttribute{
		Required:    true,
		Description: description,
		Validators: []validator.String{
			stringvalidator.LengthAtLeast(1),
		},
	}
}

func postgresqlGCPIAMAuth() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Optional:    true,
		Description: "Authenticate with GCP IAM.",
		Attributes: map[string]schema.Attribute{
			attr.ImpersonateServiceAccount: schema.StringAttribute{
				Required: true,
				Description: "The email of the GCP service account to impersonate before connecting. It must end in `" +
					model.GCPServiceAccountSuffix + "`.",
				Validators: []validator.String{
					stringvalidator.RegexMatches(gcpServiceAccountRegexp, "must end in "+model.GCPServiceAccountSuffix),
				},
			},
			attr.ProjectID: schema.StringAttribute{
				Required:    true,
				Description: "The ID of the Google Cloud project that contains the GCP database instance.",
			},
			attr.InstanceID: schema.StringAttribute{
				Required:    true,
				Description: "The ID of the GCP database instance.",
			},
		},
	}
}

func postgresqlAuths() schema.SetNestedAttribute {
	return schema.SetNestedAttribute{
		Required: true,
		Description: "The database users this Resource connects as, and how the Gateway authenticates each. " +
			"Each entry sets exactly one of `password`, `aws_iam` or `gcp_iam`. " +
			"At least one entry is required and no two entries may use the same database user.",
		Validators: []validator.Set{
			setvalidator.SizeAtLeast(1),
		},
		NestedObject: schema.NestedAttributeObject{
			Attributes: map[string]schema.Attribute{
				attr.Password: schema.SingleNestedAttribute{
					Optional:    true,
					Description: "Authenticate with a user and a password stored in the Gateway configuration.",
					Attributes: map[string]schema.Attribute{
						attr.User:       requiredNonEmptyString("The PostgreSQL user to connect as."),
						attr.Credential: requiredNonEmptyString("The name of a credential defined in the Gateway configuration."),
					},
				},
				attr.AWSIAM: schema.SingleNestedAttribute{
					Optional:    true,
					Description: "Authenticate with AWS IAM.",
					Attributes: map[string]schema.Attribute{
						attr.User:   requiredNonEmptyString("The PostgreSQL user to connect as."),
						attr.Region: requiredNonEmptyString("The AWS region of the PostgreSQL database."),
						attr.AssumeRoleARN: schema.StringAttribute{
							Optional:    true,
							Description: "The ARN of an AWS IAM role to assume before connecting.",
							Validators: []validator.String{
								stringvalidator.LengthAtLeast(1),
							},
						},
					},
				},
				attr.GCPIAM: postgresqlGCPIAMAuth(),
			},
		},
	}
}

// ValidateConfig checks the rules that span several attributes: each auth sets
// exactly one method and database users are unique. Unknown values are skipped; they are checked again at apply.
func (r *postgresqlResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config postgresqlResourceModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)

	if resp.Diagnostics.HasError() || config.Auths.IsNull() || config.Auths.IsUnknown() {
		return
	}

	users := make(map[string]bool)

	// allIAM stays true only while every entry is known and none uses a
	// password: only then does the API pin the upstream TLS mode.
	allIAM := len(config.Auths.Elements()) > 0

	for _, element := range config.Auths.Elements() {
		obj, ok := element.(types.Object)
		if !ok || obj.IsNull() || obj.IsUnknown() {
			allIAM = false

			continue
		}

		elementPath := path.Root(attr.Auths).AtSetValue(element)

		var authModel postgresqlAuthModel

		// Only a failed conversion skips the entry: an error reported for an
		// earlier entry must not hide the problems of the ones after it.
		diags := obj.As(ctx, &authModel, basetypes.ObjectAsOptions{})
		resp.Diagnostics.Append(diags...)

		if diags.HasError() || !validateAuthMethodCount(authModel, elementPath, &resp.Diagnostics) {
			allIAM = false

			continue
		}

		auth, known := postgresqlAuthFromTerraform(ctx, authModel, &resp.Diagnostics)
		if !known {
			allIAM = false

			continue
		}

		if auth.Password != nil {
			allIAM = false
		}

		user := auth.DatabaseUser()
		if users[user] {
			resp.Diagnostics.AddAttributeError(elementPath, "Duplicate database user",
				fmt.Sprintf("The database user %q is used by more than one entry in `%s`.", user, attr.Auths))
		}

		users[user] = true
	}

	if allIAM {
		validateIAMOnlyTLSMode(ctx, config.Upstream, &resp.Diagnostics)
	}
}

// validateIAMOnlyTLSMode reports an upstream TLS mode other than VERIFY_FULL
// when no auth uses a password: the API then always stores VERIFY_FULL, and
// any other value would come back changed after apply. An omitted or unknown
// TLS mode passes.
func validateIAMOnlyTLSMode(ctx context.Context, upstreamObj types.Object, diagnostics *diag.Diagnostics) {
	if upstreamObj.IsNull() || upstreamObj.IsUnknown() {
		return
	}

	var upstream postgresqlUpstreamModel

	diags := upstreamObj.As(ctx, &upstream, basetypes.ObjectAsOptions{})
	diagnostics.Append(diags...)

	if diags.HasError() || upstream.TLSMode.IsNull() || upstream.TLSMode.IsUnknown() {
		return
	}

	if upstream.TLSMode.ValueString() != model.TLSClientModeVerifyFull {
		diagnostics.AddAttributeError(path.Root(attr.Upstream).AtName(attr.TLSMode), "Invalid upstream TLS mode",
			fmt.Sprintf("`%s` must be %q when every entry in `%s` uses `%s` or `%s`, got: %q.",
				attr.TLSMode, model.TLSClientModeVerifyFull, attr.Auths, attr.AWSIAM, attr.GCPIAM,
				upstream.TLSMode.ValueString()))
	}
}

// validateAuthMethodCount reports whether the auth sets exactly one method. An
// unknown method may still resolve to null, so it passes until apply.
func validateAuthMethodCount(auth postgresqlAuthModel, elementPath path.Path, diagnostics *diag.Diagnostics) bool {
	set := 0

	for _, method := range []types.Object{auth.Password, auth.AWSIAM, auth.GCPIAM} {
		if method.IsUnknown() {
			return false
		}

		if !method.IsNull() {
			set++
		}
	}

	if set != 1 {
		diagnostics.AddAttributeError(elementPath, "Invalid auths entry",
			fmt.Sprintf("Each `%s` entry must set exactly one of `%s`, `%s` or `%s`.", attr.Auths, attr.Password, attr.AWSIAM, attr.GCPIAM))

		return false
	}

	return true
}

// postgresqlAuthFromTerraform converts one auths entry. The bool is false when
// a value the conversion depends on is still unknown.
func postgresqlAuthFromTerraform(ctx context.Context, auth postgresqlAuthModel, diagnostics *diag.Diagnostics) (model.PostgreSQLAuth, bool) {
	switch {
	case !auth.Password.IsNull():
		var password postgresqlPasswordAuthModel

		diagnostics.Append(auth.Password.As(ctx, &password, basetypes.ObjectAsOptions{})...)

		return model.PostgreSQLAuth{Password: &model.PostgreSQLPasswordAuth{
			User:       password.User.ValueString(),
			Credential: password.Credential.ValueString(),
		}}, !password.User.IsUnknown()

	case !auth.AWSIAM.IsNull():
		var awsIAM postgresqlAWSIAMAuthModel

		diagnostics.Append(auth.AWSIAM.As(ctx, &awsIAM, basetypes.ObjectAsOptions{})...)

		return model.PostgreSQLAuth{AWSIAM: &model.PostgreSQLAWSIAMAuth{
			User:          awsIAM.User.ValueString(),
			Region:        awsIAM.Region.ValueString(),
			AssumeRoleARN: awsIAM.AssumeRoleARN.ValueStringPointer(),
		}}, !awsIAM.User.IsUnknown()

	case !auth.GCPIAM.IsNull():
		var gcpIAM postgresqlGCPIAMAuthModel

		diagnostics.Append(auth.GCPIAM.As(ctx, &gcpIAM, basetypes.ObjectAsOptions{})...)

		return model.PostgreSQLAuth{GCPIAM: &model.PostgreSQLGCPIAMAuth{
			ImpersonateServiceAccount: gcpIAM.ImpersonateServiceAccount.ValueString(),
			ProjectID:                 gcpIAM.ProjectID.ValueString(),
			InstanceID:                gcpIAM.InstanceID.ValueString(),
		}}, !gcpIAM.ImpersonateServiceAccount.IsUnknown()
	}

	return model.PostgreSQLAuth{}, false
}

func postgresqlAuthsFromTerraform(ctx context.Context, auths types.Set, diagnostics *diag.Diagnostics) []model.PostgreSQLAuth {
	var authModels []postgresqlAuthModel

	diagnostics.Append(auths.ElementsAs(ctx, &authModels, false)...)

	if diagnostics.HasError() {
		return nil
	}

	res := make([]model.PostgreSQLAuth, 0, len(authModels))

	for _, authModel := range authModels {
		auth, _ := postgresqlAuthFromTerraform(ctx, authModel, diagnostics)
		res = append(res, auth)
	}

	return res
}

func postgresqlAuthObject(auth model.PostgreSQLAuth) (types.Object, diag.Diagnostics) {
	attributes := map[string]tfattr.Value{
		attr.Password: types.ObjectNull(postgresqlPasswordAuthAttributeTypes),
		attr.AWSIAM:   types.ObjectNull(postgresqlAWSIAMAuthAttributeTypes),
		attr.GCPIAM:   types.ObjectNull(postgresqlGCPIAMAuthAttributeTypes),
	}

	var (
		obj   types.Object
		diags diag.Diagnostics
	)

	switch {
	case auth.Password != nil:
		obj, diags = types.ObjectValue(postgresqlPasswordAuthAttributeTypes, map[string]tfattr.Value{
			attr.User:       types.StringValue(auth.Password.User),
			attr.Credential: types.StringValue(auth.Password.Credential),
		})
		attributes[attr.Password] = obj
	case auth.AWSIAM != nil:
		obj, diags = types.ObjectValue(postgresqlAWSIAMAuthAttributeTypes, map[string]tfattr.Value{
			attr.User:          types.StringValue(auth.AWSIAM.User),
			attr.Region:        types.StringValue(auth.AWSIAM.Region),
			attr.AssumeRoleARN: types.StringPointerValue(auth.AWSIAM.AssumeRoleARN),
		})
		attributes[attr.AWSIAM] = obj
	case auth.GCPIAM != nil:
		obj, diags = types.ObjectValue(postgresqlGCPIAMAuthAttributeTypes, map[string]tfattr.Value{
			attr.ImpersonateServiceAccount: types.StringValue(auth.GCPIAM.ImpersonateServiceAccount),
			attr.ProjectID:                 types.StringValue(auth.GCPIAM.ProjectID),
			attr.InstanceID:                types.StringValue(auth.GCPIAM.InstanceID),
		})
		attributes[attr.GCPIAM] = obj
	}

	if diags.HasError() {
		return types.ObjectNull(postgresqlAuthAttributeTypes), diags
	}

	return types.ObjectValue(postgresqlAuthAttributeTypes, attributes)
}

func postgresqlAuthsToTerraform(auths []model.PostgreSQLAuth) (types.Set, diag.Diagnostics) {
	elementType := types.ObjectType{AttrTypes: postgresqlAuthAttributeTypes}

	var diagnostics diag.Diagnostics

	elements := make([]tfattr.Value, 0, len(auths))

	for _, auth := range auths {
		obj, diags := postgresqlAuthObject(auth)
		diagnostics.Append(diags...)

		elements = append(elements, obj)
	}

	if diagnostics.HasError() {
		return types.SetNull(elementType), diagnostics
	}

	set, diags := types.SetValue(elementType, elements)
	diagnostics.Append(diags...)

	return set, diagnostics
}

func postgresqlDownstreamObject(ctx context.Context, downstream model.PostgreSQLDownstream) (types.Object, diag.Diagnostics) {
	return types.ObjectValueFrom(ctx, postgresqlDownstreamAttributeTypes, postgresqlDownstreamModel{
		Port: types.Int64Value(downstream.Port),
	})
}

func postgresqlUpstreamObject(ctx context.Context, upstream model.PostgreSQLUpstream) (types.Object, diag.Diagnostics) {
	return types.ObjectValueFrom(ctx, postgresqlUpstreamAttributeTypes, postgresqlUpstreamModel{
		Port:    types.Int64Value(upstream.Port),
		TLSMode: types.StringValue(upstream.TLSMode),
	})
}

// postgresqlDownstreamFromTerraform falls back to the schema defaults for a null
// or unknown value; the planned value is always known once defaults apply.
func postgresqlDownstreamFromTerraform(ctx context.Context, obj types.Object, diagnostics *diag.Diagnostics) model.PostgreSQLDownstream {
	downstream := model.PostgreSQLDownstream{Port: model.DefaultPostgreSQLPort}

	if obj.IsNull() || obj.IsUnknown() {
		return downstream
	}

	var value postgresqlDownstreamModel

	diagnostics.Append(obj.As(ctx, &value, basetypes.ObjectAsOptions{})...)

	if !value.Port.IsNull() && !value.Port.IsUnknown() {
		downstream.Port = value.Port.ValueInt64()
	}

	return downstream
}

func postgresqlUpstreamFromTerraform(ctx context.Context, obj types.Object, diagnostics *diag.Diagnostics) model.PostgreSQLUpstream {
	upstream := model.PostgreSQLUpstream{Port: model.DefaultPostgreSQLPort, TLSMode: model.TLSClientModeVerifyFull}

	if obj.IsNull() || obj.IsUnknown() {
		return upstream
	}

	var value postgresqlUpstreamModel

	diagnostics.Append(obj.As(ctx, &value, basetypes.ObjectAsOptions{})...)

	if !value.Port.IsNull() && !value.Port.IsUnknown() {
		upstream.Port = value.Port.ValueInt64()
	}

	if !value.TLSMode.IsNull() && !value.TLSMode.IsUnknown() {
		upstream.TLSMode = value.TLSMode.ValueString()
	}

	return upstream
}

func (r *postgresqlResource) buildResource(ctx context.Context, plan *postgresqlResourceModel, diagnostics *diag.Diagnostics, operation string) *model.PostgreSQLResource {
	pam, err := convertPAMResource(&plan.pamResourceModel)
	if err != nil {
		addErr(diagnostics, err, operation, TwingatePostgreSQLResource)

		return nil
	}

	downstream := postgresqlDownstreamFromTerraform(ctx, plan.Downstream, diagnostics)
	upstream := postgresqlUpstreamFromTerraform(ctx, plan.Upstream, diagnostics)
	auths := postgresqlAuthsFromTerraform(ctx, plan.Auths, diagnostics)

	if diagnostics.HasError() {
		return nil
	}

	return &model.PostgreSQLResource{
		PAMResource: pam,
		Database:    plan.Database.ValueString(),
		Downstream:  downstream,
		Upstream:    upstream,
		Auths:       auths,
	}
}

func (r *postgresqlResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan postgresqlResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)

	if resp.Diagnostics.HasError() {
		return
	}

	input := r.buildResource(ctx, &plan, &resp.Diagnostics, operationCreate)
	if resp.Diagnostics.HasError() {
		return
	}

	res, err := r.client.CreatePostgreSQLResource(ctx, input)
	if err == nil {
		err = r.registerCreatedAccess(res.BaseResource, convertAuthoritativeFlag(plan.IsAuthoritative))
	}

	r.helper(ctx, res, &plan, &resp.State, &resp.Diagnostics, err, operationCreate)
}

func (r *postgresqlResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state postgresqlResourceModel

	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	res, err := r.client.ReadPostgreSQLResource(ctx, state.ID.ValueString())

	r.helper(ctx, res, &state, &resp.State, &resp.Diagnostics, err, operationRead)
}

func (r *postgresqlResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state postgresqlResourceModel

	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)

	if resp.Diagnostics.HasError() {
		return
	}

	input := r.buildResource(ctx, &plan, &resp.Diagnostics, operationUpdate)
	if resp.Diagnostics.HasError() {
		return
	}

	input.ID = state.ID.ValueString()

	if err := r.claimInlineAccess(input.ID, input.GroupsAccess); err != nil {
		addErr(&resp.Diagnostics, err, operationUpdate, TwingatePostgreSQLResource)

		return
	}

	if err := updateResourceAccess(ctx, r.client, input.ID, convertAuthoritativeFlag(plan.IsAuthoritative), plan.accessModel, state.accessModel, baseResourceAccess(input.BaseResource), r.readAccess(input.ID)); err != nil {
		addErr(&resp.Diagnostics, err, operationUpdate, TwingatePostgreSQLResource)

		return
	}

	var (
		res *model.PostgreSQLResource
		err error
	)

	if isPostgreSQLResourceChanged(&plan, &state) {
		res, err = r.client.UpdatePostgreSQLResource(ctx, input)
	} else {
		res, err = r.client.ReadPostgreSQLResource(ctx, input.ID)
		if res != nil {
			keepPlannedAccess(&res.PAMResource, input.PAMResource)
		}
	}

	r.helper(ctx, res, &plan, &resp.State, &resp.Diagnostics, err, operationUpdate)
}

// isPostgreSQLResourceChanged reports whether the update mutation is needed.
func isPostgreSQLResourceChanged(plan, state *postgresqlResourceModel) bool {
	return isPAMResourceChanged(&plan.pamResourceModel, &state.pamResourceModel) ||
		!plan.Database.Equal(state.Database) ||
		!plan.Downstream.Equal(state.Downstream) ||
		!plan.Upstream.Equal(state.Upstream) ||
		!plan.Auths.Equal(state.Auths)
}

func (r *postgresqlResource) readAccess(resourceID string) func(ctx context.Context) (resourceAccess, error) {
	return func(ctx context.Context) (resourceAccess, error) {
		remote, err := r.client.ReadPostgreSQLResource(ctx, resourceID)
		if err != nil {
			return resourceAccess{}, err //nolint:wrapcheck
		}

		return baseResourceAccess(remote.BaseResource), nil
	}
}

func (r *postgresqlResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	deleteResource(ctx, req, resp, TwingatePostgreSQLResource, r.client.DeletePostgreSQLResource)
}

func (r *postgresqlResource) helper(ctx context.Context, res *model.PostgreSQLResource, state *postgresqlResourceModel, respState *tfsdk.State, diagnostics *diag.Diagnostics, err error, operation string) {
	if err != nil {
		if errors.Is(err, client.ErrGraphqlResultIsEmpty) {
			respState.RemoveResource(ctx)

			return
		}

		addErr(diagnostics, err, operation, TwingatePostgreSQLResource)

		return
	}

	setPAMResourceState(ctx, &state.pamResourceModel, res.PAMResource, diagnostics)

	if diagnostics.HasError() {
		return
	}

	downstream, diags := postgresqlDownstreamObject(ctx, res.Downstream)
	diagnostics.Append(diags...)

	upstream, diags := postgresqlUpstreamObject(ctx, res.Upstream)
	diagnostics.Append(diags...)

	auths, diags := postgresqlAuthsToTerraform(res.Auths)
	diagnostics.Append(diags...)

	if diagnostics.HasError() {
		return
	}

	state.Database = types.StringValue(res.Database)
	state.Downstream = downstream
	state.Upstream = upstream
	state.Auths = auths

	diags = respState.Set(ctx, state)
	diagnostics.Append(diags...)
}
