package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// instancePlan is the plan of instanceConfig: the computed values are unknown.
func instancePlan() instanceModel {
	plan := instanceConfig()
	plan.ID, plan.FlavorName = types.StringUnknown(), types.StringUnknown()
	plan.ImageID, plan.ImageName = types.StringUnknown(), types.StringUnknown()
	plan.AvailabilityZone, plan.KeyPair, plan.ConfigDrive = types.StringUnknown(), types.StringUnknown(), types.BoolUnknown()
	plan.AllMetadata, plan.AllTags = types.MapUnknown(types.StringType), types.SetUnknown(types.StringType)
	plan.Preemptible, plan.PreemptibleForbiddenUntil = types.BoolValue(false), types.StringUnknown()
	plan.PowerState = types.StringValue(powerActive)
	plan.Network = networks(plannedNetwork(networkModel{Port: types.StringValue(portID)}))
	plan.AccessIPv4, plan.AccessIPv6 = types.StringUnknown(), types.StringUnknown()
	plan.StopBeforeDestroy = types.BoolValue(false)
	plan.Created, plan.Updated = types.StringUnknown(), types.StringUnknown()

	return plan
}

// plannedNetwork is a configured network item with its computed values unknown.
func plannedNetwork(item networkModel) networkModel {
	for _, value := range []*types.String{&item.UUID, &item.Name, &item.Port, &item.FixedIPv4, &item.FixedIPv6, &item.MAC} {
		if value.IsNull() {
			*value = types.StringUnknown()
		}
	}
	if item.AccessNetwork.IsNull() {
		item.AccessNetwork = types.BoolValue(false)
	}

	return item
}

