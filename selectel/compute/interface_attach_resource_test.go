package compute

import (
	"net/http"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	interfacesPath = serverPath + "/os-interface"
	interfacePath  = interfacesPath + "/" + portID
)

func interfaceAttachPlan() interfaceAttachModel {
	return interfaceAttachModel{
		ID: types.StringUnknown(), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		InstanceID: types.StringValue(serverID), PortID: types.StringValue(portID),
		NetworkID: types.StringUnknown(), FixedIP: types.StringUnknown(), Timeouts: attachTimeoutsValue("", ""),
	}
}

func interfaceAttachState() interfaceAttachModel {
	state := interfaceAttachPlan()
	state.ID = types.StringValue(serverID + "/" + portID)
	state.NetworkID, state.FixedIP = types.StringValue(networkID), types.StringValue("10.0.0.5")

	return state
}

func apiAttachedInterface() map[string]any {
	return map[string]any{"interfaceAttachment": apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.5")}
}

// interfaceWithAddresses is the attached port with the addresses in the order
// in which the cloud lists them: by their text.
func interfaceWithAddresses(addresses ...string) map[string]any {
	view := apiInterface(portID, networkID, "fa:16:3e:00:00:01", "")
	fixedIPs := make([]map[string]string, 0, len(addresses))
	for _, address := range addresses {
		fixedIPs = append(fixedIPs, map[string]string{"ip_address": address, "subnet_id": "subnet"})
	}
	view["fixed_ips"] = fixedIPs

	return map[string]any{"interfaceAttachment": view}
}

func interfaceAttach(f *fakeAPI) *interfaceAttachResource {
	return &interfaceAttachResource{connection: f.connection(), pollInterval: time.Millisecond}
}

func TestInterfaceAttachCreate(t *testing.T) {
	t.Run("repeats while the server is busy with another task", func(t *testing.T) {
		f := newFakeAPI(t)
		busy := 2
		f.on("POST "+interfacesPath, func(w http.ResponseWriter, _ []byte) {
			if busy > 0 {
				busy--
				f.reply(w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": 409, "message": "Cannot 'attach_interface' instance while it is in task_state detaching"}})

				return
			}
			f.reply(w, http.StatusOK, apiAttachedInterface())
		})
		f.answer("GET "+interfacePath, http.StatusOK, apiAttachedInterface())

		_, ok, diags := createResource(t, interfaceAttach(f), interfaceAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		assert.True(t, ok)
		assert.Equal(t, 3, f.count("POST "+interfacesPath))
	})

	t.Run("a port: the state shows its network and address", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+interfacesPath, http.StatusOK, apiAttachedInterface())
		reads := 0
		f.on("GET "+interfacePath, func(w http.ResponseWriter, _ []byte) {
			reads++
			if reads < 3 {
				f.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "not yet"}})
				return
			}
			f.reply(w, http.StatusOK, apiAttachedInterface())
		})

		state, ok, diags := createResource(t, interfaceAttach(f), interfaceAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, interfaceAttachState(), state)
		assert.Equal(t, 3, reads, "the attachment is ready only when the server shows the interface")
		assert.JSONEq(t, `{"interfaceAttachment": {"port_id": "`+portID+`"}}`, f.lastBody("POST "+interfacesPath))
	})

	t.Run("a network with an address: the state shows the port that the cloud created", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+interfacesPath, http.StatusOK, apiAttachedInterface())
		f.answer("GET "+interfacePath, http.StatusOK, apiAttachedInterface())
		plan := interfaceAttachPlan()
		plan.PortID, plan.NetworkID, plan.FixedIP = types.StringUnknown(), types.StringValue(networkID), types.StringValue("10.0.0.5")

		state, _, diags := createResource(t, interfaceAttach(f), plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.JSONEq(t,
			`{"interfaceAttachment": {"net_id": "`+networkID+`", "fixed_ips": [{"ip_address": "10.0.0.5"}]}}`,
			f.lastBody("POST "+interfacesPath))
		assert.Equal(t, portID, state.PortID.ValueString())
		assert.Equal(t, serverID+"/"+portID, state.ID.ValueString())
		assert.Equal(t, "10.0.0.5", state.FixedIP.ValueString())
	})

	t.Run("the configured address stays when the port gets an automatic IPv6 address", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+interfacesPath, http.StatusOK, interfaceWithAddresses("2001:db8::5", "213.0.0.5"))
		f.answer("GET "+interfacePath, http.StatusOK, interfaceWithAddresses("2001:db8::5", "213.0.0.5"))
		plan := interfaceAttachPlan()
		plan.PortID, plan.NetworkID, plan.FixedIP = types.StringUnknown(), types.StringValue(networkID), types.StringValue("213.0.0.5")

		state, ok, diags := createResource(t, interfaceAttach(f), plan)
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, "213.0.0.5", state.FixedIP.ValueString())
	})

	t.Run("a refusal leaves no state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+interfacesPath, http.StatusConflict, "Port is still in use")

		_, ok, diags := createResource(t, interfaceAttach(f), interfaceAttachPlan())
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "Port is still in use")
	})

	t.Run("a lost answer for a port is resolved by reading the attachment", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+interfacesPath, http.StatusBadGateway, "Bad Gateway")
		f.answer("GET "+interfacePath, http.StatusOK, apiAttachedInterface())

		state, ok, diags := createResource(t, interfaceAttach(f), interfaceAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, interfaceAttachState(), state)
		assert.Equal(t, 1, f.count("POST "+interfacesPath))
	})

	t.Run("a lost answer for a port that is not attached leaves no state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+interfacesPath, http.StatusBadGateway, "Bad Gateway")
		f.fault("GET "+interfacePath, http.StatusNotFound, "Port not found")

		_, ok, diags := createResource(t, interfaceAttach(f), interfaceAttachPlan())
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "Bad Gateway")
	})

	t.Run("a lost answer for a network points to the import", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+interfacesPath, http.StatusBadGateway, "Bad Gateway")
		plan := interfaceAttachPlan()
		plan.PortID, plan.NetworkID = types.StringUnknown(), types.StringValue(networkID)

		_, ok, diags := createResource(t, interfaceAttach(f), plan)
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "network attribute of the selectel_compute_instance_v2 data source")
		assert.Contains(t, diags[0].Detail(), "import the attachment with the ID "+serverID+"/<port_id>")
	})

	t.Run("a timeout from the timeouts block keeps the ID", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+interfacesPath, http.StatusOK, apiAttachedInterface())
		f.fault("GET "+interfacePath, http.StatusNotFound, "not yet")
		plan := interfaceAttachPlan()
		plan.Timeouts = attachTimeoutsValue("50ms", "")

		started := time.Now()
		state, ok, diags := createResource(t, interfaceAttach(f), plan)
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Less(t, time.Since(started), 5*time.Second, "the configured timeout bounds the wait")
		assert.Equal(t, serverID+"/"+portID, state.ID.ValueString())
	})
}

