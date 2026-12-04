package mks

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	mksclient "github.com/selectel/mks-go/v2/pkg/mksclient"
)

// providerTypeName is the last segment of this provider's address.
const providerTypeName = "selectel"

// clusterV1State is the JSON of a selectel_mks_cluster_v1 state. A pointer is nil for null.
type clusterV1State struct {
	ID                            *string  `json:"id"`
	Name                          *string  `json:"name"`
	ProjectID                     *string  `json:"project_id"`
	Region                        *string  `json:"region"`
	KubeVersion                   *string  `json:"kube_version"`
	EnableAutorepair              *bool    `json:"enable_autorepair"`
	EnablePatchVersionAutoUpgrade *bool    `json:"enable_patch_version_auto_upgrade"`
	NetworkID                     *string  `json:"network_id"`
	SubnetID                      *string  `json:"subnet_id"`
	MaintenanceWindowStart        *string  `json:"maintenance_window_start"`
	MaintenanceWindowEnd          *string  `json:"maintenance_window_end"`
	Zonal                         *bool    `json:"zonal"`
	ClusterType                   *string  `json:"cluster_type"`
	KubeAPIIP                     *string  `json:"kube_api_ip"`
	Status                        *string  `json:"status"`
	FeatureGates                  []string `json:"feature_gates"`
	AdmissionControllers          []string `json:"admission_controllers"`
	PrivateKubeAPI                *bool    `json:"private_kube_api"`
	CNIType                       *string  `json:"cni_type"`
	CNICiliumSettings             []struct {
		EnvoyDaemonset *bool `json:"envoy_daemonset"`
		HubbleRelay    *bool `json:"hubble_relay"`
	} `json:"cni_cilium_settings"`
	EnableAuditLogs bool `json:"enable_audit_logs"`
	OIDC            []struct {
		Enabled       bool   `json:"enabled"`
		ProviderName  string `json:"provider_name"`
		IssuerURL     string `json:"issuer_url"`
		ClientID      string `json:"client_id"`
		UsernameClaim string `json:"username_claim"`
		GroupsClaim   string `json:"groups_claim"`
		CACerts       string `json:"ca_certs"`
	} `json:"oidc"`
}

// nodegroupV1State is the JSON of a selectel_mks_nodegroup_v1 state.
type nodegroupV1State struct {
	ID               *string           `json:"id"`
	ClusterID        *string           `json:"cluster_id"`
	ProjectID        *string           `json:"project_id"`
	Status           *string           `json:"status"`
	AvailabilityZone *string           `json:"availability_zone"`
	NodesCount       *int64            `json:"nodes_count"`
	CPUs             *int64            `json:"cpus"`
	RAMMB            *int64            `json:"ram_mb"`
	VolumeGB         *int64            `json:"volume_gb"`
	VolumeType       *string           `json:"volume_type"`
	LocalVolume      *bool             `json:"local_volume"`
	FlavorID         *string           `json:"flavor_id"`
	Labels           map[string]string `json:"labels"`
	Taints           []struct {
		Key    string `json:"key"`
		Value  string `json:"value"`
		Effect string `json:"effect"`
	} `json:"taints"`
	EnableAutoscale           *bool   `json:"enable_autoscale"`
	AutoscaleMinNodes         *int64  `json:"autoscale_min_nodes"`
	AutoscaleMaxNodes         *int64  `json:"autoscale_max_nodes"`
	UserData                  *string `json:"user_data"`
	InstallNvidiaDevicePlugin *bool   `json:"install_nvidia_device_plugin"`
	Preemptible               *bool   `json:"preemptible"`
	NodegroupType             *string `json:"nodegroup_type"`
	Nodes                     []struct {
		ID       string `json:"id"`
		IP       string `json:"ip"`
		Hostname string `json:"hostname"`
	} `json:"nodes"`
}

// timeoutsAttrTypes are the attributes of the timeouts block of both resources.
var timeoutsAttrTypes = map[string]attr.Type{
	"create": types.StringType,
	"update": types.StringType,
	"delete": types.StringType,
}

