package compute

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const flavorDocsURL = "https://docs.selectel.ru/en/cloud-servers/create/create-flavor/"

var (
	// flavorIDPattern follows the API: Latin letters, digits, spaces, dots,
	// underscores and hyphens, without spaces at the ends.
	flavorIDPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]([a-zA-Z0-9. _-]{0,253}[a-zA-Z0-9._-])?$`)
	digitsPattern   = regexp.MustCompile(`^[0-9]+$`)
	gpuPattern      = regexp.MustCompile(`^[^:\s]+:[1-9][0-9]*$`)
)

func flavorIDValidator() validator.String {
	return schemadoc.DescribeString(stringvalidator.All(
		stringvalidator.RegexMatches(flavorIDPattern,
			"must have from 1 to 255 Latin letters, digits, spaces and the characters . _ -, and cannot start or end with a space"),
		notOnlyDigits{},
	), "The ID has from 1 to 255 characters: Latin letters, digits, spaces, and `.`, `_`, `-`. It cannot start or end with a space or consist only of digits.")
}

// notOnlyDigits rejects the numeric IDs that the cloud keeps for its own flavors.
type notOnlyDigits struct{}

func (notOnlyDigits) Description(context.Context) string { return "cannot consist only of digits" }

func (v notOnlyDigits) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v notOnlyDigits) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if digitsPattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid flavor ID",
			"Value "+req.ConfigValue.String()+" "+v.Description(ctx)+".")
	}
}

type flavorResource struct{ connection }

func NewFlavorResource() resource.Resource { return &flavorResource{} }

var (
	_ resource.Resource                = (*flavorResource)(nil)
	_ resource.ResourceWithConfigure   = (*flavorResource)(nil)
	_ resource.ResourceWithImportState = (*flavorResource)(nil)
)

type flavorModel struct {
	ID          types.String `tfsdk:"id"`
	ProjectID   types.String `tfsdk:"project_id"`
	Region      types.String `tfsdk:"region"`
	FlavorID    types.String `tfsdk:"flavor_id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	VCPUs       types.Int64  `tfsdk:"vcpus"`
	RAM         types.Int64  `tfsdk:"ram"`
	Disk        types.Int64  `tfsdk:"disk"`

	// The line parameters are kept from the configuration: the API does not return them.
	GPU              types.String `tfsdk:"gpu"`
	DedicatedCPUs    types.Bool   `tfsdk:"dedicated_cpus"`
	HighFreq         types.Bool   `tfsdk:"highfreq"`
	UltraHighFreq    types.Bool   `tfsdk:"ultra_highfreq"`
	NetworkQoS       types.Int64  `tfsdk:"network_qos"`
	AvailabilityZone types.String `tfsdk:"availability_zone"`
	VCPUsVendor      types.String `tfsdk:"vcpus_vendor"`

	ExtraSpecs        types.Map     `tfsdk:"extra_specs"`
	AvailabilityZones types.List    `tfsdk:"availability_zones"`
	Swap              types.Int64   `tfsdk:"swap"`
	Ephemeral         types.Int64   `tfsdk:"ephemeral"`
	RxTxFactor        types.Float64 `tfsdk:"rx_tx_factor"`
}

func (r *flavorResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_flavor_v2"
}

