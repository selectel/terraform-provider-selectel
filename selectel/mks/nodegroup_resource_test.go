package mks

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/mks-go/v2/pkg/mksclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func labelsMap(labels map[string]string) types.Map {
	values := map[string]attr.Value{}
	for k, v := range labels {
		values[k] = types.StringValue(v)
	}

	return types.MapValueMust(types.StringType, values)
}

func taintsList(effects ...string) types.List {
	taints := make([]attr.Value, 0, len(effects))
	for _, effect := range effects {
		taints = append(taints, types.ObjectValueMust(nodegroupTaintAttrTypes, map[string]attr.Value{
			"key": types.StringValue("dedicated"), "value": types.StringValue("gpu"), "effect": types.StringValue(effect),
		}))
	}

	return types.ListValueMust(types.ObjectType{AttrTypes: nodegroupTaintAttrTypes}, taints)
}

func fakeNodegroupResource(t *testing.T) (*fakeAPI, *nodegroupResource) {
	t.Helper()
	fake := newFakeAPI(t)
	fake.seedCluster(testClusterID)
	config := &testProviderConfig{client: fake.client(), project: testProject, pool: "ru-1"}

	return fake, &nodegroupResource{connection: connection{config: config}, pollInterval: time.Millisecond}
}

func mustCreateNodegroup(t *testing.T, r *nodegroupResource, plan nodegroupModel) nodegroupModel {
	t.Helper()
	state, diags := createNodegroup(t, r, plan)
	require.False(t, diags.HasError(), "%v", diags)

	return readNodegroupModel(t, state)
}

func TestNodegroupCreateSendsFields(t *testing.T) {
	fake, r := fakeNodegroupResource(t)
	fake.seedTask(testClusterID, "", "UPGRADE_CLUSTER_CONFIG", true)
	fake.seedTask(testClusterID, "nodegroup-0", "RESIZE_NODEGROUP", true)

	plan := nodegroupPlan()
	plan.Labels = labelsMap(map[string]string{"role": "web"})
	plan.Taints = taintsList("NoSchedule")
	plan.UserData = types.StringValue("IyEvYmluL3NoCg==")
	got := mustCreateNodegroup(t, r, plan)

	body := fake.lastBody(routeCreateNodegroup)["nodegroups"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{
		"count": float64(2), "segment": "ru-7a", "enable_autoscale": false, "user_data": "IyEvYmluL3NoCg==",
		"labels": map[string]any{"role": "web"},
		"taints": []any{map[string]any{"key": "dedicated", "value": "gpu", "effect": "NoSchedule"}},
		"cloud_nodegroup_config": map[string]any{
			"flavor_id": "flavor-1", "volume_gb": float64(32), "volume_type": "fast.ru-7a",
		},
	}, body)

	assert.Equal(t, types.StringValue(testNodegroupID), got.ID)
	assert.Equal(t, types.StringValue(keystoneProject), got.ProjectID)
	assert.Equal(t, types.StringValue("ACTIVE"), got.Status)
	assert.Equal(t, nodesList("nodegroup-1", 2), got.Nodes)
	assert.Equal(t, plan.Labels, got.Labels)
	assert.Equal(t, plan.Taints, got.Taints)
	assert.Equal(t, plan.CloudNodegroupConfig, got.CloudNodegroupConfig)
	assert.Equal(t, []string{"ru-7"}, r.config.(*testProviderConfig).gotPool)
}

func TestNodegroupProjectID(t *testing.T) {
	for _, tt := range []struct {
		name      string
		planProj  types.String
		wantState string
	}{
		{name: "omitted takes the provider project", planProj: types.StringUnknown(), wantState: keystoneProject},
		{name: "configured dashed stays as configured", planProj: types.StringValue(apiProject), wantState: apiProject},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, r := fakeNodegroupResource(t)

			plan := nodegroupPlan()
			plan.ProjectID = tt.planProj
			got := mustCreateNodegroup(t, r, plan)

			assert.Equal(t, types.StringValue(tt.wantState), got.ProjectID)
			assert.Equal(t, []string{keystoneProject}, r.config.(*testProviderConfig).gotProject)
		})
	}
}

func TestNodegroupCreateWithAutoscaleStartsFromTheMinimum(t *testing.T) {
	fake, r := fakeNodegroupResource(t)

	plan := nodegroupPlan()
	plan.NodesCount = types.Int64Unknown()
	plan.EnableAutoscale = types.BoolValue(true)
	plan.AutoscaleMinNodes = types.Int64Value(3)
	plan.AutoscaleMaxNodes = types.Int64Value(5)
	got := mustCreateNodegroup(t, r, plan)

	body := fake.lastBody(routeCreateNodegroup)["nodegroups"].([]any)[0].(map[string]any)
	assert.Equal(t, float64(3), body["count"])
	assert.Equal(t, types.Int64Value(3), got.NodesCount)
	assert.Equal(t, types.Int64Value(3), got.AutoscaleMinNodes)
	assert.Equal(t, types.Int64Value(5), got.AutoscaleMaxNodes)
}

