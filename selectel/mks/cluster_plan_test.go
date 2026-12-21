package mks

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validateConfig(t *testing.T, r *clusterResource, config clusterModel) resource.ValidateConfigResponse {
	t.Helper()
	resp := resource.ValidateConfigResponse{}
	r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{
		Config: tfsdk.Config(clusterStateOf(t, r, config)),
	}, &resp)

	return resp
}

func TestClusterValidateConfigRules(t *testing.T) {
	r := &clusterResource{}
	for _, tt := range []struct {
		name   string
		mutate func(m *clusterModel)
		want   string
	}{
		{name: "cilium settings need the Cilium CNI", mutate: func(m *clusterModel) {
			m.CNICiliumSettings = ciliumObject(types.BoolValue(true), types.BoolValue(false))
		}, want: "Cilium settings need the Cilium CNI"},
		{name: "BASIC rejects patch version auto-upgrade", mutate: func(m *clusterModel) {
			m.ClusterType, m.EnablePatchVersionAutoUpgrade = types.StringValue("BASIC"), types.BoolValue(true)
		}, want: "Patch version auto-upgrade is not available for BASIC clusters"},
		{name: "lower-case basic rejects patch version auto-upgrade", mutate: func(m *clusterModel) {
			m.ClusterType, m.EnablePatchVersionAutoUpgrade = types.StringValue("basic"), types.BoolValue(true)
		}, want: "Patch version auto-upgrade is not available for BASIC clusters"},
		{name: "lower-case cilium accepts cilium settings", mutate: func(m *clusterModel) {
			m.CNIType = types.StringValue("cilium")
			m.CNICiliumSettings = ciliumObject(types.BoolValue(true), types.BoolValue(false))
		}},
		{name: "cloud cluster rejects cloud_subnet_cidr", mutate: func(m *clusterModel) {
			m.WorkersType, m.CloudSubnetCIDR = types.StringValue("CLOUD"), types.StringValue("10.20.0.0/24")
		}, want: "Cloud subnet CIDR is not available for cloud clusters"},
		{name: "dedicated cluster rejects enable_autorepair true", mutate: func(m *clusterModel) {
			m.WorkersType, m.EnableAutorepair = types.StringValue("DEDICATED"), types.BoolValue(true)
		}, want: "Auto-repair is not available for dedicated clusters"},
		{name: "dedicated cluster rejects subnet_cidr", mutate: func(m *clusterModel) {
			m.WorkersType, m.EnableAutorepair = types.StringValue("DEDICATED"), types.BoolValue(false)
			m.SubnetCIDR = types.StringValue("10.222.0.0/16")
		}, want: "Subnet CIDR is not available for dedicated clusters"},
		{name: "cloud cluster accepts subnet_cidr", mutate: func(m *clusterModel) {
			m.WorkersType, m.SubnetCIDR = types.StringValue("CLOUD"), types.StringValue("10.222.0.0/16")
		}},
		{name: "dedicated cluster accepts cloud_subnet_cidr and no autorepair", mutate: func(m *clusterModel) {
			m.WorkersType, m.EnableAutorepair = types.StringValue("DEDICATED"), types.BoolValue(false)
			m.CloudSubnetCIDR = types.StringValue("10.20.0.0/24")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := clusterPlan()
			tt.mutate(&config)
			resp := validateConfig(t, r, config)
			if tt.want == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

				return
			}
			require.True(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			assert.Equal(t, tt.want, resp.Diagnostics.Errors()[0].Summary())
		})
	}
}

