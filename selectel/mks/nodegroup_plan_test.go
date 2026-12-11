package mks

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func nodegroupConfig() nodegroupModel {
	m := nodegroupPlan()
	m.ProjectID = types.StringNull()
	m.UserData = types.StringNull()
	m.InstallNvidiaDevicePlugin = types.BoolNull()
	m.Cidr = types.StringNull()
	m.NodegroupType = types.StringNull()
	m.Status = types.StringNull()
	m.Nodes = types.ListNull(types.ObjectType{AttrTypes: nodegroupNodeAttrTypes})
	m.ID = types.StringNull()

	return m
}

func TestNodegroupValidateConfigRules(t *testing.T) {
	r := &nodegroupResource{}
	for _, tt := range []struct {
		name   string
		mutate func(m *nodegroupModel)
		want   string
	}{
		{name: "nodes_count is required without autoscaling", mutate: func(m *nodegroupModel) {
			m.NodesCount = types.Int64Null()
		}, want: "Missing node count"},
		{name: "autoscaling needs no nodes_count", mutate: func(m *nodegroupModel) {
			m.NodesCount, m.EnableAutoscale = types.Int64Null(), types.BoolValue(true)
			m.AutoscaleMinNodes, m.AutoscaleMaxNodes = types.Int64Value(1), types.Int64Value(3)
		}},
		{name: "autoscaling needs both limits", mutate: func(m *nodegroupModel) {
			m.EnableAutoscale, m.AutoscaleMinNodes = types.BoolValue(true), types.Int64Value(1)
		}, want: "Missing autoscaling limits"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := nodegroupConfig()
			tt.mutate(&config)
			resp := resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{
				Config: tfsdk.Config(nodegroupStateOf(t, r, config)),
			}, &resp)
			if tt.want == "" {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

				return
			}
			require.True(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			assert.Equal(t, tt.want, resp.Diagnostics.Errors()[0].Summary())
		})
	}
}

func TestNodegroupModifyPlanSegmentInPool(t *testing.T) {
	r := &nodegroupResource{}
	for _, tt := range []struct {
		name      string
		pool      types.String
		segment   types.String
		dedicated bool
		want      diag.Diagnostics
	}{
		{name: "ru-7a is in ru-7", pool: types.StringValue("ru-7"), segment: types.StringValue("ru-7a")},
		{name: "ru-10a-infer is in ru-10", pool: types.StringValue("ru-10"), segment: types.StringValue("ru-10a-infer")},
		{name: "ru-3a is not in ru-7", pool: types.StringValue("ru-7"), segment: types.StringValue("ru-3a"), want: diag.Diagnostics{
			diag.NewAttributeErrorDiagnostic(path.Root("segment"), "Segment not in pool",
				`segment "ru-3a" is not in pool "ru-7": want a segment of the pool, for example, ru-7a.`),
		}},
		{name: "ru-10a is not in ru-1", pool: types.StringValue("ru-1"), segment: types.StringValue("ru-10a"), want: diag.Diagnostics{
			diag.NewAttributeErrorDiagnostic(path.Root("segment"), "Segment not in pool",
				`segment "ru-10a" is not in pool "ru-1": want a segment of the pool, for example, ru-1a.`),
		}},
		{name: "a bare pool is not a segment", pool: types.StringValue("ru-1"), segment: types.StringValue("ru-1"), want: diag.Diagnostics{
			diag.NewAttributeErrorDiagnostic(path.Root("segment"), "Segment not in pool",
				`segment "ru-1" is not in pool "ru-1": want a segment of the pool, for example, ru-1a.`),
		}},
		{name: "unknown segment", pool: types.StringValue("ru-7"), segment: types.StringUnknown()},
		{name: "a dedicated segment is not checked against the pool", pool: types.StringValue("ru-7"), segment: types.StringValue("MSK-1"), dedicated: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := nodegroupConfig()
			config.Pool, config.Segment = tt.pool, tt.segment
			if tt.dedicated {
				config.CloudNodegroupConfig = types.ObjectNull(nodegroupCloudConfigAttrTypes)
				config.DedicatedNodegroupConfig = dedicatedConfigObject(nil)
			}
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config(nodegroupStateOf(t, r, config)), Plan: tfsdk.Plan(nodegroupStateOf(t, r, config)),
				State: emptyNodegroupState(t, r),
			}
			resp := resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, &resp)
			assert.Equal(t, tt.want, resp.Diagnostics)
		})
	}
}