func TestCreatedNodegroupID(t *testing.T) {
	listed := func(id, segment, flavorID string, labels map[string]string) mksclient.NodegroupListItem {
		return mksclient.NodegroupListItem{
			Id: id, Segment: segment, Labels: labels,
			CloudNodegroupConfig: &mksclient.CloudNodegroupConfigInfo{FlavorId: flavorID},
		}
	}
	opts := mksclient.NodegroupCreateStruct{
		Segment: "ru-7a", Labels: &map[string]string{"role": "web"},
		CloudNodegroupConfig: &mksclient.CloudNodegroupConfig{FlavorId: "flavor-1"},
	}
	mine := listed("mine", "ru-7a", "flavor-1", map[string]string{"role": "web"})
	old := listed("old", "ru-7a", "flavor-1", map[string]string{"role": "web"})
	for _, tt := range []struct {
		name    string
		after   []mksclient.NodegroupListItem
		want    string
		wantErr string
	}{
		{name: "a node group listed before is not new", after: []mksclient.NodegroupListItem{old, mine}, want: "mine"},
		{name: "another segment is not a match", after: []mksclient.NodegroupListItem{old, listed("other", "ru-7b", "flavor-1", map[string]string{"role": "web"}), mine}, want: "mine"},
		{name: "other labels are not a match", after: []mksclient.NodegroupListItem{listed("other", "ru-7a", "flavor-1", nil), mine}, want: "mine"},
		{name: "another flavor is not a match", after: []mksclient.NodegroupListItem{listed("other", "ru-7a", "flavor-2", map[string]string{"role": "web"}), mine}, want: "mine"},
		{
			name: "two matches fail", after: []mksclient.NodegroupListItem{mine, listed("twin", "ru-7a", "flavor-1", map[string]string{"role": "web"})},
			wantErr: "2 of the new node groups [mine twin] match the configuration, want 1: import the right one as <cluster_id>/<nodegroup_id>",
		},
		{name: "no match fails", after: []mksclient.NodegroupListItem{old}, wantErr: "0 of the new node groups [] match"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := createdNodegroupID([]mksclient.NodegroupListItem{old}, tt.after, opts)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNodegroupCreateFailedListAfterTheCreateAdvisesImport(t *testing.T) {
	fake, r := fakeNodegroupResource(t)
	fake.afterCreate = func() { fake.failNext[routeNodegroups] = fakeFailure{status: http.StatusForbidden, left: 1} }

	state, diags := createNodegroup(t, r, nodegroupPlan())
	assertErrorContains(t, diags, "Error creating node group", "the node group was created, but listing the node groups of cluster",
		"import it as <cluster_id>/<nodegroup_id>")
	assert.True(t, state.Raw.IsNull())
}

func TestNodegroupCreatesOfOneClusterTakeTurns(t *testing.T) {
	fake, r := fakeNodegroupResource(t)
	gate := &fakeGate{arrived: make(chan struct{}, 2), release: make(chan struct{})}
	fake.createGate = gate
	results := make(chan diag.Diagnostics, 2)
	create := func(segment string) func() {
		plan := nodegroupPlan()
		plan.Segment = types.StringValue(segment)
		req := resource.CreateRequest{Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan))}
		resp := resource.CreateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}

		return func() {
			r.Create(context.Background(), req, &resp)
			results <- resp.Diagnostics
		}
	}
	first, second := create("ru-7a"), create("ru-7b")

	go first()
	select {
	case <-gate.arrived:
	case <-time.After(5 * time.Second):
		require.FailNow(t, "the first create never reached the API")
	}
	go second()
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, 1, fake.callCount(routeNodegroups))

	close(gate.release)
	for range 2 {
		select {
		case diags := <-results:
			assert.False(t, diags.HasError(), "%v", diags)
		case <-time.After(5 * time.Second):
			require.FailNow(t, "a create did not finish")
		}
	}
	assert.Len(t, fake.nodegroups, 2)
}

func TestNodegroupCreateKeepsTheNodegroupWhenTheWaitFails(t *testing.T) {
	t.Run("a failed task saves the node group and reports the task", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.failTasks("CREATE_NODEGROUP", true)

		state, diags := createNodegroup(t, r, nodegroupPlan())
		assertErrorContains(t, diags, "Error waiting for the node group to become ready", "task CREATE_NODEGROUP", "fake details of CREATE_NODEGROUP")
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.StringValue(testNodegroupID), got.ID)
		assert.Equal(t, types.StringValue("PENDING_CREATE"), got.Status)
	})
	t.Run("a failed read after the wait saves the planned node group", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.failTasks("CREATE_NODEGROUP", true)
		fake.fail(routeNodegroup, http.StatusForbidden)

		state, diags := createNodegroup(t, r, nodegroupPlan())
		assertErrorContains(t, diags, "Error reading node group", "task CREATE_NODEGROUP", "fake error 403")
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.StringValue(testNodegroupID), got.ID)
		assert.Equal(t, types.StringValue(keystoneProject), got.ProjectID)
		assert.Equal(t, types.StringValue("ru-7a"), got.Segment)
		assert.True(t, got.Status.IsNull())
	})
}

