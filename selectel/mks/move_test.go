package mks

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/selectel/mks-go/v2/pkg/mksclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const v1Provider = "registry.terraform.io/selectel/selectel"

const clusterV1JSON = `{
  "admission_controllers": [],
  "cluster_type": "BASIC",
  "cni_cilium_settings": [],
  "cni_type": "CALICO",
  "enable_audit_logs": false,
  "enable_autorepair": true,
  "enable_patch_version_auto_upgrade": false,
  "enable_pod_security_policy": false,
  "feature_gates": [],
  "id": "5340b834-1a2b-4c2f-9d0a-89d24d99c0b8",
  "kube_api_ip": "192.0.2.10",
  "kube_version": "1.36.2",
  "maintenance_window_end": "03:00:00",
  "maintenance_window_start": "01:00:00",
  "name": "test-cluster",
  "network_id": "fake-network",
  "oidc": [
    {
      "ca_certs": "",
      "client_id": "",
      "enabled": false,
      "groups_claim": "",
      "issuer_url": "",
      "provider_name": "",
      "username_claim": ""
    }
  ],
  "private_kube_api": false,
  "project_id": "35b965e88e5948488eed5e509833033c",
  "region": "ru-7",
  "status": "ACTIVE",
  "subnet_id": "fake-subnet",
  "timeouts": null,
  "zonal": true
}`

const nodegroupV1JSON = `{
  "affinity_policy": null,
  "autoscale_max_nodes": 0,
  "autoscale_min_nodes": 0,
  "availability_zone": "ru-7a",
  "cluster_id": "5340b834-1a2b-4c2f-9d0a-89d24d99c0b8",
  "cpus": null,
  "enable_autoscale": false,
  "flavor_id": "1351",
  "id": "5340b834-1a2b-4c2f-9d0a-89d24d99c0b8/nodegroup-1",
  "install_nvidia_device_plugin": false,
  "keypair_name": null,
  "labels": null,
  "local_volume": true,
  "nodegroup_type": "STANDARD",
  "nodes": [
    {
      "hostname": "nodegroup-1-0",
      "id": "nodegroup-1-node-0",
      "ip": "198.51.100.1"
    }
  ],
  "nodes_count": 1,
  "preemptible": false,
  "project_id": "35b965e88e5948488eed5e509833033c",
  "ram_mb": null,
  "region": "ru-7",
  "status": "ACTIVE",
  "taints": [],
  "timeouts": null,
  "user_data": "",
  "volume_gb": 32,
  "volume_type": ""
}`

func v1JSONWith(t *testing.T, raw string, overrides map[string]any) string {
	t.Helper()
	var v1 map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &v1))
	maps.Copy(v1, overrides)
	out, err := json.Marshal(v1)
	require.NoError(t, err)

	return string(out)
}

func moveState(t *testing.T, r resource.ResourceWithMoveState, target tfsdk.State, provider, sourceType, raw string) resource.MoveStateResponse {
	t.Helper()
	resp := resource.MoveStateResponse{TargetState: target}
	r.MoveState(context.Background())[0].StateMover(context.Background(), resource.MoveStateRequest{
		SourceProviderAddress: provider,
		SourceTypeName:        sourceType,
		SourceRawState:        &tfprotov6.RawState{JSON: []byte(raw)},
	}, &resp)

	return resp
}

func movedCluster(t *testing.T, r *clusterResource, raw string) clusterModel {
	t.Helper()
	resp := moveState(t, r, emptyState(t, r), v1Provider, "selectel_mks_cluster_v1", raw)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	return readClusterModel(t, resp.TargetState)
}

func movedNodegroup(t *testing.T, r *nodegroupResource, raw string) nodegroupModel {
	t.Helper()
	resp := moveState(t, r, emptyNodegroupState(t, r), v1Provider, "selectel_mks_nodegroup_v1", raw)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

	return readNodegroupModel(t, resp.TargetState)
}

