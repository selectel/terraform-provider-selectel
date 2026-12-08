package compute

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInstanceWaitTransientErrors checks that a temporary error of a status
// read during a wait continues the wait instead of failing the operation.
func TestInstanceWaitTransientErrors(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		f := newServerFake(t)
		f.transient, f.statuses = 2, []string{statusBuild}

		state, ok, diags := createResource(t, f.resource(), instancePlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, serverID, state.ID.ValueString())
		assert.Equal(t, 1, f.count("POST "+serversPath), "the request is not repeated")
		assert.Zero(t, f.unstable, "the temporary errors were served")
	})

	t.Run("stop", func(t *testing.T) {
		f := newServerFake(t)
		f.transient = 2

		state, diags := updateResource(t, f.resource(), powered(powerShutoff), powered(powerActive))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, powerShutoff, state.PowerState.ValueString())
		assert.Zero(t, f.unstable, "the temporary errors were served")
	})

	t.Run("resize", func(t *testing.T) {
		f := newServerFake(t)
		f.transient = 2

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"resize", "confirmResize"}, f.actions)
		assert.Equal(t, "1013", state.FlavorID.ValueString())
		assert.Zero(t, f.unstable, "the temporary errors were served")
	})

	t.Run("the end of the preemptible mode", func(t *testing.T) {
		f := newServerFake(t)
		f.transient = 2
		f.view["tags"] = []string{preemptibleTag}
		prior := instanceState()
		prior.Preemptible = types.BoolValue(true)

		state, diags := updateResource(t, f.resource(), instanceState(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, forbidTime, state.PreemptibleForbiddenUntil.ValueString())
		assert.Zero(t, f.unstable, "the temporary errors were served")
	})

	t.Run("delete", func(t *testing.T) {
		f := newServerFake(t)
		f.transient = 2

		require.False(t, deleteResource(t, f.resource(), instanceState()).HasError())
		assert.True(t, f.deleted)
		assert.Zero(t, f.unstable, "the temporary errors were served")
	})
}

func TestInstanceDeleteWaitTimeout(t *testing.T) {
	f := newServerFake(t)
	f.on("DELETE "+serverPath, func(w http.ResponseWriter, _ []byte) { w.WriteHeader(http.StatusNoContent) })
	prior := instanceState()
	prior.Timeouts = timeouts.Value{Object: types.ObjectValueMust(
		map[string]attr.Type{"create": types.StringType, "update": types.StringType, "delete": types.StringType},
		map[string]attr.Value{"create": types.StringNull(), "update": types.StringNull(), "delete": types.StringValue("50ms")},
	)}

	diags := deleteResource(t, f.resource(), prior)
	require.True(t, diags.HasError(), "an accepted deletion that does not finish is an error")
	assert.Contains(t, diags[0].Detail(), "wait for deleted cloud server")
}
