package compute

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/selectel/compute-go/pkg/v1/volumeattach"
)

var _ resource.ResourceWithImportState = (*instanceResource)(nil)

// ImportState builds the whole state of an existing server: the read that
// follows an import keeps only the tags, the metadata keys and the block
// devices that the state already has.
func (r *instanceResource) ImportState(
	ctx context.Context,
	req resource.ImportStateRequest,
	resp *resource.ImportStateResponse,
) {
	if !uuidPattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid cloud server import ID", fmt.Sprintf("Expected a cloud server UUID, got %q.", req.ID))
		return
	}
	project, region, diags := r.importScope()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	clients, err := r.serverClients(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	volumes, err := r.blockStorageClient(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	view, _, err := server.Get(ctx, clients.compute, req.ID)
	if sdk.IsKind(err, sdk.KindNotFound) {
		resp.Diagnostics.AddError("Cloud server not found",
			fmt.Sprintf("Cloud server %s is not found in project %s, pool %s.", req.ID, project, region))

		return
	}
	if err != nil {
		resp.Diagnostics.Append(apiError("Read cloud server", region, err))
		return
	}
	model := importedInstance(req.ID, project, region)
	resp.Diagnostics.Append(model.importArguments(ctx, view)...)
	devices, err := bootDevices(ctx, clients.compute, volumes, view)
	if err != nil {
		resp.Diagnostics.AddError("Read the volumes of the cloud server", err.Error())
		return
	}
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: blockDeviceTypes}, devices)
	resp.Diagnostics.Append(d...)
	model.BlockDevice = list
	exists, diags := model.refresh(ctx, clients)
	resp.Diagnostics.Append(diags...)
	if !exists {
		resp.Diagnostics.AddError("Cloud server not found", fmt.Sprintf("Cloud server %s disappeared during the import.", req.ID))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &model)...)
}

// importedInstance is the state of a server before anything is read: the
// arguments that the API does not return are not set.
func importedInstance(id, project, region string) instanceModel {
	return instanceModel{
		ID: types.StringValue(id), ProjectID: types.StringValue(project), Region: types.StringValue(region),
		Metadata: types.MapNull(types.StringType), Tags: types.SetNull(types.StringType),
		Network:           types.ListValueMust(types.ObjectType{AttrTypes: networkTypes}, []attr.Value{}),
		SchedulerHints:    types.ObjectNull(schedulerHintsTypes),
		StopBeforeDestroy: types.BoolValue(false),
		Timeouts: timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{
			"create": types.StringType, "update": types.StringType, "delete": types.StringType,
		})},
	}
}

// importArguments sets the arguments that a read limits to their configured
// content: every visible metadata key and every tag except the preemptible one,
// which is the preemptible argument.
func (m *instanceModel) importArguments(ctx context.Context, view *server.View) diag.Diagnostics {
	var diags diag.Diagnostics
	if visible := withoutToken(view.Metadata); len(visible) != 0 {
		metadata, d := types.MapValueFrom(ctx, types.StringType, visible)
		diags.Append(d...)
		m.Metadata = metadata
	}
	tags := slices.DeleteFunc(slices.Clone(view.Tags), func(tag string) bool { return tag == preemptibleTag })
	if len(tags) != 0 {
		set, d := types.SetValueFrom(ctx, types.StringType, tags)
		diags.Append(d...)
		m.Tags = set
	}

	return diags
}

// bootDevices describes the bootable network volume of the server as it is: a
// value that differs from the actual one would replace the server after the
// import. A server that boots from an image has none. The API reports no boot
// index, and the order of the attached volumes is not defined, so the boot
// volume is the one attached as the first disk of its bus, such as /dev/vda.
func bootDevices(
	ctx context.Context, compute *sdk.Client, volumes *blockstorage.Client, view *server.View,
) ([]blockDeviceModel, error) {
	devices := make([]blockDeviceModel, 0, 1)
	if view.Image.ID != "" || len(view.VolumesAttached) == 0 {
		return devices, nil
	}
	attachments, _, err := volumeattach.List(ctx, compute, view.ID)
	if err != nil {
		return nil, fmt.Errorf("list the volume attachments: %w", err)
	}
	var root []volumeattach.View
	for _, attachment := range attachments {
		if strings.HasSuffix(attachment.Device, "da") {
			root = append(root, attachment)
		}
	}
	if len(root) != 1 {
		return nil, fmt.Errorf("find the boot volume: %d volumes are attached as the first disk", len(root))
	}
	found, _, err := volume.Get(ctx, volumes, root[0].VolumeID)
	if err != nil {
		return nil, fmt.Errorf("read volume %s: %w", root[0].VolumeID, err)
	}
	image := types.StringNull()
	if id := found.VolumeImageMetadata["image_id"]; id != "" {
		image = types.StringValue(id)
	}
	deleteOnTermination := false
	for _, attached := range view.VolumesAttached {
		if attached.ID == found.ID {
			deleteOnTermination = attached.DeleteOnTermination
		}
	}

	return append(devices, blockDeviceModel{
		SourceType: types.StringValue(sourceImage), DestinationType: types.StringValue(destVolume),
		UUID: image, VolumeSize: types.Int64Value(int64(found.Size)), BootIndex: types.Int64Value(0),
		DeleteOnTermination: types.BoolValue(deleteOnTermination),
		VolumeType:          types.StringValue(found.VolumeType),
		GuestFormat:         types.StringNull(), DeviceType: types.StringNull(), DiskBus: types.StringNull(),
	}), nil
}