func TestNodegroupFlavorWithALocalDisk(t *testing.T) {
	t.Run("a configured network volume replaced by the flavor fails after the node group is saved", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.flavorDisks["flavor-1"] = 100

		plan := nodegroupPlan()
		plan.CloudNodegroupConfig = cloudConfigObject(map[string]attr.Value{
			"volume_gb": types.Int64Unknown(), "volume_type": types.StringUnknown(),
		})
		state, diags := createNodegroup(t, r, plan)
		assertErrorContains(t, diags, "Volume replaced by the flavor",
			"Flavor flavor-1 has a local disk, so the node group got local_volume = true instead of false")
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.StringValue(testNodegroupID), got.ID)
	})
	t.Run("a zero volume size replaced by the flavor fails after the node group is saved", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.flavorDisks["flavor-1"] = 100

		plan := nodegroupPlan()
		plan.CloudNodegroupConfig = cloudConfigObject(map[string]attr.Value{
			"volume_gb": types.Int64Value(0), "volume_type": types.StringUnknown(), "local_volume": types.BoolUnknown(),
		})
		state, diags := createNodegroup(t, r, plan)
		assertErrorContains(t, diags, "Volume replaced by the flavor", "volume_gb = 100 instead of 0")
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.StringValue(testNodegroupID), got.ID)
	})
	t.Run("an omitted volume takes the flavor values", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.flavorDisks["flavor-1"] = 100

		plan := nodegroupPlan()
		plan.CloudNodegroupConfig = cloudConfigObject(map[string]attr.Value{
			"volume_gb": types.Int64Unknown(), "volume_type": types.StringUnknown(), "local_volume": types.BoolUnknown(),
		})
		got := mustCreateNodegroup(t, r, plan)
		assert.Equal(t, cloudConfigObject(map[string]attr.Value{
			"volume_gb": types.Int64Value(100), "volume_type": types.StringValue(""), "local_volume": types.BoolValue(true),
		}), got.CloudNodegroupConfig)
	})
}

func TestNodegroupUpdate(t *testing.T) {
	for _, tt := range []struct {
		name       string
		prior      func(m *nodegroupModel)
		mutate     func(m *nodegroupModel)
		wantPatch  map[string]any
		wantResize map[string]any
	}{
		{name: "changed labels go alone, with no resize", mutate: func(m *nodegroupModel) {
			m.Labels = labelsMap(map[string]string{"role": "db"})
		}, wantPatch: map[string]any{"labels": map[string]any{"role": "db"}}},
		{name: "removed labels and taints are cleared", prior: func(m *nodegroupModel) {
			m.Labels, m.Taints = labelsMap(map[string]string{"role": "web"}), taintsList("NoSchedule")
		}, mutate: func(m *nodegroupModel) {
			m.Labels, m.Taints = types.MapNull(types.StringType), types.ListNull(types.ObjectType{AttrTypes: nodegroupTaintAttrTypes})
		}, wantPatch: map[string]any{"labels": map[string]any{}, "taints": []any{}}},
		{name: "a changed count resizes", mutate: func(m *nodegroupModel) {
			m.NodesCount = types.Int64Value(3)
		}, wantResize: map[string]any{"desired": float64(3)}},
		{name: "the autoscale fields go together", mutate: func(m *nodegroupModel) {
			m.EnableAutoscale, m.AutoscaleMinNodes, m.AutoscaleMaxNodes = types.BoolValue(true), types.Int64Value(1), types.Int64Value(4)
		}, wantPatch: map[string]any{"enable_autoscale": true, "autoscale_min_nodes": float64(1), "autoscale_max_nodes": float64(4)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake, r := fakeNodegroupResource(t)
			plan := nodegroupPlan()
			if tt.prior != nil {
				tt.prior(&plan)
			}
			prior := mustCreateNodegroup(t, r, plan)
			plan = prior
			tt.mutate(&plan)
			plan.Status = types.StringUnknown()
			plan.Nodes = types.ListUnknown(types.ObjectType{AttrTypes: nodegroupNodeAttrTypes})

			got, diags := updateNodegroup(t, r, prior, plan)
			require.False(t, diags.HasError(), "%v", diags)

			assert.Equal(t, len(tt.wantPatch) > 0, fake.callCount(routePatchNodegroup) == 1)
			if tt.wantPatch != nil {
				assert.Equal(t, map[string]any{"nodegroup": tt.wantPatch}, fake.lastBody(routePatchNodegroup))
			}
			assert.Equal(t, len(tt.wantResize) > 0, fake.callCount(routeResizeNodegroup) == 1)
			if tt.wantResize != nil {
				assert.Equal(t, map[string]any{"nodegroup": tt.wantResize}, fake.lastBody(routeResizeNodegroup))
			}
			assert.Equal(t, plan.NodesCount, got.NodesCount)
			assert.Equal(t, plan.Labels, got.Labels)
			assert.Equal(t, plan.Taints, got.Taints)
			assert.Equal(t, types.StringValue("ACTIVE"), got.Status)
		})
	}
}

func TestNodegroupUpdateFailsOnAnyFailedTask(t *testing.T) {
	fake, r := fakeNodegroupResource(t)
	prior := mustCreateNodegroup(t, r, nodegroupPlan())
	fake.failTasks("UPDATE_NODEGROUP_TAINTS", true)

	plan := prior
	plan.Labels = labelsMap(map[string]string{"role": "db"})
	plan.Taints = taintsList("NoExecute")
	_, diags := updateNodegroup(t, r, prior, plan)

	assertErrorContains(t, diags, "Error updating node group", "task UPDATE_NODEGROUP_TAINTS", "ended in ERROR")
	assert.Equal(t, mksclient.NodegroupDetailedStatusACTIVE, fake.nodegroups["nodegroup-1"].Status)
}