func TestInstanceCreate(t *testing.T) {
	t.Run("a server on a port that boots from a network volume", func(t *testing.T) {
		f := newServerFake(t)
		f.statuses = []string{statusBuild, statusBuild}

		state, ok, diags := createResource(t, f.resource(), instancePlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, instanceState(), state)
		assert.Equal(t, map[string]any{
			"name": "web", "flavorRef": "1012",
			"networks": []any{map[string]any{"port": portID}},
			"block_device_mapping_v2": []any{map[string]any{
				"source_type": "image", "destination_type": "volume", "uuid": imageID, "boot_index": float64(0),
				"volume_size": float64(10), "delete_on_termination": false,
			}},
		}, f.createBody(), "no image, no security groups, no password")
		assert.Equal(t, 1, f.count("POST "+serversPath))
		assert.Empty(t, f.actions)
	})

	t.Run("a network mode instead of networks", func(t *testing.T) {
		for mode, interfaces := range map[string][]map[string]any{
			networkNone: {},
			networkAuto: {apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.5")},
		} {
			f := newServerFake(t)
			f.interfaces = interfaces
			if len(interfaces) == 0 {
				f.view["addresses"] = map[string]any{}
			}
			plan := instancePlan()
			plan.Network, plan.NetworkMode = types.ListUnknown(networkObject), types.StringValue(mode)

			state, ok, diags := createResource(t, f.resource(), plan)
			require.False(t, diags.HasError(), "%s: %v", mode, diags)
			require.True(t, ok, mode)
			assert.Equal(t, mode, f.createBody()["networks"], "the API takes the mode in place of the networks")
			assert.Equal(t, mode, state.NetworkMode.ValueString())
			var items []networkModel
			require.False(t, state.Network.ElementsAs(context.Background(), &items, false).HasError())
			require.Len(t, items, len(interfaces), mode)
			for _, item := range items {
				assert.Equal(t, portID, item.Port.ValueString(), "the interface that the cloud chose")
				assert.Equal(t, networkID, item.UUID.ValueString())
			}
		}
	})

	t.Run("names of the flavor, the image and the network are resolved before the request", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.view["key_name"], f.view["config_drive"] = "deploy", "True"
		plan := instancePlan()
		plan.FlavorID, plan.FlavorName = types.StringUnknown(), types.StringValue(flavorName)
		plan.ImageName, plan.BlockDevice = types.StringValue("Ubuntu 24.04"), types.ListNull(blockDeviceObject)
		plan.Network = networks(plannedNetwork(networkModel{Name: types.StringValue("net"), FixedIPv4: types.StringValue("10.0.0.5")}))
		plan.KeyPair, plan.ConfigDrive = types.StringValue("deploy"), types.BoolValue(true)
		plan.AvailabilityZone = types.StringValue("ru-9a")
		plan.UserData = types.StringValue("#cloud-config")
		plan.Metadata = types.MapValueMust(types.StringType, map[string]attr.Value{"owner": types.StringValue("team")})
		f.view["metadata"] = map[string]string{"owner": "team"}

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "1012", state.FlavorID.ValueString())
		assert.Equal(t, flavorName, state.FlavorName.ValueString())
		assert.Equal(t, imageID, state.ImageID.ValueString())
		assert.Equal(t, "Ubuntu 24.04", state.ImageName.ValueString())
		assert.Equal(t, "#cloud-config", state.UserData.ValueString(), "user_data stays as configured")
		body := f.createBody()
		assert.Equal(t, "1012", body["flavorRef"])
		assert.Equal(t, imageID, body["imageRef"])
		assert.Equal(t, []any{map[string]any{"uuid": networkID, "fixed_ip": "10.0.0.5"}}, body["networks"])
		assert.Equal(t, "I2Nsb3VkLWNvbmZpZw==", body["user_data"])
		assert.Equal(t, "deploy", body["key_name"])
		assert.Equal(t, true, body["config_drive"])
		assert.Equal(t, "ru-9a", body["availability_zone"])
		assert.Equal(t, map[string]any{"owner": "team"}, body["metadata"])
	})

	t.Run("a network known by its name keeps its ID while the addresses do not show it", func(t *testing.T) {
		f := newServerFake(t)
		// The port has no address yet, so the server addresses do not name its network.
		f.view["addresses"] = map[string]any{}
		plan := instancePlan()
		plan.Network = networks(plannedNetwork(networkModel{Name: types.StringValue("net")}))

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		items := networkItems(t, state)
		require.Len(t, items, 1, "the item is matched by the network ID")
		assert.Equal(t, networkID, items[0].UUID.ValueString())
		assert.Equal(t, "net", items[0].Name.ValueString())
		assert.Equal(t, portID, items[0].Port.ValueString())
	})

	t.Run("a port with the name of its network sends only the port", func(t *testing.T) {
		f := newServerFake(t)
		f.answer("GET /v2.0/ports/"+portID, http.StatusOK, map[string]any{"port": map[string]any{"id": portID, "network_id": networkID}})
		f.answer("GET /v2.0/networks/"+networkID, http.StatusOK, map[string]any{"network": map[string]any{"id": networkID, "name": "net"}})
		plan := instancePlan()
		plan.Network = networks(plannedNetwork(networkModel{
			UUID: types.StringValue(networkID), Port: types.StringValue(portID), Name: types.StringValue("net"),
		}))

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []any{map[string]any{"uuid": networkID, "port": portID}}, f.createBody()["networks"])
		items := networkItems(t, state)
		require.Len(t, items, 1)
		assert.Equal(t, "net", items[0].Name.ValueString())
	})

	t.Run("flavor_id with the name of the same flavor is read by its ID", func(t *testing.T) {
		f := newServerFake(t)
		plan := instancePlan()
		plan.FlavorID, plan.FlavorName = types.StringValue("1012"), types.StringValue(flavorName)

		_, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "1012", f.createBody()["flavorRef"])
		assert.Zero(t, f.count("GET /flavors/detail"), "the flavor is not searched by name")
	})

	t.Run("an ID and a name of different objects stop the creation", func(t *testing.T) {
		for name, change := range map[string]func(*instanceModel){
			"flavor": func(m *instanceModel) { m.FlavorName = types.StringValue("SL1.2-2048") },
			"image": func(m *instanceModel) {
				m.BlockDevice = devices()
				m.ImageID, m.ImageName = types.StringValue(imageID), types.StringValue("Debian 12")
			},
		} {
			f := newServerFake(t)
			plan := instancePlan()
			change(&plan)

			_, ok, diags := createResource(t, f.resource(), plan)
			require.True(t, diags.HasError(), name)
			assert.False(t, ok, name)
			assert.Contains(t, diags[0].Detail(), "set only one of "+name+"_id and "+name+"_name", name)
			assert.Zero(t, f.count("POST "+serversPath), name)
		}
	})

	t.Run("an extra blank volume, a group, a preemptible server and a password", func(t *testing.T) {
		f := newServerFake(t)
		f.view["tags"] = []string{"web", preemptibleTag}
		f.view["server_groups"] = []string{groupID}
		extra := blockDeviceModel{
			SourceType: types.StringValue(sourceBlank), DestinationType: types.StringValue(destVolume),
			VolumeSize: types.Int64Value(5), BootIndex: types.Int64Value(-1), DeleteOnTermination: types.BoolValue(true),
		}
		plan := instancePlan()
		plan.BlockDevice = devices(bootVolume(), extra)
		plan.SchedulerHints = hints(groupID)
		plan.Preemptible = types.BoolValue(true)
		plan.Tags = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("web")})
		plan.AdminPass, plan.AdminPassVersion = types.StringValue("secret"), types.Int64Value(1)

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		body := f.createBody()
		assert.Len(t, body["block_device_mapping_v2"], 2)
		assert.Equal(t, map[string]any{"group": groupID}, body["os:scheduler_hints"])
		assert.ElementsMatch(t, []any{"web", preemptibleTag}, body["tags"])
		assert.Equal(t, "secret", body["adminPass"])
		assert.NotContains(t, body, "security_groups")

		assert.True(t, state.Preemptible.ValueBool())
		assert.Equal(t, plan.Tags, state.Tags, "tags do not show the preemptible tag")
		assert.Len(t, state.AllTags.Elements(), 2)
		assert.Equal(t, hints(groupID), state.SchedulerHints)
		assert.True(t, state.AdminPass.IsNull(), "the password is not stored")
		assert.Equal(t, int64(1), state.AdminPassVersion.ValueInt64())
	})

	t.Run("the access network gives the access address", func(t *testing.T) {
		f := newServerFake(t)
		second := "77777777-7777-4777-8777-777777777777"
		f.interfaces = append(f.interfaces, apiInterface(second, otherGroup, "fa:16:3e:00:00:02", "192.168.0.7"))
		f.view["addresses"].(map[string]any)["public"] = []map[string]any{
			{"addr": "192.168.0.7", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:02"},
		}
		plan := instancePlan()
		plan.Network = networks(
			plannedNetwork(networkModel{Port: types.StringValue(portID)}),
			plannedNetwork(networkModel{Port: types.StringValue(second), AccessNetwork: types.BoolValue(true)}),
		)

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "192.168.0.7", state.AccessIPv4.ValueString())
		var items []networkModel
		require.False(t, state.Network.ElementsAs(t.Context(), &items, false).HasError())
		require.Len(t, items, 2)
		assert.Equal(t, "public", items[1].Name.ValueString())
		assert.Equal(t, otherGroup, items[1].UUID.ValueString())
		assert.Equal(t, "fa:16:3e:00:00:02", items[1].MAC.ValueString())
	})

	t.Run("a server created stopped", func(t *testing.T) {
		f := newServerFake(t)
		f.statuses = []string{statusBuild}
		plan := instancePlan()
		plan.PowerState = types.StringValue(powerShutoff)

		state, _, diags := createResource(t, f.resource(), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"os-stop"}, f.actions)
		assert.Equal(t, powerShutoff, state.PowerState.ValueString())
	})
}