func TestClusterStringValidators(t *testing.T) {
	var s resource.SchemaResponse
	(&clusterResource{}).Schema(context.Background(), resource.SchemaRequest{}, &s)
	for _, tt := range []struct {
		name  string
		field string
		value string
		want  string
	}{
		{name: "a 32-character name is accepted", field: "name", value: strings.Repeat("a", 32)},
		{name: "a 33-character name is rejected", field: "name", value: strings.Repeat("a", 33), want: "at most 32"},
		{name: "a name with a leading hyphen is rejected", field: "name", value: "-cluster", want: "not start with a hyphen"},
		{name: "a name with an underscore is rejected", field: "name", value: "my_cluster", want: "must contain Latin letters, digits, and hyphens"},
		{name: "a window start with a one-digit hour is rejected", field: "maintenance_window_start", value: "7:00:00", want: "must be in the hh:mm:ss form"},
		{name: "a window start at hour 24 is rejected", field: "maintenance_window_start", value: "24:00:00", want: "must be in the hh:mm:ss form"},
		{name: "a window start at minute 60 is rejected", field: "maintenance_window_start", value: "07:60:00", want: "must be in the hh:mm:ss form"},
		{name: "a window start at second 60 is rejected", field: "maintenance_window_start", value: "07:00:60", want: "must be in the hh:mm:ss form"},
		{name: "a window start in the hh:mm:ss form is accepted", field: "maintenance_window_start", value: "07:00:00"},
		{name: "the last window start of the day is accepted", field: "maintenance_window_start", value: "23:59:59"},
		{name: "a kube version without the patch is accepted", field: "kube_version", value: "1.31"},
		{name: "a kube version with the patch is accepted", field: "kube_version", value: "1.31.8"},
		{name: "a kube version without the minor is rejected", field: "kube_version", value: "1", want: "must be in the x.y or x.y.z form"},
		{name: "a kube version with a placeholder is rejected", field: "kube_version", value: "1.31.x", want: "must be in the x.y or x.y.z form"},
		{name: "a kube version with the v prefix is accepted", field: "kube_version", value: "v1.31.8"},
		{name: "a kube version with another prefix is rejected", field: "kube_version", value: "k1.31.8", want: "must be in the x.y or x.y.z form"},
		{name: "a lower-case cluster type is accepted", field: "cluster_type", value: "high_availability"},
		{name: "an unknown cluster type is rejected", field: "cluster_type", value: "zonal", want: "value must be one of"},
		{name: "a mixed-case CNI type is accepted", field: "cni_type", value: "Cilium"},
		{name: "an unknown CNI type is rejected", field: "cni_type", value: "flannel", want: "value must be one of"},
		{name: "an empty project ID is rejected", field: "project_id", value: "", want: "character count must be at least 1"},
		{name: "an empty network ID is rejected", field: "network_id", value: "", want: "must be a lowercase UUID"},
		{name: "an upper-case network ID is rejected", field: "network_id", value: strings.ToUpper(testClusterID), want: "must be a lowercase UUID"},
		{name: "a lower-case network ID is accepted", field: "network_id", value: testClusterID},
		{name: "an empty subnet ID is rejected", field: "subnet_id", value: "", want: "must be a lowercase UUID"},
		{name: "a subnet ID without dashes is rejected", field: "subnet_id", value: strings.ReplaceAll(testClusterID, "-", ""), want: "must be a lowercase UUID"},
		{name: "an empty cloud subnet CIDR is rejected", field: "cloud_subnet_cidr", value: "", want: "character count must be at least 1"},
		{name: "a /12 pods CIDR is accepted", field: "kube_pods_cidr", value: "10.16.0.0/12"},
		{name: "a /16 pods CIDR is accepted", field: "kube_pods_cidr", value: "10.10.0.0/16"},
		{name: "a /11 pods CIDR is rejected", field: "kube_pods_cidr", value: "10.32.0.0/11", want: "prefix length from /12 to /16"},
		{name: "a /17 pods CIDR is rejected", field: "kube_pods_cidr", value: "10.10.0.0/17", want: "prefix length from /12 to /16"},
		{name: "a pods CIDR with host bits is rejected", field: "kube_pods_cidr", value: "10.10.1.0/16", want: "network address"},
		{name: "an IPv6 pods CIDR is rejected", field: "kube_pods_cidr", value: "fd00::/16", want: "IPv4 network address"},
		{name: "a pods address without a prefix is rejected", field: "kube_pods_cidr", value: "10.10.0.0", want: "IPv4 network address"},
		{name: "a /24 service CIDR is accepted", field: "kube_service_cidr", value: "10.96.0.0/24"},
		{name: "a /25 service CIDR is rejected", field: "kube_service_cidr", value: "10.96.0.0/25", want: "prefix length from /12 to /24"},
		{name: "a /11 service CIDR is rejected", field: "kube_service_cidr", value: "10.96.0.0/11", want: "prefix length from /12 to /24"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := tfsdk.Config(clusterStateOf(t, &clusterResource{}, clusterPlan()))
			var resp validator.StringResponse
			for _, rule := range s.Schema.Attributes[tt.field].(schema.StringAttribute).Validators {
				rule.ValidateString(context.Background(), validator.StringRequest{
					Path: path.Root(tt.field), PathExpression: path.MatchRoot(tt.field),
					ConfigValue: types.StringValue(tt.value), Config: config,
				}, &resp)
			}
			if tt.want == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

				return
			}
			assertErrorContains(t, resp.Diagnostics, tt.want)
		})
	}
}

