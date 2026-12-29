package compute

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/volumeattach"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/serverbusy"
)

var attachTimeouts = schemadoc.Timeouts{Create: 10 * time.Minute, Delete: 10 * time.Minute}

type volumeAttachResource struct {
	connection
	pollInterval time.Duration
}

func NewVolumeAttachResource() resource.Resource {
	return &volumeAttachResource{pollInterval: 3 * time.Second}
}

var (
	_ resource.Resource                = (*volumeAttachResource)(nil)
	_ resource.ResourceWithConfigure   = (*volumeAttachResource)(nil)
	_ resource.ResourceWithImportState = (*volumeAttachResource)(nil)
)

type volumeAttachModel struct {
	ID         types.String   `tfsdk:"id"`
	ProjectID  types.String   `tfsdk:"project_id"`
	Region     types.String   `tfsdk:"region"`
	InstanceID types.String   `tfsdk:"instance_id"`
	VolumeID   types.String   `tfsdk:"volume_id"`
	Tag        types.String   `tfsdk:"tag"`
	Device     types.String   `tfsdk:"device"`
	Timeouts   timeouts.Value `tfsdk:"timeouts"`
}

func (r *volumeAttachResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_compute_volume_attach_v2"
}

func (r *volumeAttachResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *volumeAttachResource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	docs := schemadoc.Resource{Name: "volume attachment", Location: serverLocation}
	replace := []planmodifier.String{schemadoc.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates and manages a network volume attachment to a cloud server in Cloud Servers using the v2 public API. A cloud server supports up to 255 network volumes on the virtio-scsi bus, up to 26 on virtio-blk, and up to 4 on IDE. Changing any argument creates a new volume attachment. " +
			"For more information about network volumes, see the [official Selectel documentation](https://docs.selectel.ru/en/cloud-servers/volumes/about-network-volumes/).",
		Attributes: map[string]schema.Attribute{
			"id":         docs.ComputedStable("Identifier of the attachment in the `<instance_id>/<volume_id>` format. This identifier is also used for import."),
			"project_id": docs.ProjectID(),
			"region":     docs.Region(),
			"instance_id": docs.String(schema.StringAttribute{
				Required: true, Validators: []validator.String{schemadoc.UUID()}, PlanModifiers: replace,
			}, serverIDField),
			"volume_id": docs.String(schema.StringAttribute{
				Required: true, Validators: []validator.String{schemadoc.UUID()}, PlanModifiers: replace,
			}, schemadoc.Field{
				Definition: "Unique identifier of the network volume.",
				Behavior:   "A network volume can be attached to only one cloud server at a time.",
				Source:     schemadoc.FromResource("selectel_compute_volume_v3", "network volume ID"),
			}),
			"tag": docs.String(schema.StringAttribute{
				Optional: true, Validators: []validator.String{schemadoc.NonEmpty()}, PlanModifiers: replace,
			}, schemadoc.Field{Definition: "Device tag exposed in the cloud server metadata."}),
			"device": docs.ComputedStable("Device path of the network volume on the cloud server, for example, `/dev/sdb`. The cloud selects the path automatically."),
		},
		Blocks: map[string]schema.Block{"timeouts": docs.Timeouts(ctx, attachTimeouts)},
	}
}

