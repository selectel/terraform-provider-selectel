package compute

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
)

// settablePowerStates are the states that a configuration can ask for. Every
// other observed state, such as error or migrating, is left as it is.
var settablePowerStates = []string{powerActive, powerShutoff, powerPaused, powerShelved}

// isSet reports whether a configuration sets a value; an unknown value counts as set.
func isSet(value attr.Value) bool { return !value.IsNull() }

// blockDevices decodes the known devices of a configuration, a plan or a state.
func blockDevices(ctx context.Context, list types.List) ([]blockDeviceModel, diag.Diagnostics) {
	if list.IsNull() || list.IsUnknown() {
		return nil, nil
	}
	var devices []blockDeviceModel
	diags := list.ElementsAs(ctx, &devices, false)

	return devices, diags
}

// bootsFromVolume reports whether a device is the bootable network volume.
func (d blockDeviceModel) bootsFromVolume() bool {
	return d.DestinationType.ValueString() == destVolume && !d.BootIndex.IsUnknown() && d.BootIndex.ValueInt64() == 0
}

// namesImage reports whether a configuration or a plan names the image of the
// server. A plan of a server that boots from a network volume keeps the empty
// image that the state shows.
func (m instanceModel) namesImage() bool {
	named := func(value types.String) bool { return isSet(value) && (value.IsUnknown() || value.ValueString() != "") }

	return named(m.ImageID) || named(m.ImageName)
}

// checkBootSource rejects a server that boots both from an image and from a
// network volume, and the power state that needs a network volume.
func checkBootSource(ctx context.Context, m instanceModel) diag.Diagnostics {
	devices, diags := blockDevices(ctx, m.BlockDevice)
	bootDevice := slices.IndexFunc(devices, blockDeviceModel.bootsFromVolume)
	if m.namesImage() && bootDevice >= 0 {
		diags.AddAttributeError(path.Root("block_device").AtListIndex(bootDevice), "Conflicting boot sources",
			`A block device with destination_type = "volume" and boot_index = 0, the default, is the bootable network volume, `+
				"which conflicts with image_id and image_name. An omitted block_device keeps the block devices of the cloud server. "+
				"To create a cloud server that boots from an image with a data volume, set boot_index = -1 on this block device. "+
				"To move a cloud server from its network volume to an image, set block_device = []: "+
				"a change of block_device creates a new cloud server. "+
				"To add a data volume to an existing cloud server, use selectel_compute_volume_attach_v2. "+
				"To boot from a network volume, remove image_id and image_name, and set the image as the source of the boot device.")
	}
	if m.PowerState.ValueString() == powerShelved && m.namesImage() && bootDevice < 0 {
		diags.AddAttributeError(path.Root("power_state"), "Unsupported power state",
			fmt.Sprintf("%s is available only for a cloud server that boots from a network volume.", powerShelved))
	}

	return diags
}

// ValidateConfig checks the rules that need no API call, so a mistake is
// reported at plan time and never reaches the cloud.
func (r *instanceResource) ValidateConfig(
	ctx context.Context,
	req resource.ValidateConfigRequest,
	resp *resource.ValidateConfigResponse,
) {
	var config instanceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	switch {
	case !isSet(config.Network) && !isSet(config.NetworkMode):
		resp.Diagnostics.AddError("Missing network", "Set network or network_mode.")
	case isSet(config.Network) && isSet(config.NetworkMode):
		resp.Diagnostics.AddAttributeError(path.Root("network_mode"), "Conflicting network arguments",
			"Set only one of network and network_mode.")
	}
	if _, reserved := config.Metadata.Elements()[createTokenKey]; reserved {
		resp.Diagnostics.AddAttributeError(path.Root("metadata").AtMapKey(createTokenKey), "Reserved metadata key",
			fmt.Sprintf("The provider writes %s to find a created cloud server; remove it from metadata.", createTokenKey))
	}
	resp.Diagnostics.Append(checkBootSource(ctx, config)...)
}

