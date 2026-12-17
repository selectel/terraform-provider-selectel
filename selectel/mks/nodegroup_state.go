package mks

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	mksclient "github.com/selectel/mks-go/v2/pkg/mksclient"
)

type nodegroupModel struct {
	ID                        types.String   `tfsdk:"id"`
	ClusterID                 types.String   `tfsdk:"cluster_id"`
	ProjectID                 types.String   `tfsdk:"project_id"`
	Pool                      types.String   `tfsdk:"pool"`
	Segment                   types.String   `tfsdk:"segment"`
	NodesCount                types.Int64    `tfsdk:"nodes_count"`
	Labels                    types.Map      `tfsdk:"labels"`
	Taints                    types.List     `tfsdk:"taints"`
	EnableAutoscale           types.Bool     `tfsdk:"enable_autoscale"`
	AutoscaleMinNodes         types.Int64    `tfsdk:"autoscale_min_nodes"`
	AutoscaleMaxNodes         types.Int64    `tfsdk:"autoscale_max_nodes"`
	UserData                  types.String   `tfsdk:"user_data"`
	InstallNvidiaDevicePlugin types.Bool     `tfsdk:"install_nvidia_device_plugin"`
	Preemptible               types.Bool     `tfsdk:"preemptible"`
	CloudNodegroupConfig      types.Object   `tfsdk:"cloud_nodegroup_config"`
	DedicatedNodegroupConfig  types.Object   `tfsdk:"dedicated_nodegroup_config"`
	Cidr                      types.String   `tfsdk:"cidr"`
	NodegroupType             types.String   `tfsdk:"nodegroup_type"`
	Status                    types.String   `tfsdk:"status"`
	Nodes                     types.List     `tfsdk:"nodes"`
	Timeouts                  timeouts.Value `tfsdk:"timeouts"`
}

type nodegroupTaintModel struct {
	Key    types.String `tfsdk:"key"`
	Value  types.String `tfsdk:"value"`
	Effect types.String `tfsdk:"effect"`
}

type nodegroupNodeModel struct {
	ID       types.String `tfsdk:"id"`
	IP       types.String `tfsdk:"ip"`
	Hostname types.String `tfsdk:"hostname"`
}

type nodegroupCloudConfigModel struct {
	FlavorID    types.String `tfsdk:"flavor_id"`
	CPUs        types.Int64  `tfsdk:"cpus"`
	RAMMB       types.Int64  `tfsdk:"ram_mb"`
	VolumeGB    types.Int64  `tfsdk:"volume_gb"`
	VolumeType  types.String `tfsdk:"volume_type"`
	LocalVolume types.Bool   `tfsdk:"local_volume"`
}

type nodegroupDedicatedConfigModel struct {
	ServiceUUID            types.String `tfsdk:"service_uuid"`
	PricePlanUUID          types.String `tfsdk:"price_plan_uuid"`
	RootSizeGB             types.Int64  `tfsdk:"root_size_gb"`
	CreateStoragePartition types.Bool   `tfsdk:"create_storage_partition"`
	Currency               types.String `tfsdk:"currency"`
}

// nodegroupID is the node group part of the <cluster_id>/<nodegroup_id> ID.
func (m *nodegroupModel) nodegroupID() string {
	_, nodegroupID, _ := strings.Cut(m.ID.ValueString(), "/")

	return nodegroupID
}