func TestClusterSubnetCIDRRules(t *testing.T) {
	r := &clusterResource{}
	var s resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &s)
	for _, tt := range []struct {
		name   string
		value  string
		mutate func(m *clusterModel)
		want   string
	}{
		{name: "a /16 node subnet is accepted", value: "10.222.0.0/16"},
		{name: "a /24 node subnet is accepted", value: "10.30.0.0/24"},
		{name: "a /15 node subnet is rejected", value: "10.222.0.0/15", want: "prefix length from /16 to /24"},
		{name: "a /25 node subnet is rejected", value: "10.30.0.0/25", want: "prefix length from /16 to /24"},
		{name: "a node subnet with network_id is rejected", value: "10.30.0.0/24", mutate: func(m *clusterModel) {
			m.NetworkID = types.StringValue(testClusterID)
		}, want: "network_id"},
		{name: "a node subnet with subnet_id is rejected", value: "10.30.0.0/24", mutate: func(m *clusterModel) {
			m.SubnetID = types.StringValue(testClusterID)
		}, want: "subnet_id"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			model := clusterPlan()
			model.NetworkID, model.SubnetID = types.StringNull(), types.StringNull()
			model.SubnetCIDR = types.StringValue(tt.value)
			if tt.mutate != nil {
				tt.mutate(&model)
			}
			config := tfsdk.Config(clusterStateOf(t, r, model))

			var resp validator.StringResponse
			for _, rule := range s.Schema.Attributes["subnet_cidr"].(schema.StringAttribute).Validators {
				rule.ValidateString(context.Background(), validator.StringRequest{
					Path: path.Root("subnet_cidr"), PathExpression: path.MatchRoot("subnet_cidr"),
					ConfigValue: model.SubnetCIDR, Config: config,
				}, &resp)
			}
			if tt.want == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

				return
			}
			assertErrorContains(t, resp.Diagnostics, tt.want)
		})
	}
}

