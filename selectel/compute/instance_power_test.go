package compute

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func powered(state string) instanceModel {
	model := instanceState()
	model.PowerState = types.StringValue(state)

	return model
}

func TestInstanceUpdatePowerState(t *testing.T) {
	for name, test := range map[string]struct {
		status, from, to string
		actions          []string
	}{
		"stop":                {statusActive, powerActive, powerShutoff, []string{"os-stop"}},
		"start":               {statusShutoff, powerShutoff, powerActive, []string{"os-start"}},
		"pause":               {statusActive, powerActive, powerPaused, []string{"pause"}},
		"unpause":             {statusPaused, powerPaused, powerActive, []string{"unpause"}},
		"shelve":              {statusActive, powerActive, powerShelved, []string{"shelve"}},
		"shelve of a stopped": {statusShutoff, powerShutoff, powerShelved, []string{"shelve"}},
		"unshelve":            {statusOffloaded, powerShelved, powerActive, []string{"unshelve"}},
		"paused to stopped":   {statusPaused, powerPaused, powerShutoff, []string{"unpause", "os-stop"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServerFake(t)
			f.view["status"] = test.status

			state, diags := updateResource(t, f.resource(), powered(test.to), powered(test.from))
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, test.actions, f.actions)
			assert.Equal(t, test.to, state.PowerState.ValueString())
			assert.Equal(t, serverID, state.ID.ValueString(), "the server is not replaced")
		})
	}

	t.Run("a refused transition shows the actual state", func(t *testing.T) {
		for _, action := range []string{"shelve", "os-stop", "pause"} {
			f := newServerFake(t)
			f.failAction[action] = http.StatusForbidden
			wanted := map[string]string{"shelve": powerShelved, "os-stop": powerShutoff, "pause": powerPaused}[action]

			state, diags := updateResource(t, f.resource(), powered(wanted), powered(powerActive))
			require.True(t, diags.HasError())
			assert.Contains(t, diags[0].Detail(), action+" is not allowed")
			assert.Equal(t, powerActive, state.PowerState.ValueString())
			assert.Equal(t, serverID, state.ID.ValueString())
		}
	})
}

func TestInstanceUpdateOrder(t *testing.T) {
	t.Run("leaving active comes last", func(t *testing.T) {
		f := newServerFake(t)
		plan := powered(powerShutoff)
		plan.Name = types.StringValue("web-2")
		plan.Metadata = stringMap(map[string]string{"owner": "team"})
		plan.Tags = stringSet("web")

		_, diags := updateResource(t, f.resource(), plan, powered(powerActive))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{
			"PUT " + serverPath, "POST " + serverPath + "/metadata", "PUT " + serverPath + "/tags/web", "POST " + actionPath,
		}, f.writes())
		assert.Equal(t, []string{"os-stop"}, f.actions)
	})

	t.Run("entering active comes first", func(t *testing.T) {
		f := newServerFake(t)
		f.view["status"] = statusShutoff
		plan := powered(powerActive)
		plan.Name = types.StringValue("web-2")
		plan.AdminPassVersion, plan.AdminPass = types.Int64Value(1), types.StringValue("secret")

		_, diags := updateResource(t, f.resource(), plan, powered(powerShutoff))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"POST " + actionPath, "PUT " + serverPath, "POST " + actionPath}, f.writes())
		assert.Equal(t, []string{"os-start", "changePassword"}, f.actions, "the password is changed on a running server")
	})
}

func resized() instanceModel {
	plan := instanceState()
	plan.FlavorID, plan.FlavorName = types.StringValue("1013"), types.StringUnknown()

	return plan
}

