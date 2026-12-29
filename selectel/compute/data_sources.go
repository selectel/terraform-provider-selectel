package compute

import (
	"context"
	"fmt"
	"slices"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/availabilityzone"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/servergroup"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

type flavorDataSource struct{ dataConnection }

func NewFlavorDataSource() datasource.DataSource { return &flavorDataSource{} }

type flavorDataModel struct {
	ID                types.String  `tfsdk:"id"`
	ProjectID         types.String  `tfsdk:"project_id"`
	Region            types.String  `tfsdk:"region"`
	FlavorID          types.String  `tfsdk:"flavor_id"`
	Name              types.String  `tfsdk:"name"`
	Description       types.String  `tfsdk:"description"`
	VCPUs             types.Int64   `tfsdk:"vcpus"`
	RAM               types.Int64   `tfsdk:"ram"`
	Disk              types.Int64   `tfsdk:"disk"`
	MinRAM            types.Int64   `tfsdk:"min_ram"`
	MinDisk           types.Int64   `tfsdk:"min_disk"`
	IsPublic          types.Bool    `tfsdk:"is_public"`
	Swap              types.Int64   `tfsdk:"swap"`
	RxTxFactor        types.Float64 `tfsdk:"rx_tx_factor"`
	ExtraSpecs        types.Map     `tfsdk:"extra_specs"`
	AvailabilityZones types.List    `tfsdk:"availability_zones"`
}

func (d *flavorDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_flavor_v2"
}

func (d *flavorDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	docs := schemadoc.DataSource{Name: "flavor", Location: serverLocation}
	size := func(what, definition string) schema.Int64Attribute {
		return docs.Int64(schema.Int64Attribute{
			Optional: true, Computed: true,
			Validators: []validator.Int64{schemadoc.AtLeast(0)},
		}, schemadoc.Field{Definition: definition, Behavior: docs.IfOmitted(what)})
	}
	minimum := func(definition string) schema.Int64Attribute {
		return docs.Int64(schema.Int64Attribute{
			Optional:   true,
			Validators: []validator.Int64{schemadoc.AtLeast(0), schemadoc.ConflictsWith("flavor_id")},
		}, schemadoc.Field{Definition: definition})
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provides information about a flavor in Cloud Servers. This data source finds a flavor by `flavor_id` or matches a single flavor across both public flavors and the account's private flavors using the specified filter arguments. " +
			"For more information about flavors, see the [official Selectel documentation](" + flavorDocsURL + ").",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ID(),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"flavor_id": docs.Filter("ID", schemadoc.Field{
				Definition: "Unique identifier of the flavor to search for.",
				Behavior:   "The found flavor must also match any other specified filters.",
				Source:     schemadoc.FromOpenStackCLI("flavor ID", "openstack flavor list --all", "ID"),
			}, schemadoc.NonEmpty(), schemadoc.ConflictsWith("name", "min_disk", "min_ram")),
			"name": docs.Filter("name", schemadoc.Field{
				Definition: "Exact name of the flavor to search for.",
				Source:     schemadoc.FromOpenStackCLI("flavor name", "openstack flavor list --all", "Name"),
			}, schemadoc.NonEmpty(), schemadoc.ConflictsWith("flavor_id")),
			"description": docs.Filter("description", schemadoc.Field{
				Definition: "Exact description of the flavor to search for.",
				Behavior:   "The description is free-form text.",
			}),
			"vcpus":    size("number of vCPUs", "Number of vCPUs of the flavor to search for."),
			"ram":      size("amount of RAM", "Amount of RAM in MB of the flavor to search for."),
			"disk":     size("size of the local disk", "Size of the local disk in GB of the flavor to search for."),
			"min_ram":  minimum("Minimum amount of RAM in MB of the flavor to search for."),
			"min_disk": minimum("Minimum size of the local disk in GB of the flavor to search for."),
			"is_public": docs.Bool(schema.BoolAttribute{
				Optional: true, Computed: true,
			}, schemadoc.Field{
				Definition: "Specifies if the search is limited to public or private flavors.",
				Behavior:   "Set to `true` to search only public flavors, or `false` to search only private flavors of the account. " + docs.IfOmitted("value"),
			}),
			"swap":         schema.Int64Attribute{Computed: true, Description: "Size of the swap disk in MB."},
			"rx_tx_factor": schema.Float64Attribute{Computed: true, Description: "Ratio of received to transmitted network bandwidth."},
			"extra_specs": schema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Extra properties of the flavor, for example, `hw:cpu_policy = \"dedicated\"` for a flavor with dedicated cores.",
			},
			"availability_zones": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Sorted pool segments where the flavor is available.",
			},
		},
	}
}

