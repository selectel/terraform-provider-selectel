package compute

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stringSet(values ...string) types.Set {
	elements := make([]attr.Value, len(values))
	for i, value := range values {
		elements[i] = types.StringValue(value)
	}

	return types.SetValueMust(types.StringType, elements)
}

func stringMap(values map[string]string) types.Map {
	elements := map[string]attr.Value{}
	for key, value := range values {
		elements[key] = types.StringValue(value)
	}

	return types.MapValueMust(types.StringType, elements)
}

// writes are the requests of the fake that change the server, in order.
func (f *serverFake) writes() []string {
	var writes []string
	for _, call := range f.calls {
		if call[:4] != "GET " {
			writes = append(writes, call)
		}
	}

	return writes
}

func TestInstanceUpdateNameAndUserData(t *testing.T) {
	for name, test := range map[string]struct {
		change func(plan, prior *instanceModel)
		body   string
	}{
		"rename":            {func(plan, _ *instanceModel) { plan.Name = types.StringValue("web-2") }, `{"server": {"name": "web-2"}}`},
		"new user data":     {func(plan, _ *instanceModel) { plan.UserData = types.StringValue("#cloud-config") }, `{"server": {"user_data": "I2Nsb3VkLWNvbmZpZw=="}}`},
		"removed user data": {func(_, prior *instanceModel) { prior.UserData = types.StringValue("#cloud-config") }, `{"server": {"user_data": null}}`},
		"name and user data": {
			func(plan, _ *instanceModel) {
				plan.Name, plan.UserData = types.StringValue("web-2"), types.StringValue("#cloud-config")
			},
			`{"server": {"name": "web-2", "user_data": "I2Nsb3VkLWNvbmZpZw=="}}`,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServerFake(t)
			plan, prior := instanceState(), instanceState()
			test.change(&plan, &prior)

			state, diags := updateResource(t, f.resource(), plan, prior)
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, []string{"PUT " + serverPath}, f.writes(), "one request, no power action")
			assert.JSONEq(t, test.body, f.lastBody("PUT "+serverPath))
			assert.Equal(t, plan.Name, state.Name)
			assert.Equal(t, plan.UserData, state.UserData)
			assert.Equal(t, serverID, state.ID.ValueString())
		})
	}
}

func TestInstanceUpdateMetadata(t *testing.T) {
	f := newServerFake(t)
	f.view["metadata"] = map[string]string{"owner": "team", "stale": "x", "outside": "kept"}
	prior := instanceState()
	prior.Metadata = stringMap(map[string]string{"owner": "team", "stale": "x", "same": "1"})
	f.view["metadata"].(map[string]string)["same"] = "1"
	plan := instanceState()
	plan.Metadata = stringMap(map[string]string{"owner": "ops", "same": "1", "new": "y"})

	state, diags := updateResource(t, f.resource(), plan, prior)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, []string{"POST " + serverPath + "/metadata", "DELETE " + serverPath + "/metadata/stale"}, f.writes())
	assert.JSONEq(t, `{"metadata": {"owner": "ops", "new": "y"}}`, f.lastBody("POST "+serverPath+"/metadata"),
		"only the changed keys are sent")
	assert.Equal(t, plan.Metadata, state.Metadata)
	assert.Equal(t, stringMap(map[string]string{"owner": "ops", "same": "1", "new": "y", "outside": "kept"}), state.AllMetadata,
		"a key set outside Terraform is kept")
}

func TestInstanceUpdateZoneOfShelvedServer(t *testing.T) {
	f := newServerFake(t)
	f.view["status"], f.view["OS-EXT-AZ:availability_zone"] = "SHELVED_OFFLOADED", ""
	prior := instanceState()
	prior.PowerState, prior.AvailabilityZone = types.StringValue(powerShelved), types.StringValue("")
	plan := prior
	plan.AvailabilityZone = types.StringValue("ru-9a")

	state, diags := updateResource(t, f.resource(), plan, prior)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, "ru-9a", state.AvailabilityZone.ValueString(), "the configured pool segment is taken as it is")
	assert.Empty(t, f.writes(), "the change needs no API request")
}