func TestNodegroupModifyPlan(t *testing.T) {
	r := &nodegroupResource{}
	for _, tt := range []struct {
		name   string
		state  func(m *nodegroupModel)
		mutate func(m *nodegroupModel)
		check  func(t *testing.T, plan nodegroupModel)
	}{
		{
			name: "an unchanged node group keeps the status and the nodes", mutate: func(_ *nodegroupModel) {},
			check: func(t *testing.T, plan nodegroupModel) {
				assert.Equal(t, types.StringValue("ACTIVE"), plan.Status)
				assert.Equal(t, nodesList("nodegroup-1", 2), plan.Nodes)
			},
		},
		{name: "a change sets the status and the nodes unknown", mutate: func(m *nodegroupModel) {
			m.Labels = labelsMap(map[string]string{"role": "db"})
		}, check: func(t *testing.T, plan nodegroupModel) {
			assert.True(t, plan.Status.IsUnknown())
			assert.True(t, plan.Nodes.IsUnknown())
		}},
		{name: "a count change without autoscaling stays", mutate: func(m *nodegroupModel) {
			m.NodesCount = types.Int64Value(3)
		}, check: func(t *testing.T, plan nodegroupModel) {
			assert.Equal(t, types.Int64Value(3), plan.NodesCount)
		}},
		{name: "a count change under autoscaling is no change", state: func(m *nodegroupModel) {
			m.EnableAutoscale, m.AutoscaleMinNodes, m.AutoscaleMaxNodes = types.BoolValue(true), types.Int64Value(1), types.Int64Value(4)
		}, mutate: func(m *nodegroupModel) {
			m.NodesCount = types.Int64Value(3)
		}, check: func(t *testing.T, plan nodegroupModel) {
			assert.Equal(t, types.Int64Value(2), plan.NodesCount)
			assert.Equal(t, types.StringValue("ACTIVE"), plan.Status)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := nodegroupState()
			if tt.state != nil {
				tt.state(&state)
			}
			plan := state
			tt.mutate(&plan)
			req := resource.ModifyPlanRequest{
				Config: tfsdk.Config(nodegroupStateOf(t, r, plan)), Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan)),
				State: nodegroupStateOf(t, r, state),
			}
			resp := resource.ModifyPlanResponse{Plan: req.Plan}
			r.ModifyPlan(context.Background(), req, &resp)
			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			var got nodegroupModel
			require.False(t, resp.Plan.Get(context.Background(), &got).HasError())
			tt.check(t, got)
		})
	}
}

func TestNodegroupFlavorRules(t *testing.T) {
	r := &nodegroupResource{}
	var s resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &s)
	cloud := s.Schema.Attributes["cloud_nodegroup_config"].(schema.SingleNestedAttribute).Attributes
	for _, tt := range []struct {
		name   string
		config map[string]attr.Value
		want   string
	}{
		{name: "a flavor alone is accepted", config: map[string]attr.Value{}},
		{name: "cpus and ram_mb alone are accepted", config: map[string]attr.Value{
			"flavor_id": types.StringNull(), "cpus": types.Int64Value(2), "ram_mb": types.Int64Value(4096),
		}},
		{name: "a flavor with cpus is rejected", config: map[string]attr.Value{
			"cpus": types.Int64Value(2), "ram_mb": types.Int64Value(4096),
		}, want: "cloud_nodegroup_config.flavor_id"},
		{name: "neither a flavor nor cpus is rejected", config: map[string]attr.Value{
			"flavor_id": types.StringNull(),
		}, want: "cloud_nodegroup_config.cpus"},
		{name: "cpus without ram_mb is rejected", config: map[string]attr.Value{
			"flavor_id": types.StringNull(), "cpus": types.Int64Value(2),
		}, want: "cloud_nodegroup_config.ram_mb"},
		{name: "ram_mb without cpus is rejected", config: map[string]attr.Value{
			"ram_mb": types.Int64Value(4096),
		}, want: "cloud_nodegroup_config.cpus"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			model := nodegroupConfig()
			model.CloudNodegroupConfig = cloudConfigObject(tt.config)
			config := tfsdk.Config(nodegroupStateOf(t, r, model))
			var cfg nodegroupCloudConfigModel
			require.False(t, model.CloudNodegroupConfig.As(context.Background(), &cfg, basetypes.ObjectAsOptions{}).HasError())

			var diags diag.Diagnostics
			at := func(name string) (path.Path, path.Expression) {
				return path.Root("cloud_nodegroup_config").AtName(name), path.MatchRoot("cloud_nodegroup_config").AtName(name)
			}
			for _, rule := range cloud["flavor_id"].(schema.StringAttribute).Validators {
				p, e := at("flavor_id")
				var resp validator.StringResponse
				rule.ValidateString(context.Background(), validator.StringRequest{Path: p, PathExpression: e, ConfigValue: cfg.FlavorID, Config: config}, &resp)
				diags.Append(resp.Diagnostics...)
			}
			for name, value := range map[string]types.Int64{"cpus": cfg.CPUs, "ram_mb": cfg.RAMMB} {
				for _, rule := range cloud[name].(schema.Int64Attribute).Validators {
					p, e := at(name)
					var resp validator.Int64Response
					rule.ValidateInt64(context.Background(), validator.Int64Request{Path: p, PathExpression: e, ConfigValue: value, Config: config}, &resp)
					diags.Append(resp.Diagnostics...)
				}
			}
			if tt.want == "" {
				assert.False(t, diags.HasError(), "%v", diags)

				return
			}
			assertErrorContains(t, diags, tt.want)
		})
	}
}