func (r *flavorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *flavorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	docs := schemadoc.Resource{Name: "flavor", Location: serverLocation}
	replace := []planmodifier.String{schemadoc.RequiresReplace()}
	replaceInt := []planmodifier.Int64{schemadoc.RequiresReplaceInt64()}
	const lineBehavior = "This argument is not returned by the API or restored on import. After import, leave it unset. Otherwise, the flavor is replaced. " +
		"Its effect is reflected in `extra_specs` and `availability_zones`."
	line := func(definition string) schema.BoolAttribute {
		return docs.Bool(schema.BoolAttribute{
			Optional:      true,
			PlanModifiers: []planmodifier.Bool{schemadoc.BoolRequiresReplace()},
		}, schemadoc.Field{Definition: definition, Behavior: lineBehavior})
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a private flavor in Cloud Servers using the v2 public API. " +
			"Private flavors are available to all projects in the account and must have a unique name. Changing any argument creates a new flavor. " +
			"For more information about flavors, see the [official Selectel documentation](" + flavorDocsURL + ").",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ID(),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"flavor_id": docs.String(schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				Validators:    []validator.String{flavorIDValidator()},
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Custom unique identifier for the flavor.",
				Behavior:   "The ID must be unused in the pool. If omitted, the API generates an ID automatically.",
			}),
			"name": docs.String(schema.StringAttribute{
				Required:      true,
				Validators:    []validator.String{schemadoc.NonEmptyTrimmed(), schemadoc.LengthAtMost(255)},
				PlanModifiers: replace,
			}, schemadoc.Field{Definition: "Name of the flavor."}),
			"description": docs.String(schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Description of the flavor.",
				Behavior:   "If omitted, a new flavor has an empty description, and an imported flavor keeps its existing description.",
			}),
			"vcpus": docs.Int64(schema.Int64Attribute{
				Required:      true,
				Validators:    []validator.Int64{schemadoc.AtLeast(1)},
				PlanModifiers: replaceInt,
			}, schemadoc.Field{Definition: "Number of vCPUs."}),
			"ram": docs.Int64(schema.Int64Attribute{
				Required:      true,
				Validators:    []validator.Int64{schemadoc.AtLeast(1)},
				PlanModifiers: replaceInt,
			}, schemadoc.Field{Definition: "Amount of RAM in MB."}),
			"disk": docs.Int64(schema.Int64Attribute{
				Required:      true,
				Validators:    []validator.Int64{schemadoc.AtLeast(0)},
				PlanModifiers: replaceInt,
			}, schemadoc.Field{
				Definition: "Size of the local disk in GB.",
				Behavior:   "Set to `0` to create a flavor without a local disk for cloud servers that boot from a network volume.",
			}),
			"gpu": docs.String(schema.StringAttribute{
				Optional: true,
				Validators: []validator.String{schemadoc.DescribeString(
					stringvalidator.RegexMatches(gpuPattern, "must have the format <model>:<count>"),
					"The format is `<model>:<count>`.",
				)},
				PlanModifiers: replace,
			}, schemadoc.Field{Definition: "GPU model and count.", Behavior: lineBehavior}),
			"dedicated_cpus": line("Specifies if the flavor uses dedicated cores."),
			"highfreq":       line("Specifies if the flavor uses high-frequency CPUs."),
			"ultra_highfreq": line("Specifies if the flavor uses ultra high-frequency CPUs."),
			"network_qos": docs.Int64(schema.Int64Attribute{
				Optional:      true,
				Validators:    []validator.Int64{schemadoc.AtLeast(1)},
				PlanModifiers: replaceInt,
			}, schemadoc.Field{Definition: "Network bandwidth class of the flavor.", Behavior: lineBehavior}),
			"availability_zone": docs.String(schema.StringAttribute{
				Optional:      true,
				Validators:    []validator.String{schemadoc.NonEmptyTrimmed()},
				PlanModifiers: replace,
			}, schemadoc.Field{
				Definition: "Target pool segment for the flavor, for example, `ru-9a`.",
				Behavior:   "The resulting pool segments in `availability_zones` may differ. " + lineBehavior,
				Source:     schemadoc.FromDataSource("selectel_compute_availability_zones_v2", "available pool segments"),
			}),
			"vcpus_vendor": docs.String(schema.StringAttribute{
				Optional:      true,
				Validators:    []validator.String{schemadoc.OneOf("intel", "amd")},
				PlanModifiers: replace,
			}, schemadoc.Field{Definition: "CPU vendor.", Behavior: lineBehavior}),
			"extra_specs": schema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Extra properties of the flavor, for example, `hw:cpu_policy = \"dedicated\"` for a flavor with dedicated cores.",
			},
			"availability_zones": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Sorted pool segments where the flavor is available.",
			},
			"swap":         schema.Int64Attribute{Computed: true, Description: "Size of the swap disk in MB."},
			"ephemeral":    schema.Int64Attribute{Computed: true, Description: "Size of the ephemeral disk in GB."},
			"rx_tx_factor": schema.Float64Attribute{Computed: true, Description: "Ratio of received to transmitted network bandwidth."},
		},
	}
}