func TestInterfaceAttachSchemaRules(t *testing.T) {
	r := &interfaceAttachResource{}
	for _, name := range []string{"project_id", "region", "instance_id", "port_id", "network_id", "fixed_ip"} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
	assert.NotContains(t, resourceSchema(r).Attributes, "tag")

	config := interfaceAttachPlan()
	config.ID, config.NetworkID, config.FixedIP = types.StringNull(), types.StringNull(), types.StringNull()
	assert.False(t, validateConfig(t, r, config).HasError(), "a port")

	byNetwork := config
	byNetwork.PortID, byNetwork.NetworkID, byNetwork.FixedIP = types.StringNull(), types.StringValue(networkID), types.StringValue("10.0.0.5")
	assert.False(t, validateConfig(t, r, byNetwork).HasError(), "a network with an address")

	both := config
	both.NetworkID = types.StringValue(networkID)
	assert.True(t, validateConfig(t, r, both).HasError(), "a port and a network together")

	neither := config
	neither.PortID = types.StringNull()
	assert.True(t, validateConfig(t, r, neither).HasError(), "neither a port nor a network")

	addressWithoutNetwork := config
	addressWithoutNetwork.FixedIP = types.StringValue("10.0.0.5")
	assert.True(t, validateConfig(t, r, addressWithoutNetwork).HasError(), "an address without a network")
}

func TestInterfaceAttachRead(t *testing.T) {
	t.Run("follows the API", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+interfacePath, http.StatusOK, map[string]any{
			"interfaceAttachment": apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.9"),
		})

		state, ok, diags := readResource(t, interfaceAttach(f), interfaceAttachState())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, "10.0.0.9", state.FixedIP.ValueString(), "the first address of the interface")
	})

	t.Run("the known address stays while the interface has it", func(t *testing.T) {
		for name, test := range map[string]struct {
			known     types.String
			addresses []string
			want      string
		}{
			"listed after another address":   {types.StringValue("213.0.0.5"), []string{"2001:db8::5", "213.0.0.5"}, "213.0.0.5"},
			"removed outside Terraform":      {types.StringValue("213.0.0.5"), []string{"2001:db8::5", "213.0.0.9"}, "2001:db8::5"},
			"unknown after an import":        {types.StringNull(), []string{"2001:db8::5", "213.0.0.5"}, "2001:db8::5"},
			"an interface without addresses": {types.StringValue("213.0.0.5"), nil, ""},
		} {
			f := newFakeAPI(t)
			f.answer("GET "+interfacePath, http.StatusOK, interfaceWithAddresses(test.addresses...))
			prior := interfaceAttachState()
			prior.FixedIP = test.known

			state, ok, diags := readResource(t, interfaceAttach(f), prior)
			require.False(t, diags.HasError(), "%s: %v", name, diags)
			require.True(t, ok, name)
			assert.Equal(t, test.want, state.FixedIP.ValueString(), name)
		}
	})

	t.Run("a detached interface leaves the state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+interfacePath, http.StatusNotFound, "Port not found")

		_, ok, diags := readResource(t, interfaceAttach(f), interfaceAttachState())
		assert.False(t, diags.HasError())
		assert.False(t, ok)
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("GET "+interfacePath, status, "failure")

			state, ok, diags := readResource(t, interfaceAttach(f), interfaceAttachState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, interfaceAttachState(), state)
		})
	}
}