func modifyPlan(t *testing.T, r *clusterResource, state, config, plan clusterModel) resource.ModifyPlanResponse {
	t.Helper()
	req := resource.ModifyPlanRequest{
		Config: tfsdk.Config(clusterStateOf(t, r, config)), Plan: tfsdk.Plan(clusterStateOf(t, r, plan)),
		State: clusterStateOf(t, r, state),
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(context.Background(), req, &resp)

	return resp
}

func TestClusterModifyPlanAcceptsASkippedMinorVersion(t *testing.T) {
	plan := clusterState()
	plan.KubeVersion = types.StringValue("1.34.1")

	resp := modifyPlan(t, &clusterResource{}, clusterState(), plan, plan)

	require.Empty(t, resp.Diagnostics)
	var got clusterModel
	require.False(t, resp.Plan.Get(context.Background(), &got).HasError())
	assert.Equal(t, types.StringValue("1.34.1"), got.KubeVersion)
}

func TestCompareKubeVersions(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{a: "1.31.10", b: "1.31.9", want: 1},
		{a: "1.31.9", b: "1.31.10", want: -1},
		{a: "1.31.9", b: "1.31.9", want: 0},
		{a: "1.31", b: "1.31.9", want: 0},
		{a: "1.31.9", b: "1.31", want: 0},
		{a: "1.10", b: "1.9.5", want: 1},
		{a: "1.9.5", b: "1.10", want: -1},
		{a: "1.31", b: "2.1", want: -1},
	} {
		t.Run(tt.a+" and "+tt.b, func(t *testing.T) {
			got, err := compareKubeVersions(tt.a, tt.b)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestClusterModifyPlanMinorKubeVersion(t *testing.T) {
	for _, tt := range []struct {
		name   string
		state  string
		config string
		want   string
	}{
		{name: "the minor version of the state changes nothing", state: "1.31.8", config: "1.31", want: "1.31.8"},
		{name: "a lower minor version changes nothing", state: "1.32.3", config: "1.31", want: "1.32.3"},
		{name: "a lower minor version against a minor state changes nothing", state: "1.32", config: "1.31", want: "1.32"},
		{name: "a higher minor version is planned", state: "1.31", config: "1.32", want: "1.32"},
		{name: "a patch version against a minor state is planned", state: "1.31", config: "1.31.8", want: "1.31.8"},
		{name: "the state version with the v prefix changes nothing", state: "1.31.8", config: "v1.31.8", want: "1.31.8"},
		{name: "the state version without the v prefix changes nothing", state: "v1.31.8", config: "1.31.8", want: "v1.31.8"},
		{name: "the minor of the state version with the v prefix changes nothing", state: "1.31.8", config: "v1.31", want: "1.31.8"},
		{name: "a higher version with the v prefix is planned", state: "1.31.8", config: "v1.32", want: "v1.32"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan := withKubeVersion(clusterState(), tt.config)

			resp := modifyPlan(t, &clusterResource{}, withKubeVersion(clusterState(), tt.state), plan, plan)

			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			var got clusterModel
			require.False(t, resp.Plan.Get(context.Background(), &got).HasError())
			assert.Equal(t, types.StringValue(tt.want), got.KubeVersion)
		})
	}
}

func TestClusterModifyPlanState(t *testing.T) {
	r := &clusterResource{}
	for _, tt := range []struct {
		name   string
		mutate func(m *clusterModel)
		check  func(t *testing.T, plan clusterModel)
	}{
		{name: "a lower kube_version keeps the state version", mutate: func(m *clusterModel) {
			m.KubeVersion = types.StringValue("1.31.5")
		}, check: func(t *testing.T, plan clusterModel) {
			assert.Equal(t, types.StringValue("1.31.8"), plan.KubeVersion)
		}},
		{name: "plan equal to state keeps the known values", mutate: func(_ *clusterModel) {}, check: func(t *testing.T, plan clusterModel) {
			assert.Equal(t, types.StringValue("ACTIVE"), plan.Status)
			assert.Equal(t, types.StringValue("08:00:00"), plan.MaintenanceWindowEnd)
		}},
		{name: "a change sets the status unknown", mutate: func(m *clusterModel) {
			m.EnableAutorepair = types.BoolValue(false)
		}, check: func(t *testing.T, plan clusterModel) {
			assert.True(t, plan.Status.IsUnknown())
			assert.Equal(t, types.StringValue("08:00:00"), plan.MaintenanceWindowEnd)
		}},
		{name: "a kube_version change keeps the window end", mutate: func(m *clusterModel) {
			m.KubeVersion = types.StringValue(testKubeVersionUp)
		}, check: func(t *testing.T, plan clusterModel) {
			assert.Equal(t, types.StringValue("08:00:00"), plan.MaintenanceWindowEnd)
		}},
		{name: "a window start change sets the window end unknown", mutate: func(m *clusterModel) {
			m.MaintenanceWindowStart = types.StringValue("07:00:00")
		}, check: func(t *testing.T, plan clusterModel) {
			assert.True(t, plan.MaintenanceWindowEnd.IsUnknown())
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			plan := clusterState()
			tt.mutate(&plan)
			resp := modifyPlan(t, r, clusterState(), plan, plan)
			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			var got clusterModel
			require.False(t, resp.Plan.Get(context.Background(), &got).HasError())
			tt.check(t, got)
		})
	}
}

func TestClusterModifyPlanKubernetesOptions(t *testing.T) {
	omitted := types.ObjectNull(kubeOptionsAttrTypes)
	unknown := types.ObjectUnknown(kubeOptionsAttrTypes)
	kept := clusterState().KubernetesOptions
	configured := kubeOptionsObject(nil)
	for _, tt := range []struct {
		name        string
		kubeVersion types.String
		config      types.Object
		plan        types.Object
		want        types.Object
	}{
		{name: "omitted options on a minor change are unknown", kubeVersion: types.StringValue(testKubeVersionUp), config: omitted, plan: kept, want: unknown},
		{name: "omitted options with an unknown kube_version are unknown", kubeVersion: types.StringUnknown(), config: omitted, plan: kept, want: unknown},
		{name: "omitted options on a patch change keep the state value", kubeVersion: types.StringValue("1.31.9"), config: omitted, plan: kept, want: kept},
		{name: "omitted options on a lower minor keep the state value", kubeVersion: types.StringValue("1.30.9"), config: omitted, plan: kept, want: kept},
		{name: "configured options on a minor change keep the configured value", kubeVersion: types.StringValue(testKubeVersionUp), config: configured, plan: configured, want: configured},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config, plan := clusterState(), clusterState()
			config.KubeVersion, plan.KubeVersion = tt.kubeVersion, tt.kubeVersion
			config.KubernetesOptions, plan.KubernetesOptions = tt.config, tt.plan

			resp := modifyPlan(t, &clusterResource{}, clusterState(), config, plan)

			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			var got clusterModel
			require.False(t, resp.Plan.Get(context.Background(), &got).HasError())
			assert.Equal(t, tt.want, got.KubernetesOptions)
		})
	}
}

func TestClusterKeepStateModifiers(t *testing.T) {
	for _, tt := range []struct {
		name     string
		modify   planmodifier.String
		stateV   types.String
		configV  types.String
		plan     types.String
		expected types.String
	}{
		{name: "a case-only name change keeps the state name", modify: nameCase, stateV: types.StringValue("test-cluster"), configV: types.StringNull(), plan: types.StringValue("Test-Cluster"), expected: types.StringValue("test-cluster")},
		{name: "a case-only name change against another name is not rewritten", modify: nameCase, stateV: types.StringValue("test-cluster"), configV: types.StringNull(), plan: types.StringValue("other-cluster"), expected: types.StringValue("other-cluster")},
		{name: "a case-only cluster type change keeps the state value", modify: enumCase, stateV: types.StringValue("BASIC"), configV: types.StringValue("basic"), plan: types.StringValue("basic"), expected: types.StringValue("BASIC")},
		{name: "another cluster type is not rewritten", modify: enumCase, stateV: types.StringValue("BASIC"), configV: types.StringValue("high_availability"), plan: types.StringValue("high_availability"), expected: types.StringValue("high_availability")},
		{name: "a dash-only project change keeps the state project", modify: sameProjectID, stateV: types.StringValue("a07abc12310546f1b9291ab301a7d75b"), configV: types.StringValue("a07abc12-3105-46f1-b929-1ab301a7d75b"), plan: types.StringValue("a07abc12-3105-46f1-b929-1ab301a7d75b"), expected: types.StringValue("a07abc12310546f1b9291ab301a7d75b")},
		{name: "another project is not rewritten", modify: sameProjectID, stateV: types.StringValue("a07abc12310546f1b9291ab301a7d75b"), configV: types.StringValue("c07abc12310546f1b9291ab301a7d75b"), plan: types.StringValue("c07abc12310546f1b9291ab301a7d75b"), expected: types.StringValue("c07abc12310546f1b9291ab301a7d75b")},
		{name: "a null state project keeps the plan", modify: sameProjectID, stateV: types.StringNull(), configV: types.StringValue("x"), plan: types.StringValue("x"), expected: types.StringValue("x")},
		{name: "whitespace-only ca_certs keeps the state value", modify: trimmedStringKeep, stateV: types.StringValue("cert-1"), configV: types.StringValue("cert-1\n"), plan: types.StringValue("cert-1\n"), expected: types.StringValue("cert-1")},
		{name: "another ca_certs value is not rewritten", modify: trimmedStringKeep, stateV: types.StringValue("cert-1"), configV: types.StringValue("cert-2"), plan: types.StringValue("cert-2"), expected: types.StringValue("cert-2")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := planmodifier.StringResponse{PlanValue: tt.plan}
			tt.modify.PlanModifyString(context.Background(), planmodifier.StringRequest{
				StateValue: tt.stateV, ConfigValue: tt.configV, PlanValue: tt.plan,
			}, &resp)
			assert.Equal(t, tt.expected, resp.PlanValue)
		})
	}
}

