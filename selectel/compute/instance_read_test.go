package compute

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func networkItems(t *testing.T, state instanceModel) []networkModel {
	t.Helper()
	var items []networkModel
	require.False(t, state.Network.ElementsAs(t.Context(), &items, false).HasError())

	return items
}

func TestInstanceReadPowerState(t *testing.T) {
	for name, test := range map[string]struct {
		status, prior, want string
	}{
		"stopped outside Terraform":            {statusShutoff, powerActive, powerShutoff},
		"paused":                               {statusPaused, powerActive, powerPaused},
		"preempted by the cloud":               {statusOffloaded, powerActive, powerShelved},
		"error":                                {statusError, powerActive, "error"},
		"migrating":                            {"MIGRATING", powerActive, "migrating"},
		"a reboot keeps the power state":       {"REBOOT", powerActive, powerActive},
		"a resize keeps the power state":       {statusResize, powerShutoff, powerShutoff},
		"a rebuild keeps the power state":      {statusRebuild, powerActive, powerActive},
		"a password change keeps active state": {statusPassword, powerActive, powerActive},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServerFake(t)
			f.view["status"] = test.status
			prior := instanceState()
			prior.PowerState = types.StringValue(test.prior)

			state, ok, diags := readResource(t, f.resource(), prior)
			require.False(t, diags.HasError(), "%v", diags)
			require.True(t, ok)
			assert.Equal(t, test.want, state.PowerState.ValueString())
		})
	}
}

func TestInstanceReadOffloadedKeepsZone(t *testing.T) {
	f := newServerFake(t)
	f.view["status"] = statusOffloaded
	// A server that runs on no host has no zone in the API.
	f.view["OS-EXT-AZ:availability_zone"] = ""
	prior := instanceState()
	prior.PowerState = types.StringValue(powerShelved)

	state, ok, diags := readResource(t, f.resource(), prior)
	require.False(t, diags.HasError(), "%v", diags)
	require.True(t, ok)
	assert.Equal(t, prior.AvailabilityZone, state.AvailabilityZone)
	assert.NotEmpty(t, state.AvailabilityZone.ValueString())
}