var nullTimeouts = timeouts.Value{Object: types.ObjectNull(timeoutsAttrTypes)}

func TestClusterMoveFromV1(t *testing.T) {
	const v1Project = "0123456789abcdef0123456789abcdef"
	fake, r := fakeResource(t)
	oidc := mksclient.OIDC{
		Enabled: true, ProviderName: "example", IssuerUrl: "https://issuer.example.com", ClientId: "kubernetes",
		UsernameClaim: "email", GroupsClaim: "groups",
	}
	fake.updateCluster(testClusterID, func(c *mksclient.ClusterDetailed) {
		*c = mksclient.ClusterDetailed{
			Id: testClusterID, Name: "test-cluster", Pool: "ru-7", ProjectId: fakeAPIProjectID(v1Project), KubeVersion: "1.36.2",
			ClusterType: mksclient.HIGHAVAILABILITY, NetworkType: mksclient.ClusterDetailedNetworkType(mksclient.ClusterNetworkTypeSTANDARD),
			NetworkId: "fake-network", SubnetId: "fake-subnet", MaintenanceWindowStart: "01:00:00", MaintenanceWindowEnd: "03:00:00",
			EnableAutorepair: true, EnablePatchVersionAutoUpgrade: true, KubeApiIp: "192.0.2.10", Status: "ACTIVE",
			CniType:           mksclient.ClusterDetailedCniType(mksclient.ClusterCniTypeCILIUM),
			CniCiliumSettings: &mksclient.CNICiliumSettings{EnvoyDaemonset: new(true), HubbleRelay: new(false)},
			KubernetesOptions: mksclient.KubernetesOptions{
				FeatureGates: []string{"TopologyManager"}, AdmissionControllers: []string{"NodeRestriction"},
				AuditLogs: mksclient.AuditLogs{Enabled: true}, Oidc: oidc,
			},
		}
	})
	raw := v1JSONWith(t, clusterV1JSON, map[string]any{
		"name": "Test-Cluster", "project_id": v1Project, "cluster_type": "HIGH_AVAILABILITY", "zonal": false, "enable_patch_version_auto_upgrade": true,
		"cni_type":              "CILIUM",
		"cni_cilium_settings":   []any{map[string]any{"envoy_daemonset": true, "hubble_relay": false}},
		"feature_gates":         []any{"TopologyManager"},
		"admission_controllers": []any{"NodeRestriction"},
		"enable_audit_logs":     true,
		"oidc": []any{map[string]any{
			"enabled": true, "provider_name": "example", "issuer_url": "https://issuer.example.com", "client_id": "kubernetes",
			"username_claim": "email", "groups_claim": "groups", "ca_certs": "",
		}},
	})

	state, diags := readCluster(t, r, movedCluster(t, r, raw))
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, []string{"ru-7"}, r.config.(*testProviderConfig).gotPool)
	assert.Equal(t, []string{v1Project}, r.config.(*testProviderConfig).gotProject)
	assert.Equal(t, clusterModel{
		ID:                            types.StringValue(testClusterID),
		Name:                          types.StringValue("Test-Cluster"),
		Pool:                          types.StringValue("ru-7"),
		ProjectID:                     types.StringValue(v1Project),
		KubeVersion:                   types.StringValue("1.36.2"),
		ClusterType:                   types.StringValue("HIGH_AVAILABILITY"),
		WorkersType:                   types.StringValue("CLOUD"),
		NetworkID:                     types.StringValue("fake-network"),
		SubnetID:                      types.StringValue("fake-subnet"),
		CloudSubnetCIDR:               types.StringNull(),
		PrivateKubeAPI:                types.BoolValue(false),
		MaintenanceWindowStart:        types.StringValue("01:00:00"),
		MaintenanceWindowEnd:          types.StringValue("03:00:00"),
		EnableAutorepair:              types.BoolValue(true),
		EnablePatchVersionAutoUpgrade: types.BoolValue(true),
		CNIType:                       types.StringValue("CILIUM"),
		CNICiliumSettings:             ciliumObject(types.BoolValue(true), types.BoolValue(false)),
		KubernetesOptions: kubeOptionsObject(map[string]attr.Value{
			"feature_gates": types.SetValueMust(types.StringType, []attr.Value{types.StringValue("TopologyManager")}),
			"audit_logs":    auditLogsObject(types.BoolValue(true)),
			"oidc": oidcObjectOf(map[string]attr.Value{
				"enabled":        types.BoolValue(true),
				"provider_name":  types.StringValue("example"),
				"issuer_url":     types.StringValue("https://issuer.example.com"),
				"client_id":      types.StringValue("kubernetes"),
				"username_claim": types.StringValue("email"),
				"groups_claim":   types.StringValue("groups"),
				"ca_certs":       trimmedString(""),
			}),
		}),
		Status:    types.StringValue("ACTIVE"),
		KubeAPIIP: types.StringValue("192.0.2.10"),
		Timeouts:  nullTimeouts,
	}, readClusterModel(t, state))
}

