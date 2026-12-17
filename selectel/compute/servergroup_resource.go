package compute

import (
	"context"
	"fmt"
	"math"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/servergroup"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

type serverGroupResource struct{ connection }

func NewServerGroupResource() resource.Resource { return &serverGroupResource{} }

var (
	_ resource.Resource                   = (*serverGroupResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverGroupResource)(nil)
	_ resource.ResourceWithImportState    = (*serverGroupResource)(nil)
	_ resource.ResourceWithValidateConfig = (*serverGroupResource)(nil)
)

type serverGroupModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Region    types.String `tfsdk:"region"`
	Name      types.String `tfsdk:"name"`
	Policies  types.List   `tfsdk:"policies"`
	Rules     types.Object `tfsdk:"rules"`
	Members   types.List   `tfsdk:"members"`
}

type serverGroupRules struct {
	MaxServerPerHost types.Int64 `tfsdk:"max_server_per_host"`
}

var serverGroupRulesTypes = map[string]attr.Type{"max_server_per_host": types.Int64Type}

func (r *serverGroupResource) Metadata(
	_ context.Context,
	req resource.MetadataRequest,
	resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_compute_servergroup_v2"
}

func (r *serverGroupResource) Configure(
	_ context.Context,
	req resource.ConfigureRequest,
	resp *resource.ConfigureResponse,
) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *serverGroupResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	policies := []string{policyAntiAffinity, policySoftAntiAffinity}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a placement group in Cloud Servers using the v2 public API. A placement group distributes cloud servers across different hosts. A project can have up to 100 placement groups, and each group can contain up to 15 cloud servers at a time. Changing any argument creates a new placement group. " +
			"For more information about placement groups, see the [official Selectel documentation](" + placementGroupsDocs + ").",
		Attributes: map[string]schema.Attribute{
			"id":         serverGroupDocs.ID(),
			"project_id": serverGroupDocs.ProjectID(),
			"region":     serverGroupDocs.Region(),
			"name": serverGroupDocs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{schemadoc.NonEmptyTrimmed(), schemadoc.LengthAtMost(255)},
				PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
			}, schemadoc.Field{Definition: "Name of the placement group."}),
			"policies": serverGroupDocs.List(schema.ListAttribute{
				Required:    true,
				ElementType: types.StringType,
				Validators: []validator.List{
					schemadoc.DescribeList(listvalidator.SizeBetween(1, 1), "The list must contain exactly one policy."),
					schemadoc.DescribeList(
						listvalidator.ValueStringsAre(stringvalidator.OneOf(policies...)),
						"Available values are "+schemadoc.CodeList(policies)+".",
					),
				},
				PlanModifiers: []planmodifier.List{schemadoc.RequiresReplaceList()},
			}, schemadoc.Field{
				Definition: "Placement policy of the placement group.",
				Behavior: "With `anti-affinity`, cloud server creation fails if no host satisfies the policy. " +
					"With `soft-anti-affinity`, cloud servers are placed on hosts that already run group members when no separate host is available. " +
					"Do not set `rules` with `soft-anti-affinity`.",
			}),
			"rules": serverGroupDocs.Object(schema.SingleNestedAttribute{
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.Object{
					objectplanmodifier.UseStateForUnknown(),
					schemadoc.RequiresReplaceObject(),
				},
				Attributes: map[string]schema.Attribute{
					"max_server_per_host": serverGroupDocs.Int64(schema.Int64Attribute{
						Required: true,
						// The SDK sends the value as an int, which has 32 bits on 32-bit builds.
						Validators: []validator.Int64{schemadoc.Between(1, math.MaxInt32)},
					}, schemadoc.Field{
						Definition: "Maximum number of cloud servers from the placement group allowed on a single host.",
					}),
				},
			}, schemadoc.Field{
				Definition: "Rules of the placement policy.",
				Behavior:   "This argument is supported only with the `anti-affinity` policy. If omitted, the API applies the default rules.",
			}),
			"members": schema.ListAttribute{
				Computed:    true,
				ElementType: types.StringType,
				Description: "Unique identifiers of the cloud servers in the placement group.",
			},
		},
	}
}

func (r *serverGroupResource) ValidateConfig(
	ctx context.Context,
	req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse,
) {
	var config serverGroupModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || config.Rules.IsNull() || config.Rules.IsUnknown() || config.Policies.IsUnknown() {
		return
	}
	var policies []types.String
	resp.Diagnostics.Append(config.Policies.ElementsAs(ctx, &policies, false)...)
	if len(policies) == 1 && !policies[0].IsUnknown() && policies[0].ValueString() != policyAntiAffinity {
		resp.Diagnostics.AddAttributeError(path.Root("rules"), "Unsupported rules",
			fmt.Sprintf("The rules are supported only with the %q policy.", policyAntiAffinity))
	}
}