func TestInstanceRead(t *testing.T) {
	t.Run("an unchanged server has no changes", func(t *testing.T) {
		f := newServerFake(t)

		state, ok, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, instanceState(), state)
		assert.Equal(t, 1, f.count("GET "+serverPath), "the server is read with one request")
	})

	t.Run("attributes follow the API", func(t *testing.T) {
		f := newServerFake(t)
		f.view["name"], f.view["key_name"] = "renamed", "deploy"
		f.view["metadata"] = map[string]string{"owner": "team", "added": "outside"}
		f.view["tags"] = []string{"web", "outside", preemptibleTag}
		f.view["preemptible_forbidden_until"] = "2026-11-20T10:00:00+00:00"
		f.view["server_groups"] = []string{groupID}
		f.view["updated"] = "2026-11-16T10:00:00Z"
		prior := instanceState()
		prior.Metadata = types.MapValueMust(types.StringType, map[string]attr.Value{
			"owner": types.StringValue("old"), "removed": types.StringValue("outside"),
		})
		prior.Tags = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("web"), types.StringValue("removed")})

		state, _, diags := readResource(t, f.resource(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "renamed", state.Name.ValueString())
		assert.Equal(t, "deploy", state.KeyPair.ValueString())
		assert.Equal(t, types.MapValueMust(types.StringType, map[string]attr.Value{"owner": types.StringValue("team")}), state.Metadata,
			"metadata holds only the configured keys; a key removed outside Terraform is a difference")
		assert.Len(t, state.AllMetadata.Elements(), 2)
		assert.Equal(t, types.SetValueMust(types.StringType, []attr.Value{types.StringValue("web")}), state.Tags,
			"a tag added outside Terraform is not in tags; a tag removed outside is a difference that the plan returns")
		assert.Len(t, state.AllTags.Elements(), 3, "all_tags shows every tag, with the preemptible tag")
		assert.True(t, state.Preemptible.ValueBool())
		assert.Equal(t, "2026-11-20T10:00:00+00:00", state.PreemptibleForbiddenUntil.ValueString())
		assert.Equal(t, hints(groupID), state.SchedulerHints)
		assert.Equal(t, "2026-11-16T10:00:00Z", state.Updated.ValueString())
		assert.Equal(t, instanceState().BlockDevice, state.BlockDevice, "block devices are not read back")
	})

	t.Run("a server that left its group", func(t *testing.T) {
		f := newServerFake(t)
		prior := instanceState()
		prior.SchedulerHints = hints(groupID)

		state, _, diags := readResource(t, f.resource(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "", groupOf(t.Context(), state.SchedulerHints).ValueString())
	})

	t.Run("a server that boots from a network volume has no image", func(t *testing.T) {
		f := newServerFake(t)

		state, _, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "", state.ImageID.ValueString())
		assert.Equal(t, "", state.ImageName.ValueString())
		assert.Zero(t, f.count("GET /v2/images/"+imageID))
	})

	t.Run("a deleted image keeps the known image", func(t *testing.T) {
		for name, test := range map[string]struct {
			priorID, priorName, name string
		}{
			"the same image":   {imageID, "Ubuntu 24.04", "Ubuntu 24.04"},
			"an import":        {"", "", ""},
			"a rebuilt server": {"66666666-6666-4666-8666-666666666666", "Debian 12", ""},
		} {
			f := newServerFake(t)
			f.view["image"] = map[string]any{"id": imageID}
			f.fault("GET /v2/images/"+imageID, http.StatusNotFound, "No image found")
			prior := instanceState()
			prior.ImageID, prior.ImageName = types.StringValue(test.priorID), types.StringValue(test.priorName)

			state, _, diags := readResource(t, f.resource(), prior)
			require.False(t, diags.HasError(), "%s: %v", name, diags)
			assert.Equal(t, imageID, state.ImageID.ValueString(), name)
			assert.Equal(t, test.name, state.ImageName.ValueString(), name)
		}
	})

	t.Run("user data follows the cloud server", func(t *testing.T) {
		for name, test := range map[string]struct {
			prior  types.String
			actual any
			want   types.String
		}{
			"the configured text":         {types.StringValue("#cloud-config"), "I2Nsb3VkLWNvbmZpZw==", types.StringValue("#cloud-config")},
			"the configured Base64":       {types.StringValue("I2Nsb3VkLWNvbmZpZw=="), "I2Nsb3VkLWNvbmZpZw==", types.StringValue("I2Nsb3VkLWNvbmZpZw==")},
			"a change outside Terraform":  {types.StringValue("#cloud-config"), "I2Nsb3VkLWNvbmZpZyAy", types.StringValue("#cloud-config 2")},
			"a removal outside Terraform": {types.StringValue("#cloud-config"), nil, types.StringNull()},
			"an import":                   {types.StringNull(), "I2Nsb3VkLWNvbmZpZw==", types.StringValue("#cloud-config")},
			"a server without user data":  {types.StringNull(), nil, types.StringNull()},
			"user data that is not text":  {types.StringNull(), "H4sIAAAAAAAA/w==", types.StringValue("H4sIAAAAAAAA/w==")},
		} {
			f := newServerFake(t)
			f.view["user_data"] = test.actual
			prior := instanceState()
			prior.UserData = test.prior

			state, _, diags := readResource(t, f.resource(), prior)
			require.False(t, diags.HasError(), "%s: %v", name, diags)
			assert.Equal(t, test.want, state.UserData, name)
		}
	})

	t.Run("a flavor is found by name when its ID is not known", func(t *testing.T) {
		f := newServerFake(t)
		prior := instanceState()
		prior.FlavorID = types.StringValue("")

		state, _, diags := readResource(t, f.resource(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "1012", state.FlavorID.ValueString())
	})

	t.Run("a deleted flavor keeps the known flavor", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET /flavors/1012", http.StatusNotFound, "Flavor 1012 could not be found.")
		f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []map[string]any{}})

		state, _, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, instanceState().FlavorID, state.FlavorID, "an unchanged configuration plans no change")
		assert.Equal(t, instanceState().FlavorName, state.FlavorName)
	})

	t.Run("a deleted flavor of another name has no ID", func(t *testing.T) {
		f := newServerFake(t)
		f.view["flavor"] = map[string]any{"original_name": "deleted-flavor"}
		f.fault("GET /flavors/1012", http.StatusNotFound, "Flavor 1012 could not be found.")

		state, _, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "", state.FlavorID.ValueString())
		assert.Equal(t, "deleted-flavor", state.FlavorName.ValueString(), "the name is the one the API reports")
	})

	t.Run("a failed flavor list is an error", func(t *testing.T) {
		f := newServerFake(t)
		f.view["flavor"] = map[string]any{"original_name": "other"}
		f.fault("GET /flavors/detail", http.StatusInternalServerError, "failure")

		state, ok, diags := readResource(t, f.resource(), instanceState())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, instanceState(), state)
	})

	t.Run("a deleted server leaves the state", func(t *testing.T) {
		f := newServerFake(t)
		f.deleted = true

		_, ok, diags := readResource(t, f.resource(), instanceState())
		assert.False(t, diags.HasError())
		assert.False(t, ok)
	})

	t.Run("a server that the API still shows as deleted leaves the state", func(t *testing.T) {
		f := newServerFake(t)
		f.view["status"] = "DELETED"

		_, ok, diags := readResource(t, f.resource(), instanceState())
		assert.False(t, diags.HasError(), "%v", diags)
		assert.False(t, ok)
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newServerFake(t)
			f.fault("GET "+serverPath, status, "failure")

			state, ok, diags := readResource(t, f.resource(), instanceState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, instanceState(), state)
		})
	}
}

