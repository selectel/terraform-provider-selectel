package compute

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/hashicorp/go-uuid"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/selectel/images-go/pkg/v1/image"
	vpc "github.com/selectel/vpc-go/pkg/v2"
	"github.com/selectel/vpc-go/pkg/v2/network"
	"github.com/selectel/vpc-go/pkg/v2/port"
	imagelookup "github.com/terraform-providers/terraform-provider-selectel/selectel/images"
)

func (r *instanceResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan instanceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	// A write-only value is in the configuration only.
	var password types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("admin_pass_wo"), &password)...)
	duration, d := plan.Timeouts.Create(ctx, serverTimeouts.Create)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	project, region := plan.ProjectID.ValueString(), plan.Region.ValueString()
	clients, err := r.serverClients(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the cloud", err.Error())
		return
	}
	opts, diags := r.createOpts(ctx, clients, &plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	opts.AdminPass = password.ValueString()
	// A write-only value is never stored.
	plan.AdminPass = types.StringNull()
	token, err := uuid.GenerateUUID()
	if err != nil {
		resp.Diagnostics.AddError("Generate creation token", err.Error())
		return
	}
	if opts.Metadata == nil {
		opts.Metadata = map[string]string{}
	}
	opts.Metadata[createTokenKey] = token

	created, _, err := server.Create(ctx, clients.compute, *opts)
	if err != nil && !createUnresolved(err) {
		resp.Diagnostics.Append(apiError("Create cloud server", region, err))
		return
	}
	if err != nil || created.ID == "" {
		// The request is never repeated: the API has no idempotency key, and
		// a second request could create a second server. The token in the
		// state finds the server at the next refresh.
		reason := "the response has no cloud server ID"
		if err != nil {
			reason = withCauses(err)
		}
		plan.ID = types.StringValue(pendingPrefix + token)
		plan.settle()
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Cloud server creation outcome is uncertain", fmt.Sprintf(
			"The API did not confirm the creation of the cloud server %q in project %s, pool %s: %s. "+
				"The state keeps creation token %s. Refresh to find the cloud server before you apply again.",
			opts.Name, project, region, reason, token,
		))

		return
	}
	// Publish the identity before waiting, so a server that fails to build or
	// a wait that is interrupted leaves a resource that the next apply replaces.
	plan.ID = types.StringValue(created.ID)
	wanted := plan.PowerState.ValueString()
	plan.PowerState = types.StringValue(powerActive)
	plan.settle()
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.waitServer(ctx, clients.compute, created.ID, []string{statusBuild}, []string{statusActive}); err != nil {
		resp.Diagnostics.AddError("Wait for cloud server", err.Error())
		return
	}
	if err := r.setPowerState(ctx, clients.compute, created.ID, powerActive, wanted); err != nil {
		resp.Diagnostics.AddError("Set the power state of the cloud server", err.Error())
	}
	exists, diags := plan.refresh(ctx, clients)
	resp.Diagnostics.Append(diags...)
	if !exists {
		resp.Diagnostics.AddError("Read cloud server", fmt.Sprintf("Cloud server %s disappeared after creation.", created.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *instanceResource) serverClients(ctx context.Context, project, region string) (serverClients, error) {
	compute, err := r.client(ctx, project, region)
	if err != nil {
		return serverClients{}, err
	}
	imageClient, err := r.imagesClient(ctx, project, region)
	if err != nil {
		return serverClients{}, err
	}

	return serverClients{compute: compute, images: imageClient}, nil
}

// createOpts resolves the names of the plan to IDs and builds the one request
// that creates the server. Every failure here happens before that request.
func (r *instanceResource) createOpts(ctx context.Context, clients serverClients, plan *instanceModel) (*server.CreateOpts, diag.Diagnostics) {
	var diags diag.Diagnostics
	region := plan.Region.ValueString()
	flavorID, err := resolveFlavor(ctx, clients.compute, plan.FlavorID, plan.FlavorName)
	if err != nil {
		diags.AddAttributeError(path.Root("flavor_id"), "Invalid flavor", withCauses(err))
	}
	imageID, err := resolveImage(ctx, clients, plan.ImageID, plan.ImageName)
	if err != nil {
		diags.AddAttributeError(path.Root("image_id"), "Invalid image", withCauses(err))
	}
	devices, d := blockDevices(ctx, plan.BlockDevice)
	diags.Append(d...)
	requestDevices := make([]server.BlockDevice, 0, len(devices))
	for index, device := range devices {
		at := path.Root("block_device").AtListIndex(index)
		if err := device.validate(); err != nil {
			diags.AddAttributeError(at, "Invalid block device", err.Error())
		}
		requestDevices = append(requestDevices, device.request())
	}
	opts := &server.CreateOpts{
		Name:             plan.Name.ValueString(),
		FlavorID:         flavorID,
		ImageID:          imageID,
		AvailabilityZone: plan.AvailabilityZone.ValueString(),
		KeyName:          plan.KeyPair.ValueString(),
		ConfigDrive:      plan.ConfigDrive.ValueBool(),
		UserData:         encodeUserData(plan.UserData.ValueString()),
		NetworkMode:      plan.NetworkMode.ValueString(),
		BlockDevices:     requestDevices,
		ServerGroupID:    groupOf(ctx, plan.SchedulerHints).ValueString(),
	}
	diags.Append(plan.Metadata.ElementsAs(ctx, &opts.Metadata, false)...)
	diags.Append(plan.Tags.ElementsAs(ctx, &opts.Tags, false)...)
	if plan.Preemptible.ValueBool() {
		opts.Tags = append(opts.Tags, preemptibleTag)
	}
	if opts.NetworkMode == "" {
		var items []networkModel
		diags.Append(plan.Network.ElementsAs(ctx, &items, false)...)
		var vpcClient *vpc.Client
		for index, item := range items {
			at := path.Root("network").AtListIndex(index)
			if item.needsLookup() && vpcClient == nil {
				if vpcClient, err = r.vpcClient(ctx, plan.ProjectID.ValueString(), region); err != nil {
					diags.AddError("Connect to the cloud", err.Error())
					return nil, diags
				}
			}
			requested, networkID, err := item.request(ctx, vpcClient)
			if err != nil {
				diags.AddAttributeError(at, "Invalid network", err.Error())
			}
			opts.Networks = append(opts.Networks, requested)
			// The item keeps the network that it resolves to, so the server is
			// matched with it by ID, not by a name that only the addresses report.
			if networkID != "" && items[index].UUID.ValueString() == "" {
				items[index].UUID = types.StringValue(networkID)
			}
		}
		network, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: networkTypes}, items)
		diags.Append(d...)
		plan.Network = network
	}

	return opts, diags
}