// matchesFlavor checks the exact selectors and the lower bounds of the lookup.
func (m flavorDataModel) matchesFlavor(candidate *flavor.View) bool {
	exact := func(wanted types.Int64, value int) bool {
		return wanted.IsNull() || wanted.ValueInt64() == int64(value)
	}
	atLeast := func(wanted types.Int64, value int) bool {
		return wanted.IsNull() || int64(value) >= wanted.ValueInt64()
	}

	return (m.Name.IsNull() || m.Name.ValueString() == candidate.Name) &&
		(m.Description.IsNull() || m.Description.ValueString() == candidate.Description) &&
		exact(m.VCPUs, candidate.VCPUs) && exact(m.RAM, candidate.RAM) && exact(m.Disk, candidate.Disk) &&
		atLeast(m.MinRAM, candidate.RAM) && atLeast(m.MinDisk, candidate.Disk) &&
		(m.IsPublic.IsNull() || m.IsPublic.ValueBool() == candidate.IsPublic)
}

func (d *flavorDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config flavorDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := config.Region.ValueString()
	client, err := d.client(ctx, config.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	var found *flavor.View
	if id := config.FlavorID.ValueString(); id != "" {
		found, _, err = flavor.Get(ctx, client, id)
		if sdk.IsKind(err, sdk.KindNotFound) || (err == nil && !config.matchesFlavor(found)) {
			resp.Diagnostics.AddError("Flavor not found",
				fmt.Sprintf("Flavor %q that matches the selectors is not found in pool %s.", id, region))

			return
		}
		if err != nil {
			resp.Diagnostics.Append(apiError("Read flavor", region, err))
			return
		}
	} else {
		// The list holds the public flavors and the private flavors of the account.
		all, err := flavor.ListDetail(ctx, client, flavor.ListOpts{})
		if err != nil {
			resp.Diagnostics.Append(apiError("List flavors", region, err))
			return
		}
		matched := slices.DeleteFunc(all, func(candidate flavor.View) bool { return !config.matchesFlavor(&candidate) })
		switch len(matched) {
		case 0:
			resp.Diagnostics.AddError("Flavor not found", "No flavor matches the selectors. Change the search criteria.")
			return
		case 1:
			found = &matched[0]
		default:
			resp.Diagnostics.AddError("Multiple flavors found",
				fmt.Sprintf("%d flavors match the selectors. Refine the search criteria or set flavor_id.", len(matched)))

			return
		}
	}
	config.ID = types.StringValue(found.ID)
	config.FlavorID = types.StringValue(found.ID)
	config.Name = types.StringValue(found.Name)
	config.Description = types.StringValue(found.Description)
	config.VCPUs = types.Int64Value(int64(found.VCPUs))
	config.RAM = types.Int64Value(int64(found.RAM))
	config.Disk = types.Int64Value(int64(found.Disk))
	config.IsPublic = types.BoolValue(found.IsPublic)
	config.Swap = types.Int64Value(int64(found.Swap))
	config.RxTxFactor = types.Float64Value(float64(found.RxTxFactor))
	var diags diag.Diagnostics
	config.ExtraSpecs, diags = types.MapValueFrom(ctx, types.StringType, nonNilMap(found.ExtraSpecs))
	resp.Diagnostics.Append(diags...)
	config.AvailabilityZones, diags = types.ListValueFrom(ctx, types.StringType, sortedZones(found.AvailabilityZones))
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

// sortedZones orders the pool segments of a flavor, as the API keeps no order.
func sortedZones(zones []string) []string {
	return nonNilSlice(slices.Sorted(slices.Values(zones)))
}

func nonNilSlice(values []string) []string {
	if values == nil {
		return []string{}
	}

	return values
}

func nonNilMap(values map[string]string) map[string]string {
	if values == nil {
		return map[string]string{}
	}

	return values
}

type serverGroupDataSource struct{ dataConnection }

func NewServerGroupDataSource() datasource.DataSource { return &serverGroupDataSource{} }

type serverGroupDataModel struct {
	ID            types.String `tfsdk:"id"`
	ProjectID     types.String `tfsdk:"project_id"`
	Region        types.String `tfsdk:"region"`
	ServerGroupID types.String `tfsdk:"servergroup_id"`
	Name          types.String `tfsdk:"name"`
	UserID        types.String `tfsdk:"user_id"`
	Policies      types.List   `tfsdk:"policies"`
	Rules         types.Object `tfsdk:"rules"`
	Members       types.List   `tfsdk:"members"`
}

func (d *serverGroupDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_servergroup_v2"
}

func (d *serverGroupDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	docs := schemadoc.DataSource{Name: "placement group", Location: serverLocation}
	selectors := schemadoc.ExactlyOneOf("servergroup_id", "name")
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provides information about a placement group in Cloud Servers. This data source finds a placement group in the project by `servergroup_id` or `name`. " +
			"For more information about placement groups, see the [official Selectel documentation](" + placementGroupsDocs + ").",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ID(),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"servergroup_id": docs.Filter("ID", schemadoc.Field{
				Definition: "Unique identifier of the placement group to search for.",
				Source:     schemadoc.FromOpenStackCLI("placement group ID", "openstack server group list", "ID"),
			}, schemadoc.UUID(), selectors),
			"name": docs.Filter("name", schemadoc.Field{
				Definition: "Exact name of the placement group to search for.",
				Behavior:   "The name must match exactly one placement group in the project and pool.",
				Source:     schemadoc.FromOpenStackCLI("placement group name", "openstack server group list", "Name"),
			}, schemadoc.NonEmpty(), selectors),
			"user_id": docs.Computed("Unique identifier of the user that created the placement group."),
			"policies": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Placement policy of the placement group.",
			},
			"rules": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "Rules of the placement policy.",
				Attributes: map[string]schema.Attribute{
					"max_server_per_host": schema.Int64Attribute{
						Computed:            true,
						MarkdownDescription: "Maximum number of cloud servers from the placement group allowed on a single host. The value is `null` if the rule is not set.",
					},
				},
			},
			"members": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Unique identifiers of the cloud servers in the placement group.",
			},
		},
	}
}