func TestNodegroupRead(t *testing.T) {
	t.Run("a node group removed outside Terraform leaves the state", func(t *testing.T) {
		_, r := fakeNodegroupResource(t)

		state, diags := readNodegroup(t, r, nodegroupState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.True(t, state.Raw.IsNull())
	})
	t.Run("an API error keeps the state", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.fail(routeNodegroup, http.StatusForbidden)

		state, diags := readNodegroup(t, r, nodegroupState())
		assertErrorContains(t, diags, "Error reading node group", "fake error 403")
		assert.False(t, state.Raw.IsNull())
	})
	t.Run("the count follows the nodes and empty collections stay as configured", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		plan := nodegroupPlan()
		plan.Labels = labelsMap(nil)
		plan.Taints = taintsList()
		prior := mustCreateNodegroup(t, r, plan)
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { setFakeNodes(ng, 4) })

		state, diags := readNodegroup(t, r, prior)
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.Int64Value(4), got.NodesCount)
		assert.Equal(t, labelsMap(nil), got.Labels)
		assert.Equal(t, taintsList(), got.Taints)
	})
	t.Run("autoscale limits come from the API while autoscaling is on", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		plan := nodegroupPlan()
		plan.EnableAutoscale, plan.AutoscaleMinNodes, plan.AutoscaleMaxNodes = types.BoolValue(true), types.Int64Value(1), types.Int64Value(4)
		prior := mustCreateNodegroup(t, r, plan)
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) {
			ng.AutoscaleMinNodes, ng.AutoscaleMaxNodes = new(int64(2)), new(int64(6))
		})

		state, diags := readNodegroup(t, r, prior)
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, types.Int64Value(2), got.AutoscaleMinNodes)
		assert.Equal(t, types.Int64Value(6), got.AutoscaleMaxNodes)
	})
	t.Run("a node group without a cloud or dedicated config fails the read", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.CloudNodegroupConfig = nil })

		_, diags := readNodegroup(t, r, prior)
		assertErrorContains(t, diags, "Unknown node group", "has neither cloud_nodegroup_config nor dedicated_nodegroup_config")
	})
	t.Run("autoscale limits the API answers as 0 while off keep the state", func(t *testing.T) {
		_, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())

		state, diags := readNodegroup(t, r, prior)
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, prior, got)
	})
}

func TestNodegroupDelete(t *testing.T) {
	t.Run("waits until the node group is gone", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		getsBefore := fake.callCount(routeNodegroup)

		diags := deleteNodegroup(t, r, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 1, fake.callCount(routeDeleteNodegroup))
		assert.Equal(t, 1, fake.callCount(routeNodegroup)-getsBefore)
		assert.Empty(t, fake.nodegroups)
	})
	t.Run("a busy node group fails with the API text", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.Status = "PENDING_SCALE_UP" })

		diags := deleteNodegroup(t, r, prior)
		assertErrorContains(t, diags, "Error deleting node group", "nodegroup has invalid status to perform this operation")
	})
	t.Run("a node group or cluster already gone is deleted", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		require.False(t, deleteNodegroup(t, r, nodegroupState()).HasError())
		fake.removeCluster(testClusterID)
		require.False(t, deleteNodegroup(t, r, nodegroupState()).HasError())
	})
	t.Run("a failed delete task fails", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		fake.failTasks("DELETE_NODEGROUP", true)

		assertErrorContains(t, deleteNodegroup(t, r, prior), "Error deleting node group", "task DELETE_NODEGROUP")
	})
}

func TestNodegroupImport(t *testing.T) {
	importNodegroup := func(t *testing.T, r *nodegroupResource, id string) resource.ImportStateResponse {
		t.Helper()
		resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &resp)

		return resp
	}

	t.Run("takes the project and the pool from the provider", func(t *testing.T) {
		_, r := fakeNodegroupResource(t)
		created := mustCreateNodegroup(t, r, nodegroupPlan())

		resp := importNodegroup(t, r, testNodegroupID)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		imported := readNodegroupModel(t, resp.State)
		assert.Equal(t, types.StringValue(testClusterID), imported.ClusterID)
		assert.Equal(t, types.StringValue(keystoneProject), imported.ProjectID)
		assert.Equal(t, types.StringValue("ru-1"), imported.Pool)

		state, diags := readNodegroup(t, r, imported)
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, "ru-1", r.config.(*testProviderConfig).gotPool[1])
		assert.Equal(t, created.Segment, got.Segment)
		assert.Equal(t, created.Nodes, got.Nodes)
	})
	for _, id := range []string{testClusterID, testClusterID + "/", "/nodegroup-1"} {
		t.Run("rejects "+id, func(t *testing.T) {
			_, r := fakeNodegroupResource(t)

			resp := importNodegroup(t, r, id)
			assertErrorContains(t, resp.Diagnostics, "Invalid import ID", "want <cluster_id>/<nodegroup_id>")
		})
	}
	t.Run("needs the provider project and pool", func(t *testing.T) {
		r := &nodegroupResource{connection: connection{config: &testProviderConfig{}}}

		resp := importNodegroup(t, r, testNodegroupID)
		assertErrorContains(t, resp.Diagnostics, "Missing project ID")
	})
}

