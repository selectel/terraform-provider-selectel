package compute

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/interfaceattach"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/serverbusy"
)

type interfaceAttachResource struct {
	connection
	pollInterval time.Duration
}

func NewInterfaceAttachResource() resource.Resource {
	return &interfaceAttachResource{pollInterval: 3 * time.Second}
}

var (
	_ resource.Resource                = (*interfaceAttachResource)(nil)
	_ resource.ResourceWithConfigure   = (*interfaceAttachResource)(nil)
	_ resource.ResourceWithImportState = (*interfaceAttachResource)(nil)
)

type interfaceAttachModel struct {
	ID         types.String   `tfsdk:"id"`
	ProjectID  types.String   `tfsdk:"project_id"`
	Region     types.String   `tfsdk:"region"`
	InstanceID types.String   `tfsdk:"instance_id"`
	PortID     types.String   `tfsdk:"port_id"`
	NetworkID  types.String   `tfsdk:"network_id"`
	FixedIP    types.String   `tfsdk:"fixed_ip"`
	Timeouts   timeouts.Value `tfsdk:"timeouts"`
}

func (r *interfaceAttachResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_interface_attach_v2"
}

func (r *interfaceAttachResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *interfaceAttachResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	docs := schemadoc.Resource{Name: "interface attachment", Location: serverLocation}
	keepAndReplace := []planmodifier.String{stringplanmodifier.UseStateForUnknown(), schemadoc.RequiresReplace()}
	selectors := schemadoc.ExactlyOneOf("port_id", "network_id")
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a network interface attachment for a cloud server in Cloud Servers using the v2 public API. You can attach an existing network port or let the API create a port in a specified network. Changing any argument creates a new interface attachment. " +
			"For more information about network ports, see the [official Selectel documentation](https://docs.selectel.ru/en/cloud-servers/cloud-networks/ports/).",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ComputedStable("Identifier of the attachment in the `<instance_id>/<port_id>` format. This identifier is also used for import."),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"instance_id": docs.String(schema.StringAttribute{
				Required: true, Validators: []validator.String{schemadoc.UUID()},
				PlanModifiers: []planmodifier.String{schemadoc.RequiresReplace()},
			}, serverIDField),
			"port_id": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators:    []validator.String{schemadoc.UUID(), selectors},
				PlanModifiers: keepAndReplace,
			}, schemadoc.Field{
				Definition: "Unique identifier of the network port to attach.",
				Behavior:   "This argument conflicts with `fixed_ip`. When `network_id` is set instead, the cloud creates a port and this attribute shows its ID.",
				Source:     schemadoc.FromResource("selectel_vpc_port_v2", "port ID"),
			}),
			"network_id": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators:    []validator.String{schemadoc.UUID(), selectors},
				PlanModifiers: keepAndReplace,
			}, schemadoc.Field{
				Definition: "Unique identifier of the network to attach.",
				Behavior:   "This argument is required when `fixed_ip` is set. When `port_id` is set instead, this attribute shows the network of that port.",
				Source:     schemadoc.FromResource("selectel_vpc_network_v2", "network ID"),
			}),
			"fixed_ip": docs.String(schema.StringAttribute{
				Optional: true, Computed: true,
				Validators:    []validator.String{schemadoc.IPAddress(), schemadoc.AlsoRequires("network_id")},
				PlanModifiers: keepAndReplace,
			}, schemadoc.Field{
				Definition: "Fixed IP address assigned to the network interface.",
				Behavior: "This argument conflicts with `port_id`. If omitted, this attribute shows the first IP address of the network interface. " +
					"The configured address stays in state as long as it remains assigned to the interface, even if the port receives additional addresses.",
			}),
		},
		Blocks: map[string]schema.Block{"timeouts": docs.Timeouts(ctx, attachTimeouts)},
	}
}

// observe copies the port, its network and its address. A port can hold
// several addresses, such as an automatic IPv6 address next to the configured
// one, and the cloud lists them in the order of their text. So the known
// address stays while the network interface has it, and the first address
// stands for the interface otherwise.
func (m *interfaceAttachModel) observe(view *interfaceattach.View) {
	m.PortID = types.StringValue(view.PortID)
	m.NetworkID = types.StringValue(view.NetworkID)
	known := m.FixedIP.ValueString()
	if known != "" && slices.ContainsFunc(view.FixedIPs, func(ip interfaceattach.FixedIP) bool { return ip.Address == known }) {
		return
	}
	m.FixedIP = types.StringValue("")
	if len(view.FixedIPs) != 0 {
		m.FixedIP = types.StringValue(view.FixedIPs[0].Address)
	}
}