func (d *serverGroupDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config serverGroupDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := config.Region.ValueString()
	client, err := d.client(ctx, config.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	var found *servergroup.View
	if id := config.ServerGroupID.ValueString(); id != "" {
		found, _, err = servergroup.Get(ctx, client, id)
		if sdk.IsKind(err, sdk.KindNotFound) {
			resp.Diagnostics.AddError("Placement group not found",
				fmt.Sprintf("Placement group %s is not found in pool %s.", id, region))

			return
		}
		if err != nil {
			resp.Diagnostics.Append(apiError("Read placement group", region, err))
			return
		}
	} else {
		name := config.Name.ValueString()
		all, _, err := servergroup.List(ctx, client)
		if err != nil {
			resp.Diagnostics.Append(apiError("List placement groups", region, err))
			return
		}
		matched := slices.DeleteFunc(all, func(candidate servergroup.View) bool { return candidate.Name != name })
		switch len(matched) {
		case 0:
			resp.Diagnostics.AddError("Placement group not found",
				fmt.Sprintf("Placement group %q is not found in pool %s.", name, region))

			return
		case 1:
			found = &matched[0]
		default:
			resp.Diagnostics.AddError("Multiple placement groups found",
				fmt.Sprintf("%d placement groups have the name %q. Set servergroup_id.", len(matched), name))

			return
		}
	}
	config.ID = types.StringValue(found.ID)
	config.ServerGroupID = types.StringValue(found.ID)
	config.Name = types.StringValue(found.Name)
	config.UserID = types.StringValue(found.UserID)
	var diags diag.Diagnostics
	config.Policies, diags = types.ListValueFrom(ctx, types.StringType, []string{found.Policy})
	resp.Diagnostics.Append(diags...)
	limit := types.Int64Null()
	if found.Rules.MaxServerPerHost > 0 {
		limit = types.Int64Value(int64(found.Rules.MaxServerPerHost))
	}
	config.Rules, diags = types.ObjectValue(serverGroupRulesTypes, map[string]attr.Value{"max_server_per_host": limit})
	resp.Diagnostics.Append(diags...)
	config.Members, diags = types.ListValueFrom(ctx, types.StringType, nonNilSlice(found.Members))
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

const (
	zoneAvailable   = "available"
	zoneUnavailable = "unavailable"
)

type availabilityZonesDataSource struct{ dataConnection }

func NewAvailabilityZonesDataSource() datasource.DataSource { return &availabilityZonesDataSource{} }

type availabilityZonesDataModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Region    types.String `tfsdk:"region"`
	State     types.String `tfsdk:"state"`
	Names     types.List   `tfsdk:"names"`
}

func (d *availabilityZonesDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_availability_zones_v2"
}

func (d *availabilityZonesDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	docs := schemadoc.DataSource{Name: "availability zone", Location: serverLocation}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provides a list of pool segments in which you can create a cloud server in Cloud Servers. For more information about cloud server availability, see the [official Selectel documentation](" + schemadoc.LocationLink("", serverLocation).URL + ").",
		Attributes: map[string]schema.Attribute{
			"id":         docs.Computed("Pool containing the segments."),
			"project_id": docs.ProjectID(),
			"region": docs.String(schema.StringAttribute{
				Required:   true,
				Validators: []validator.String{schemadoc.NonEmptyTrimmed()},
			}, schemadoc.Field{
				Definition: "Pool containing the segments, for example, `ru-6`.",
				Concept:    schemadoc.LocationLink("available pools", serverLocation),
			}),
			"state": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.OneOf(zoneAvailable, zoneUnavailable)},
			}, schemadoc.Field{
				Definition: "State of the pool segments to filter by.",
				Behavior:   "If omitted, the data source returns pool segments in the `available` state.",
			}),
			"names": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Sorted names of the pool segments, for example, `ru-6a`.",
			},
		},
	}
}

func (d *availabilityZonesDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config availabilityZonesDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := config.Region.ValueString()
	client, err := d.client(ctx, config.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return
	}
	zones, _, err := availabilityzone.List(ctx, client)
	if err != nil {
		resp.Diagnostics.Append(apiError("List availability zones", region, err))
		return
	}
	if config.State.IsNull() {
		config.State = types.StringValue(zoneAvailable)
	}
	available := config.State.ValueString() == zoneAvailable
	names := make([]string, 0, len(zones))
	for _, zone := range zones {
		if zone.State.Available == available {
			names = append(names, zone.Name)
		}
	}
	sort.Strings(names)
	config.ID = config.Region
	var diags diag.Diagnostics
	config.Names, diags = types.ListValueFrom(ctx, types.StringType, names)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}