func TestInstanceUpdateFlavor(t *testing.T) {
	t.Run("the resource confirms the resize", func(t *testing.T) {
		f := newServerFake(t)

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"resize", "confirmResize"}, f.actions)
		assert.JSONEq(t, `{"confirmResize": null}`, f.lastBody("POST "+actionPath))
		assert.Equal(t, "1013", state.FlavorID.ValueString())
		assert.Equal(t, "SL1.2-2048", state.FlavorName.ValueString())
		assert.Equal(t, serverID, state.ID.ValueString())
		assert.Equal(t, powerActive, state.PowerState.ValueString())
	})

	t.Run("a stopped server returns to its state", func(t *testing.T) {
		f := newServerFake(t)
		f.view["status"], f.settled = statusShutoff, statusShutoff
		plan := resized()
		plan.PowerState = types.StringValue(powerShutoff)

		state, diags := updateResource(t, f.resource(), plan, powered(powerShutoff))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"resize", "confirmResize"}, f.actions)
		assert.Equal(t, powerShutoff, state.PowerState.ValueString())
	})

	t.Run("the cloud confirms the resize before the resource sees it", func(t *testing.T) {
		f := newServerFake(t)
		f.resizeOutcome = "confirmed by the cloud"

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"resize"}, f.actions, "no confirmation is needed")
		assert.Equal(t, "1013", state.FlavorID.ValueString())
	})

	t.Run("the cloud confirms the resize together with the resource", func(t *testing.T) {
		f := newServerFake(t)
		f.confirmConflict = true

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"resize", "confirmResize"}, f.actions)
		assert.Equal(t, "1013", state.FlavorID.ValueString(), "a conflict with the new flavor in place is a success")
	})

	t.Run("a resize that was not performed keeps the flavor", func(t *testing.T) {
		f := newServerFake(t)
		f.resizeOutcome = "reverted"

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "was not performed")
		assert.Contains(t, diags[0].Detail(), "Flavor's disk type does not match")
		assert.Equal(t, "1012", state.FlavorID.ValueString())
		assert.Equal(t, flavorName, state.FlavorName.ValueString())
	})

	t.Run("a refused resize keeps the flavor", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["resize"] = http.StatusBadRequest

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "resize is not allowed")
		assert.Equal(t, "1012", state.FlavorID.ValueString())
	})

	t.Run("a server in error shows the reason", func(t *testing.T) {
		f := newServerFake(t)
		f.resizeOutcome = "error"

		state, diags := updateResource(t, f.resource(), resized(), instanceState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "No valid host was found.")
		assert.Equal(t, "1012", state.FlavorID.ValueString())
	})
}

func TestInstanceUpdateRebuild(t *testing.T) {
	onImage := func() instanceModel {
		model := instanceState()
		model.ImageID, model.ImageName = types.StringValue(imageID), types.StringValue("Ubuntu 24.04")
		model.BlockDevice = types.ListNull(blockDeviceObject)

		return model
	}
	newImage := "88888888-8888-4888-8888-888888888888"
	plan := onImage()
	plan.ImageID, plan.ImageName = types.StringValue(newImage), types.StringUnknown()

	t.Run("a new image rebuilds the server", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.answer("GET /v2/images/"+newImage, http.StatusOK, map[string]any{"id": newImage, "name": "Debian 13", "status": "active"})

		state, diags := updateResource(t, f.resource(), plan, onImage())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"rebuild"}, f.actions)
		assert.JSONEq(t, `{"rebuild": {"imageRef": "`+newImage+`"}}`, f.lastBody("POST "+actionPath))
		assert.Equal(t, newImage, state.ImageID.ValueString())
		assert.Equal(t, "Debian 13", state.ImageName.ValueString())
		assert.Equal(t, serverID, state.ID.ValueString())
	})

	t.Run("a refused rebuild keeps the image", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.failAction["rebuild"] = http.StatusConflict

		state, diags := updateResource(t, f.resource(), plan, onImage())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "rebuild is not allowed")
		assert.Equal(t, imageID, state.ImageID.ValueString())
		assert.Equal(t, serverID, state.ID.ValueString())
	})
}