// decodeV1State decodes the state of typeName from this provider under any registry host and namespace, dev_overrides
// included. For another source it leaves the target state null, and Terraform reports the move as unsupported.
func decodeV1State(req resource.MoveStateRequest, typeName string, v any, diags *diag.Diagnostics) bool {
	parts := strings.Split(req.SourceProviderAddress, "/")
	if req.SourceTypeName != typeName || parts[len(parts)-1] != providerTypeName || req.SourceRawState == nil {
		return false
	}

	err := json.Unmarshal(req.SourceRawState.JSON, v)
	if err != nil {
		diags.AddError("Unable to read the "+typeName+" state", err.Error())

		return false
	}

	return true
}

func (r *clusterResource) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{{StateMover: moveClusterV1State}}
}

// moveClusterV1State maps a selectel_mks_cluster_v1 state. Read finds the cluster by id and pool, and of the moved
// values keeps only project_id, name, kube_version and timeouts.
func moveClusterV1State(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	var v1 clusterV1State
	if !decodeV1State(req, "selectel_mks_cluster_v1", &v1, &resp.Diagnostics) {
		return
	}

	clusterType := types.StringNull()
	switch {
	case v1.ClusterType != nil && *v1.ClusterType != "":
		clusterType = types.StringValue(strings.ToUpper(*v1.ClusterType))
	case v1.Zonal != nil && *v1.Zonal:
		clusterType = types.StringValue(string(mksclient.ClusterCreateStructClusterTypeBASIC))
	case v1.Zonal != nil:
		clusterType = types.StringValue(string(mksclient.ClusterCreateStructClusterTypeHIGHAVAILABILITY))
	}

	cilium := types.ObjectNull(ciliumAttrTypes)
	if len(v1.CNICiliumSettings) > 0 {
		var d diag.Diagnostics
		cilium, d = types.ObjectValueFrom(ctx, ciliumAttrTypes, clusterCiliumModel{
			EnvoyDaemonset: types.BoolPointerValue(v1.CNICiliumSettings[0].EnvoyDaemonset),
			HubbleRelay:    types.BoolPointerValue(v1.CNICiliumSettings[0].HubbleRelay),
		})
		resp.Diagnostics.Append(d...)
	}

	options := mksclient.KubernetesOptions{
		FeatureGates:         v1.FeatureGates,
		AdmissionControllers: v1.AdmissionControllers,
		AuditLogs:            mksclient.AuditLogs{Enabled: v1.EnableAuditLogs},
	}
	if len(v1.OIDC) > 0 {
		oidc := v1.OIDC[0]
		options.Oidc = mksclient.OIDC{
			Enabled:       oidc.Enabled,
			ProviderName:  oidc.ProviderName,
			IssuerUrl:     oidc.IssuerURL,
			ClientId:      oidc.ClientID,
			UsernameClaim: oidc.UsernameClaim,
			GroupsClaim:   oidc.GroupsClaim,
			CaCerts:       oidc.CACerts,
		}
	}
	kubeOptions, d := flattenKubeOptions(ctx, options)
	resp.Diagnostics.Append(d...)

	// _v1 has no workers_type: Read sets it, but plan -refresh=false skips Read, and a null would replace the cluster.
	state := clusterModel{
		ID:                            types.StringPointerValue(v1.ID),
		Name:                          types.StringPointerValue(v1.Name),
		Pool:                          types.StringPointerValue(v1.Region),
		ProjectID:                     types.StringPointerValue(v1.ProjectID),
		KubeVersion:                   types.StringPointerValue(v1.KubeVersion),
		ClusterType:                   clusterType,
		WorkersType:                   types.StringValue("CLOUD"),
		NetworkID:                     types.StringPointerValue(v1.NetworkID),
		SubnetID:                      types.StringPointerValue(v1.SubnetID),
		CloudSubnetCIDR:               types.StringNull(),
		PrivateKubeAPI:                types.BoolPointerValue(v1.PrivateKubeAPI),
		MaintenanceWindowStart:        types.StringPointerValue(v1.MaintenanceWindowStart),
		MaintenanceWindowEnd:          types.StringPointerValue(v1.MaintenanceWindowEnd),
		EnableAutorepair:              types.BoolPointerValue(v1.EnableAutorepair),
		EnablePatchVersionAutoUpgrade: types.BoolPointerValue(v1.EnablePatchVersionAutoUpgrade),
		CNIType:                       types.StringPointerValue(v1.CNIType),
		CNICiliumSettings:             cilium,
		KubernetesOptions:             kubeOptions,
		Status:                        types.StringPointerValue(v1.Status),
		KubeAPIIP:                     types.StringPointerValue(v1.KubeAPIIP),
		Timeouts:                      timeouts.Value{Object: types.ObjectNull(timeoutsAttrTypes)},
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.TargetState.Set(ctx, state)...)
}