func (r *interfaceAttachResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan interfaceAttachModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	duration, d := plan.Timeouts.Create(ctx, attachTimeouts.Create)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	region := plan.Region.ValueString()
	client, err := r.client(ctx, plan.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	serverID := plan.InstanceID.ValueString()
	// An unknown value is an empty string here: only the configured ones are sent.
	var attached *interfaceattach.View
	err = serverbusy.Retry(ctx, r.pollInterval, func() (err error) {
		attached, _, err = interfaceattach.Create(ctx, client, serverID, interfaceattach.CreateOpts{
			PortID: plan.PortID.ValueString(), NetworkID: plan.NetworkID.ValueString(), FixedIP: plan.FixedIP.ValueString(),
		})

		return err
	})
	// An attachment of a configured port is addressed by the server and the
	// port, so a request without a definite answer is resolved by reading it.
	// The port of an attachment to a network is unknown until the API answers.
	if portID := plan.PortID.ValueString(); portID != "" {
		attached, err = recoverCreated(ctx, attached, err, func(ctx context.Context) (*interfaceattach.View, error) {
			found, _, err := interfaceattach.Get(ctx, client, serverID, portID)
			return found, err
		}, nil)
	}
	if err != nil {
		diagnostic := apiError("Attach network interface", region, err)
		if createUnresolved(err) && plan.PortID.ValueString() == "" {
			diagnostic = diag.NewErrorDiagnostic(diagnostic.Summary(), diagnostic.Detail()+fmt.Sprintf(
				" The interface may be attached. Find its port in the network attribute of the "+
					"selectel_compute_instance_v2 data source for cloud server %s, "+
					"and import the attachment with the ID %s/<port_id>.", serverID, serverID))
		}
		resp.Diagnostics.Append(diagnostic)

		return
	}
	// The attachment is accepted, so it is published before the wait: a failed
	// or interrupted wait leaves an attachment that the next apply replaces.
	plan.ID = types.StringValue(serverID + "/" + attached.PortID)
	plan.observe(attached)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.waitAttached(ctx, client, serverID, attached.PortID)
	if err != nil {
		resp.Diagnostics.AddError("Wait for network interface attachment", err.Error())
		return
	}
	plan.observe(current)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// waitAttached waits until the server shows the interface.
func (r *interfaceAttachResource) waitAttached(
	ctx context.Context, client *sdk.Client, serverID, portID string,
) (*interfaceattach.View, error) {
	const attaching, attached = "attaching", "attached"
	deadline, _ := ctx.Deadline()
	wait := retry.StateChangeConf{
		Pending:      []string{attaching},
		Target:       []string{attached},
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := interfaceattach.Get(ctx, client, serverID, portID)
			switch {
			case sdk.IsKind(err, sdk.KindNotFound), isTransient(err):
				return serverID, attaching, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe the network interface: %s", withCauses(err))
			}

			return current, attached, nil
		},
	}
	current, err := wait.WaitForStateContext(ctx)
	if err != nil {
		if timedOut(err) {
			return nil, fmt.Errorf("timeout: the cloud server does not show port %s", portID)
		}

		return nil, err
	}

	return current.(*interfaceattach.View), nil
}

func (r *interfaceAttachResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state interfaceAttachModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	// The API answers not found both for a detached interface and for a deleted server.
	current, _, err := interfaceattach.Get(ctx, client, state.InstanceID.ValueString(), state.PortID.ValueString())
	if sdk.IsKind(err, sdk.KindNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read network interface attachment", region, err))
		return
	}
	state.observe(current)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only stores new timeouts: every other argument replaces the attachment.
func (r *interfaceAttachResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan interfaceAttachModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *interfaceAttachResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state interfaceAttachModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	duration, d := state.Timeouts.Delete(ctx, attachTimeouts.Delete)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	client, err := r.client(ctx, state.ProjectID.ValueString(), state.Region.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	serverID, portID := state.InstanceID.ValueString(), state.PortID.ValueString()
	err = detach(ctx, r.pollInterval, "port "+portID, func() error {
		_, err := interfaceattach.Delete(ctx, client, serverID, portID)
		return err
	}, func() error {
		_, _, err := interfaceattach.Get(ctx, client, serverID, portID)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Detach network interface", err.Error())
	}
}

func (r *interfaceAttachResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	serverID, portID, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(serverID) || !uuidPattern.MatchString(portID) {
		resp.Diagnostics.AddError("Invalid interface attachment import ID",
			fmt.Sprintf("Expected <instance_id>/<port_id> with two UUIDs, got %q.", req.ID))

		return
	}
	imported := r.importExisting(ctx, req.ID, importTarget{
		noun: "network interface attachment",
		missing: func(project, region string) string {
			return fmt.Sprintf("Cloud server %s in project %s, pool %s has no network interface of port %s.", serverID, project, region, portID)
		},
		read: func(ctx context.Context, client *sdk.Client) error {
			_, _, err := interfaceattach.Get(ctx, client, serverID, portID)
			return err
		},
	}, resp)
	if imported {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("instance_id"), serverID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("port_id"), portID)...)
	}
}
