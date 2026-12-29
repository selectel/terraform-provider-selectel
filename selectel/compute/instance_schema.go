package compute

import (
	"context"
	"regexp"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const (
	serverDocsURL      = "https://docs.selectel.ru/en/cloud-servers/about/about-cloud-server/"
	preemptibleDocsURL = "https://docs.selectel.ru/en/cloud-servers/about/preemptible-servers/"

	// preemptibleTag is the server tag by which the cloud marks a preemptible server.
	preemptibleTag = "preemptible"

	powerActive    = "active"
	powerShutoff   = "shutoff"
	powerPaused    = "paused"
	powerShelved   = "shelved_offloaded"
	networkAuto    = "auto"
	networkNone    = "none"
	sourceBlank    = "blank"
	sourceImage    = "image"
	sourceVolume   = "volume"
	sourceSnap     = "snapshot"
	destLocal      = "local"
	destVolume     = "volume"
	minTerraformWO = "1.11"
)

// The values of a block device that a cloud server on KVM can use. The API
// accepts other values that nova knows, and the cloud server then fails to build.
var (
	deviceTypes  = []string{"disk", "cdrom", "floppy", "lun"}
	diskBuses    = []string{"virtio", "scsi", "sata", "ide", "usb", "fdc"}
	guestFormats = []string{"swap", "ext2", "ext3", "ext4", "xfs"}
)

// The texts that several arguments share.
const (
	flavorChange = "Changing this resizes the cloud server in place and restarts it. " +
		"You cannot switch between a flavor with a local disk and a flavor without one. " +
		"If the current flavor no longer exists, changing the flavor creates a new cloud server."
	sameNetwork = "If you set more than one of `uuid`, `name`, and `port`, they must refer to the same network."
)

var serverDocs = schemadoc.Resource{Name: "cloud server", Location: serverLocation}

var serverTimeouts = schemadoc.Timeouts{
	Create: 30 * time.Minute,
	Update: 30 * time.Minute,
	Delete: 30 * time.Minute,
}

// zonePattern is an availability zone name without a host or a node after a colon.
var zonePattern = regexp.MustCompile(`^[^:\s]+$`)

type instanceResource struct {
	connection
	pollInterval time.Duration
}

func NewInstanceResource() resource.Resource { return &instanceResource{pollInterval: 3 * time.Second} }

var (
	_ resource.Resource                   = (*instanceResource)(nil)
	_ resource.ResourceWithConfigure      = (*instanceResource)(nil)
	_ resource.ResourceWithValidateConfig = (*instanceResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*instanceResource)(nil)
)

type instanceModel struct {
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Region    types.String `tfsdk:"region"`
	Name      types.String `tfsdk:"name"`

	FlavorID   types.String `tfsdk:"flavor_id"`
	FlavorName types.String `tfsdk:"flavor_name"`
	ImageID    types.String `tfsdk:"image_id"`
	ImageName  types.String `tfsdk:"image_name"`

	AvailabilityZone types.String `tfsdk:"availability_zone"`
	KeyPair          types.String `tfsdk:"key_pair"`
	ConfigDrive      types.Bool   `tfsdk:"config_drive"`
	UserData         types.String `tfsdk:"user_data"`

	AdminPass        types.String `tfsdk:"admin_pass_wo"`
	AdminPassVersion types.Int64  `tfsdk:"admin_pass_wo_version"`

	Metadata    types.Map `tfsdk:"metadata"`
	AllMetadata types.Map `tfsdk:"all_metadata"`
	Tags        types.Set `tfsdk:"tags"`
	AllTags     types.Set `tfsdk:"all_tags"`

	Preemptible               types.Bool   `tfsdk:"preemptible"`
	PreemptibleForbiddenUntil types.String `tfsdk:"preemptible_forbidden_until"`
	PowerState                types.String `tfsdk:"power_state"`

	Network     types.List   `tfsdk:"network"`
	NetworkMode types.String `tfsdk:"network_mode"`
	AccessIPv4  types.String `tfsdk:"access_ip_v4"`
	AccessIPv6  types.String `tfsdk:"access_ip_v6"`

	BlockDevice    types.List   `tfsdk:"block_device"`
	SchedulerHints types.Object `tfsdk:"scheduler_hints"`

	StopBeforeDestroy types.Bool     `tfsdk:"stop_before_destroy"`
	Created           types.String   `tfsdk:"created"`
	Updated           types.String   `tfsdk:"updated"`
	Timeouts          timeouts.Value `tfsdk:"timeouts"`
}

type networkModel struct {
	UUID          types.String `tfsdk:"uuid"`
	Name          types.String `tfsdk:"name"`
	Port          types.String `tfsdk:"port"`
	FixedIPv4     types.String `tfsdk:"fixed_ip_v4"`
	FixedIPv6     types.String `tfsdk:"fixed_ip_v6"`
	MAC           types.String `tfsdk:"mac"`
	AccessNetwork types.Bool   `tfsdk:"access_network"`
}

var networkTypes = map[string]attr.Type{
	"uuid": types.StringType, "name": types.StringType, "port": types.StringType,
	"fixed_ip_v4": types.StringType, "fixed_ip_v6": types.StringType, "mac": types.StringType,
	"access_network": types.BoolType,
}

type blockDeviceModel struct {
	SourceType          types.String `tfsdk:"source_type"`
	DestinationType     types.String `tfsdk:"destination_type"`
	UUID                types.String `tfsdk:"uuid"`
	VolumeSize          types.Int64  `tfsdk:"volume_size"`
	BootIndex           types.Int64  `tfsdk:"boot_index"`
	DeleteOnTermination types.Bool   `tfsdk:"delete_on_termination"`
	GuestFormat         types.String `tfsdk:"guest_format"`
	VolumeType          types.String `tfsdk:"volume_type"`
	DeviceType          types.String `tfsdk:"device_type"`
	DiskBus             types.String `tfsdk:"disk_bus"`
}

var blockDeviceTypes = map[string]attr.Type{
	"source_type": types.StringType, "destination_type": types.StringType, "uuid": types.StringType,
	"volume_size": types.Int64Type, "boot_index": types.Int64Type, "delete_on_termination": types.BoolType,
	"guest_format": types.StringType, "volume_type": types.StringType, "device_type": types.StringType,
	"disk_bus": types.StringType,
}

type schedulerHintsModel struct {
	Group types.String `tfsdk:"group"`
}

var schedulerHintsTypes = map[string]attr.Type{"group": types.StringType}

func (r *instanceResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_instance_v2"
}

func (r *instanceResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *instanceResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	docs := serverDocs
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	keepAndReplace := []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a cloud server in Cloud Servers using the v2 public API. " +
			"For more information about cloud servers, see the [official Selectel documentation](" + serverDocsURL + ").\n\n" +
			"To assign security groups to a cloud server, configure them on its network ports with the [selectel_vpc_port_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_port_v2) resource.",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ID(),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"name": docs.String(schema.StringAttribute{
				Required:   true,
				Validators: []validator.String{schemadoc.NonEmptyTrimmed(), schemadoc.LengthAtMost(255)},
			}, schemadoc.Field{Definition: "Name of the cloud server.", Behavior: "Changing this renames the cloud server in place."}),
			"flavor_id": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Unique identifier of the flavor.",
				Behavior: "Set either `flavor_id` or `flavor_name`. If you set both, they must refer to the same flavor. " +
					flavorChange,
				Source: "You can retrieve the flavor ID from the [selectel_compute_flavor_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_flavor_v2) resource for a custom flavor, or with the [selectel_compute_flavor_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_flavor_v2) data source.",
			}),
			"flavor_name": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Name of the flavor.",
				Behavior: "Set either `flavor_id` or `flavor_name`. If you set both, they must refer to the same flavor. The name must match exactly one flavor. " +
					flavorChange,
				Source: "You can retrieve the flavor name from the [selectel_compute_flavor_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_flavor_v2) resource for a custom flavor, or with the [selectel_compute_flavor_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_flavor_v2) data source.",
			}),
			"image_id": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.UUID()},
			}, schemadoc.Field{
				Definition: "Unique identifier of the image written to the local disk of the cloud server.",
				Behavior: "This argument conflicts with a bootable network volume in `block_device`. " +
					"If you also set `image_name`, both arguments must refer to the same image. " +
					"Changing this rebuilds the cloud server in place and replaces the content of the local disk. " +
					"If you retrieve the ID with a data source that uses `most_recent = true`, a newer image triggers a rebuild unless you add `image_id` to `ignore_changes` in the `lifecycle` block. " +
					"The value is empty for a cloud server that boots from a network volume.",
				Source: "You can retrieve the image ID from the [selectel_compute_image_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_image_v2) resource, or with the [selectel_compute_image_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_image_v2) data source.",
			}),
			"image_name": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Name of the image written to the local disk of the cloud server.",
				Behavior: "This argument conflicts with a bootable network volume in `block_device`. If you also set `image_id`, both arguments must refer to the same image. " +
					"The name must match exactly one active image in the project. " +
					"Changing this rebuilds the cloud server in place and replaces the content of the local disk. " +
					"If the image is deleted, this attribute keeps the last known name.",
				Source: "You can retrieve the image name from the [selectel_compute_image_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_image_v2) resource, or with the [selectel_compute_image_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_image_v2) data source.",
			}),
			"availability_zone": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators: []validator.String{schemadoc.DescribeString(
					stringvalidator.RegexMatches(zonePattern, "must be a pool segment name without a host"),
					"Specify only the pool segment name without a host.",
				)},
				// A shelved and offloaded server runs on no host, so the API
				// reports no pool segment, and an imported one has none in the
				// state: a configured segment is then taken as it is.
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					schemadoc.RequiresReplaceIf(func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = req.StateValue.ValueString() != ""
					}, "Setting this argument after importing a `shelved_offloaded` cloud server does not replace it, because the API does not report a pool segment for offloaded cloud servers."),
				},
			}, schemadoc.Field{
				Definition: "Pool segment where the cloud server is located, for example, `ru-9a`.",
				Behavior:   "If omitted, the API selects a pool segment automatically.",
				Source:     schemadoc.FromDataSource("selectel_compute_availability_zones_v2", "available pool segments"),
			}),
			"key_pair": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				PlanModifiers: keepAndReplace,
			}, schemadoc.Field{
				Definition: "Name of the public SSH key to place on the cloud server.",
				Source:     schemadoc.FromResource("selectel_compute_keypair_v2", "SSH key name"),
			}),
			"config_drive": docs.Bool(schema.BoolAttribute{
				Optional: true, Computed: true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), schemadoc.BoolRequiresReplace()},
			}, schemadoc.Field{Definition: "Specifies if the cloud server receives its metadata from a configuration drive."}),
			"user_data": docs.String(schema.StringAttribute{
				Optional: true, Sensitive: true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Cloud-init script or configuration passed to the cloud server as user data.",
				Behavior:   "Plain text is automatically Base64-encoded, while values that are already Base64-encoded are sent as is. Changing or removing this argument updates the cloud server in place without a restart and takes effect on the next boot that runs cloud-init. Changes made outside Terraform appear in the plan. On import, valid UTF-8 data is restored as plain text and binary data is restored as Base64.",
			}),
			"admin_pass_wo": docs.String(schema.StringAttribute{
				Optional: true, Sensitive: true, WriteOnly: true,
				Validators: []validator.String{schemadoc.NonEmpty()},
			}, schemadoc.Field{
				Definition: "Administrator password for the cloud server.",
				Behavior: "This write-only argument is not stored in state and requires Terraform " + minTerraformWO + " or later. " +
					"During creation, the password is applied to Windows images only. For Linux images, configure the password with `user_data`. " +
					"To update the password on a running cloud server, change `admin_pass_wo_version`. This argument is required when `admin_pass_wo_version` is set.",
			}),
			"admin_pass_wo_version": docs.Int64(schema.Int64Attribute{
				Optional:   true,
				Validators: []validator.Int64{schemadoc.AlsoRequires("admin_pass_wo")},
			}, schemadoc.Field{
				Definition: "Version trigger for updating the administrator password.",
				Behavior:   "Changing this value sets the cloud server password to `admin_pass_wo` in place while the cloud server is in the `active` power state.",
			}),
			"metadata": docs.Map(schema.MapAttribute{
				Optional: true, ElementType: types.StringType,
			}, schemadoc.Field{
				Definition: "Key-value metadata pairs for the cloud server.",
				Behavior: "Terraform manages only the configured keys in place and keeps keys set outside Terraform. " +
					"The `" + createTokenKey + "` key is reserved by the provider and cannot be set.",
			}),
			"all_metadata": schema.MapAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "All metadata of the cloud server returned by the API, excluding the provider creation token.",
			},
			"tags": docs.Set(schema.SetAttribute{
				Optional: true, ElementType: types.StringType,
				Validators: []validator.Set{schemadoc.DescribeSet(
					setvalidator.ValueStringsAre(stringvalidator.NoneOf(preemptibleTag)),
					"The `preemptible` tag cannot be set directly. Use the `preemptible` argument instead.",
				)},
			}, schemadoc.Field{
				Definition: "Tags of the cloud server.",
				Behavior:   "Terraform manages only the configured tags in place and keeps tags set outside Terraform.",
			}),
			"all_tags": schema.SetAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "All tags assigned to the cloud server, including tags set outside Terraform.",
			},
			"preemptible": docs.Bool(schema.BoolAttribute{
				Optional: true, Computed: true,
				Default: schemadoc.StaticBool(false),
			}, schemadoc.Field{
				Definition: "Specifies if the cloud server is preemptible.",
				Behavior: "You can toggle this argument in place. After preemptible mode is disabled, you may not be able to re-enable it until the time in `preemptible_forbidden_until`. " +
					"After import, set this argument to match the cloud server. Otherwise, the default value disables preemptible mode on the next apply.",
				Concept: schemadoc.Link{Title: "Preemptible cloud servers", URL: preemptibleDocsURL},
			}),
			"preemptible_forbidden_until": docs.Computed(
				"Time until which preemptible mode cannot be re-enabled for the cloud server. The value is empty when there is no restriction."),
			"power_state": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Default:    schemadoc.StaticString(powerActive),
				Validators: []validator.String{schemadoc.OneOf(powerActive, powerShutoff, powerPaused, powerShelved)},
			}, schemadoc.Field{
				Definition: "Power state of the cloud server.",
				Behavior: "Changing this value starts, stops, pauses, shelves, or unshelves the cloud server in place. `shelved_offloaded` is supported only for cloud servers that boot from a network volume. " +
					"After import, set this argument to match the cloud server. Otherwise, the default value starts the cloud server on the next apply.",
			}),
			"network": docs.ListNested(schema.ListNestedAttribute{
				Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
				Validators: []validator.List{
					schemadoc.DescribeList(listvalidator.SizeAtLeast(1), "The list must contain at least one item."),
					schemadoc.ExactlyOneOf("network", "network_mode"),
				},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"uuid": docs.String(schema.StringAttribute{
						Optional: true, Computed: true, PlanModifiers: keep,
						Validators: []validator.String{schemadoc.UUID()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the network.",
						Behavior:   sameNetwork,
						Source:     schemadoc.FromResource("selectel_vpc_network_v2", "network ID"),
					}),
					"name": docs.String(schema.StringAttribute{
						Optional: true, Computed: true, PlanModifiers: keep,
						Validators: []validator.String{schemadoc.NonEmpty()},
					}, schemadoc.Field{
						Definition: "Name of the network.",
						Behavior:   sameNetwork + " The name must match exactly one network.",
						Source:     schemadoc.FromResource("selectel_vpc_network_v2", "network name"),
					}),
					"port": docs.String(schema.StringAttribute{
						Optional: true, Computed: true, PlanModifiers: keep,
						Validators: []validator.String{schemadoc.UUID()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the network port.",
						Behavior:   sameNetwork + " Existing security groups on the port are preserved.",
						Source:     schemadoc.FromResource("selectel_vpc_port_v2", "port ID"),
					}),
					"fixed_ip_v4": docs.String(schema.StringAttribute{
						Optional: true, Computed: true, PlanModifiers: keep,
						Validators: []validator.String{schemadoc.IPv4Address()},
					}, schemadoc.Field{Definition: "IPv4 address of the cloud server in the network."}),
					"fixed_ip_v6": docs.ComputedStable("IPv6 address of the cloud server in the network."),
					"mac":         docs.ComputedStable("MAC address of the network interface."),
					"access_network": docs.Bool(schema.BoolAttribute{
						Optional: true, Computed: true, Default: schemadoc.StaticBool(false),
					}, schemadoc.Field{Definition: "Specifies if the addresses from this network are used as the access addresses of the cloud server."}),
				}},
			}, schemadoc.Field{
				Definition: "Network interfaces attached to the cloud server.",
				Behavior: "Each item must specify at least one of `uuid`, `name`, or `port`. " +
					"On creation, network interfaces are attached in the listed order. " +
					"Adding an item that does not match an existing network interface replaces the cloud server, whereas reordering or removing items does not replace the cloud server or detach its interfaces. " +
					"Interfaces attached separately, for example, with the [selectel_compute_interface_attach_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_interface_attach_v2) resource, are not listed here. " +
					"Import is an exception: it lists every attached interface, including interfaces attached separately. After import, you can keep any subset of these interfaces in any order without replacing the cloud server.",
			}),
			"network_mode": docs.String(schema.StringAttribute{
				Optional:      true,
				Validators:    []validator.String{schemadoc.OneOf(networkAuto, networkNone), schemadoc.ExactlyOneOf("network", "network_mode")},
				PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
			}, schemadoc.Field{
				Definition: "Automatic network allocation mode used instead of `network`.",
				Behavior: "Use `none` to create a cloud server without network interfaces, or `auto` to let the API select a network automatically. Import does not restore this argument. " +
					"After import, leave it unset and use `network` instead. Otherwise, the cloud server is replaced.",
			}),
			"access_ip_v4": docs.Computed("IPv4 access address of the cloud server."),
			"access_ip_v6": docs.Computed("IPv6 access address of the cloud server."),
			"block_device": docs.ListNested(schema.ListNestedAttribute{
				Optional: true, Computed: true,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplaceList()},
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"source_type": docs.String(schema.StringAttribute{
						Required:   true,
						Validators: []validator.String{schemadoc.OneOf(sourceBlank, sourceImage, sourceSnap, sourceVolume)},
					}, schemadoc.Field{Definition: "Source type of the block device."}),
					"destination_type": docs.String(schema.StringAttribute{
						Required:   true,
						Validators: []validator.String{schemadoc.OneOf(destLocal, destVolume)},
					}, schemadoc.Field{Definition: "Destination type of the block device, either a local disk or a network volume."}),
					"uuid": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.UUID()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the source image, snapshot, or network volume.",
						Behavior:   "This argument is required when `source_type` is not `blank`.",
						Source: "You can retrieve the image ID from the [selectel_compute_image_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_image_v2) resource, " +
							"the network volume ID from the [selectel_compute_volume_v3](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_volume_v3) resource, " +
							"or the snapshot ID with the [selectel_compute_snapshot_v3](https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_snapshot_v3) data source.",
					}),
					"volume_size": docs.Int64(schema.Int64Attribute{
						Optional:   true,
						Validators: []validator.Int64{schemadoc.AtLeast(1)},
					}, schemadoc.Field{
						Definition: "Size of the block device in GB.",
						Behavior:   "This argument is required when creating a network volume from an image or creating a blank local disk.",
					}),
					"boot_index": docs.Int64(schema.Int64Attribute{
						Optional: true, Computed: true, Default: schemadoc.StaticInt64(0),
					}, schemadoc.Field{
						Definition: "Boot priority of the block device.",
						Behavior:   "Set to `0` for the boot device, or use a negative value to exclude the device from booting.",
					}),
					"delete_on_termination": docs.Bool(schema.BoolAttribute{
						Optional: true, Computed: true, Default: schemadoc.StaticBool(false),
					}, schemadoc.Field{Definition: "Specifies if the network volume is deleted when the cloud server is destroyed."}),
					"guest_format": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.OneOf(guestFormats...)},
					}, schemadoc.Field{Definition: "File system of a blank local device."}),
					"volume_type": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.NonEmpty()},
					}, schemadoc.Field{
						Definition: "Volume type for the network volume.",
						Behavior:   "Import stores the exact type name returned by the API, for example, `fast.ru-9a`. After import, specify that exact name rather than a regional alias or UUID to avoid replacing the cloud server.",
						Source:     schemadoc.FromDataSource("selectel_compute_volume_type_v3", "volume type name"),
					}),
					"device_type": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.OneOf(deviceTypes...)},
					}, schemadoc.Field{Definition: "Type of the block device."}),
					"disk_bus": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.OneOf(diskBuses...)},
					}, schemadoc.Field{Definition: "Bus type of the block device."}),
				}},
			}, schemadoc.Field{
				Definition: "Block devices attached to the cloud server at creation.",
				Behavior: "A bootable network volume (`destination_type = \"volume\"` and `boot_index = 0`) conflicts with `image_id` and `image_name`. " +
					"Flavors without a local disk require booting from a network volume, while flavors with a local disk boot only from an image on the local disk. " +
					"Import restores only the bootable network volume with `source_type = \"image\"`, `destination_type = \"volume\"`, `boot_index = 0`, and the actual `uuid`, `volume_size`, `volume_type`, and `delete_on_termination` values. " +
					"After import, match these values or omit `block_device` to avoid replacing the cloud server. " +
					"Manage additional network volumes with the [selectel_compute_volume_attach_v2](https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/compute_volume_attach_v2) resource.",
			}),
			"scheduler_hints": schema.SingleNestedAttribute{
				Optional:            true,
				MarkdownDescription: "Placement settings for the cloud server. Adding or changing `group` creates a new cloud server, while removing it removes the cloud server from its placement group in place.",
				Attributes: map[string]schema.Attribute{
					"group": docs.String(schema.StringAttribute{
						Optional:   true,
						Validators: []validator.String{schemadoc.UUID()},
					}, schemadoc.Field{
						Definition: "Unique identifier of the placement group for the cloud server.",
						Source:     schemadoc.FromResource("selectel_compute_servergroup_v2", "placement group ID"),
					}),
				},
			},
			"stop_before_destroy": docs.Bool(schema.BoolAttribute{
				Optional: true, Computed: true, Default: schemadoc.StaticBool(false),
			}, schemadoc.Field{
				Definition: "Specifies if Terraform attempts to stop the cloud server before destroying it.",
				Behavior:   "If the stop operation fails, the cloud server is still destroyed.",
			}),
			"created": docs.Created(),
			"updated": docs.Updated(),
		},
		Blocks: map[string]schema.Block{"timeouts": docs.Timeouts(ctx, serverTimeouts)},
	}
}
