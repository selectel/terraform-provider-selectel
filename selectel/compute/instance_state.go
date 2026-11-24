package compute

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"slices"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/server"
	images "github.com/selectel/images-go/pkg/v1"
	"github.com/selectel/images-go/pkg/v1/image"
)

// serverClients are the services that a server operation reads and changes.
type serverClients struct {
	compute *sdk.Client
	images  *images.Client
}

// settle replaces the values that are still unknown after planning with empty
// ones, so the state can be saved before the server is ready.
func (m *instanceModel) settle() {
	for _, value := range []*types.String{
		&m.FlavorID, &m.FlavorName, &m.ImageID, &m.ImageName, &m.AvailabilityZone, &m.KeyPair,
		&m.PreemptibleForbiddenUntil, &m.AccessIPv4, &m.AccessIPv6, &m.Created, &m.Updated,
	} {
		if value.IsUnknown() {
			*value = types.StringValue("")
		}
	}
	if m.ConfigDrive.IsUnknown() {
		m.ConfigDrive = types.BoolValue(false)
	}
	if m.AllMetadata.IsUnknown() {
		m.AllMetadata = types.MapValueMust(types.StringType, map[string]attr.Value{})
	}
	if m.AllTags.IsUnknown() {
		m.AllTags = types.SetValueMust(types.StringType, []attr.Value{})
	}
	if m.Network.IsUnknown() {
		m.Network = types.ListValueMust(types.ObjectType{AttrTypes: networkTypes}, []attr.Value{})
	}
	if m.BlockDevice.IsUnknown() {
		m.BlockDevice = types.ListValueMust(types.ObjectType{AttrTypes: blockDeviceTypes}, []attr.Value{})
	}
	m.Network = settledNetworks(m.Network)
}

// settledNetworks replaces the unknown values inside the network items: a
// configured item knows only what the configuration sets until the server is read.
func settledNetworks(list types.List) types.List {
	items := make([]attr.Value, 0, len(list.Elements()))
	for _, element := range list.Elements() {
		object, ok := element.(types.Object)
		if !ok {
			return list
		}
		values := map[string]attr.Value{}
		for name, value := range object.Attributes() {
			if value.IsUnknown() {
				value = types.StringValue("")
				if name == "access_network" {
					value = types.BoolValue(false)
				}
			}
			values[name] = value
		}
		items = append(items, types.ObjectValueMust(networkTypes, values))
	}

	return types.ListValueMust(types.ObjectType{AttrTypes: networkTypes}, items)
}

// observe copies what the API reports about the server into the model. The
// arguments that the API does not return keep their values.
func (m *instanceModel) observe(ctx context.Context, clients serverClients, view *server.View) diag.Diagnostics {
	var diags diag.Diagnostics
	m.ID = types.StringValue(view.ID)
	m.Name = types.StringValue(view.Name)
	m.PowerState = types.StringValue(powerStateOf(view.Status, m.PowerState.ValueString()))
	// A shelved_offloaded server runs on no host, so the API reports no zone;
	// unshelve returns it to the zone it was created in.
	if view.AvailabilityZone != "" || m.AvailabilityZone.IsNull() || m.AvailabilityZone.IsUnknown() {
		m.AvailabilityZone = types.StringValue(view.AvailabilityZone)
	}
	m.KeyPair = types.StringValue(view.KeyName)
	m.ConfigDrive = types.BoolValue(bool(view.ConfigDrive))
	m.Created = types.StringValue(view.Created.UTC().Format(time.RFC3339))
	m.Updated = types.StringValue(view.Updated.UTC().Format(time.RFC3339))

	flavorID, flavorName, err := serverFlavor(ctx, clients.compute, m.FlavorID.ValueString(), view.Flavor.OriginalName)
	if err != nil {
		diags.AddError("Read the flavor of the cloud server", withCauses(err))
	}
	if err == nil && flavorID == "" {
		// The server keeps running on a deleted flavor, and the API still
		// reports its name. The known ID stays while the name is the same, so
		// an unchanged configuration plans no change.
		if m.FlavorName.ValueString() != view.Flavor.OriginalName {
			m.FlavorID = types.StringValue("")
		}
		flavorID, flavorName = m.FlavorID.ValueString(), view.Flavor.OriginalName
	}
	m.FlavorID, m.FlavorName = types.StringValue(flavorID), types.StringValue(flavorName)

	imageName, exists, err := serverImageName(ctx, clients.images, view.Image.ID)
	if err != nil {
		diags.AddError("Read the image of the cloud server", err.Error())
	}
	// The server keeps running from a deleted image. The known name stays while
	// the image ID is the same, so an unchanged configuration plans no rebuild;
	// an import has no name to keep.
	if err == nil && !exists && view.Image.ID == m.ImageID.ValueString() {
		imageName = m.ImageName.ValueString()
	}
	m.ImageID, m.ImageName = types.StringValue(view.Image.ID), types.StringValue(imageName)

	m.observeUserData(view.UserData)
	m.observeMetadata(ctx, view.Metadata, &diags)
	m.observeTags(ctx, view.Tags, &diags)
	m.observeGroup(view.ServerGroups)

	return diags
}