func TestInstanceCreateRejectedBeforeRequest(t *testing.T) {
	twoFlavors := func(f *serverFake) {
		f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []map[string]any{
			listedFlavor("1012", flavorName, 1, 1024, 0, true),
			listedFlavor("private", flavorName, 1, 1024, 0, false),
		}})
	}
	networkNamed := func(item networkModel) func(*instanceModel) {
		return func(m *instanceModel) { m.Network = networks(plannedNetwork(item)) }
	}
	theNetwork := func(f *serverFake) {
		f.answer("GET /v2.0/networks/"+networkID, http.StatusOK, map[string]any{"network": map[string]any{"id": networkID, "name": "net"}})
		f.answer("GET /v2.0/ports/"+portID, http.StatusOK, map[string]any{"port": map[string]any{"id": portID, "network_id": networkID}})
	}
	for name, test := range map[string]struct {
		change func(*instanceModel)
		detail string
		cloud  func(*serverFake)
	}{
		"no flavor": {
			func(m *instanceModel) { m.FlavorID = types.StringUnknown() },
			"set flavor_id or flavor_name",
			nil,
		},
		"an unknown flavor name": {
			func(m *instanceModel) { m.FlavorID, m.FlavorName = types.StringUnknown(), types.StringValue("absent") },
			`flavor "absent" is not found`,
			nil,
		},
		"an unknown image name": {
			func(m *instanceModel) { m.ImageName = types.StringValue("absent") },
			`image "absent" is not found`,
			nil,
		},
		"an ambiguous flavor name": {
			func(m *instanceModel) {
				m.FlavorID, m.FlavorName = types.StringUnknown(), types.StringValue(flavorName)
			},
			`2 flavors have the name "SL1.1-1024"; set flavor_id`,
			twoFlavors,
		},
		"a flavor ID with another flavor name": {
			func(m *instanceModel) {
				m.FlavorID, m.FlavorName = types.StringValue("1012"), types.StringValue("SL1.2-2048")
			},
			`flavor 1012 has the name "SL1.1-1024", not "SL1.2-2048"`,
			nil,
		},
		"an image ID with another image name": {
			func(m *instanceModel) {
				m.ImageID, m.ImageName = types.StringValue(imageID), types.StringValue("Debian 12")
				m.BlockDevice = types.ListNull(blockDeviceObject)
			},
			`has the name "Ubuntu 24.04", not "Debian 12"`,
			nil,
		},
		"an unknown network name": {
			networkNamed(networkModel{Name: types.StringValue("absent")}),
			`network "absent" is not found`,
			func(f *serverFake) {
				f.answer("GET /v2.0/networks", http.StatusOK, map[string]any{"networks": []any{}})
			},
		},
		"an ambiguous network name": {
			networkNamed(networkModel{Name: types.StringValue("net")}),
			`2 networks have the name "net"; set uuid`,
			func(f *serverFake) {
				f.answer("GET /v2.0/networks", http.StatusOK, map[string]any{"networks": []map[string]any{
					{"id": networkID, "name": "net"}, {"id": otherGroup, "name": "net"},
				}})
			},
		},
		"a network ID with another network name": {
			networkNamed(networkModel{UUID: types.StringValue(networkID), Name: types.StringValue("other")}),
			`has the name "net", not "other"; set only one of uuid, name and port`,
			theNetwork,
		},
		"a port with another network name": {
			networkNamed(networkModel{Port: types.StringValue(portID), Name: types.StringValue("other")}),
			`has the name "net", not "other"; set only one of uuid, name and port`,
			theNetwork,
		},
		"a port in another network": {
			networkNamed(networkModel{UUID: types.StringValue(otherGroup), Port: types.StringValue(portID)}),
			"set only one of uuid and port",
			theNetwork,
		},
		"a blank local device without a size": {
			func(m *instanceModel) {
				m.BlockDevice = devices(blockDeviceModel{
					SourceType: types.StringValue(sourceBlank), DestinationType: types.StringValue(destLocal),
					BootIndex: types.Int64Value(-1), VolumeSize: types.Int64Null(),
				})
			},
			"volume_size is required for a blank local device",
			nil,
		},
		"a network item without uuid, name and port": {
			func(m *instanceModel) { m.Network = networks(plannedNetwork(networkModel{})) },
			"set uuid, name or port",
			nil,
		},
		"an image to a network volume without a size": {
			func(m *instanceModel) {
				device := bootVolume()
				device.VolumeSize = types.Int64Null()
				m.BlockDevice = devices(device)
			},
			"volume_size is required",
			nil,
		},
		"a source without uuid": {
			func(m *instanceModel) {
				device := bootVolume()
				device.UUID = types.StringNull()
				m.BlockDevice = devices(device)
			},
			"uuid is required",
			nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newServerFake(t)
			f.answer("GET /v2/images", http.StatusOK, map[string]any{"images": []any{}})
			if test.cloud != nil {
				test.cloud(f)
			}
			plan := instancePlan()
			test.change(&plan)

			_, ok, diags := createResource(t, f.resource(), plan)
			require.True(t, diags.HasError())
			assert.False(t, ok)
			assert.Contains(t, diags[0].Detail(), test.detail)
			assert.Zero(t, f.count("POST "+serversPath), "the server is not created")
		})
	}

	t.Run("an ambiguous image name", func(t *testing.T) {
		f := newServerFake(t)
		f.answer("GET /v2/images", http.StatusOK, map[string]any{"images": []map[string]any{
			{"id": imageID, "name": "Ubuntu 24.04", "status": "active"},
			{"id": otherGroup, "name": "Ubuntu 24.04", "status": "active"},
		}})
		plan := instancePlan()
		plan.ImageName, plan.BlockDevice = types.StringValue("Ubuntu 24.04"), types.ListNull(blockDeviceObject)

		_, ok, diags := createResource(t, f.resource(), plan)
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "set image_id")
		assert.Zero(t, f.count("POST "+serversPath))
	})
}