func (r *serverGroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	var policies []string
	resp.Diagnostics.Append(plan.Policies.ElementsAs(ctx, &policies, false)...)
	opts := servergroup.CreateOpts{Name: plan.Name.ValueString()}
	withRules := !plan.Rules.IsNull() && !plan.Rules.IsUnknown()
	if withRules {
		var rules serverGroupRules
		resp.Diagnostics.Append(plan.Rules.As(ctx, &rules, objectAsOptions)...)
		opts.MaxServerPerHost = int(rules.MaxServerPerHost.ValueInt64())
	}
	if resp.Diagnostics.HasError() {
		return
	}
	// A configuration whose values are unknown at plan skips the validators,
	// so the known values are checked again before the request.
	resp.Diagnostics.Append(checkPolicy(policies, withRules)...)
	if resp.Diagnostics.HasError() {
		return
	}
	opts.Policy = policies[0]
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := plan.Region.ValueString()
	client, err := r.client(ctx, plan.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	group, _, err := servergroup.Create(ctx, client, opts)
	if err != nil {
		resp.Diagnostics.Append(apiError("Create placement group", region, err))
		return
	}
	resp.Diagnostics.Append(plan.observe(ctx, group)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// checkPolicy rejects anything but one policy, and rules with a policy other
// than anti-affinity.
func checkPolicy(policies []string, withRules bool) diag.Diagnostics {
	var diags diag.Diagnostics
	if len(policies) != 1 {
		diags.AddAttributeError(path.Root("policies"), "Invalid policies",
			fmt.Sprintf("Set exactly one policy, got %d.", len(policies)))
	} else if withRules && policies[0] != policyAntiAffinity {
		diags.AddAttributeError(path.Root("rules"), "Unsupported rules",
			fmt.Sprintf("The rules are supported only with the %q policy.", policyAntiAffinity))
	}

	return diags
}

// observe copies what the API reports. The rules are always an object, so an
// omitted rules argument keeps a known value and does not replace the group.
func (m *serverGroupModel) observe(ctx context.Context, group *servergroup.View) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(group.ID)
	m.Name = types.StringValue(group.Name)
	policies, d := types.ListValueFrom(ctx, types.StringType, []string{group.Policy})
	diags.Append(d...)
	m.Policies = policies
	limit := types.Int64Null()
	if group.Rules.MaxServerPerHost > 0 {
		limit = types.Int64Value(int64(group.Rules.MaxServerPerHost))
	}
	rules, d := types.ObjectValue(serverGroupRulesTypes, map[string]attr.Value{"max_server_per_host": limit})
	diags.Append(d...)
	m.Rules = rules
	members := group.Members
	if members == nil {
		members = []string{}
	}
	list, d := types.ListValueFrom(ctx, types.StringType, members)
	diags.Append(d...)
	m.Members = list

	return diags
}

func (r *serverGroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	group, _, err := servergroup.Get(ctx, client, state.ID.ValueString())
	if sdk.IsKind(err, sdk.KindNotFound) {
		if err := confirmServerGroupAbsent(ctx, client, state.ID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Read placement group", withCauses(err))
			return
		}
		resp.State.RemoveResource(ctx)

		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read placement group", region, err))
		return
	}
	resp.Diagnostics.Append(state.observe(ctx, group)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update has nothing to change in place: every argument replaces the group.
func (r *serverGroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior serverGroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Members = prior.Members
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverGroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverGroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	_, err = servergroup.Delete(ctx, client, state.ID.ValueString())
	switch {
	case sdk.IsKind(err, sdk.KindNotFound):
		if err := confirmServerGroupAbsent(ctx, client, state.ID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Delete placement group", withCauses(err))
		}
	case err != nil:
		resp.Diagnostics.Append(apiError("Delete placement group", region, err))
	}
}

func (r *serverGroupResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid placement group import ID", fmt.Sprintf("Expected a placement group UUID, got %q.", req.ID))
		return
	}
	r.importExisting(ctx, req.ID, importTarget{
		noun: "placement group",
		missing: func(project, region string) string {
			return fmt.Sprintf("Placement group %s is not found in project %s, pool %s.", req.ID, project, region)
		},
		read: func(ctx context.Context, client *sdk.Client) error {
			_, _, err := servergroup.Get(ctx, client, req.ID)
			return err
		},
	}, resp)
}
