package selectel

import (
	"maps"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/schema"
	"github.com/stretchr/testify/assert"
)

func TestMKSV1AttributesKnownToTheMove(t *testing.T) {
	tests := []struct {
		name     string
		resource *schema.Resource
		want     []string
	}{
		{
			name:     "selectel_mks_cluster_v1",
			resource: resourceMKSClusterV1(),
			want: []string{
				"name", "project_id", "region", "kube_version", "enable_autorepair", "enable_patch_version_auto_upgrade",
				"enable_pod_security_policy", "network_id", "subnet_id", "maintenance_window_start", "zonal", "cluster_type",
				"maintenance_window_end", "kube_api_ip", "status", "feature_gates", "admission_controllers", "private_kube_api",
				"cni_type", "cni_cilium_settings", "enable_audit_logs", "oidc",
			},
		},
		{
			name:     "selectel_mks_nodegroup_v1",
			resource: resourceMKSNodegroupV1(),
			want: []string{
				"cluster_id", "project_id", "status", "region", "availability_zone", "nodes_count", "keypair_name",
				"affinity_policy", "cpus", "ram_mb", "volume_gb", "volume_type", "local_volume", "flavor_id", "labels", "taints",
				"enable_autoscale", "autoscale_min_nodes", "autoscale_max_nodes", "user_data", "install_nvidia_device_plugin",
				"preemptible", "nodegroup_type", "nodes",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ElementsMatch(t, tt.want, slices.Collect(maps.Keys(tt.resource.Schema)),
				"a new _v1 attribute needs a decision in selectel/mks/move.go")
		})
	}
}