// serverFlavor finds the flavor of the server. The API reports only the flavor
// name, so the flavor known from the state is checked first, and then the
// flavors visible to the project are searched by name. Both results are empty
// when the flavor no longer exists.
func serverFlavor(ctx context.Context, client *sdk.Client, knownID, name string) (string, string, error) {
	if knownID != "" {
		known, _, err := flavor.Get(ctx, client, knownID)
		switch {
		case err == nil && known.Name == name:
			return known.ID, known.Name, nil
		case err != nil && !sdk.IsKind(err, sdk.KindNotFound):
			return "", "", err
		}
	}
	all, err := flavor.ListDetail(ctx, client, flavor.ListOpts{})
	if err != nil {
		return "", "", err
	}
	for _, candidate := range all {
		if candidate.Name == name {
			return candidate.ID, candidate.Name, nil
		}
	}

	return "", "", nil
}

// serverImageName is the name of the image. A server without an image has an
// empty name; for an image that no longer exists, the bool is false.
func serverImageName(ctx context.Context, client *images.Client, imageID string) (string, bool, error) {
	if imageID == "" {
		return "", true, nil
	}
	found, _, err := image.Get(ctx, client, imageID)
	if images.IsKind(err, images.KindNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read image %s: %w", imageID, err)
	}

	return found.Name, true, nil
}