func TestClusterMoveKeepsAMinorKubeVersion(t *testing.T) {
	fake, r := fakeResource(t)
	fake.updateCluster(testClusterID, func(c *mksclient.ClusterDetailed) {
		*c = mksclient.ClusterDetailed{
			Id: testClusterID, Name: "test-cluster", Pool: "ru-7", ProjectId: apiProject, KubeVersion: "1.36.2", Status: "ACTIVE",
		}
	})

	state, diags := readCluster(t, r, movedCluster(t, r, v1JSONWith(t, clusterV1JSON, map[string]any{"kube_version": "1.36"})))
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, types.StringValue("1.36"), readClusterModel(t, state).KubeVersion)
}

func TestClusterMoveSetsCloudWorkers(t *testing.T) {
	_, r := fakeResource(t)

	assert.Equal(t, types.StringValue("CLOUD"), movedCluster(t, r, clusterV1JSON).WorkersType)
}

func TestClusterMoveTakesClusterTypeFromZonal(t *testing.T) {
	_, r := fakeResource(t)
	for _, tt := range []struct {
		name      string
		overrides map[string]any
		want      types.String
	}{
		{name: "zonal", overrides: map[string]any{"cluster_type": nil, "zonal": true}, want: types.StringValue("BASIC")},
		{name: "regional", overrides: map[string]any{"cluster_type": "", "zonal": false}, want: types.StringValue("HIGH_AVAILABILITY")},
		{name: "neither", overrides: map[string]any{"cluster_type": nil, "zonal": nil}, want: types.StringNull()},
		{name: "cluster_type wins", overrides: map[string]any{"cluster_type": "high_availability", "zonal": true}, want: types.StringValue("HIGH_AVAILABILITY")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := movedCluster(t, r, v1JSONWith(t, clusterV1JSON, tt.overrides))
			assert.Equal(t, tt.want, got.ClusterType)
		})
	}
}

func TestClusterMoveReadsNullAsEmpty(t *testing.T) {
	_, r := fakeResource(t)
	nulls := v1JSONWith(t, clusterV1JSON, map[string]any{
		"feature_gates": nil, "admission_controllers": nil, "cni_cilium_settings": nil, "oidc": nil,
	})

	got := movedCluster(t, r, nulls)
	assert.Equal(t, movedCluster(t, r, clusterV1JSON), got)
	assert.True(t, got.CNICiliumSettings.IsNull())
	assert.Equal(t, nullTimeouts, got.Timeouts)
}