func TestInstanceUpdateTagsAndPreemptible(t *testing.T) {
	t.Run("tags of a preemptible server change one by one", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{"web", "old", "outside", preemptibleTag}
		prior := instanceState()
		prior.Tags, prior.Preemptible = stringSet("web", "old"), types.BoolValue(true)
		plan := prior
		plan.Tags = stringSet("web", "new")

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"PUT " + serverPath + "/tags/new", "DELETE " + serverPath + "/tags/old"}, f.writes())
		assert.True(t, state.Preemptible.ValueBool(), "the server stays preemptible")
		assert.True(t, stringSet("web", "new").Equal(state.Tags), "%s", state.Tags)
		assert.True(t, stringSet("web", "new", "outside", preemptibleTag).Equal(state.AllTags), "%s", state.AllTags)
	})

	t.Run("a server stops being preemptible", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{preemptibleTag}
		prior := instanceState()
		prior.Preemptible = types.BoolValue(true)
		plan := instanceState()

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"DELETE " + serverPath + "/tags/" + preemptibleTag}, f.writes())
		assert.False(t, state.Preemptible.ValueBool())
		assert.Equal(t, "2026-11-20T10:00:00+00:00", state.PreemptibleForbiddenUntil.ValueString())
		assert.Equal(t, serverID, state.ID.ValueString())
	})

	t.Run("the update waits until the cloud sets the forbid time", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{preemptibleTag}
		f.forbidReads = 3
		prior := instanceState()
		prior.Preemptible = types.BoolValue(true)

		state, diags := updateResource(t, f.resource(), instanceState(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.False(t, state.Preemptible.ValueBool())
		assert.Equal(t, forbidTime, state.PreemptibleForbiddenUntil.ValueString())
	})

	t.Run("a pool without a forbid period does not wait", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{preemptibleTag}
		f.noForbidPeriod = true
		prior := instanceState()
		prior.Preemptible = types.BoolValue(true)

		state, diags := updateResource(t, f.resource(), instanceState(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.False(t, state.Preemptible.ValueBool())
		assert.Empty(t, state.PreemptibleForbiddenUntil.ValueString())
	})

	t.Run("a cloud that restores the tag fails the update", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{preemptibleTag}
		f.restoreTag = true
		prior := instanceState()
		prior.Preemptible = types.BoolValue(true)

		state, diags := updateResource(t, f.resource(), instanceState(), prior)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "kept cloud server")
		assert.True(t, state.Preemptible.ValueBool(), "the state shows that the server is still preemptible")
	})

	t.Run("the cloud refuses to make the server preemptible", func(t *testing.T) {
		f := newServerFake(t)
		f.failTag[preemptibleTag] = http.StatusForbidden
		f.view["preemptible_forbidden_until"] = "2026-11-20T10:00:00+00:00"
		prior := instanceState()
		prior.PreemptibleForbiddenUntil = types.StringValue("2026-11-20T10:00:00+00:00")
		plan := prior
		plan.Preemptible = types.BoolValue(true)

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "forbidden until")
		assert.False(t, state.Preemptible.ValueBool(), "the state shows the actual mode")
	})
}

func TestInstanceUpdateLeavesGroup(t *testing.T) {
	leaving := func() (instanceModel, instanceModel) {
		prior := instanceState()
		prior.SchedulerHints = hints(groupID)

		return instanceState(), prior
	}

	t.Run("in place", func(t *testing.T) {
		f := newServerFake(t)
		f.view["server_groups"] = []string{groupID}
		plan, prior := leaving()

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"leaveServerGroup"}, f.actions)
		assert.True(t, state.SchedulerHints.IsNull())
		assert.Equal(t, serverID, state.ID.ValueString())
	})

	t.Run("an invalid request for a server that is already out of the group is a success", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["leaveServerGroup"] = http.StatusBadRequest
		plan, prior := leaving()

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.True(t, state.SchedulerHints.IsNull())
	})

	t.Run("an invalid request for a server that is still in the group is an error", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["leaveServerGroup"] = http.StatusBadRequest
		f.view["server_groups"] = []string{groupID}
		plan, prior := leaving()

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "leaveServerGroup is not allowed")
		assert.Equal(t, hints(groupID), state.SchedulerHints, "the state keeps the group")
	})

	t.Run("another refusal is an error", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["leaveServerGroup"] = http.StatusConflict
		f.view["server_groups"] = []string{groupID}
		plan, prior := leaving()

		state, diags := updateResource(t, f.resource(), plan, prior)
		require.True(t, diags.HasError())
		assert.Equal(t, hints(groupID), state.SchedulerHints)
	})
}

func TestInstanceUpdatePassword(t *testing.T) {
	versioned := func(version int64) instanceModel {
		model := instanceState()
		model.AdminPassVersion = types.Int64Value(version)

		return model
	}

	t.Run("a new version changes the password", func(t *testing.T) {
		f := newServerFake(t)
		plan := versioned(2)
		plan.AdminPass = types.StringValue("secret")

		state, diags := updateResource(t, f.resource(), plan, versioned(1))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"changePassword"}, f.actions)
		assert.JSONEq(t, `{"changePassword": {"adminPass": "secret"}}`, f.lastBody("POST "+actionPath))
		assert.Equal(t, int64(2), state.AdminPassVersion.ValueInt64())
		assert.True(t, state.AdminPass.IsNull(), "the password is not stored")
	})

	t.Run("a refusal keeps the previous version", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["changePassword"] = http.StatusConflict
		plan := versioned(2)
		plan.AdminPass = types.StringValue("secret")

		state, diags := updateResource(t, f.resource(), plan, versioned(1))
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "changePassword is not allowed")
		assert.Equal(t, int64(1), state.AdminPassVersion.ValueInt64())
	})
}

func TestInstanceUpdateKeepsDoneStepsOnFailure(t *testing.T) {
	f := newServerFake(t)
	f.failTag[preemptibleTag] = http.StatusForbidden
	plan := instanceState()
	plan.Name, plan.Preemptible = types.StringValue("web-2"), types.BoolValue(true)

	state, diags := updateResource(t, f.resource(), plan, instanceState())
	require.True(t, diags.HasError())
	assert.Equal(t, "web-2", state.Name.ValueString(), "the rename is done and stays in the state")
	assert.False(t, state.Preemptible.ValueBool())
}

func TestChanges(t *testing.T) {
	changed, removed := mapChanges(t.Context(), stringMap(map[string]string{"a": "1", "b": "2", "c": "3"}),
		stringMap(map[string]string{"a": "1", "b": "x", "d": "4"}))
	assert.Equal(t, map[string]string{"b": "x", "d": "4"}, changed)
	assert.Equal(t, []string{"c"}, removed)

	added, deleted := setChanges(t.Context(), stringSet("a", "b"), stringSet("b", "c"))
	assert.Equal(t, []string{"c"}, added)
	assert.Equal(t, []string{"a"}, deleted)

	changed, removed = mapChanges(t.Context(), types.MapNull(types.StringType), types.MapNull(types.StringType))
	assert.Empty(t, changed)
	assert.Empty(t, removed)
}