// observeUserData keeps the configured value while the server has the same user
// data. Other user data is shown as text, or as Base64 when it is not text.
func (m *instanceModel) observeUserData(actual string) {
	if encodeUserData(m.UserData.ValueString()) == actual {
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(actual)
	switch {
	case actual == "":
		m.UserData = types.StringNull()
	case err == nil && utf8.Valid(decoded):
		m.UserData = types.StringValue(string(decoded))
	default:
		m.UserData = types.StringValue(actual)
	}
}

// observeMetadata keeps metadata limited to the configured keys, with the
// values of the server, and shows everything in all_metadata.
func (m *instanceModel) observeMetadata(ctx context.Context, actual map[string]string, diags *diag.Diagnostics) {
	actual = withoutToken(actual)
	all, d := types.MapValueFrom(ctx, types.StringType, nonNilMap(actual))
	diags.Append(d...)
	m.AllMetadata = all
	if m.Metadata.IsNull() || m.Metadata.IsUnknown() {
		return
	}
	configured := map[string]string{}
	for key := range m.Metadata.Elements() {
		if value, ok := actual[key]; ok {
			configured[key] = value
		}
	}
	m.Metadata, d = types.MapValueFrom(ctx, types.StringType, configured)
	diags.Append(d...)
}

// observeTags keeps tags limited to the configured tags that the server has.
// The preemptible tag is shown as the preemptible argument and in all_tags.
func (m *instanceModel) observeTags(ctx context.Context, actual []string, diags *diag.Diagnostics) {
	all, d := types.SetValueFrom(ctx, types.StringType, nonNilSlice(actual))
	diags.Append(d...)
	m.AllTags = all
	m.Preemptible = types.BoolValue(slices.Contains(actual, preemptibleTag))
	if m.Tags.IsNull() || m.Tags.IsUnknown() {
		return
	}
	var configured []string
	diags.Append(m.Tags.ElementsAs(ctx, &configured, false)...)
	kept := slices.DeleteFunc(configured, func(tag string) bool { return !slices.Contains(actual, tag) })
	m.Tags, d = types.SetValueFrom(ctx, types.StringType, nonNilSlice(kept))
	diags.Append(d...)
}

// observeGroup shows the placement group of the server. Scheduler hints without
// a group stay as they are configured.
func (m *instanceModel) observeGroup(groups []string) {
	if len(groups) != 0 {
		m.SchedulerHints = types.ObjectValueMust(schedulerHintsTypes, map[string]attr.Value{"group": types.StringValue(groups[0])})
		return
	}
	if !m.SchedulerHints.IsNull() && !m.SchedulerHints.IsUnknown() {
		m.SchedulerHints = types.ObjectValueMust(schedulerHintsTypes, map[string]attr.Value{"group": types.StringNull()})
	}
}

// observeNetworks matches the network interfaces of the server with the
// network items of the model. Interfaces beyond the items are not shown, and an
// item without an interface disappears. A model without items, as after an
// import or with a network mode, gets every interface, sorted by network and port.
// An item that keeps its port while the server uses another port of the same
// network gets a warning: the state keeps the configured port, so the plan
// does not replace the server for it.
func (m *instanceModel) observeNetworks(ctx context.Context, view *server.View, interfaces []server.Interface) diag.Diagnostics {
	var diags diag.Diagnostics
	var items []networkModel
	if !m.Network.IsNull() && !m.Network.IsUnknown() {
		diags.Append(m.Network.ElementsAs(ctx, &items, false)...)
	}
	candidates := interfaceCandidates(view, interfaces)
	result := candidates
	if len(items) != 0 {
		result = make([]networkModel, 0, len(items))
		for i, found := range matchNetworks(items, candidates, networkModel.servedBy) {
			if found < 0 {
				continue
			}
			if port := items[i].Port.ValueString(); port != "" && port != candidates[found].Port.ValueString() {
				diags.AddAttributeWarning(path.Root("network").AtListIndex(i), "Network port changed outside Terraform",
					fmt.Sprintf("Port %s is not attached to cloud server %s, which uses port %s of the same network. "+
						"The state keeps port %s. Attach it to the cloud server again, or replace the cloud server with terraform apply -replace.",
						port, view.ID, candidates[found].Port.ValueString(), port))
			}
			result = append(result, items[i].identify(candidates[found]))
		}
	}
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: networkTypes}, result)
	diags.Append(d...)
	m.Network = list
	m.AccessIPv4, m.AccessIPv6 = accessAddresses(result, view)

	return diags
}

// interfaceCandidates is the interfaces of the server as network items. The
// API keeps no order of interfaces, so they are sorted to keep the list, and
// the access addresses taken from it, the same between reads.
func interfaceCandidates(view *server.View, interfaces []server.Interface) []networkModel {
	names := networkNames(view)
	candidates := make([]networkModel, 0, len(interfaces))
	for _, found := range slices.SortedFunc(slices.Values(interfaces), func(a, b server.Interface) int {
		return cmp.Or(cmp.Compare(a.NetworkID, b.NetworkID), cmp.Compare(a.PortID, b.PortID))
	}) {
		candidates = append(candidates, networkOf(found, names))
	}

	return candidates
}

// identify is the observed interface as the item: what the item already knows
// about its identity stays, and the interface adds the rest. The match tied the
// interface to the network of the item, and possibly to another port of it, so
// the network and the port of the item stay. The name stays while the API
// reports none for the interface, as for a port without addresses; a name that
// the API reports shows a renamed network.
func (n networkModel) identify(observed networkModel) networkModel {
	if n.UUID.ValueString() != "" {
		observed.UUID = n.UUID
	}
	if n.Port.ValueString() != "" {
		observed.Port = n.Port
	}
	if n.Name.ValueString() != "" && observed.Name.ValueString() == "" {
		observed.Name = n.Name
	}
	observed.AccessNetwork = types.BoolValue(n.AccessNetwork.ValueBool())

	return observed
}