// resolveFlavor returns the ID of the configured flavor. flavor_id takes
// priority; a flavor name must match exactly one visible flavor.
func resolveFlavor(ctx context.Context, client *sdk.Client, id, name types.String) (string, error) {
	if id.ValueString() != "" {
		found, _, err := flavor.Get(ctx, client, id.ValueString())
		if err != nil {
			return "", fmt.Errorf("read flavor %s: %w", id.ValueString(), err)
		}
		if name.ValueString() != "" && found.Name != name.ValueString() {
			return "", fmt.Errorf("flavor %s has the name %q, not %q; set only one of flavor_id and flavor_name",
				found.ID, found.Name, name.ValueString())
		}

		return found.ID, nil
	}
	if name.ValueString() == "" {
		return "", fmt.Errorf("set flavor_id or flavor_name")
	}
	all, err := flavor.ListDetail(ctx, client, flavor.ListOpts{})
	if err != nil {
		return "", fmt.Errorf("list flavors: %w", err)
	}
	var matched []string
	for _, candidate := range all {
		if candidate.Name == name.ValueString() {
			matched = append(matched, candidate.ID)
		}
	}
	switch len(matched) {
	case 0:
		return "", fmt.Errorf("flavor %q is not found", name.ValueString())
	case 1:
		return matched[0], nil
	default:
		return "", fmt.Errorf("%d flavors have the name %q; set flavor_id", len(matched), name.ValueString())
	}
}

// resolveImage returns the ID of the configured image, or an empty string for
// a server that boots from a network volume.
func resolveImage(ctx context.Context, clients serverClients, id, name types.String) (string, error) {
	if id.ValueString() != "" {
		if name.ValueString() == "" {
			return id.ValueString(), nil
		}
		found, _, err := image.Get(ctx, clients.images, id.ValueString())
		if err != nil {
			return "", fmt.Errorf("read image %s: %w", id.ValueString(), err)
		}
		if found.Name != name.ValueString() {
			return "", fmt.Errorf("image %s has the name %q, not %q; set only one of image_id and image_name",
				found.ID, found.Name, name.ValueString())
		}

		return found.ID, nil
	}
	if name.ValueString() == "" {
		return "", nil
	}
	found, err := imagelookup.FindByName(ctx, clients.images, name.ValueString())
	if err != nil {
		return "", fmt.Errorf("find image %q: %w", name.ValueString(), err)
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("image %q is not found", name.ValueString())
	case 1:
		return found[0].ID, nil
	default:
		return "", fmt.Errorf("%d images have the name %q; set image_id", len(found), name.ValueString())
	}
}