func boolPointer(value types.Bool) *bool {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	known := value.ValueBool()

	return &known
}

func (r *flavorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan flavorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := plan.Region.ValueString()
	client, err := r.client(ctx, plan.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	// An unknown flavor_id is an empty string here, and the API generates the ID.
	created, _, err := flavor.Create(ctx, client, flavor.CreateOpts{
		ID:               plan.FlavorID.ValueString(),
		Name:             plan.Name.ValueString(),
		Description:      plan.Description.ValueString(),
		VCPUs:            int(plan.VCPUs.ValueInt64()),
		RAM:              int(plan.RAM.ValueInt64()),
		Disk:             int(plan.Disk.ValueInt64()),
		IsPublic:         false,
		GPU:              plan.GPU.ValueString(),
		DedicatedCPUs:    boolPointer(plan.DedicatedCPUs),
		NetworkQoS:       int(plan.NetworkQoS.ValueInt64()),
		AvailabilityZone: plan.AvailabilityZone.ValueString(),
		HighFreq:         boolPointer(plan.HighFreq),
		UltraHighFreq:    boolPointer(plan.UltraHighFreq),
		VCPUsVendor:      plan.VCPUsVendor.ValueString(),
	})
	if err != nil {
		resp.Diagnostics.Append(apiError("Create flavor", region, err))
		return
	}
	resp.Diagnostics.Append(plan.observe(ctx, created)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// observe copies what the API reports and leaves the line parameters as they are.
func (m *flavorModel) observe(ctx context.Context, view *flavor.View) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(view.ID)
	m.FlavorID = types.StringValue(view.ID)
	m.Name = types.StringValue(view.Name)
	m.Description = types.StringValue(view.Description)
	m.VCPUs = types.Int64Value(int64(view.VCPUs))
	m.RAM = types.Int64Value(int64(view.RAM))
	m.Disk = types.Int64Value(int64(view.Disk))
	specs := view.ExtraSpecs
	if specs == nil {
		specs = map[string]string{}
	}
	extraSpecs, d := types.MapValueFrom(ctx, types.StringType, specs)
	diags.Append(d...)
	m.ExtraSpecs = extraSpecs
	availabilityZones, d := types.ListValueFrom(ctx, types.StringType, sortedZones(view.AvailabilityZones))
	diags.Append(d...)
	m.AvailabilityZones = availabilityZones
	m.Swap = types.Int64Value(int64(view.Swap))
	m.Ephemeral = types.Int64Value(int64(view.Ephemeral))
	m.RxTxFactor = types.Float64Value(float64(view.RxTxFactor))

	return diags
}

func (r *flavorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state flavorModel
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
	view, _, err := flavor.Get(ctx, client, state.ID.ValueString())
	if sdk.IsKind(err, sdk.KindNotFound) {
		if err := confirmFlavorAbsent(ctx, client, state.ID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Read flavor", withCauses(err))
			return
		}
		resp.State.RemoveResource(ctx)

		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read flavor", region, err))
		return
	}
	resp.Diagnostics.Append(state.observe(ctx, view)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update has nothing to change in place: the API cannot change a flavor, so
// every argument replaces it.
func (r *flavorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior flavorModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
}

func (r *flavorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state flavorModel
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
	_, err = flavor.Delete(ctx, client, state.ID.ValueString())
	switch {
	case sdk.IsKind(err, sdk.KindNotFound):
		if err := confirmFlavorAbsent(ctx, client, state.ID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Delete flavor", withCauses(err))
		}
	case err != nil:
		resp.Diagnostics.Append(apiError("Delete flavor", region, err))
	}
}

func (r *flavorResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	r.importExisting(ctx, req.ID, importTarget{
		noun: "flavor",
		missing: func(_, region string) string {
			return fmt.Sprintf("Flavor %q is not found in pool %s.", req.ID, region)
		},
		read: func(ctx context.Context, client *sdk.Client) error {
			_, _, err := flavor.Get(ctx, client, req.ID)
			return err
		},
	}, resp)
}