func TestNodegroupMoveFromV1(t *testing.T) {
	taint := []any{map[string]any{"effect": "NoSchedule", "key": "dedicated", "value": "gpu"}}
	for _, tt := range []struct {
		name      string
		overrides map[string]any
		api       func(ng *mksclient.NodegroupDetailed)
		want      func(m *nodegroupModel)
	}{
		{
			name:      "flavor with zero cpus and ram_mb",
			overrides: map[string]any{"cpus": 0, "ram_mb": 0},
		},
		{
			name: "cpus and ram_mb with labels, taints and autoscaling",
			overrides: map[string]any{
				"cpus": 2, "ram_mb": 4096, "flavor_id": "fake-flavor-2-4096", "labels": map[string]any{"env": "v1"}, "taints": taint,
				"enable_autoscale": true, "autoscale_min_nodes": 1, "autoscale_max_nodes": 2, "local_volume": false,
				"volume_type": "basic.ru-7a",
			},
			api: func(ng *mksclient.NodegroupDetailed) {
				ng.CloudNodegroupConfig.FlavorId = "fake-flavor-2-4096"
				ng.CloudNodegroupConfig.VolumeType = "basic.ru-7a"
				ng.CloudNodegroupConfig.LocalVolume = false
				ng.Labels = map[string]string{"env": "v1"}
				ng.Taints = []mksclient.NodegroupTaint{{Key: "dedicated", Value: "gpu", Effect: "NoSchedule"}}
				ng.EnableAutoscale = true
				ng.AutoscaleMinNodes = new(int64(1))
				ng.AutoscaleMaxNodes = new(int64(2))
			},
			want: func(m *nodegroupModel) {
				m.CloudNodegroupConfig = cloudConfigObject(map[string]attr.Value{
					"flavor_id": types.StringValue("fake-flavor-2-4096"), "cpus": types.Int64Value(2), "ram_mb": types.Int64Value(4096),
					"volume_type": types.StringValue("basic.ru-7a"),
				})
				m.Labels = labelsMap(map[string]string{"env": "v1"})
				m.Taints = taintsList("NoSchedule")
				m.EnableAutoscale = types.BoolValue(true)
				m.AutoscaleMinNodes = types.Int64Value(1)
				m.AutoscaleMaxNodes = types.Int64Value(2)
			},
		},
		{
			name:      "autoscaling off with empty labels and taints",
			overrides: map[string]any{"labels": map[string]any{}, "taints": []any{}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake, r := fakeNodegroupResource(t)
			fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) {
				*ng = mksclient.NodegroupDetailed{
					Id: "nodegroup-1", ClusterId: testClusterID, Segment: "ru-7a", Status: "ACTIVE",
					NodegroupType: mksclient.NodegroupDetailedNodegroupTypeSTANDARD,
					CloudNodegroupConfig: &mksclient.CloudNodegroupConfigInfo{
						FlavorId: "1351", VolumeGb: 32, VolumeType: "fast.ru-7a", LocalVolume: true,
					},
				}
				setFakeNodes(ng, 1)
				if tt.api != nil {
					tt.api(ng)
				}
			})
			want := nodegroupModel{
				ID:                        types.StringValue(testNodegroupID),
				ClusterID:                 types.StringValue(testClusterID),
				ProjectID:                 types.StringValue(keystoneProject),
				Segment:                   types.StringValue("ru-7a"),
				NodesCount:                types.Int64Value(1),
				Labels:                    types.MapNull(types.StringType),
				Taints:                    types.ListNull(types.ObjectType{AttrTypes: nodegroupTaintAttrTypes}),
				EnableAutoscale:           types.BoolValue(false),
				AutoscaleMinNodes:         types.Int64Null(),
				AutoscaleMaxNodes:         types.Int64Null(),
				UserData:                  types.StringValue(""),
				InstallNvidiaDevicePlugin: types.BoolValue(false),
				Preemptible:               types.BoolValue(false),
				CloudNodegroupConfig: cloudConfigObject(map[string]attr.Value{
					"flavor_id": types.StringValue("1351"), "local_volume": types.BoolValue(true),
				}),
				NodegroupType: types.StringValue("STANDARD"),
				Status:        types.StringValue("ACTIVE"),
				Nodes:         nodesList("nodegroup-1", 1),
				Timeouts:      nullTimeouts,
			}
			if tt.want != nil {
				tt.want(&want)
			}

			state, diags := readNodegroup(t, r, movedNodegroup(t, r, v1JSONWith(t, nodegroupV1JSON, tt.overrides)))
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, []string{"ru-7"}, r.config.(*testProviderConfig).gotPool)
			assert.Equal(t, want, readNodegroupModel(t, state))
		})
	}
}

