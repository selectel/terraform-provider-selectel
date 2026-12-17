package compute

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/compute-go/pkg/v1/server"
)

// A network item is matched with a network interface in three passes: its own
// port first, then an interface of its network with its address, and only
// then any interface of its network. The API lists interfaces by port ID, not
// in the order they were made, so the order of the list never decides which
// item an interface belongs to. match decides which interfaces an item may
// take at all.
//
// matchNetworks returns, for each item, the index of the candidate it takes,
// or -1 when no candidate is left for it.
func matchNetworks(items, candidates []networkModel, match func(item, candidate networkModel) bool) []int {
	found := make([]int, len(items))
	for i := range found {
		found[i] = -1
	}
	taken := make([]bool, len(candidates))
	for _, prefer := range []func(item, candidate networkModel) bool{
		networkModel.ownsPort,
		networkModel.hasAddressOf,
		func(networkModel, networkModel) bool { return true },
	} {
		for i, item := range items {
			if found[i] >= 0 {
				continue
			}
			for j, candidate := range candidates {
				if !taken[j] && match(item, candidate) && prefer(item, candidate) {
					found[i], taken[j] = j, true

					break
				}
			}
		}
	}

	return found
}

// servedBy reports whether the interface is the port or in the network of the
// item: a read keeps an item while its network still serves the server,
// possibly through another port.
func (n networkModel) servedBy(candidate networkModel) bool {
	if n.ownsPort(candidate) {
		return true
	}
	if n.UUID.ValueString() != "" {
		return candidate.UUID.ValueString() == n.UUID.ValueString()
	}

	return n.Name.ValueString() != "" && candidate.Name.ValueString() == n.Name.ValueString()
}

// describes reports whether the item of a configuration describes the item of
// the state: every value that the configuration sets is the value of the state.
// A value that is not known yet describes nothing.
func (n networkModel) describes(candidate networkModel) bool {
	for _, pair := range [][2]types.String{
		{n.UUID, candidate.UUID}, {n.Name, candidate.Name}, {n.Port, candidate.Port}, {n.FixedIPv4, candidate.FixedIPv4},
	} {
		configured, actual := pair[0], pair[1]
		if configured.IsUnknown() || !configured.IsNull() && configured.ValueString() != actual.ValueString() {
			return false
		}
	}

	return true
}

// ownsPort reports whether the candidate is the port of the item.
func (n networkModel) ownsPort(candidate networkModel) bool {
	return n.Port.ValueString() != "" && candidate.Port.ValueString() == n.Port.ValueString()
}

// hasAddressOf reports whether the candidate has an address of the item.
func (n networkModel) hasAddressOf(candidate networkModel) bool {
	for _, address := range []string{n.FixedIPv4.ValueString(), n.FixedIPv6.ValueString()} {
		if address != "" && (address == candidate.FixedIPv4.ValueString() || address == candidate.FixedIPv6.ValueString()) {
			return true
		}
	}

	return false
}

// planNetworks plans the network items of an existing cloud server. Each
// configured item stands for the interface that it describes; the items keep
// the order of the configuration, and the interfaces that no item describes
// are not listed. The items are matched with the state first. An item that
// describes none of them may name an interface that the state does not list,
// as after an import with fewer items or with an interface attached by
// another resource, so the interfaces of the cloud server are read then. Only
// an item that describes no interface replaces the cloud server: neither the
// order of the items nor the interfaces left out do.
func (r *instanceResource) planNetworks(ctx context.Context, config types.List, prior instanceModel) (types.List, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	if config.IsUnknown() {
		return types.ListUnknown(types.ObjectType{AttrTypes: networkTypes}), true, diags
	}
	var items, current []networkModel
	diags.Append(config.ElementsAs(ctx, &items, false)...)
	if !prior.Network.IsNull() && !prior.Network.IsUnknown() {
		diags.Append(prior.Network.ElementsAs(ctx, &current, false)...)
	}
	if diags.HasError() {
		return config, false, diags
	}
	if planned, ok := describedNetworks(ctx, items, current, &diags); ok || diags.HasError() {
		return planned, false, diags
	}
	attached, err := r.interfaceItems(ctx, prior)
	if err != nil {
		diags.Append(apiError("Read the network interfaces of the cloud server", prior.Region.ValueString(), err))
		return config, false, diags
	}
	if planned, ok := describedNetworks(ctx, items, attached, &diags); ok || diags.HasError() {
		return planned, false, diags
	}

	return unknownComputed(items), true, diags
}

// describedNetworks is the list of the candidates that the items describe, in
// the order of the items, or false when an item describes none of them.
func describedNetworks(ctx context.Context, items, candidates []networkModel, diags *diag.Diagnostics) (types.List, bool) {
	planned := make([]networkModel, len(items))
	for i, found := range matchNetworks(items, candidates, networkModel.describes) {
		if found < 0 {
			return types.List{}, false
		}
		planned[i] = candidates[found]
		planned[i].AccessNetwork = types.BoolValue(items[i].AccessNetwork.ValueBool())
	}
	list, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: networkTypes}, planned)
	diags.Append(d...)

	return list, !d.HasError()
}

// interfaceItems reads the network interfaces of the cloud server as items.
func (r *instanceResource) interfaceItems(ctx context.Context, prior instanceModel) ([]networkModel, error) {
	client, err := r.client(ctx, prior.ProjectID.ValueString(), prior.Region.ValueString())
	if err != nil {
		return nil, err
	}
	view, _, err := server.Get(ctx, client, prior.ID.ValueString())
	if err != nil {
		return nil, err
	}
	interfaces, _, err := server.ListInterfaces(ctx, client, view.ID)
	if err != nil {
		return nil, err
	}

	return interfaceCandidates(view, interfaces), nil
}

// unknownComputed is the configured network items of a new cloud server: what
// the configuration does not set is not known until the server is read.
func unknownComputed(items []networkModel) types.List {
	elements := make([]attr.Value, len(items))
	for i, item := range items {
		values := map[string]attr.Value{
			"uuid": item.UUID, "name": item.Name, "port": item.Port, "fixed_ip_v4": item.FixedIPv4,
			"fixed_ip_v6": types.StringUnknown(), "mac": types.StringUnknown(),
			"access_network": types.BoolValue(item.AccessNetwork.ValueBool()),
		}
		for _, name := range []string{"uuid", "name", "port", "fixed_ip_v4"} {
			if values[name].IsNull() {
				values[name] = types.StringUnknown()
			}
		}
		elements[i] = types.ObjectValueMust(networkTypes, values)
	}

	return types.ListValueMust(types.ObjectType{AttrTypes: networkTypes}, elements)
}
