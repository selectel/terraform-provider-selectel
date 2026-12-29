package compute

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

type instanceDataSource struct{ dataConnection }

func NewInstanceDataSource() datasource.DataSource { return &instanceDataSource{} }

type instanceDataModel struct {
	ID                        types.String `tfsdk:"id"`
	ProjectID                 types.String `tfsdk:"project_id"`
	Region                    types.String `tfsdk:"region"`
	Name                      types.String `tfsdk:"name"`
	FlavorID                  types.String `tfsdk:"flavor_id"`
	FlavorName                types.String `tfsdk:"flavor_name"`
	ImageID                   types.String `tfsdk:"image_id"`
	ImageName                 types.String `tfsdk:"image_name"`
	AvailabilityZone          types.String `tfsdk:"availability_zone"`
	KeyPair                   types.String `tfsdk:"key_pair"`
	Metadata                  types.Map    `tfsdk:"metadata"`
	Tags                      types.Set    `tfsdk:"tags"`
	Preemptible               types.Bool   `tfsdk:"preemptible"`
	PreemptibleForbiddenUntil types.String `tfsdk:"preemptible_forbidden_until"`
	PowerState                types.String `tfsdk:"power_state"`
	Network                   types.List   `tfsdk:"network"`
	AccessIPv4                types.String `tfsdk:"access_ip_v4"`
	AccessIPv6                types.String `tfsdk:"access_ip_v6"`
	Created                   types.String `tfsdk:"created"`
	Updated                   types.String `tfsdk:"updated"`
}

type instanceDataNetwork struct {
	UUID      types.String `tfsdk:"uuid"`
	Name      types.String `tfsdk:"name"`
	Port      types.String `tfsdk:"port"`
	FixedIPv4 types.String `tfsdk:"fixed_ip_v4"`
	FixedIPv6 types.String `tfsdk:"fixed_ip_v6"`
	MAC       types.String `tfsdk:"mac"`
}

var instanceDataNetworkTypes = map[string]attr.Type{
	"uuid": types.StringType, "name": types.StringType, "port": types.StringType,
	"fixed_ip_v4": types.StringType, "fixed_ip_v6": types.StringType, "mac": types.StringType,
}

func (d *instanceDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_instance_v2"
}

func (d *instanceDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	docs := schemadoc.DataSource{Name: "cloud server", Location: serverLocation}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provides information about a cloud server in Cloud Servers. This data source finds a cloud server in the project by its ID. " +
			"For more information about cloud servers, see the [official Selectel documentation](" + serverDocsURL + ").",
		Attributes: map[string]schema.Attribute{
			"id": docs.String(schema.StringAttribute{
				Required:   true,
				Validators: []validator.String{schemadoc.UUID()},
			}, serverIDField),
			"project_id":        docs.ProjectID(),
			"region":            docs.Region(),
			"name":              docs.Computed("Name of the cloud server."),
			"flavor_id":         docs.Computed("Unique identifier of the flavor. The value is empty if the flavor no longer exists."),
			"flavor_name":       docs.Computed("Name of the flavor. The value is empty if the flavor no longer exists."),
			"image_id":          docs.Computed("Unique identifier of the image. The value is empty for a cloud server that boots from a network volume."),
			"image_name":        docs.Computed("Name of the image. The value is empty if the image no longer exists."),
			"availability_zone": docs.Computed("Pool segment where the cloud server is located."),
			"key_pair":          docs.Computed("Name of the public SSH key placed on the cloud server."),
			"metadata": schema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "Key-value pairs of the cloud server. The map contains both custom pairs and service pairs added by the Control panel.",
			},
			"tags": schema.SetAttribute{
				Computed: true, ElementType: types.StringType,
				MarkdownDescription: "Tags assigned to the cloud server, excluding the `preemptible` tag.",
			},
			"preemptible": schema.BoolAttribute{Computed: true, Description: "Specifies if the cloud server is preemptible."},
			"preemptible_forbidden_until": docs.Computed(
				"Time until which preemptible mode cannot be re-enabled for the cloud server. The value is empty when there is no restriction."),
			"power_state": docs.Computed("Current status of the cloud server in lowercase, for example, `active`, `shutoff`, or `shelved_offloaded`."),
			"network": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Network interfaces of the cloud server, sorted by network ID and port ID.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"uuid":        docs.Computed("Unique identifier of the network."),
					"name":        docs.Computed("Name of the network."),
					"port":        docs.Computed("Unique identifier of the network port."),
					"fixed_ip_v4": docs.Computed("IPv4 address of the cloud server in the network."),
					"fixed_ip_v6": docs.Computed("IPv6 address of the cloud server in the network."),
					"mac":         docs.Computed("MAC address of the network interface."),
				}},
			},
			"access_ip_v4": docs.Computed("IPv4 access address of the cloud server."),
			"access_ip_v6": docs.Computed("IPv6 access address of the cloud server."),
			"created":      docs.Created(),
			"updated":      docs.Updated(),
		},
	}
}

func (d *instanceDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config instanceDataModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	project, region, id := config.ProjectID.ValueString(), config.Region.ValueString(), config.ID.ValueString()
	compute, err := d.client(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	imageClient, err := d.imagesClient(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	view, _, err := server.Get(ctx, compute, id)
	if serverGone(view, err) {
		resp.Diagnostics.AddError("Cloud server not found",
			fmt.Sprintf("Cloud server %s is not found in project %s, pool %s.", id, project, region))

		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read cloud server", region, err))
		return
	}
	// The server is read the same way as by the resource after an import.
	model := importedInstance(id, project, region)
	resp.Diagnostics.Append(model.importArguments(ctx, view)...)
	resp.Diagnostics.Append(model.observeServer(ctx, serverClients{compute: compute, images: imageClient}, view)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A deleted flavor has no ID, and the data source shows no name for it.
	if model.FlavorID.ValueString() == "" {
		model.FlavorName = types.StringValue("")
	}
	state := instanceDataModel{
		ID: model.ID, ProjectID: model.ProjectID, Region: model.Region, Name: model.Name,
		FlavorID: model.FlavorID, FlavorName: model.FlavorName, ImageID: model.ImageID, ImageName: model.ImageName,
		AvailabilityZone: model.AvailabilityZone, KeyPair: model.KeyPair,
		Metadata: model.AllMetadata, Tags: types.SetValueMust(types.StringType, nil),
		Preemptible: model.Preemptible, PreemptibleForbiddenUntil: model.PreemptibleForbiddenUntil,
		// The data source reports any status, including the transitional ones.
		PowerState: types.StringValue(strings.ToLower(view.Status)),
		AccessIPv4: model.AccessIPv4, AccessIPv6: model.AccessIPv6,
		Created: model.Created, Updated: model.Updated,
	}
	if !model.Tags.IsNull() {
		state.Tags = model.Tags
	}
	var interfaces []networkModel
	resp.Diagnostics.Append(model.Network.ElementsAs(ctx, &interfaces, false)...)
	listed := make([]instanceDataNetwork, 0, len(interfaces))
	for _, item := range interfaces {
		listed = append(listed, instanceDataNetwork{
			UUID: item.UUID, Name: item.Name, Port: item.Port,
			FixedIPv4: item.FixedIPv4, FixedIPv6: item.FixedIPv6, MAC: item.MAC,
		})
	}
	var diags diag.Diagnostics
	state.Network, diags = types.ListValueFrom(ctx, types.ObjectType{AttrTypes: instanceDataNetworkTypes}, listed)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