func TestInterfaceAttachDelete(t *testing.T) {
	detaching := func(f *fakeAPI, rejections int) {
		accepted := false
		f.on("DELETE "+interfacePath, func(w http.ResponseWriter, _ []byte) {
			if rejections > 0 {
				rejections--
				if rejections%2 == 0 {
					// A parallel attach or detach keeps the server busy.
					f.reply(w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": 409, "message": "Cannot 'detach' instance while it is in task_state detaching"}})
				} else {
					f.reply(w, http.StatusBadRequest, map[string]any{"badRequest": map[string]any{"code": 400, "message": "Instance is in task_state rebooting"}})
				}

				return
			}
			accepted = true
			w.WriteHeader(http.StatusAccepted)
		})
		f.on("GET "+interfacePath, func(w http.ResponseWriter, _ []byte) {
			if accepted {
				f.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "gone"}})
				return
			}
			f.reply(w, http.StatusOK, apiAttachedInterface())
		})
	}

	t.Run("detaches, repeating while the API rejects the request as invalid or the server is busy", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 2)

		diags := deleteResource(t, interfaceAttach(f), interfaceAttachState())
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 3, f.count("DELETE "+interfacePath))
	})

	t.Run("an interface that is already detached", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("DELETE "+interfacePath, http.StatusNotFound, "Port not found")

		assert.False(t, deleteResource(t, interfaceAttach(f), interfaceAttachState()).HasError())
	})

	t.Run("another refusal keeps the resource", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("DELETE "+interfacePath, http.StatusForbidden, "Policy doesn't allow it.")

		diags := deleteResource(t, interfaceAttach(f), interfaceAttachState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
	})

	t.Run("the delete timeout from the timeouts block ends the repeats", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 1_000_000)
		state := interfaceAttachState()
		state.Timeouts = attachTimeoutsValue("", "50ms")

		diags := deleteResource(t, interfaceAttach(f), state)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "still attached")
	})
}

func TestInterfaceAttachImport(t *testing.T) {
	existing := newFakeAPI(t)
	existing.answer("GET "+interfacePath, http.StatusOK, apiAttachedInterface())
	r := interfaceAttach(existing)

	state, diags := importResource(t, r, serverID+"/"+portID)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, serverID+"/"+portID, stringAt(t, state, "id"))
	assert.Equal(t, serverID, stringAt(t, state, "instance_id"))
	assert.Equal(t, portID, stringAt(t, state, "port_id"))
	assert.Equal(t, testProject, stringAt(t, state, "project_id"))
	assert.Equal(t, testRegion, stringAt(t, state, "region"))

	f := newFakeAPI(t)
	f.answer("GET "+interfacePath, http.StatusOK, apiAttachedInterface())
	imported := interfaceAttachState()
	imported.NetworkID, imported.FixedIP = types.StringNull(), types.StringNull()
	read, ok, diags := readResource(t, interfaceAttach(f), imported)
	require.False(t, diags.HasError(), "%v", diags)
	require.True(t, ok)
	assert.Equal(t, interfaceAttachState(), read)

	raw, diags := importResource(t, r, serverID)
	require.True(t, diags.HasError())
	assert.True(t, raw.Raw.IsNull())

	missing := newFakeAPI(t)
	missing.fault("GET "+interfacePath, http.StatusNotFound, "Port could not be found")
	raw, diags = importResource(t, interfaceAttach(missing), serverID+"/"+portID)
	require.True(t, diags.HasError())
	assert.Equal(t, "Network interface attachment not found", diags[0].Summary())
	assert.Contains(t, diags[0].Detail(), "project "+testProject+", pool "+testRegion, "the error names the scope")
	assert.True(t, raw.Raw.IsNull())

	unscoped := &interfaceAttachResource{connection: connection{config: fakeConfig{project: testProject}}}
	raw, diags = importResource(t, unscoped, serverID+"/"+portID)
	require.True(t, diags.HasError())
	assert.Contains(t, diags[0].Detail(), "region")
	assert.True(t, raw.Raw.IsNull())
}