func TestNodegroupMoveReadsZeroAsNull(t *testing.T) {
	_, r := fakeNodegroupResource(t)
	zeros := v1JSONWith(t, nodegroupV1JSON, map[string]any{
		"cpus": 0, "ram_mb": 0, "autoscale_min_nodes": 0, "autoscale_max_nodes": 0, "labels": map[string]any{}, "taints": []any{},
	})
	nulls := v1JSONWith(t, nodegroupV1JSON, map[string]any{
		"cpus": nil, "ram_mb": nil, "autoscale_min_nodes": nil, "autoscale_max_nodes": nil, "labels": nil, "taints": nil,
	})

	got := movedNodegroup(t, r, zeros)
	assert.Equal(t, movedNodegroup(t, r, nulls), got)
	assert.True(t, got.AutoscaleMinNodes.IsNull())
	assert.True(t, got.Labels.IsNull())
}

func TestMoveIgnoresOtherSources(t *testing.T) {
	_, cluster := fakeResource(t)
	_, nodegroup := fakeNodegroupResource(t)
	for _, tt := range []struct {
		name       string
		r          resource.ResourceWithMoveState
		target     tfsdk.State
		provider   string
		sourceType string
		raw        string
		moved      bool
	}{
		{
			name: "cluster from another provider", r: cluster, target: emptyState(t, cluster),
			provider: "registry.terraform.io/example/notselectel", sourceType: "selectel_mks_cluster_v1", raw: clusterV1JSON,
		},
		{
			name: "cluster from another type", r: cluster, target: emptyState(t, cluster),
			provider: v1Provider, sourceType: "selectel_mks_nodegroup_v1", raw: nodegroupV1JSON,
		},
		{
			name: "cluster from a dev_overrides address", r: cluster, target: emptyState(t, cluster),
			provider: "terraform.local/local/selectel", sourceType: "selectel_mks_cluster_v1", raw: clusterV1JSON, moved: true,
		},
		{
			name: "node group from another provider", r: nodegroup, target: emptyNodegroupState(t, nodegroup),
			provider: "registry.terraform.io/example/notselectel", sourceType: "selectel_mks_nodegroup_v1", raw: nodegroupV1JSON,
		},
		{
			name: "node group from another type", r: nodegroup, target: emptyNodegroupState(t, nodegroup),
			provider: v1Provider, sourceType: "selectel_mks_cluster_v1", raw: clusterV1JSON,
		},
		{
			name: "node group from a dev_overrides address", r: nodegroup, target: emptyNodegroupState(t, nodegroup),
			provider: "terraform.local/local/selectel", sourceType: "selectel_mks_nodegroup_v1", raw: nodegroupV1JSON, moved: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := moveState(t, tt.r, tt.target, tt.provider, tt.sourceType, tt.raw)
			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			assert.Equal(t, tt.moved, !resp.TargetState.Raw.IsNull())
		})
	}
}

func TestMoveFailsOnAnUnreadableState(t *testing.T) {
	_, r := fakeResource(t)

	resp := moveState(t, r, emptyState(t, r), v1Provider, "selectel_mks_cluster_v1", `{"name": 1}`)
	assertErrorContains(t, resp.Diagnostics, "Unable to read the selectel_mks_cluster_v1 state")
	assert.True(t, resp.TargetState.Raw.IsNull())
}