func TestNodegroupValidateConfigDedicated(t *testing.T) {
	r := &nodegroupResource{}
	autoscaling := diag.NewAttributeErrorDiagnostic(path.Root("enable_autoscale"), "Autoscaling with a dedicated node group",
		"Dedicated node groups do not support autoscaling: remove enable_autoscale, autoscale_min_nodes and autoscale_max_nodes.")
	for _, tt := range []struct {
		name   string
		mutate func(m *nodegroupModel)
		want   diag.Diagnostic
	}{
		{name: "enable_autoscale is rejected", mutate: func(m *nodegroupModel) {
			m.EnableAutoscale = types.BoolValue(true)
		}, want: autoscaling},
		{name: "autoscale_min_nodes is rejected", mutate: func(m *nodegroupModel) {
			m.AutoscaleMinNodes = types.Int64Value(1)
		}, want: autoscaling},
		{name: "autoscale_max_nodes is rejected", mutate: func(m *nodegroupModel) {
			m.AutoscaleMaxNodes = types.Int64Value(3)
		}, want: autoscaling},
		{name: "unknown autoscale limits are accepted", mutate: func(m *nodegroupModel) {
			m.AutoscaleMinNodes, m.AutoscaleMaxNodes = types.Int64Unknown(), types.Int64Unknown()
		}},
		{name: "nodes_count is required without an autoscaling hint", mutate: func(m *nodegroupModel) {
			m.NodesCount = types.Int64Null()
		}, want: diag.NewAttributeErrorDiagnostic(path.Root("nodes_count"), "Missing node count", "Set nodes_count.")},
		{name: "preemptible is rejected", mutate: func(m *nodegroupModel) {
			m.Preemptible = types.BoolValue(true)
		}, want: diag.NewAttributeErrorDiagnostic(path.Root("preemptible"), "Preemptible dedicated node group",
			"Dedicated node groups cannot be preemptible: remove preemptible.")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config := nodegroupConfig()
			config.Segment = types.StringValue("MSK-1")
			config.CloudNodegroupConfig = types.ObjectNull(nodegroupCloudConfigAttrTypes)
			config.DedicatedNodegroupConfig = dedicatedConfigObject(nil)
			tt.mutate(&config)
			resp := resource.ValidateConfigResponse{}
			r.ValidateConfig(context.Background(), resource.ValidateConfigRequest{
				Config: tfsdk.Config(nodegroupStateOf(t, r, config)),
			}, &resp)
			if tt.want == nil {
				assert.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)

				return
			}
			assert.Contains(t, resp.Diagnostics, tt.want)
		})
	}
}