func TestInstanceCreateFailures(t *testing.T) {
	for name, test := range map[string]struct {
		status  int
		message string
	}{
		"a quota":                             {http.StatusForbidden, "Quota exceeded for instances."},
		"an image on a flavor without a disk": {http.StatusForbidden, "It is restricted to create image-backed server with zero disk flavor"},
		"a boot volume on a local-disk flavor": {
			http.StatusForbidden, "It is restricted to create volume-backed server with non zero disk flavor",
		},
		"an invalid request": {http.StatusBadRequest, "Invalid key_name provided."},
	} {
		t.Run(name+" is rejected without a state", func(t *testing.T) {
			f := newServerFake(t)
			f.fault("POST "+serversPath, test.status, test.message)

			_, ok, diags := createResource(t, f.resource(), instancePlan())
			require.True(t, diags.HasError())
			assert.False(t, ok)
			assert.Equal(t, "Create cloud server", diags[0].Summary())
			assert.Contains(t, diags[0].Detail(), test.message)
			assert.Equal(t, 1, f.count("POST "+serversPath))
		})
	}

	t.Run("a server error leaves the outcome uncertain", func(t *testing.T) {
		for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable} {
			f := newServerFake(t)
			f.fault("POST "+serversPath, status, "failure")

			state, ok, diags := createResource(t, f.resource(), instancePlan())
			require.True(t, diags.HasError())
			require.True(t, ok, "the state keeps the creation token")
			token := f.createToken()
			require.NotEmpty(t, token)
			assert.Equal(t, pendingPrefix+token, state.ID.ValueString())
			assert.Equal(t, "Cloud server creation outcome is uncertain", diags[0].Summary())
			assert.Contains(t, diags[0].Detail(), "Refresh to find the cloud server")
			assert.Equal(t, 1, f.count("POST "+serversPath), "the request is not repeated")
		}
	})

	t.Run("a response without an ID leaves the outcome uncertain", func(t *testing.T) {
		f := newServerFake(t)
		f.on("POST "+serversPath, func(w http.ResponseWriter, _ []byte) {
			f.reply(w, http.StatusAccepted, map[string]any{"server": map[string]any{"name": "web"}})
		})

		state, ok, diags := createResource(t, f.resource(), instancePlan())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, pendingPrefix+f.createToken(), state.ID.ValueString())
		assert.Contains(t, diags[0].Detail(), "the response has no cloud server ID")
	})

	t.Run("a broken connection leaves the outcome uncertain", func(t *testing.T) {
		f := newServerFake(t)
		f.on("POST "+serversPath, func(w http.ResponseWriter, _ []byte) {
			hijacked, _, err := w.(http.Hijacker).Hijack()
			if assert.NoError(t, err) {
				_ = hijacked.Close()
			}
		})

		state, ok, diags := createResource(t, f.resource(), instancePlan())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, pendingPrefix+f.createToken(), state.ID.ValueString())
		assert.Equal(t, "Cloud server creation outcome is uncertain", diags[0].Summary())
		assert.Equal(t, 1, f.count("POST "+serversPath), "the request is not repeated")
	})

	t.Run("a server that fails to build keeps its ID", func(t *testing.T) {
		f := newServerFake(t)
		f.statuses = []string{statusBuild}
		f.view["status"] = statusError
		f.view["fault"] = map[string]any{"code": 500, "message": "No valid host was found."}

		state, ok, diags := createResource(t, f.resource(), instancePlan())
		require.True(t, diags.HasError())
		require.True(t, ok, "Terraform replaces a resource whose creation failed with a state")
		assert.Equal(t, serverID, state.ID.ValueString())
		assert.Contains(t, diags[0].Detail(), "No valid host was found.")
	})
}

func TestEncodeUserData(t *testing.T) {
	assert.Empty(t, encodeUserData(""))
	assert.Equal(t, "I2Nsb3VkLWNvbmZpZw==", encodeUserData("#cloud-config"))
	assert.Equal(t, "I2Nsb3VkLWNvbmZpZw==", encodeUserData("I2Nsb3VkLWNvbmZpZw=="), "a Base64 value is sent as is")
}