// networkNames maps the MAC address of an interface to its network name, which
// only the server addresses report.
func networkNames(view *server.View) map[string]string {
	names := map[string]string{}
	for name, addresses := range view.Addresses {
		for _, address := range addresses {
			names[address.MAC] = name
		}
	}

	return names
}

func networkOf(found server.Interface, names map[string]string) networkModel {
	item := networkModel{
		UUID: types.StringValue(found.NetworkID), Name: types.StringValue(names[found.MAC]),
		Port: types.StringValue(found.PortID), MAC: types.StringValue(found.MAC),
		FixedIPv4: types.StringValue(""), FixedIPv6: types.StringValue(""), AccessNetwork: types.BoolValue(false),
	}
	for _, address := range found.FixedIPs {
		switch version := addressVersion(address.Address); {
		case version == 4 && item.FixedIPv4.ValueString() == "":
			item.FixedIPv4 = types.StringValue(address.Address)
		case version == 6 && item.FixedIPv6.ValueString() == "":
			item.FixedIPv6 = types.StringValue(address.Address)
		}
	}

	return item
}

func addressVersion(address string) int {
	for _, char := range address {
		if char == ':' {
			return 6
		}
	}

	return 4
}

// accessAddresses are the addresses of the access network or, without one, of
// the first network that has an address. The addresses that the API reports
// take priority.
func accessAddresses(items []networkModel, view *server.View) (types.String, types.String) {
	v4, v6 := view.AccessIPv4, view.AccessIPv6
	if v4 == "" && v6 == "" {
		chosen := slices.IndexFunc(items, func(item networkModel) bool { return item.AccessNetwork.ValueBool() })
		if chosen < 0 {
			chosen = slices.IndexFunc(items, func(item networkModel) bool {
				return item.FixedIPv4.ValueString() != "" || item.FixedIPv6.ValueString() != ""
			})
		}
		if chosen >= 0 {
			v4, v6 = items[chosen].FixedIPv4.ValueString(), items[chosen].FixedIPv6.ValueString()
		}
	}

	return types.StringValue(v4), types.StringValue(v6)
}

// serverDeleted is the status of a deleted cloud server that the API still
// returns for a while after the deletion.
const serverDeleted = "DELETED"

// serverGone reports a read that found no cloud server, or a deleted one.
func serverGone(view *server.View, err error) bool {
	return sdk.IsKind(err, sdk.KindNotFound) || err == nil && view.Status == serverDeleted
}

// refresh reads the server and its interfaces into the model. The bool is
// false when the server no longer exists. A pending ID is resolved first, so
// the read never takes a server whose creation is not confirmed for a deleted one.
func (m *instanceModel) refresh(ctx context.Context, clients serverClients) (bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	id, err := recoverServerID(ctx, clients.compute, m.ID.ValueString())
	if err != nil {
		diags.AddError("Find the created cloud server", withCauses(err))
		return true, diags
	}
	m.ID = types.StringValue(id)
	view, _, err := server.Get(ctx, clients.compute, id)
	if serverGone(view, err) {
		if err == nil {
			return false, diags
		}
		if err := confirmServerAbsent(ctx, clients.compute, id); err != nil {
			diags.AddError("Read cloud server", withCauses(err))
			return true, diags
		}

		return false, diags
	}
	if err != nil {
		diags.Append(apiError("Read cloud server", m.Region.ValueString(), err))
		return true, diags
	}
	diags.Append(m.observeServer(ctx, clients, view)...)

	return true, diags
}

// observeServer writes a server that is already read, with its interfaces, into the model.
func (m *instanceModel) observeServer(ctx context.Context, clients serverClients, view *server.View) diag.Diagnostics {
	var diags diag.Diagnostics
	interfaces, _, err := server.ListInterfaces(ctx, clients.compute, view.ID)
	if err != nil {
		diags.Append(apiError("Read the network interfaces of the cloud server", m.Region.ValueString(), err))
		return diags
	}
	diags.Append(m.observe(ctx, clients, view)...)
	diags.Append(m.observeNetworks(ctx, view, interfaces)...)
	m.PreemptibleForbiddenUntil = types.StringValue(view.PreemptibleForbiddenUntil.Time)

	return diags
}