func TestInstanceReadNetworks(t *testing.T) {
	extraPort := "77777777-7777-4777-8777-777777777777"

	t.Run("an interface attached later is not listed", func(t *testing.T) {
		for _, network := range []string{networkID, otherGroup} {
			f := newServerFake(t)
			f.interfaces = append(f.interfaces, apiInterface(extraPort, network, "fa:16:3e:00:00:02", "10.0.0.6"))

			state, _, diags := readResource(t, f.resource(), instanceState())
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, instanceState().Network, state.Network, "the plan of the server stays empty")
		}
	})

	t.Run("a server with a network mode lists every interface", func(t *testing.T) {
		f := newServerFake(t)
		prior := instanceState()
		prior.Network = types.ListValueMust(networkObject, []attr.Value{})
		prior.NetworkMode = types.StringValue(networkNone)

		state, _, diags := readResource(t, f.resource(), prior)
		require.False(t, diags.HasError(), "%v", diags)
		items := networkItems(t, state)
		require.Len(t, items, 1)
		assert.Equal(t, portID, items[0].Port.ValueString())
		assert.Equal(t, networkID, items[0].UUID.ValueString())
		assert.Equal(t, "net", items[0].Name.ValueString())
	})

	t.Run("the last interface of a network detached outside removes the item", func(t *testing.T) {
		f := newServerFake(t)
		f.interfaces = nil
		f.view["addresses"] = map[string]any{}

		state, _, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Empty(t, networkItems(t, state), "the changed list replaces the server in the plan")
	})

	t.Run("another interface of the same network keeps the item with its port", func(t *testing.T) {
		f := newServerFake(t)
		f.interfaces = []map[string]any{apiInterface(extraPort, networkID, "fa:16:3e:00:00:02", "10.0.0.6")}
		f.view["addresses"] = map[string]any{"net": []map[string]any{
			{"addr": "10.0.0.6", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:02"},
		}}

		state, _, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		items := networkItems(t, state)
		require.Len(t, items, 1)
		assert.Equal(t, portID, items[0].Port.ValueString(), "the port stays as it is in the state")
		assert.Equal(t, "10.0.0.6", items[0].FixedIPv4.ValueString())
		assert.Equal(t, "fa:16:3e:00:00:02", items[0].MAC.ValueString())
		require.Len(t, diags.Warnings(), 1, "the port that is no longer attached gets a warning")
		assert.Equal(t, "Network port changed outside Terraform", diags.Warnings()[0].Summary())
		assert.Contains(t, diags.Warnings()[0].Detail(), "Port "+portID+" is not attached")
		assert.Contains(t, diags.Warnings()[0].Detail(), "uses port "+extraPort)
	})

	t.Run("the name of a network stays while the addresses do not report it", func(t *testing.T) {
		for name, test := range map[string]struct {
			addresses map[string]any
			want      string
		}{
			"a port without addresses": {map[string]any{}, "net"},
			"a renamed network": {map[string]any{"net-2": []map[string]any{
				{"addr": "10.0.0.5", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:01"},
			}}, "net-2"},
		} {
			f := newServerFake(t)
			f.view["addresses"] = test.addresses

			state, _, diags := readResource(t, f.resource(), instanceState())
			require.False(t, diags.HasError(), "%v", diags)
			items := networkItems(t, state)
			require.Len(t, items, 1, name)
			assert.Equal(t, test.want, items[0].Name.ValueString(), name)
		}
	})

	t.Run("items of one network keep their interfaces whatever the API order", func(t *testing.T) {
		second := networkModel{
			UUID: types.StringValue(networkID), Name: types.StringValue("net"), Port: types.StringValue(extraPort),
			FixedIPv4: types.StringValue("10.0.0.6"), FixedIPv6: types.StringValue(""), MAC: types.StringValue("fa:16:3e:00:00:02"),
			AccessNetwork: types.BoolValue(false),
		}
		for name, change := range map[string]func(*networkModel){
			"known ports":                      func(*networkModel) {},
			"addresses before ports are known": func(item *networkModel) { item.Port = types.StringUnknown() },
		} {
			f := newServerFake(t)
			// The API lists the interface of the second item first.
			f.interfaces = []map[string]any{
				apiInterface(extraPort, networkID, "fa:16:3e:00:00:02", "10.0.0.6"),
				apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.5"),
			}
			f.view["addresses"] = map[string]any{"net": []map[string]any{
				{"addr": "10.0.0.6", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:02"},
				{"addr": "10.0.0.5", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:01"},
			}}
			prior := instanceState()
			items := networkItems(t, prior)
			items = append(items, second)
			for i := range items {
				change(&items[i])
			}
			prior.Network = networks(items...)

			state, _, diags := readResource(t, f.resource(), prior)
			require.False(t, diags.HasError(), "%v", diags)
			got := networkItems(t, state)
			require.Len(t, got, 2, name)
			assert.Equal(t, []string{portID, extraPort}, []string{got[0].Port.ValueString(), got[1].Port.ValueString()}, name)
			assert.Equal(t, []string{"10.0.0.5", "10.0.0.6"}, []string{got[0].FixedIPv4.ValueString(), got[1].FixedIPv4.ValueString()}, name)
		}
	})

	t.Run("a failed interface list keeps the state", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath+"/os-interface", http.StatusInternalServerError, "failure")

		state, ok, diags := readResource(t, f.resource(), instanceState())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, instanceState(), state)
	})
}