func TestClusterTypeCaseOnlyChangeKeepsTheCluster(t *testing.T) {
	ctx := context.Background()
	var cluster resource.SchemaResponse
	(&clusterResource{}).Schema(ctx, resource.SchemaRequest{}, &cluster)
	state := tfsdk.State{Raw: tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})}
	plan := tfsdk.Plan{Raw: tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})}

	for _, tt := range []struct {
		name, field, stateV, configV string
		replace                      bool
	}{
		{name: "a lower-case cluster type keeps the imported cluster", field: "cluster_type", stateV: "HIGH_AVAILABILITY", configV: "high_availability"},
		{name: "a lower-case CNI type keeps the imported cluster", field: "cni_type", stateV: "CALICO", configV: "calico"},
		{name: "another CNI type replaces the cluster", field: "cni_type", stateV: "CALICO", configV: "cilium", replace: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resp := planmodifier.StringResponse{PlanValue: types.StringValue(tt.configV)}
			for _, m := range cluster.Schema.Attributes[tt.field].(schema.StringAttribute).PlanModifiers {
				m.PlanModifyString(ctx, planmodifier.StringRequest{
					State: state, StateValue: types.StringValue(tt.stateV), Plan: plan,
					PlanValue: resp.PlanValue, ConfigValue: types.StringValue(tt.configV),
				}, &resp)
			}
			assert.Equal(t, tt.replace, resp.RequiresReplace)
		})
	}
}