func expandNodegroupCreateOpts(ctx context.Context, plan nodegroupModel) (mksclient.NodegroupCreateStruct, diag.Diagnostics) {
	opts := mksclient.NodegroupCreateStruct{
		Count:                     plan.NodesCount.ValueInt64(),
		Segment:                   plan.Segment.ValueString(),
		EnableAutoscale:           knownBoolPointer(plan.EnableAutoscale),
		AutoscaleMinNodes:         plan.AutoscaleMinNodes.ValueInt64Pointer(),
		AutoscaleMaxNodes:         plan.AutoscaleMaxNodes.ValueInt64Pointer(),
		InstallNvidiaDevicePlugin: knownBoolPointer(plan.InstallNvidiaDevicePlugin),
		Preemptible:               plan.Preemptible.ValueBool(),
		UserData:                  plan.UserData.ValueString(),
		Cidr:                      plan.Cidr.ValueString(),
	}
	if plan.NodesCount.IsUnknown() {
		// Only with autoscaling, see ValidateConfig.
		opts.Count = plan.AutoscaleMinNodes.ValueInt64()
	}

	var diags diag.Diagnostics
	if !plan.Labels.IsNull() {
		labels := map[string]string{}
		diags.Append(plan.Labels.ElementsAs(ctx, &labels, false)...)
		opts.Labels = &labels
	}
	if !plan.Taints.IsNull() {
		taints, d := expandNodegroupTaints(ctx, plan.Taints)
		diags.Append(d...)
		opts.Taints = &taints
	}

	if !plan.CloudNodegroupConfig.IsNull() {
		var cloud nodegroupCloudConfigModel
		diags.Append(plan.CloudNodegroupConfig.As(ctx, &cloud, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
		opts.CloudNodegroupConfig = &mksclient.CloudNodegroupConfig{
			FlavorId:    cloud.FlavorID.ValueString(),
			Cpus:        cloud.CPUs.ValueInt64(),
			RamMb:       cloud.RAMMB.ValueInt64(),
			VolumeGb:    cloud.VolumeGB.ValueInt64(),
			VolumeType:  cloud.VolumeType.ValueString(),
			LocalVolume: cloud.LocalVolume.ValueBool(),
		}

		return opts, diags
	}

	var dedicated nodegroupDedicatedConfigModel
	diags.Append(plan.DedicatedNodegroupConfig.As(ctx, &dedicated, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
	opts.DedicatedNodegroupConfig = &mksclient.DedicatedNodegroupConfig{
		ServiceUuid:            dedicated.ServiceUUID.ValueString(),
		PricePlanUuid:          dedicated.PricePlanUUID.ValueString(),
		CreateStoragePartition: knownBoolPointer(dedicated.CreateStoragePartition),
	}
	if !dedicated.RootSizeGB.IsUnknown() {
		opts.DedicatedNodegroupConfig.RootSizeGb = dedicated.RootSizeGB.ValueInt64Pointer()
	}
	if !dedicated.Currency.IsNull() {
		opts.DedicatedNodegroupConfig.Currency = new(mksclient.DedicatedNodegroupConfigCurrency(dedicated.Currency.ValueString()))
	}

	return opts, diags
}

// expandNodegroupPatch collects the fields that change in place. A removed
// labels or taints argument is sent empty, which clears it.
func expandNodegroupPatch(ctx context.Context, plan, state nodegroupModel) (mksclient.NodegroupUpdateStruct, bool, diag.Diagnostics) {
	var diags diag.Diagnostics
	patch := mksclient.NodegroupUpdateStruct{}
	changed := false

	if !plan.Labels.Equal(state.Labels) {
		labels := map[string]string{}
		if !plan.Labels.IsNull() {
			diags.Append(plan.Labels.ElementsAs(ctx, &labels, false)...)
		}
		patch.Labels = &labels
		changed = true
	}
	if !plan.Taints.Equal(state.Taints) {
		taints, d := expandNodegroupTaints(ctx, plan.Taints)
		diags.Append(d...)
		patch.Taints = &taints
		changed = true
	}
	if !plan.EnableAutoscale.Equal(state.EnableAutoscale) || !plan.AutoscaleMinNodes.Equal(state.AutoscaleMinNodes) ||
		!plan.AutoscaleMaxNodes.Equal(state.AutoscaleMaxNodes) {
		patch.EnableAutoscale = plan.EnableAutoscale.ValueBoolPointer()
		if !plan.AutoscaleMinNodes.IsNull() {
			patch.AutoscaleMinNodes = new(int(plan.AutoscaleMinNodes.ValueInt64()))
		}
		if !plan.AutoscaleMaxNodes.IsNull() {
			patch.AutoscaleMaxNodes = new(int(plan.AutoscaleMaxNodes.ValueInt64()))
		}
		changed = true
	}

	return patch, changed, diags
}

// expandNodegroupTaints never returns nil, so a null or empty list clears the taints.
func expandNodegroupTaints(ctx context.Context, list types.List) ([]mksclient.NodegroupTaint, diag.Diagnostics) {
	var models []nodegroupTaintModel
	diags := list.ElementsAs(ctx, &models, false)

	taints := make([]mksclient.NodegroupTaint, 0, len(models))
	for _, m := range models {
		taints = append(taints, mksclient.NodegroupTaint{
			Key:    m.Key.ValueString(),
			Value:  m.Value.ValueString(),
			Effect: mksclient.NodegroupTaintEffect(m.Effect.ValueString()),
		})
	}

	return taints, diags
}

// createdNodegroupID picks the new node group that matches the create options, because the API returns no ID.
// Another client can create node groups in the cluster at the same time.
func createdNodegroupID(before, after []mksclient.NodegroupListItem, opts mksclient.NodegroupCreateStruct) (string, error) {
	var created, matching []string
	for _, ng := range after {
		if slices.ContainsFunc(before, func(b mksclient.NodegroupListItem) bool { return b.Id == ng.Id }) {
			continue
		}
		created = append(created, ng.Id)
		if ng.Segment != opts.Segment || !maps.Equal(ng.Labels, valueOrZero(opts.Labels)) {
			continue
		}
		if opts.CloudNodegroupConfig != nil {
			// The API returns neither cpus nor ram_mb, so only a configured flavor_id narrows the match.
			flavorID := opts.CloudNodegroupConfig.FlavorId
			if flavorID != "" && (ng.CloudNodegroupConfig == nil || ng.CloudNodegroupConfig.FlavorId != flavorID) {
				continue
			}
		}
		dedicated := opts.DedicatedNodegroupConfig
		if dedicated != nil && (ng.DedicatedNodegroupConfig == nil || ng.DedicatedNodegroupConfig.ServiceUuid != dedicated.ServiceUuid) {
			continue
		}
		matching = append(matching, ng.Id)
	}
	if len(matching) == 1 {
		return matching[0], nil
	}

	return "", fmt.Errorf("%d of the new node groups %v match the configuration, want 1: "+
		"import the right one as <cluster_id>/<nodegroup_id>", len(matching), created)
}

func (m *nodegroupModel) fromAPI(ctx context.Context, ng *mksclient.NodegroupDetailed, prior nodegroupModel, applied bool) diag.Diagnostics {
	var diags diag.Diagnostics

	m.ID = types.StringValue(ng.ClusterId + "/" + ng.Id)
	m.ClusterID = types.StringValue(ng.ClusterId)
	m.Segment = types.StringValue(ng.Segment)
	if !applied || prior.NodesCount.IsUnknown() {
		// After an apply the state keeps the planned count: the autoscaler can move the nodes at any time.
		m.NodesCount = types.Int64Value(int64(len(ng.Nodes)))
	}
	m.EnableAutoscale = types.BoolValue(ng.EnableAutoscale)
	// While autoscaling is off, the API answers the limits stored before, or 0.
	m.AutoscaleMinNodes = prior.AutoscaleMinNodes
	m.AutoscaleMaxNodes = prior.AutoscaleMaxNodes
	if ng.EnableAutoscale {
		m.AutoscaleMinNodes = types.Int64PointerValue(ng.AutoscaleMinNodes)
		m.AutoscaleMaxNodes = types.Int64PointerValue(ng.AutoscaleMaxNodes)
	}
	m.UserData = types.StringValue(ng.UserData)
	m.InstallNvidiaDevicePlugin = types.BoolValue(ng.InstallNvidiaDevicePlugin)
	m.Preemptible = types.BoolValue(ng.Preemptible)
	m.NodegroupType = types.StringValue(string(ng.NodegroupType))
	m.Status = types.StringValue(string(ng.Status))

	var d diag.Diagnostics
	m.Labels = types.MapNull(types.StringType)
	if len(ng.Labels) > 0 {
		m.Labels, d = types.MapValueFrom(ctx, types.StringType, ng.Labels)
		diags.Append(d...)
	} else if !prior.Labels.IsNull() && len(prior.Labels.Elements()) == 0 {
		// A configured empty map stays, so the state matches the configuration.
		m.Labels = prior.Labels
	}

	taintType := types.ObjectType{AttrTypes: nodegroupTaintAttrTypes}
	m.Taints = types.ListNull(taintType)
	if len(ng.Taints) > 0 {
		taints := make([]nodegroupTaintModel, 0, len(ng.Taints))
		for _, t := range ng.Taints {
			taints = append(taints, nodegroupTaintModel{
				Key:    types.StringValue(t.Key),
				Value:  types.StringValue(t.Value),
				Effect: types.StringValue(string(t.Effect)),
			})
		}
		m.Taints, d = types.ListValueFrom(ctx, taintType, taints)
		diags.Append(d...)
	} else if !prior.Taints.IsNull() && len(prior.Taints.Elements()) == 0 {
		m.Taints = prior.Taints
	}

	nodes := make([]nodegroupNodeModel, 0, len(ng.Nodes))
	for _, n := range ng.Nodes {
		nodes = append(nodes, nodegroupNodeModel{
			ID:       types.StringValue(n.Id),
			IP:       types.StringValue(n.Ip),
			Hostname: types.StringValue(n.Hostname),
		})
	}
	m.Nodes, d = types.ListValueFrom(ctx, types.ObjectType{AttrTypes: nodegroupNodeAttrTypes}, nodes)
	diags.Append(d...)

	m.CloudNodegroupConfig = types.ObjectNull(nodegroupCloudConfigAttrTypes)
	m.DedicatedNodegroupConfig = types.ObjectNull(nodegroupDedicatedConfigAttrTypes)
	m.Cidr = types.StringNull()
	if ng.DedicatedNodegroupConfig != nil {
		// The API never returns currency, so it comes from prior.
		priorDedicated := nodegroupDedicatedConfigModel{Currency: types.StringNull()}
		if !prior.DedicatedNodegroupConfig.IsNull() {
			diags.Append(prior.DedicatedNodegroupConfig.As(ctx, &priorDedicated, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
		}
		pricePlanUUID := ng.DedicatedNodegroupConfig.PricePlanUuid
		// The API returns the UUID in lowercase, so the configured spelling of the same UUID is kept.
		if strings.EqualFold(priorDedicated.PricePlanUUID.ValueString(), pricePlanUUID) {
			pricePlanUUID = priorDedicated.PricePlanUUID.ValueString()
		}
		m.DedicatedNodegroupConfig, d = types.ObjectValueFrom(ctx, nodegroupDedicatedConfigAttrTypes, nodegroupDedicatedConfigModel{
			ServiceUUID:            types.StringValue(ng.DedicatedNodegroupConfig.ServiceUuid),
			PricePlanUUID:          types.StringValue(pricePlanUUID),
			RootSizeGB:             types.Int64PointerValue(ng.DedicatedNodegroupConfig.RootSizeGb),
			CreateStoragePartition: types.BoolPointerValue(ng.DedicatedNodegroupConfig.CreateStoragePartition),
			Currency:               priorDedicated.Currency,
		})
		diags.Append(d...)
		m.Cidr = types.StringPointerValue(ng.Cidr)

		return diags
	}
	if ng.CloudNodegroupConfig == nil {
		diags.AddError("Unknown node group", fmt.Sprintf("node group %s has neither cloud_nodegroup_config nor dedicated_nodegroup_config", ng.Id))

		return diags
	}
	var priorCloud nodegroupCloudConfigModel
	if !prior.CloudNodegroupConfig.IsNull() {
		diags.Append(prior.CloudNodegroupConfig.As(ctx, &priorCloud, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
	}
	// The API never returns cpus and ram_mb, so they come from prior.
	m.CloudNodegroupConfig, d = types.ObjectValueFrom(ctx, nodegroupCloudConfigAttrTypes, nodegroupCloudConfigModel{
		FlavorID:    types.StringValue(ng.CloudNodegroupConfig.FlavorId),
		CPUs:        priorCloud.CPUs,
		RAMMB:       priorCloud.RAMMB,
		VolumeGB:    types.Int64Value(ng.CloudNodegroupConfig.VolumeGb),
		VolumeType:  types.StringValue(ng.CloudNodegroupConfig.VolumeType),
		LocalVolume: types.BoolValue(ng.CloudNodegroupConfig.LocalVolume),
	})
	diags.Append(d...)

	return diags
}

// checkFlavorVolume fails when the API replaced a configured volume_gb or
// local_volume with the values of the flavor, which it does without an error.
func checkFlavorVolume(ctx context.Context, planned types.Object, got *mksclient.CloudNodegroupConfigInfo) diag.Diagnostics {
	var cloud nodegroupCloudConfigModel
	diags := planned.As(ctx, &cloud, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})
	if diags.HasError() || got == nil {
		return diags
	}

	var replaced []string
	if !cloud.LocalVolume.IsUnknown() && cloud.LocalVolume.ValueBool() != got.LocalVolume {
		replaced = append(replaced, fmt.Sprintf("local_volume = %t instead of %t", got.LocalVolume, cloud.LocalVolume.ValueBool()))
	}
	if !cloud.VolumeGB.IsUnknown() && cloud.VolumeGB.ValueInt64() != got.VolumeGb {
		replaced = append(replaced, fmt.Sprintf("volume_gb = %d instead of %d", got.VolumeGb, cloud.VolumeGB.ValueInt64()))
	}
	if len(replaced) > 0 {
		diags.AddAttributeError(path.Root("cloud_nodegroup_config"), "Volume replaced by the flavor",
			fmt.Sprintf("Flavor %s has a local disk, so the node group got %s. "+
				"Omit volume_gb and local_volume with this flavor: the API takes them from the flavor.",
				got.FlavorId, strings.Join(replaced, " and ")))
	}

	return diags
}