func (r *nodegroupResource) MoveState(_ context.Context) []resource.StateMover {
	return []resource.StateMover{{StateMover: moveNodegroupV1State}}
}

// moveNodegroupV1State maps a selectel_mks_nodegroup_v1 state. The fields Read keeps from the state turn the empty
// values of _v1 into null, so a configuration that omits them plans no change.
func moveNodegroupV1State(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
	var v1 nodegroupV1State
	if !decodeV1State(req, "selectel_mks_nodegroup_v1", &v1, &resp.Diagnostics) {
		return
	}

	positiveOrNull := func(v *int64) types.Int64 {
		if v == nil || *v <= 0 {
			return types.Int64Null()
		}

		return types.Int64Value(*v)
	}

	cloud, d := types.ObjectValueFrom(ctx, nodegroupCloudConfigAttrTypes, nodegroupCloudConfigModel{
		FlavorID:    types.StringPointerValue(v1.FlavorID),
		CPUs:        positiveOrNull(v1.CPUs),
		RAMMB:       positiveOrNull(v1.RAMMB),
		VolumeGB:    types.Int64PointerValue(v1.VolumeGB),
		VolumeType:  types.StringPointerValue(v1.VolumeType),
		LocalVolume: types.BoolPointerValue(v1.LocalVolume),
	})
	resp.Diagnostics.Append(d...)

	labels := types.MapNull(types.StringType)
	if len(v1.Labels) > 0 {
		labels, d = types.MapValueFrom(ctx, types.StringType, v1.Labels)
		resp.Diagnostics.Append(d...)
	}

	taintType := types.ObjectType{AttrTypes: nodegroupTaintAttrTypes}
	taints := types.ListNull(taintType)
	if len(v1.Taints) > 0 {
		models := make([]nodegroupTaintModel, 0, len(v1.Taints))
		for _, t := range v1.Taints {
			models = append(models, nodegroupTaintModel{
				Key:    types.StringValue(t.Key),
				Value:  types.StringValue(t.Value),
				Effect: types.StringValue(t.Effect),
			})
		}
		taints, d = types.ListValueFrom(ctx, taintType, models)
		resp.Diagnostics.Append(d...)
	}

	nodes := make([]nodegroupNodeModel, 0, len(v1.Nodes))
	for _, n := range v1.Nodes {
		nodes = append(nodes, nodegroupNodeModel{
			ID:       types.StringValue(n.ID),
			IP:       types.StringValue(n.IP),
			Hostname: types.StringValue(n.Hostname),
		})
	}
	nodesList, d := types.ListValueFrom(ctx, types.ObjectType{AttrTypes: nodegroupNodeAttrTypes}, nodes)
	resp.Diagnostics.Append(d...)

	state := nodegroupModel{
		ID:                        types.StringPointerValue(v1.ID),
		ClusterID:                 types.StringPointerValue(v1.ClusterID),
		ProjectID:                 types.StringPointerValue(v1.ProjectID),
		Segment:                   types.StringPointerValue(v1.AvailabilityZone),
		NodesCount:                types.Int64PointerValue(v1.NodesCount),
		Labels:                    labels,
		Taints:                    taints,
		EnableAutoscale:           types.BoolPointerValue(v1.EnableAutoscale),
		AutoscaleMinNodes:         positiveOrNull(v1.AutoscaleMinNodes),
		AutoscaleMaxNodes:         positiveOrNull(v1.AutoscaleMaxNodes),
		UserData:                  types.StringPointerValue(v1.UserData),
		InstallNvidiaDevicePlugin: types.BoolPointerValue(v1.InstallNvidiaDevicePlugin),
		Preemptible:               types.BoolPointerValue(v1.Preemptible),
		CloudNodegroupConfig:      cloud,
		NodegroupType:             types.StringPointerValue(v1.NodegroupType),
		Status:                    types.StringPointerValue(v1.Status),
		Nodes:                     nodesList,
		Timeouts:                  timeouts.Value{Object: types.ObjectNull(timeoutsAttrTypes)},
	}
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.TargetState.Set(ctx, state)...)
}