// ModifyPlan resolves what the schema cannot express: the two ways to name a
// flavor and an image, the observed power states that are not changed, the
// network interfaces that the configured networks stand for, the boot source
// that the plan keeps from the state, and the changes that need a new cloud server.
func (r *instanceResource) ModifyPlan(
	ctx context.Context,
	req resource.ModifyPlanRequest,
	resp *resource.ModifyPlanResponse,
) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, prior instanceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.FlavorID, plan.FlavorName = planPair(config.FlavorID, config.FlavorName, prior.FlavorID, prior.FlavorName)
	plan.ImageID, plan.ImageName = planPair(config.ImageID, config.ImageName, prior.ImageID, prior.ImageName)
	// An observed state that a configuration cannot ask for, such as error,
	// stays in the plan: no action leaves it. The wanted state waits for the
	// cloud server to leave it, and the warning says so.
	if observed := prior.PowerState.ValueString(); !slices.Contains(settablePowerStates, observed) {
		if wanted := plan.PowerState.ValueString(); wanted != observed && !plan.PowerState.IsUnknown() {
			resp.Diagnostics.AddAttributeWarning(path.Root("power_state"), "Power state is not applied",
				fmt.Sprintf("Cloud server %s is in the %s state, which Terraform cannot change. "+
					"power_state = %q is applied after the cloud server leaves this state.", prior.ID.ValueString(), observed, wanted))
		}
		plan.PowerState = prior.PowerState
	}
	replaceNetworks := false
	if !config.Network.IsNull() {
		var diags diag.Diagnostics
		plan.Network, replaceNetworks, diags = r.planNetworks(ctx, config.Network, prior)
		resp.Diagnostics.Append(diags...)
	}
	// The boot source of a server is chosen at creation. ValidateConfig checks
	// a configured block_device, and a change of it creates a new cloud
	// server, which Terraform plans anew. An omitted block_device keeps the
	// devices of the server, so the plan must agree with them.
	if config.BlockDevice.IsNull() {
		resp.Diagnostics.Append(checkBootSource(ctx, plan)...)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
	if replaceNetworks {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("network"))
	}

	flavorChanges := !plan.FlavorID.Equal(prior.FlavorID) || !plan.FlavorName.Equal(prior.FlavorName)
	if flavorChanges && r.flavorGone(ctx, prior, &resp.Diagnostics) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("flavor_id"))
	}
	// A server leaves its placement group in place, but joins a group only at creation.
	wanted, current := groupOf(ctx, plan.SchedulerHints), groupOf(ctx, prior.SchedulerHints)
	if (wanted.IsUnknown() || wanted.ValueString() != "") && !wanted.Equal(current) {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("scheduler_hints"))
	}
}

// flavorGone reports whether the flavor of the server no longer exists. A
// server on a deleted flavor is not resized: it gets the new flavor with a new
// cloud server. The flavor is read only when the plan changes it.
func (r *instanceResource) flavorGone(ctx context.Context, prior instanceModel, diags *diag.Diagnostics) bool {
	if prior.FlavorID.ValueString() == "" {
		return true
	}
	client, err := r.client(ctx, prior.ProjectID.ValueString(), prior.Region.ValueString())
	if err != nil {
		diags.AddError("Connect to the Compute service", err.Error())
		return false
	}
	_, _, err = flavor.Get(ctx, client, prior.FlavorID.ValueString())
	if err == nil {
		return false
	}
	if !sdk.IsKind(err, sdk.KindNotFound) {
		diags.Append(apiError("Read the flavor of the cloud server", prior.Region.ValueString(), err))
		return false
	}
	// A 404 alone may come from a flavor that the project cannot read, and
	// the replacement must not follow from it.
	if err := confirmFlavorAbsent(ctx, client, prior.FlavorID.ValueString()); err != nil {
		diags.AddError("Read the flavor of the cloud server", withCauses(err))
		return false
	}

	return true
}

// planPair plans the ID and the name of one object, of which a configuration
// sets either or both. The one that is not set follows the other: it keeps its
// value while the other is unchanged and becomes unknown when the other changes.
func planPair(configID, configName, priorID, priorName types.String) (types.String, types.String) {
	switch {
	case configID.IsNull() && configName.IsNull():
		return priorID, priorName
	case configID.IsNull():
		if configName.Equal(priorName) {
			return priorID, configName
		}

		return types.StringUnknown(), configName
	case configName.IsNull():
		if configID.Equal(priorID) {
			return configID, priorName
		}

		return configID, types.StringUnknown()
	default:
		return configID, configName
	}
}

// groupOf is the placement group of scheduler hints; an omitted value is an empty group.
func groupOf(ctx context.Context, hints types.Object) types.String {
	if hints.IsUnknown() {
		return types.StringUnknown()
	}
	if hints.IsNull() {
		return types.StringValue("")
	}
	var model schedulerHintsModel
	if hints.As(ctx, &model, objectAsOptions).HasError() || model.Group.IsNull() {
		return types.StringValue("")
	}

	return model.Group
}