func TestNodegroupWritesIdentity(t *testing.T) {
	ctx := context.Background()
	want := nodegroupIdentityModel{
		ClusterID: types.StringValue(testClusterID), ID: types.StringValue("nodegroup-1"),
		ProjectID: types.StringValue(keystoneProject), Pool: types.StringValue("ru-7"),
	}
	for _, tt := range []struct {
		name string
		call func(t *testing.T, fake *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics)
	}{
		{name: "create", call: func(t *testing.T, _ *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics) {
			plan := nodegroupPlan()
			plan.ProjectID = types.StringValue(apiProject)
			resp := resource.CreateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
			r.Create(ctx, resource.CreateRequest{Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan))}, &resp)

			return resp.Identity, resp.Diagnostics
		}},
		{name: "read", call: func(t *testing.T, _ *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics) {
			prior := mustCreateNodegroup(t, r, nodegroupPlan())
			prior.ProjectID = types.StringValue(apiProject)
			state := nodegroupStateOf(t, r, prior)
			resp := resource.ReadResponse{State: state, Identity: identityOf(t, r, nil)}
			r.Read(ctx, resource.ReadRequest{State: state, Identity: identityOf(t, r, nil)}, &resp)

			return resp.Identity, resp.Diagnostics
		}},
		{name: "read of a removed node group", call: func(t *testing.T, _ *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics) {
			state := nodegroupStateOf(t, r, nodegroupState())
			resp := resource.ReadResponse{State: state, Identity: identityOf(t, r, nil)}
			r.Read(ctx, resource.ReadRequest{State: state, Identity: identityOf(t, r, nil)}, &resp)
			assert.True(t, resp.State.Raw.IsNull())

			return resp.Identity, resp.Diagnostics
		}},
		{name: "update", call: func(t *testing.T, _ *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics) {
			prior := mustCreateNodegroup(t, r, nodegroupPlan())
			prior.ProjectID = types.StringValue(apiProject)
			plan := prior
			plan.Labels = labelsMap(map[string]string{"role": "db"})
			resp := resource.UpdateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
			r.Update(ctx, resource.UpdateRequest{
				State: nodegroupStateOf(t, r, prior), Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan)),
			}, &resp)

			return resp.Identity, resp.Diagnostics
		}},
		{name: "import by ID", call: func(t *testing.T, _ *fakeAPI, r *nodegroupResource) (*tfsdk.ResourceIdentity, diag.Diagnostics) {
			r.config.(*testProviderConfig).pool = "ru-7"
			resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
			r.ImportState(ctx, resource.ImportStateRequest{ID: testNodegroupID}, &resp)

			return resp.Identity, resp.Diagnostics
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fake, r := fakeNodegroupResource(t)

			identity, diags := tt.call(t, fake, r)
			require.False(t, diags.HasError(), "%v", diags)
			var got nodegroupIdentityModel
			require.False(t, identity.Get(ctx, &got).HasError())
			assert.Equal(t, want, got)
		})
	}
}

func TestNodegroupImportByIdentity(t *testing.T) {
	const identityProject = "0123456789abcdef0123456789abcdef"
	ctx := context.Background()
	_, r := fakeNodegroupResource(t)
	created := mustCreateNodegroup(t, r, nodegroupPlan())
	config := r.config.(*testProviderConfig)

	given := nodegroupIdentityModel{
		ClusterID: types.StringValue(testClusterID), ID: types.StringValue("nodegroup-1"),
		ProjectID: types.StringValue(fakeAPIProjectID(identityProject)), Pool: types.StringValue("ru-7"),
	}
	resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, given)}
	r.ImportState(ctx, resource.ImportStateRequest{Identity: identityOf(t, r, given)}, &resp)
	require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
	imported := readNodegroupModel(t, resp.State)
	assert.Equal(t, types.StringValue(testNodegroupID), imported.ID)
	assert.Equal(t, types.StringValue(testClusterID), imported.ClusterID)
	assert.Equal(t, types.StringValue(identityProject), imported.ProjectID)
	assert.Equal(t, types.StringValue("ru-7"), imported.Pool)
	assert.True(t, imported.Segment.IsNull())
	var stored nodegroupIdentityModel
	require.False(t, resp.Identity.Get(ctx, &stored).HasError())
	assert.Equal(t, types.StringValue(identityProject), stored.ProjectID)

	state := nodegroupStateOf(t, r, imported)
	readResp := resource.ReadResponse{State: state, Identity: identityOf(t, r, stored)}
	r.Read(ctx, resource.ReadRequest{State: state, Identity: resp.Identity}, &readResp)
	require.False(t, readResp.Diagnostics.HasError(), "%v", readResp.Diagnostics)
	assert.Equal(t, "ru-7", config.gotPool[len(config.gotPool)-1])
	assert.Equal(t, identityProject, config.gotProject[len(config.gotProject)-1])
	assert.Equal(t, created.Segment, readNodegroupModel(t, readResp.State).Segment)
}