func TestClusterOIDCModifierRules(t *testing.T) {
	r := &clusterResource{}
	oidcOf := func(enabled types.Bool, claim types.String) types.Object {
		return oidcObjectOf(map[string]attr.Value{"enabled": enabled, "username_claim": claim})
	}
	reqAt := func(t *testing.T, r *clusterResource, config, state clusterModel, field string) planmodifier.StringRequest {
		t.Helper()

		return planmodifier.StringRequest{
			Config:      tfsdk.Config(clusterStateOf(t, r, config)),
			State:       clusterStateOf(t, r, state),
			ConfigValue: types.StringNull(),
			StateValue:  types.StringValue("https://issuer.example.com"),
			Path:        path.Root("kubernetes_options").AtName("oidc").AtName(field),
		}
	}
	t.Run("an OIDC parameter set while OIDC is disabled fails the plan", func(t *testing.T) {
		config := clusterPlan()
		config.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{
			"oidc": oidcObjectOf(map[string]attr.Value{"provider_name": types.StringValue("keycloak")}),
		})
		req := reqAt(t, r, config, clusterState(), "provider_name")
		req.ConfigValue = types.StringValue("keycloak")
		req.StateValue = types.StringNull()
		resp := planmodifier.StringResponse{PlanValue: req.ConfigValue}
		oidcPlanModifier{}.PlanModifyString(context.Background(), req, &resp)
		require.True(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, "OIDC parameter set while OIDC is disabled", resp.Diagnostics.Errors()[0].Summary())
	})
	t.Run("an empty claim while enabled fails the plan", func(t *testing.T) {
		config := clusterPlan()
		config.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": oidcOf(types.BoolValue(true), types.StringValue(""))})
		req := reqAt(t, r, config, clusterState(), "username_claim")
		req.ConfigValue = types.StringValue("")
		req.StateValue = types.StringNull()
		resp := planmodifier.StringResponse{PlanValue: types.StringValue("")}
		oidcPlanModifier{enabledDefault: "sub"}.PlanModifyString(context.Background(), req, &resp)
		require.True(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, "Empty OIDC claim while OIDC is enabled", resp.Diagnostics.Errors()[0].Summary())
		assert.Contains(t, resp.Diagnostics.Errors()[0].Detail(), "username_claim cannot be empty while OIDC is enabled: omit it to get")
	})
	t.Run("a null claim while enabled plans the OIDC default", func(t *testing.T) {
		config := clusterPlan()
		config.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": oidcOf(types.BoolValue(true), types.StringNull())})
		state := clusterState()
		state.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": enabledOIDCObject()})
		req := reqAt(t, r, config, state, "username_claim")
		req.ConfigValue = types.StringNull()
		req.StateValue = types.StringNull()
		resp := planmodifier.StringResponse{PlanValue: types.StringUnknown()}
		oidcPlanModifier{enabledDefault: "sub"}.PlanModifyString(context.Background(), req, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, types.StringValue("sub"), resp.PlanValue)
	})
	t.Run("null enabled with an enabled state keeps the plan parameter", func(t *testing.T) {
		config := clusterPlan()
		config.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": oidcOf(types.BoolNull(), types.StringValue("https://issuer.example.com"))})
		state := clusterState()
		state.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": enabledOIDCObject()})
		req := reqAt(t, r, config, state, "issuer_url")
		req.ConfigValue = types.StringValue("https://issuer.example.com")
		resp := planmodifier.StringResponse{PlanValue: req.ConfigValue}
		oidcPlanModifier{}.PlanModifyString(context.Background(), req, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, types.StringValue("https://issuer.example.com"), resp.PlanValue)
	})
	t.Run("null enabled on create plans an empty parameter", func(t *testing.T) {
		config := clusterPlan()
		config.KubernetesOptions = kubeOptionsObject(map[string]attr.Value{"oidc": oidcOf(types.BoolNull(), types.StringNull())})
		req := reqAt(t, r, config, clusterState(), "issuer_url")
		req.State = emptyState(t, r)
		req.ConfigValue = types.StringNull()
		req.StateValue = types.StringNull()
		resp := planmodifier.StringResponse{PlanValue: types.StringUnknown()}
		oidcPlanModifier{}.PlanModifyString(context.Background(), req, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, types.StringValue(""), resp.PlanValue)
	})
}