// validate checks the combinations that the API rejects only after it has
// accepted the request.
func (d blockDeviceModel) validate() error {
	source, destination := d.SourceType.ValueString(), d.DestinationType.ValueString()
	sized := d.VolumeSize.ValueInt64() > 0
	switch {
	case source != sourceBlank && d.UUID.ValueString() == "":
		return fmt.Errorf("uuid is required for the %s source", source)
	case source == sourceImage && destination == destVolume && !sized:
		return fmt.Errorf("volume_size is required for an image written to a network volume")
	case source == sourceBlank && destination == destLocal && !sized:
		return fmt.Errorf("volume_size is required for a blank local device")
	}

	return nil
}

func (d blockDeviceModel) request() server.BlockDevice {
	return server.BlockDevice{
		SourceType:          d.SourceType.ValueString(),
		DestinationType:     d.DestinationType.ValueString(),
		UUID:                d.UUID.ValueString(),
		BootIndex:           int(d.BootIndex.ValueInt64()),
		VolumeSize:          int(d.VolumeSize.ValueInt64()),
		DeleteOnTermination: d.DeleteOnTermination.ValueBool(),
		GuestFormat:         d.GuestFormat.ValueString(),
		VolumeType:          d.VolumeType.ValueString(),
		DeviceType:          d.DeviceType.ValueString(),
		DiskBus:             d.DiskBus.ValueString(),
	}
}

// needsLookup reports whether the network of the item must be read before
// the request: to resolve a name, or to check that the arguments agree.
func (n networkModel) needsLookup() bool {
	return n.Name.ValueString() != "" || (n.UUID.ValueString() != "" && n.Port.ValueString() != "")
}

// request is the network of the create request and the ID of the network that
// the item resolves to, empty for a port when no lookup is needed. A network
// that is known only by its name is resolved to its ID. When an item sets more
// than one of uuid, name and port, they must name the same network: the request
// carries only the port or the network ID, and the state would otherwise differ
// from the configuration.
func (n networkModel) request(ctx context.Context, client *vpc.Client) (server.Network, string, error) {
	requested := server.Network{
		UUID: n.UUID.ValueString(), Port: n.Port.ValueString(), FixedIP: n.FixedIPv4.ValueString(),
	}
	name := n.Name.ValueString()
	switch {
	case requested.UUID == "" && requested.Port == "" && name == "":
		return requested, "", fmt.Errorf("set uuid, name or port")
	case requested.UUID == "" && requested.Port == "":
		id, err := networkByName(ctx, client, name)
		requested.UUID = id

		return requested, id, err
	case !n.needsLookup():
		return requested, requested.UUID, nil
	}
	networkID := requested.UUID
	if requested.Port != "" {
		found, err := port.Get(ctx, client, requested.Port)
		if err != nil {
			return requested, "", fmt.Errorf("read port %s: %w", requested.Port, err)
		}
		if networkID != "" && found.NetworkID != networkID {
			return requested, "", fmt.Errorf("port %s is in the network %s, not %s; set only one of uuid and port",
				requested.Port, found.NetworkID, networkID)
		}
		networkID = found.NetworkID
	}
	if name == "" {
		return requested, networkID, nil
	}
	found, err := network.Get(ctx, client, networkID)
	if err != nil {
		return requested, "", fmt.Errorf("read network %s: %w", networkID, err)
	}
	if found.Name != name {
		return requested, "", fmt.Errorf("network %s has the name %q, not %q; set only one of uuid, name and port",
			networkID, found.Name, name)
	}

	return requested, networkID, nil
}

// networkByName returns the ID of the only network with the name.
func networkByName(ctx context.Context, client *vpc.Client, name string) (string, error) {
	found, err := network.List(ctx, client, vpc.ListOptions{
		SelectionOptions: vpc.SelectionOptions{Filters: map[string][]string{"name": {name}}},
	})
	if err != nil {
		return "", fmt.Errorf("find network %q: %w", name, err)
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("network %q is not found", name)
	case 1:
		return found[0].ID, nil
	default:
		return "", fmt.Errorf("%d networks have the name %q; set uuid", len(found), name)
	}
}

// encodeUserData encodes plain text to Base64, which the API requires; a value
// that is already Base64 is sent as is.
func encodeUserData(value string) string {
	if value == "" {
		return ""
	}
	if _, err := base64.StdEncoding.DecodeString(value); err == nil {
		return value
	}

	return base64.StdEncoding.EncodeToString([]byte(value))
}