func TestNodegroupImportRejectsAnIncompleteIdentity(t *testing.T) {
	valid := func(edit func(m *nodegroupIdentityModel)) nodegroupIdentityModel {
		m := nodegroupIdentityModel{
			ClusterID: types.StringValue(testClusterID), ID: types.StringValue("nodegroup-1"),
			ProjectID: types.StringValue(apiProject), Pool: types.StringValue("ru-7"),
		}
		edit(&m)

		return m
	}
	for _, tt := range []struct {
		name     string
		identity nodegroupIdentityModel
		want     string
	}{
		{name: "cluster_id", identity: valid(func(m *nodegroupIdentityModel) { m.ClusterID = types.StringValue("") }), want: "cluster_id is empty"},
		{name: "id", identity: valid(func(m *nodegroupIdentityModel) { m.ID = types.StringValue("") }), want: "id is empty"},
		{name: "project_id", identity: valid(func(m *nodegroupIdentityModel) { m.ProjectID = types.StringValue("") }), want: "project_id is empty"},
		{name: "pool", identity: valid(func(m *nodegroupIdentityModel) { m.Pool = types.StringValue("") }), want: "pool is empty"},
		{
			name:     "id with the cluster",
			identity: valid(func(m *nodegroupIdentityModel) { m.ID = types.StringValue(testNodegroupID) }),
			want:     `got id "` + testNodegroupID + `", want the node group ID only, without <cluster_id>/`,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, r := fakeNodegroupResource(t)

			resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, tt.identity)}
			r.ImportState(context.Background(), resource.ImportStateRequest{Identity: identityOf(t, r, tt.identity)}, &resp)
			assertErrorContains(t, resp.Diagnostics, "Invalid import identity", tt.want)
			assert.True(t, resp.State.Raw.IsNull())
		})
	}
}

func TestNodegroupCRUDFailsWithoutAClient(t *testing.T) {
	fake, r := fakeNodegroupResource(t)
	r.config.(*testProviderConfig).clientErr = errors.New("no such auth token")

	relabeled := nodegroupState()
	relabeled.Labels = labelsMap(map[string]string{"role": "db"})
	for _, call := range []func() diag.Diagnostics{
		func() diag.Diagnostics { _, d := createNodegroup(t, r, nodegroupPlan()); return d },
		func() diag.Diagnostics { _, d := readNodegroup(t, r, nodegroupState()); return d },
		func() diag.Diagnostics { _, d := updateNodegroup(t, r, nodegroupState(), relabeled); return d },
		func() diag.Diagnostics { return deleteNodegroup(t, r, nodegroupState()) },
	} {
		assertErrorContains(t, call(), "Error initializing MKS client", "connect to Managed Kubernetes")
	}
	assert.Equal(t, 0, fake.callCount(routeNodegroups)+fake.callCount(routeNodegroup)+fake.callCount(routeTasks))
}

func TestNodegroupUpdateErrors(t *testing.T) {
	t.Run("a rejected patch fails with the API text", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		fake.failWithBody(routePatchNodegroup, http.StatusConflict, "application/json",
			`{"error":{"message":"cluster or one of nodegroups has invalid status to perform this operation"}}`)

		plan := prior
		plan.Labels = labelsMap(map[string]string{"role": "db"})
		_, diags := updateNodegroup(t, r, prior, plan)
		assertErrorContains(t, diags, "Error updating node group", "'"+testNodegroupID+"'", "invalid status to perform this operation")
		assert.Equal(t, 0, fake.callCount(routeResizeNodegroup))
	})
	t.Run("a failed read after the update fails", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, nodegroupPlan())
		fake.fail(routeNodegroup, http.StatusForbidden)

		plan := prior
		plan.NodesCount = types.Int64Value(3)
		_, diags := updateNodegroup(t, r, prior, plan)
		assertErrorContains(t, diags, "Error reading node group", "fake error 403")
		assert.Equal(t, 1, fake.callCount(routeResizeNodegroup))
	})
}