func (r *volumeAttachResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan volumeAttachModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	duration, d := plan.Timeouts.Create(ctx, attachTimeouts.Create)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	project, region := plan.ProjectID.ValueString(), plan.Region.ValueString()
	client, err := r.client(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	volumes, err := r.blockStorageClient(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	serverID, volumeID, tag := plan.InstanceID.ValueString(), plan.VolumeID.ValueString(), plan.Tag.ValueString()
	var attached *volumeattach.View
	err = serverbusy.Retry(ctx, r.pollInterval, func() (err error) {
		attached, _, err = volumeattach.Create(ctx, client, serverID, volumeattach.CreateOpts{VolumeID: volumeID, Tag: tag})

		return err
	})
	// The attachment is addressed by the server and the volume, so a request
	// without a definite answer is resolved by reading it. An attachment with
	// another tag was made by another request.
	attached, err = recoverCreated(ctx, attached, err, func(ctx context.Context) (*volumeattach.View, error) {
		found, _, err := volumeattach.Get(ctx, client, serverID, volumeID)
		return found, err
	}, func(found *volumeattach.View) error {
		if found.Tag != tag {
			return fmt.Errorf("network volume %s is already attached to cloud server %s with the tag %q", volumeID, serverID, found.Tag)
		}

		return nil
	})
	if err != nil {
		resp.Diagnostics.Append(apiError("Attach network volume", region, err))
		return
	}
	// The attachment is accepted, so it is published before the wait: a failed
	// or interrupted wait leaves an attachment that the next apply replaces.
	plan.ID = types.StringValue(serverID + "/" + volumeID)
	plan.Device = types.StringValue(attached.Device)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.waitAttached(ctx, client, volumes, serverID, volumeID)
	if err != nil {
		resp.Diagnostics.AddError("Wait for network volume attachment", err.Error())
		return
	}
	plan.Device = types.StringValue(current.Device)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// waitAttached waits until the server shows the attachment and the volume is
// in use. A volume in the error status ends the wait.
func (r *volumeAttachResource) waitAttached(
	ctx context.Context, client *sdk.Client, volumes *blockstorage.Client, serverID, volumeID string,
) (*volumeattach.View, error) {
	const attaching, attached = "attaching", "attached"
	deadline, _ := ctx.Deadline()
	// The wait refreshes in its own goroutine, so the last observation is shared atomically.
	var last atomic.Pointer[string]
	observe := func(text string) { last.Store(&text) }
	observe("the attachment is not visible yet")
	wait := retry.StateChangeConf{
		Pending:      []string{attaching},
		Target:       []string{attached},
		Timeout:      time.Until(deadline),
		PollInterval: r.pollInterval,
		Refresh: func() (any, string, error) {
			current, _, err := volumeattach.Get(ctx, client, serverID, volumeID)
			switch {
			case sdk.IsKind(err, sdk.KindNotFound), isTransient(err):
				return serverID, attaching, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe the attachment: %s", withCauses(err))
			}
			found, _, err := volume.Get(ctx, volumes, volumeID)
			if err != nil {
				if blockstorage.IsKind(err, blockstorage.KindNotFound) {
					return nil, "", fmt.Errorf("network volume %s is not found", volumeID)
				}

				return current, attaching, nil
			}
			observe("the network volume is in the " + found.Status + " status")
			switch found.Status {
			case "in-use":
				return current, attached, nil
			case "error":
				return nil, "", fmt.Errorf("network volume %s is in the error status", volumeID)
			}

			return current, attaching, nil
		},
	}
	current, err := wait.WaitForStateContext(ctx)
	if err != nil {
		if timedOut(err) {
			return nil, fmt.Errorf("timeout: %s", *last.Load())
		}

		return nil, err
	}

	return current.(*volumeattach.View), nil
}

func (r *volumeAttachResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state volumeAttachModel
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
	// The API answers not found both for a detached volume and for a deleted server.
	current, _, err := volumeattach.Get(ctx, client, state.InstanceID.ValueString(), state.VolumeID.ValueString())
	if sdk.IsKind(err, sdk.KindNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read network volume attachment", region, err))
		return
	}
	state.InstanceID = types.StringValue(current.ServerID)
	state.VolumeID = types.StringValue(current.VolumeID)
	state.Device = types.StringValue(current.Device)
	state.Tag = types.StringNull()
	if current.Tag != "" {
		state.Tag = types.StringValue(current.Tag)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only stores new timeouts: every other argument replaces the attachment.
func (r *volumeAttachResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan volumeAttachModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *volumeAttachResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state volumeAttachModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	duration, d := state.Timeouts.Delete(ctx, attachTimeouts.Delete)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	region := state.Region.ValueString()
	client, err := r.client(ctx, state.ProjectID.ValueString(), region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	serverID, volumeID := state.InstanceID.ValueString(), state.VolumeID.ValueString()
	err = detach(ctx, r.pollInterval, "network volume "+volumeID, func() error {
		_, err := volumeattach.Delete(ctx, client, serverID, volumeID)
		return err
	}, func() error {
		_, _, err := volumeattach.Get(ctx, client, serverID, volumeID)
		return err
	})
	if err != nil {
		resp.Diagnostics.AddError("Detach network volume", err.Error())
	}
}

// detach asks the cloud to detach an object from a server and waits until the
// server no longer shows it. The API rejects a request as invalid while the
// server is in a transitional state, so such a request is repeated; an object
// that is already detached is a success. A wait that ends at the deadline
// reports the last refusal of the request, which may tell why it never passed.
func detach(ctx context.Context, interval time.Duration, what string, request, observe func() error) error {
	const attached, detached = "attached", "detached"
	deadline, _ := ctx.Deadline()
	requested := false
	// The wait refreshes in its own goroutine, so the last refusal is shared atomically.
	var refused atomic.Pointer[string]
	wait := retry.StateChangeConf{
		Pending:      []string{attached},
		Target:       []string{detached},
		Timeout:      time.Until(deadline),
		PollInterval: interval,
		Refresh: func() (any, string, error) {
			if !requested {
				err := request()
				switch {
				case err == nil:
					requested = true
					refused.Store(nil)
				case sdk.IsKind(err, sdk.KindNotFound):
					return what, detached, nil
				case sdk.IsKind(err, sdk.KindInvalidRequest), serverbusy.Is(err), isTransient(err):
					// A request that the deadline cut off got no answer, so it is not a refusal.
					if ctx.Err() == nil {
						text := withCauses(err)
						refused.Store(&text)
					}

					return what, attached, nil
				default:
					return nil, "", fmt.Errorf("detach %s: %s", what, withCauses(err))
				}
			}
			err := observe()
			switch {
			case sdk.IsKind(err, sdk.KindNotFound):
				return what, detached, nil
			case err != nil && !isTransient(err):
				return nil, "", fmt.Errorf("observe %s: %s", what, withCauses(err))
			}

			return what, attached, nil
		},
	}
	if _, err := wait.WaitForStateContext(ctx); err != nil {
		if !timedOut(err) {
			return err
		}
		if last := refused.Load(); last != nil {
			return fmt.Errorf("timeout: %s is still attached; the last detach request was refused: %s", what, *last)
		}

		return fmt.Errorf("timeout: %s is still attached", what)
	}

	return nil
}

func (r *volumeAttachResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	serverID, volumeID, ok := strings.Cut(req.ID, "/")
	if !ok || !uuidPattern.MatchString(serverID) || !uuidPattern.MatchString(volumeID) {
		resp.Diagnostics.AddError("Invalid volume attachment import ID",
			fmt.Sprintf("Expected <instance_id>/<volume_id> with two UUIDs, got %q.", req.ID))

		return
	}
	imported := r.importExisting(ctx, req.ID, importTarget{
		noun: "network volume attachment",
		missing: func(project, region string) string {
			return fmt.Sprintf("Cloud server %s in project %s, pool %s has no network volume %s attached.", serverID, project, region, volumeID)
		},
		read: func(ctx context.Context, client *sdk.Client) error {
			_, _, err := volumeattach.Get(ctx, client, serverID, volumeID)
			return err
		},
	}, resp)
	if imported {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("instance_id"), serverID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("volume_id"), volumeID)...)
	}
}
