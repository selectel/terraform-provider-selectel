package mks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/identityschema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/mks-go/v2/pkg/mksclient"
	"github.com/selectel/mks-go/v2/pkg/nodegroup"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/mutexkv"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const objectNodegroup = "nodegroup"

var nodegroupTimeouts = schemadoc.Timeouts{
	Create: 60 * time.Minute,
	Update: 60 * time.Minute,
	Delete: 60 * time.Minute,
}

const dedicatedNodegroupTimeout = 160 * time.Minute

// nodegroupLocks serialises the node group creates of one cluster, so the list
// before and after a create tells this provider's node groups apart.
var nodegroupLocks = mutexkv.NewMutexKV()

var (
	_ resource.ResourceWithConfigure      = &nodegroupResource{}
	_ resource.ResourceWithIdentity       = &nodegroupResource{}
	_ resource.ResourceWithImportState    = &nodegroupResource{}
	_ resource.ResourceWithModifyPlan     = &nodegroupResource{}
	_ resource.ResourceWithMoveState      = &nodegroupResource{}
	_ resource.ResourceWithValidateConfig = &nodegroupResource{}
)

type nodegroupResource struct {
	connection
	pollInterval time.Duration
}

func NewNodegroupResource() resource.Resource {
	return &nodegroupResource{pollInterval: 10 * time.Second}
}

func (r *nodegroupResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_mks_nodegroup_v2"
}

func (r *nodegroupResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	resp.Diagnostics.Append(r.configure(req.ProviderData)...)
}

