package mks

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (r *nodegroupResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config nodegroupModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The API needs a count to create the node group, and the autoscaler starts from autoscale_min_nodes.
	if config.NodesCount.IsNull() && !config.EnableAutoscale.IsUnknown() && !config.EnableAutoscale.ValueBool() {
		detail := "Set nodes_count, or enable autoscaling with enable_autoscale = true."
		if !config.DedicatedNodegroupConfig.IsNull() {
			detail = "Set nodes_count."
		}
		resp.Diagnostics.AddAttributeError(path.Root("nodes_count"), "Missing node count", detail)
	}
	if config.EnableAutoscale.ValueBool() && (config.AutoscaleMinNodes.IsNull() || config.AutoscaleMaxNodes.IsNull()) {
		resp.Diagnostics.AddAttributeError(path.Root("enable_autoscale"), "Missing autoscaling limits",
			"enable_autoscale = true requires both autoscale_min_nodes and autoscale_max_nodes.")
	}
	validateDedicatedInputs(config, &resp.Diagnostics)
}

// validateDedicatedInputs rejects the inputs the API silently turns off for a dedicated node group.
func validateDedicatedInputs(config nodegroupModel, diags *diag.Diagnostics) {
	dedicated := config.DedicatedNodegroupConfig
	if !dedicated.IsNull() && !dedicated.IsUnknown() {
		minSet := !config.AutoscaleMinNodes.IsNull() && !config.AutoscaleMinNodes.IsUnknown()
		maxSet := !config.AutoscaleMaxNodes.IsNull() && !config.AutoscaleMaxNodes.IsUnknown()
		if config.EnableAutoscale.ValueBool() || minSet || maxSet {
			diags.AddAttributeError(path.Root("enable_autoscale"), "Autoscaling with a dedicated node group",
				"Dedicated node groups do not support autoscaling: remove enable_autoscale, autoscale_min_nodes and autoscale_max_nodes.")
		}
		if config.Preemptible.ValueBool() {
			diags.AddAttributeError(path.Root("preemptible"), "Preemptible dedicated node group",
				"Dedicated node groups cannot be preemptible: remove preemptible.")
		}
	}
}

func (r *nodegroupResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}

	var config nodegroupModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Terraform validates the config with root module variables unknown, so the checks that need them run here too.
	validateDedicatedInputs(config, &resp.Diagnostics)
	if !config.CloudNodegroupConfig.IsNull() && !config.CloudNodegroupConfig.IsUnknown() &&
		!config.Pool.IsUnknown() && !config.Segment.IsUnknown() {
		pool, segment := config.Pool.ValueString(), config.Segment.ValueString()
		if !strings.HasPrefix(segment, pool) || len(segment) == len(pool) || !unicode.IsLetter(rune(segment[len(pool)])) {
			resp.Diagnostics.AddAttributeError(path.Root("segment"), "Segment not in pool",
				fmt.Sprintf("segment %q is not in pool %q: want a segment of the pool, for example, %sa.", segment, pool, pool))
		}
	}
	if req.State.Raw.IsNull() {
		return
	}

	var state, plan nodegroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The autoscaler owns the node count.
	if plan.EnableAutoscale.ValueBool() && !plan.NodesCount.Equal(state.NodesCount) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("nodes_count"), state.NodesCount)...)
	}

	// An update changes the status and can change the nodes while it runs.
	if !resp.Plan.Raw.Equal(req.State.Raw) {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), types.StringUnknown())...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("nodes"), types.ListUnknown(types.ObjectType{AttrTypes: nodegroupNodeAttrTypes}))...)
	}
}