func TestNodegroupDedicated(t *testing.T) {
	dedicatedPlan := func() nodegroupModel {
		m := nodegroupPlan()
		m.Segment = types.StringValue("MSK-1")
		m.CloudNodegroupConfig = types.ObjectNull(nodegroupCloudConfigAttrTypes)
		m.DedicatedNodegroupConfig = dedicatedConfigObject(nil)

		return m
	}
	createBody := func(fake *fakeAPI) map[string]any {
		return fake.lastBody(routeCreateNodegroup)["nodegroups"].([]any)[0].(map[string]any)
	}

	t.Run("a create sends the dedicated config and saves the API defaults", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		got := mustCreateNodegroup(t, r, dedicatedPlan())
		assert.Equal(t, map[string]any{
			"count": float64(2), "segment": "MSK-1", "enable_autoscale": false,
			"dedicated_nodegroup_config": map[string]any{"service_uuid": "service-1", "price_plan_uuid": "plan-1"},
		}, createBody(fake))
		assert.True(t, got.CloudNodegroupConfig.IsNull())
		assert.Equal(t, dedicatedConfigObject(map[string]attr.Value{"root_size_gb": types.Int64Value(100), "create_storage_partition": types.BoolValue(true)}), got.DedicatedNodegroupConfig)
		assert.Equal(t, types.StringValue("DEDICATED"), got.NodegroupType)
		assert.Equal(t, types.StringValue("10.0.0.0/24"), got.Cidr)

		state, diags := readNodegroup(t, r, got)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, got, readNodegroupModel(t, state))
	})
	t.Run("a configured root size and storage partition go into the create request", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		plan := dedicatedPlan()
		plan.DedicatedNodegroupConfig = dedicatedConfigObject(map[string]attr.Value{
			"root_size_gb": types.Int64Value(200), "create_storage_partition": types.BoolValue(false),
		})
		mustCreateNodegroup(t, r, plan)
		config := createBody(fake)["dedicated_nodegroup_config"].(map[string]any)
		assert.Equal(t, float64(200), config["root_size_gb"])
		assert.Equal(t, false, config["create_storage_partition"])
	})
	t.Run("a configured cidr goes into the create request", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		plan := dedicatedPlan()
		plan.Cidr = types.StringValue("10.2.0.0/24")
		got := mustCreateNodegroup(t, r, plan)
		assert.Equal(t, "10.2.0.0/24", createBody(fake)["cidr"])
		assert.Equal(t, types.StringValue("10.2.0.0/24"), got.Cidr)
	})
	t.Run("a configured currency is sent and kept though the API does not return it", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		plan := dedicatedPlan()
		plan.DedicatedNodegroupConfig = dedicatedConfigObject(map[string]attr.Value{"currency": types.StringValue("bonus")})
		got := mustCreateNodegroup(t, r, plan)
		assert.Equal(t, "bonus", createBody(fake)["dedicated_nodegroup_config"].(map[string]any)["currency"])
		assert.Nil(t, fake.nodegroups["nodegroup-1"].DedicatedNodegroupConfig.Currency)

		state, diags := readNodegroup(t, r, got)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, plan.DedicatedNodegroupConfig.Attributes()["currency"],
			readNodegroupModel(t, state).DedicatedNodegroupConfig.Attributes()["currency"])
	})
	t.Run("the configured spelling of the price plan UUID is kept", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		plan := dedicatedPlan()
		plan.DedicatedNodegroupConfig = dedicatedConfigObject(map[string]attr.Value{"price_plan_uuid": types.StringValue("PLAN-1")})
		got := mustCreateNodegroup(t, r, plan)
		fake.nodegroups["nodegroup-1"].DedicatedNodegroupConfig.PricePlanUuid = "plan-1"

		state, diags := readNodegroup(t, r, got)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, types.StringValue("PLAN-1"), readNodegroupModel(t, state).DedicatedNodegroupConfig.Attributes()["price_plan_uuid"])
	})
	t.Run("labels and taints change with one patch without autoscaling fields", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, dedicatedPlan())

		plan := prior
		plan.Labels = labelsMap(map[string]string{"role": "db"})
		plan.Taints = taintsList("NoSchedule")
		got, diags := updateNodegroup(t, r, prior, plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, plan.Labels, got.Labels)
		assert.Equal(t, plan.Taints, got.Taints)
		assert.Equal(t, 1, fake.callCount(routePatchNodegroup))
		assert.Equal(t, map[string]any{"nodegroup": map[string]any{
			"labels": map[string]any{"role": "db"},
			"taints": []any{map[string]any{"key": "dedicated", "value": "gpu", "effect": "NoSchedule"}},
		}}, fake.lastBody(routePatchNodegroup))
		assert.Equal(t, 0, fake.callCount(routeResizeNodegroup))
	})
	t.Run("a changed count resizes", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		prior := mustCreateNodegroup(t, r, dedicatedPlan())

		plan := prior
		plan.NodesCount = types.Int64Value(3)
		got, diags := updateNodegroup(t, r, prior, plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, map[string]any{"nodegroup": map[string]any{"desired": float64(3)}}, fake.lastBody(routeResizeNodegroup))
		assert.Equal(t, 0, fake.callCount(routePatchNodegroup))
		assert.Equal(t, types.Int64Value(3), got.NodesCount)
	})
	t.Run("an import by ID reads the dedicated config without currency", func(t *testing.T) {
		_, r := fakeNodegroupResource(t)
		created := mustCreateNodegroup(t, r, dedicatedPlan())

		resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
		r.ImportState(context.Background(), resource.ImportStateRequest{ID: testNodegroupID}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		state, diags := readNodegroup(t, r, readNodegroupModel(t, resp.State))
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, created.DedicatedNodegroupConfig, got.DedicatedNodegroupConfig)
		assert.Equal(t, created.Cidr, got.Cidr)
		assert.True(t, got.CloudNodegroupConfig.IsNull())
	})
	t.Run("an import by identity reads the dedicated config without currency", func(t *testing.T) {
		ctx := context.Background()
		_, r := fakeNodegroupResource(t)
		created := mustCreateNodegroup(t, r, dedicatedPlan())

		given := nodegroupIdentityModel{
			ClusterID: types.StringValue(testClusterID), ID: types.StringValue("nodegroup-1"),
			ProjectID: types.StringValue(apiProject), Pool: types.StringValue("ru-7"),
		}
		resp := resource.ImportStateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, given)}
		r.ImportState(ctx, resource.ImportStateRequest{Identity: identityOf(t, r, given)}, &resp)
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		state, diags := readNodegroup(t, r, readNodegroupModel(t, resp.State))
		require.False(t, diags.HasError(), "%v", diags)
		got := readNodegroupModel(t, state)
		assert.Equal(t, created.DedicatedNodegroupConfig, got.DedicatedNodegroupConfig)
		assert.Equal(t, created.Cidr, got.Cidr)
	})
	t.Run("a create waits while another node group is not ACTIVE", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		mustCreateNodegroup(t, r, nodegroupPlan())
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.Status = "PENDING_CREATE" })
		listsBefore := fake.callCount(routeNodegroups)

		req := resource.CreateRequest{Plan: tfsdk.Plan(nodegroupStateOf(t, r, dedicatedPlan()))}
		resp := resource.CreateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
		done := make(chan struct{})
		go func() {
			r.Create(context.Background(), req, &resp)
			close(done)
		}()
		require.Eventually(t, func() bool { return fake.callCount(routeNodegroups) >= listsBefore+2 }, 5*time.Second, time.Millisecond)
		assert.Equal(t, 1, fake.callCount(routeCreateNodegroup))

		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.Status = "ACTIVE" })
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "the create did not finish")
		}
		require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
		assert.Equal(t, 2, fake.callCount(routeCreateNodegroup))
	})
	t.Run("a create that waited past its timeout for the cluster lock makes no API call", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)

		nodegroupLocks.Lock(testClusterID)
		plan := dedicatedPlan()
		plan.Timeouts = timeoutsOf(50*time.Millisecond, 2*time.Second, 2*time.Second)
		req := resource.CreateRequest{Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan))}
		resp := resource.CreateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}
		done := make(chan struct{})
		go func() {
			r.Create(context.Background(), req, &resp)
			close(done)
		}()
		time.Sleep(100 * time.Millisecond)
		nodegroupLocks.Unlock(testClusterID)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			require.FailNow(t, "the create did not finish")
		}
		assertErrorContains(t, resp.Diagnostics, "Error creating node group",
			"the create of a node group of cluster "+testClusterID+" timed out while waiting for other node groups of the cluster to finish")
		assert.Equal(t, 0, fake.callCount(routeCreateNodegroup))
	})
	t.Run("two dedicated creates of one cluster take turns until the first one's tasks are done", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		fake.stickTasks("CREATE_NODEGROUP", true)
		fake.afterCreate = func() {
			for id, ng := range fake.nodegroups {
				ng.Status = "ACTIVE"
				fake.nodegroups[id] = ng
			}
		}
		results := make(chan diag.Diagnostics, 2)
		create := func(serviceUUID string) func() {
			plan := dedicatedPlan()
			plan.DedicatedNodegroupConfig = dedicatedConfigObject(map[string]attr.Value{"service_uuid": types.StringValue(serviceUUID)})
			req := resource.CreateRequest{Plan: tfsdk.Plan(nodegroupStateOf(t, r, plan))}
			resp := resource.CreateResponse{State: emptyNodegroupState(t, r), Identity: identityOf(t, r, nil)}

			return func() {
				r.Create(context.Background(), req, &resp)
				results <- resp.Diagnostics
			}
		}
		first, second := create("service-1"), create("service-2")

		go first()
		require.Eventually(t, func() bool { return fake.callCount(routeCreateNodegroup) == 1 }, 5*time.Second, time.Millisecond)
		go second()
		time.Sleep(50 * time.Millisecond)
		assert.Equal(t, 1, fake.callCount(routeCreateNodegroup))

		fake.stickTasks("CREATE_NODEGROUP", false)
		for range 2 {
			select {
			case diags := <-results:
				assert.False(t, diags.HasError(), "%v", diags)
			case <-time.After(5 * time.Second):
				require.FailNow(t, "a create did not finish")
			}
		}
		assert.Equal(t, 2, fake.callCount(routeCreateNodegroup))
	})
	t.Run("a node group in ERROR fails the create at once", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		mustCreateNodegroup(t, r, nodegroupPlan())
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.Status = "ERROR" })

		state, diags := createNodegroup(t, r, dedicatedPlan())
		assertErrorContains(t, diags, "Error creating node group",
			"node group nodegroup-1 of cluster "+testClusterID+" is in ERROR: fix or delete it before creating a dedicated node group")
		assert.True(t, state.Raw.IsNull())
		assert.Equal(t, 1, fake.callCount(routeCreateNodegroup))
	})
	t.Run("a cloud create does not wait for the other node groups", func(t *testing.T) {
		fake, r := fakeNodegroupResource(t)
		mustCreateNodegroup(t, r, nodegroupPlan())
		fake.updateNodegroup("nodegroup-1", func(ng *mksclient.NodegroupDetailed) { ng.Status = "PENDING_CREATE" })
		listsBefore := fake.callCount(routeNodegroups)

		mustCreateNodegroup(t, r, nodegroupPlan())
		assert.Equal(t, listsBefore+2, fake.callCount(routeNodegroups))
	})
}

func TestCreatedDedicatedNodegroupID(t *testing.T) {
	listed := func(id, serviceUUID string) mksclient.NodegroupListItem {
		return mksclient.NodegroupListItem{
			Id: id, Segment: "MSK-1",
			DedicatedNodegroupConfig: &mksclient.DedicatedNodegroupConfig{ServiceUuid: serviceUUID},
		}
	}
	opts := mksclient.NodegroupCreateStruct{
		Segment: "MSK-1", DedicatedNodegroupConfig: &mksclient.DedicatedNodegroupConfig{ServiceUuid: "service-1"},
	}
	mine := listed("mine", "service-1")
	for _, tt := range []struct {
		name  string
		after []mksclient.NodegroupListItem
	}{
		{name: "another configuration is not a match", after: []mksclient.NodegroupListItem{listed("other", "service-2"), mine}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := createdNodegroupID(nil, tt.after, opts)
			require.NoError(t, err)
			assert.Equal(t, "mine", got)
		})
	}
}