func (r *nodegroupResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan nodegroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	dedicated := !plan.DedicatedNodegroupConfig.IsNull()
	defaultTimeouts := nodegroupTimeouts
	if dedicated {
		defaultTimeouts.Create = dedicatedNodegroupTimeout
	}
	timeout, diags := plan.Timeouts.Create(ctx, defaultTimeouts.Create)
	resp.Diagnostics.Append(diags...)
	client, projectID, diags := r.client(ctx, plan.ProjectID, plan.Pool.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	opts, diags := expandNodegroupCreateOpts(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ProjectID = types.StringValue(projectID)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	clusterID := plan.ClusterID.ValueString()
	nodegroupLocks.Lock(clusterID)
	if ctx.Err() != nil {
		nodegroupLocks.Unlock(clusterID)
		resp.Diagnostics.AddError("Error creating node group",
			fmt.Sprintf("the create of a node group of cluster %s timed out while waiting for other node groups of the cluster to finish", clusterID))

		return
	}
	var err error
	if dedicated {
		// A dedicated create holds the lock until it is ACTIVE: the API creates one only while the other node groups are ACTIVE.
		defer nodegroupLocks.Unlock(clusterID)
		err = waitNodegroupsSettled(ctx, client, clusterID, r.pollInterval)
	}
	var before []mksclient.NodegroupListItem
	if err == nil {
		before, err = nodegroup.List(ctx, client, clusterID)
	}
	if err == nil {
		err = nodegroup.Create(ctx, client, clusterID, []mksclient.NodegroupCreateStruct{opts})
	}
	var after []mksclient.NodegroupListItem
	if err == nil {
		after, err = nodegroup.List(ctx, client, clusterID)
		if err != nil {
			err = fmt.Errorf("the node group was created, but listing the node groups of cluster %s failed, so its ID is unknown: "+
				"import it as <cluster_id>/<nodegroup_id>: %w", clusterID, err)
		}
	}
	if !dedicated {
		nodegroupLocks.Unlock(clusterID)
	}
	var nodegroupID string
	if err == nil {
		nodegroupID, err = createdNodegroupID(before, after, opts)
	}
	if err != nil {
		resp.Diagnostics.AddError("Error creating node group", errCreatingObject(objectNodegroup, err).Error())

		return
	}

	id := clusterID + "/" + nodegroupID
	waitErr := newCreatedTaskWaiter(client, clusterID, nodegroupID, r.pollInterval).Wait(ctx)
	// Save the node group even when the wait failed, which can be ctx ending, so Terraform taints it instead of losing it.
	readCtx, readCancel := context.WithTimeout(context.WithoutCancel(ctx), readAfterWaitTimeout)
	defer readCancel()
	got, err := nodegroup.Get(readCtx, client, clusterID, nodegroupID)
	if err != nil {
		resp.Diagnostics.Append(plannedState(req.Plan, &resp.State)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
		resp.Diagnostics.AddError("Error reading node group", errGettingObject(objectNodegroup, id, errors.Join(waitErr, err)).Error())

		return
	}
	state := plan
	resp.Diagnostics.Append(state.fromAPI(ctx, got, plan, true)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	resp.Diagnostics.Append(state.setIdentity(ctx, resp.Identity)...)
	if waitErr != nil {
		resp.Diagnostics.AddError("Error waiting for the node group to become ready", waitErr.Error())
	}
	if !plan.CloudNodegroupConfig.IsNull() {
		resp.Diagnostics.Append(checkFlavorVolume(ctx, plan.CloudNodegroupConfig, got.CloudNodegroupConfig)...)
	}
}

func (r *nodegroupResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state nodegroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	client, _, diags := r.client(ctx, state.ProjectID, state.Pool.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	got, err := nodegroup.Get(ctx, client, state.ClusterID.ValueString(), state.nodegroupID())
	if isNotFound(err) {
		// The framework wants an identity even for a removed resource, and a state moved from _v1 has none yet.
		resp.Diagnostics.Append(state.setIdentity(ctx, resp.Identity)...)
		resp.State.RemoveResource(ctx)

		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Error reading node group", errGettingObject(objectNodegroup, state.ID.ValueString(), err).Error())

		return
	}

	prior := state
	resp.Diagnostics.Append(state.fromAPI(ctx, got, prior, false)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	resp.Diagnostics.Append(state.setIdentity(ctx, resp.Identity)...)
}

func (r *nodegroupResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state nodegroupModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	defaultTimeouts := nodegroupTimeouts
	if !plan.DedicatedNodegroupConfig.IsNull() {
		defaultTimeouts.Update = dedicatedNodegroupTimeout
	}
	timeout, diags := plan.Timeouts.Update(ctx, defaultTimeouts.Update)
	resp.Diagnostics.Append(diags...)
	client, _, diags := r.client(ctx, state.ProjectID, state.Pool.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	patch, changed, diags := expandNodegroupPatch(ctx, plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	clusterID, nodegroupID := state.ClusterID.ValueString(), state.nodegroupID()
	var err error
	if changed {
		err = callAndWaitTasks(ctx, client, clusterID, nodegroupID, r.pollInterval, func() error {
			return nodegroup.Patch(ctx, client, clusterID, nodegroupID, patch)
		})
	}
	// A resize to the current count is an API error.
	if err == nil && !plan.NodesCount.Equal(state.NodesCount) {
		err = callAndWaitTasks(ctx, client, clusterID, nodegroupID, r.pollInterval, func() error {
			return nodegroup.Resize(ctx, client, clusterID, nodegroupID, plan.NodesCount.ValueInt64())
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Error updating node group", errUpdatingObject(objectNodegroup, state.ID.ValueString(), err).Error())

		return
	}

	got, err := nodegroup.Get(ctx, client, clusterID, nodegroupID)
	if err != nil {
		resp.Diagnostics.AddError("Error reading node group", errGettingObject(objectNodegroup, state.ID.ValueString(), err).Error())

		return
	}
	resp.Diagnostics.Append(plan.fromAPI(ctx, got, plan, true)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	resp.Diagnostics.Append(plan.setIdentity(ctx, resp.Identity)...)
}

func (r *nodegroupResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state nodegroupModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	timeout, diags := state.Timeouts.Delete(ctx, nodegroupTimeouts.Delete)
	resp.Diagnostics.Append(diags...)
	client, _, diags := r.client(ctx, state.ProjectID, state.Pool.ValueString())
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	clusterID, nodegroupID := state.ClusterID.ValueString(), state.nodegroupID()
	err := callAndWaitTasks(ctx, client, clusterID, nodegroupID, r.pollInterval, func() error {
		return nodegroup.Delete(ctx, client, clusterID, nodegroupID)
	})
	if err == nil {
		err = poll(ctx, r.pollInterval, func() (string, bool, error) {
			got, err := nodegroup.Get(ctx, client, clusterID, nodegroupID)
			if err != nil {
				return "", isNotFound(err), err
			}

			return fmt.Sprintf("node group %s is in %s", got.Id, got.Status), false, nil
		})
	}
	// A 404 from the tasks or the node group means it is gone, with its cluster or alone.
	if err != nil && !isNotFound(err) {
		resp.Diagnostics.AddError("Error deleting node group", errDeletingObject(objectNodegroup, state.ID.ValueString(), err).Error())
	}
}

type nodegroupIdentityModel struct {
	ClusterID types.String `tfsdk:"cluster_id"`
	ID        types.String `tfsdk:"id"`
	ProjectID types.String `tfsdk:"project_id"`
	Pool      types.String `tfsdk:"pool"`
}

func (r *nodegroupResource) IdentitySchema(_ context.Context, _ resource.IdentitySchemaRequest, resp *resource.IdentitySchemaResponse) {
	resp.IdentitySchema = identityschema.Schema{
		Attributes: map[string]identityschema.Attribute{
			"cluster_id": identityschema.StringAttribute{
				RequiredForImport: true,
				Description: nodegroupDocs.String(schema.StringAttribute{}, schemadoc.Field{
					Definition: "Unique identifier of the cluster.",
					Source:     schemadoc.FromResource("selectel_mks_cluster_v2", "cluster ID"),
				}).MarkdownDescription,
			},
			"id": identityschema.StringAttribute{
				RequiredForImport: true,
				Description: nodegroupDocs.String(schema.StringAttribute{}, schemadoc.Field{
					Definition: "Unique identifier of the node group without the cluster ID, the part of `id` after the slash.",
				}).MarkdownDescription,
			},
			"project_id": identityProjectID,
			"pool": identityschema.StringAttribute{
				RequiredForImport: true,
				Description: nodegroupDocs.String(schema.StringAttribute{}, schemadoc.Field{
					Definition: "Pool where the node group is located, for example, `ru-7`.",
					Concept:    schemadoc.LocationLink("available pools", nodegroupDocs.Location),
				}).MarkdownDescription,
			},
		},
	}
}

func (m *nodegroupModel) setIdentity(ctx context.Context, identity *tfsdk.ResourceIdentity) diag.Diagnostics {
	return identity.Set(ctx, nodegroupIdentityModel{
		ClusterID: m.ClusterID,
		ID:        types.StringValue(m.nodegroupID()),
		ProjectID: types.StringValue(keystoneProjectID(m.ProjectID.ValueString())),
		Pool:      m.Pool,
	})
}

// ImportState takes the node group from the identity, or takes the project and the pool from the provider
// configuration for an import by ID, because the ID carries neither, like selectel_mks_nodegroup_v1.
func (r *nodegroupResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if req.ID == "" {
		var identity nodegroupIdentityModel
		resp.Diagnostics.Append(req.Identity.Get(ctx, &identity)...)
		if resp.Diagnostics.HasError() {
			return
		}
		for _, part := range []struct {
			name  string
			value types.String
		}{{"cluster_id", identity.ClusterID}, {"id", identity.ID}, {"project_id", identity.ProjectID}, {"pool", identity.Pool}} {
			if part.value.ValueString() == "" {
				resp.Diagnostics.AddError("Invalid import identity", part.name+" is empty")
			}
		}
		if strings.Contains(identity.ID.ValueString(), "/") {
			resp.Diagnostics.AddError("Invalid import identity",
				fmt.Sprintf("got id %q, want the node group ID only, without <cluster_id>/", identity.ID.ValueString()))
		}
		if resp.Diagnostics.HasError() {
			return
		}
		imported := nodegroupModel{
			ID:        types.StringValue(identity.ClusterID.ValueString() + "/" + identity.ID.ValueString()),
			ClusterID: identity.ClusterID,
			ProjectID: types.StringValue(keystoneProjectID(identity.ProjectID.ValueString())),
			Pool:      identity.Pool,
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), imported.ID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), imported.ClusterID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), imported.ProjectID)...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("pool"), imported.Pool)...)
		resp.Diagnostics.Append(imported.setIdentity(ctx, resp.Identity)...)

		return
	}

	clusterID, nodegroupID, _ := strings.Cut(req.ID, "/")
	if clusterID == "" || nodegroupID == "" {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("got %q, want <cluster_id>/<nodegroup_id>", req.ID))

		return
	}
	projectID, pool, diags := r.importScope()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), clusterID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), projectID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("pool"), pool)...)
	imported := nodegroupModel{
		ID:        types.StringValue(req.ID),
		ClusterID: types.StringValue(clusterID),
		ProjectID: types.StringValue(projectID),
		Pool:      types.StringValue(pool),
	}
	resp.Diagnostics.Append(imported.setIdentity(ctx, resp.Identity)...)
}