func TestNodegroupConfigBlockRules(t *testing.T) {
	r := &nodegroupResource{}
	var s resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &s)
	dedicated := dedicatedConfigObject(nil)
	for _, tt := range []struct {
		name      string
		cloud     types.Object
		dedicated types.Object
		cidr      types.String
		want      string
	}{
		{name: "a cloud block alone is accepted", cloud: cloudConfigObject(nil), dedicated: types.ObjectNull(nodegroupDedicatedConfigAttrTypes)},
		{
			name: "a dedicated block with cidr is accepted", cloud: types.ObjectNull(nodegroupCloudConfigAttrTypes), dedicated: dedicated,
			cidr: types.StringValue("10.2.0.0/24"),
		},
		{
			name: "an empty cidr is rejected", cloud: types.ObjectNull(nodegroupCloudConfigAttrTypes), dedicated: dedicated,
			cidr: types.StringValue(""), want: "character count must be at least 1",
		},
		{name: "both blocks are rejected", cloud: cloudConfigObject(nil), dedicated: dedicated, want: "2 attributes specified"},
		{
			name: "neither block is rejected", cloud: types.ObjectNull(nodegroupCloudConfigAttrTypes),
			dedicated: types.ObjectNull(nodegroupDedicatedConfigAttrTypes), want: "No attribute specified",
		},
		{
			name: "cidr with the cloud block is rejected", cloud: cloudConfigObject(nil), dedicated: types.ObjectNull(nodegroupDedicatedConfigAttrTypes),
			cidr: types.StringValue("10.2.0.0/24"), want: `Attribute "dedicated_nodegroup_config" must be specified when "cidr" is specified`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			model := nodegroupConfig()
			model.CloudNodegroupConfig, model.DedicatedNodegroupConfig = tt.cloud, tt.dedicated
			if !tt.cidr.IsNull() {
				model.Cidr = tt.cidr
			}
			config := tfsdk.Config(nodegroupStateOf(t, r, model))

			var diags diag.Diagnostics
			for name, value := range map[string]types.Object{"cloud_nodegroup_config": tt.cloud, "dedicated_nodegroup_config": tt.dedicated} {
				for _, rule := range s.Schema.Attributes[name].(schema.SingleNestedAttribute).Validators {
					var resp validator.ObjectResponse
					rule.ValidateObject(context.Background(), validator.ObjectRequest{
						Path: path.Root(name), PathExpression: path.MatchRoot(name), ConfigValue: value, Config: config,
					}, &resp)
					diags.Append(resp.Diagnostics...)
				}
			}
			for _, rule := range s.Schema.Attributes["cidr"].(schema.StringAttribute).Validators {
				var resp validator.StringResponse
				rule.ValidateString(context.Background(), validator.StringRequest{
					Path: path.Root("cidr"), PathExpression: path.MatchRoot("cidr"), ConfigValue: model.Cidr, Config: config,
				}, &resp)
				diags.Append(resp.Diagnostics...)
			}
			if tt.want == "" {
				assert.False(t, diags.HasError(), "%v", diags)

				return
			}
			assertErrorContains(t, diags, tt.want)
		})
	}
}

func TestNodegroupTimeoutsDocumentDedicatedDefaults(t *testing.T) {
	var s resource.SchemaResponse
	(&nodegroupResource{}).Schema(context.Background(), resource.SchemaRequest{}, &s)
	block := s.Schema.Blocks["timeouts"].(schema.SingleNestedBlock)
	for _, name := range []string{"create", "update"} {
		assert.Contains(t, block.Attributes[name].GetMarkdownDescription(),
			"If omitted, the timeout is `1h`. For a dedicated node group, it is `2h40m`.", name)
	}
	assert.NotContains(t, block.Attributes["delete"].GetMarkdownDescription(), "dedicated")
}

func TestNodegroupModifyPlanRejectsResolvedDedicatedInputs(t *testing.T) {
	r := &nodegroupResource{}
	config := nodegroupConfig()
	config.Segment = types.StringValue("MSK-1")
	config.CloudNodegroupConfig = types.ObjectNull(nodegroupCloudConfigAttrTypes)
	config.DedicatedNodegroupConfig = dedicatedConfigObject(nil)
	config.Preemptible = types.BoolValue(true)
	req := resource.ModifyPlanRequest{
		Config: tfsdk.Config(nodegroupStateOf(t, r, config)), Plan: tfsdk.Plan(nodegroupStateOf(t, r, config)),
		State: emptyNodegroupState(t, r),
	}
	resp := resource.ModifyPlanResponse{Plan: req.Plan}
	r.ModifyPlan(context.Background(), req, &resp)
	assert.Contains(t, resp.Diagnostics, diag.NewAttributeErrorDiagnostic(path.Root("preemptible"), "Preemptible dedicated node group",
		"Dedicated node groups cannot be preemptible: remove preemptible."))
}