func TestInstanceDelete(t *testing.T) {
	t.Run("deletes the server and waits until it is gone", func(t *testing.T) {
		f := newServerFake(t)
		reads := 0
		f.on("DELETE "+serverPath, func(w http.ResponseWriter, _ []byte) { w.WriteHeader(http.StatusNoContent) })
		f.on("GET "+serverPath, func(w http.ResponseWriter, _ []byte) {
			reads++
			if reads < 3 {
				f.reply(w, http.StatusOK, map[string]any{"server": map[string]any{"id": serverID, "status": statusActive}})
				return
			}
			f.deleted = true
			f.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "gone"}})
		})

		diags := deleteResource(t, f.resource(), instanceState())
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 3, reads)
		assert.Empty(t, f.actions, "no stop without stop_before_destroy")
	})

	t.Run("a server that is already gone", func(t *testing.T) {
		f := newServerFake(t)
		f.deleted = true
		f.fault("DELETE "+serverPath, http.StatusNotFound, "Instance could not be found.")

		assert.False(t, deleteResource(t, f.resource(), instanceState()).HasError())
		assert.Equal(t, 1, f.count("GET "+serversPath+"/detail"), "the list confirms the absence")
	})

	t.Run("a rejected deletion keeps the resource", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("DELETE "+serverPath, http.StatusConflict, "Instance is locked")

		diags := deleteResource(t, f.resource(), instanceState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Instance is locked")
	})

	t.Run("stop_before_destroy stops the server first", func(t *testing.T) {
		f := newServerFake(t)
		prior := instanceState()
		prior.StopBeforeDestroy = types.BoolValue(true)

		diags := deleteResource(t, f.resource(), prior)
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"os-stop"}, f.actions)
		assert.Equal(t, []string{"POST " + actionPath, "GET " + serverPath, "DELETE " + serverPath},
			[]string{f.calls[0], f.calls[1], f.calls[2]}, "the stop comes before the deletion")
	})

	t.Run("a failed stop does not prevent the deletion", func(t *testing.T) {
		f := newServerFake(t)
		f.failAction["os-stop"] = http.StatusConflict
		prior := instanceState()
		prior.StopBeforeDestroy = types.BoolValue(true)

		diags := deleteResource(t, f.resource(), prior)
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 1, diags.WarningsCount())
		assert.Equal(t, 1, f.count("DELETE "+serverPath))
	})
}
