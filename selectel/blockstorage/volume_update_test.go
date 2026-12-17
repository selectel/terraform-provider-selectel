package blockstorage

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateFields(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*volumeModel)
		request map[string]any
	}{
		{"name", func(m *volumeModel) { m.Name = types.StringValue("new") }, map[string]any{"name": "new"}},
		{"description", func(m *volumeModel) { m.Description = types.StringValue("new description") }, map[string]any{"description": "new description"}},
		{"clear fields", func(m *volumeModel) { m.Name = types.StringValue(""); m.Description = types.StringValue("") }, map[string]any{"name": "", "description": ""}},
		{
			"metadata", func(m *volumeModel) { m.Metadata = metadata(map[string]string{"team": "new", iopsKey: "3000"}) },
			map[string]any{"metadata": map[string]any{"team": "new", iopsKey: "3000", bandwidthKey: "123", createTokenKey: "token"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := apiVolume()
			current.Metadata = map[string]string{"team": "old", "remove": "old", iopsKey: "2000", bandwidthKey: "123", createTokenKey: "token"}
			var request map[string]any
			client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method {
				case "GET":
					writeJSON(t, w, 200, map[string]any{"volume": current})
				case "PUT":
					var body struct {
						Volume json.RawMessage `json:"volume"`
					}
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					assert.NoError(t, json.Unmarshal(body.Volume, &request))
					if _, ok := request["metadata"]; ok {
						current.Metadata = nil
					}
					assert.NoError(t, json.Unmarshal(body.Volume, &current))
					writeJSON(t, w, 200, map[string]any{"volume": current})
				default:
					t.Errorf("unexpected %s request", req.Method)
					w.WriteHeader(400)
				}
			})
			r := testResource(client)
			prior := model()
			prior.Metadata = metadata(map[string]string{"team": "old", "remove": "old", iopsKey: "2000"})
			plan := prior
			tc.change(&plan)
			response := resource.UpdateResponse{State: stateOf(t, r, prior)}
			r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &response)
			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			assert.Equal(t, tc.request, request)
			state := readModel(t, response.State)
			assert.Equal(t, plan.Name, state.Name)
			assert.Equal(t, plan.Description, state.Description)
			assert.Equal(t, plan.Metadata, state.Metadata)
			assert.Equal(t, prior.ID, state.ID)
		})
	}
}

func TestUpdateResize(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		remoteSize, target     int
		attached, online       bool
		readError, extendError bool
		finalStatus            string
		// wantError is the summary of the error and wantDetail is a part of its detail.
		wantError, wantDetail string
		wantExtends, wantSize int
	}{
		{name: "grow", remoteSize: 10, target: 20, wantExtends: 1, wantSize: 20},
		{name: "online", remoteSize: 10, target: 20, attached: true, online: true, wantExtends: 1, wantSize: 20},
		{
			name: "attached blocked", remoteSize: 10, target: 20, attached: true, wantSize: 10,
			wantError: "Online resize is disabled", wantDetail: "Detach the volume or set enable_online_resize = true",
		},
		{name: "shrink", remoteSize: 10, target: 5, wantError: "Volume shrinking is unsupported", wantSize: 10},
		{name: "read fails", remoteSize: 10, target: 20, readError: true, wantError: "Read volume before update", wantSize: 10},
		{name: "resize fails", remoteSize: 10, target: 20, extendError: true, wantError: "Update volume", wantDetail: "request resize", wantExtends: 1, wantSize: 10},
		{name: "wait fails", remoteSize: 10, target: 20, finalStatus: "error_extending", wantError: "Update volume", wantDetail: "wait for resize", wantExtends: 1, wantSize: 10},
		{name: "already resized", remoteSize: 20, target: 20, wantSize: 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := apiVolume()
			current.Size = tc.remoteSize
			if tc.attached {
				current.Status = "in-use"
			}
			extends := 0
			client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method {
				case "GET":
					if tc.readError {
						w.WriteHeader(503)
						return
					}
					writeJSON(t, w, 200, map[string]any{"volume": current})
				case "POST":
					extends++
					var body map[string]map[string]int
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					assert.Equal(t, tc.target, body["os-extend"]["new_size"])
					if tc.online {
						assert.Contains(t, req.Header.Get("OpenStack-API-Version"), "3.42")
					}
					if tc.extendError {
						w.WriteHeader(500)
						return
					}
					if tc.finalStatus != "" {
						current.Status = tc.finalStatus
					} else {
						current.Size = tc.target
					}
					w.WriteHeader(202)
				default:
					t.Errorf("unexpected %s request", req.Method)
					w.WriteHeader(400)
				}
			})
			r := testResource(client)
			prior := model()
			plan := prior
			plan.Size = types.Int64Value(int64(tc.target))
			plan.OnlineResize = types.BoolValue(tc.online)
			response := resource.UpdateResponse{State: stateOf(t, r, prior)}
			r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &response)
			assertOnlyError(t, response.Diagnostics, tc.wantError, tc.wantDetail)
			assert.Equal(t, tc.wantExtends, extends)
			state := readModel(t, response.State)
			assert.Equal(t, int64(tc.wantSize), state.Size.ValueInt64())
			assert.Equal(t, prior.ID, state.ID)
		})
	}
}

func TestUpdatePartialSuccessAndRetry(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rejectUpdate bool
	}{
		{"update rejected", true}, {"resize rejected after update", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := apiVolume()
			// total_iops_sec has a server default, which the plan changes.
			current.Metadata = map[string]string{"team": "old", "remove": "old", iopsKey: "500", createTokenKey: "token"}
			failNext := true
			// updates and extends count the requests that the API accepted.
			updates, extends := 0, 0
			client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method {
				case "GET":
					writeJSON(t, w, 200, map[string]any{"volume": current})
				case "PUT":
					if tc.rejectUpdate && failNext {
						failNext = false
						w.WriteHeader(500)
						return
					}
					var body struct {
						Volume json.RawMessage `json:"volume"`
					}
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					var fields map[string]json.RawMessage
					assert.NoError(t, json.Unmarshal(body.Volume, &fields))
					if _, ok := fields["metadata"]; ok {
						current.Metadata = nil
					}
					assert.NoError(t, json.Unmarshal(body.Volume, &current))
					updates++
					writeJSON(t, w, 200, map[string]any{"volume": current})
				case "POST":
					if failNext {
						failNext = false
						w.WriteHeader(500)
						return
					}
					extends++
					current.Size = 20
					w.WriteHeader(202)
				default:
					t.Errorf("unexpected %s request", req.Method)
					w.WriteHeader(400)
				}
			})
			r := testResource(client)
			prior := model()
			prior.Metadata = metadata(map[string]string{"team": "old", "remove": "old"})
			plan := prior
			plan.Name = types.StringValue("new")
			plan.Metadata = metadata(map[string]string{"team": "new", iopsKey: "1000"})
			plan.Size = types.Int64Value(20)
			response := resource.UpdateResponse{State: stateOf(t, r, prior)}
			r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &response)
			require.True(t, response.Diagnostics.HasError())
			state := readModel(t, response.State)
			assert.Equal(t, prior.ID, state.ID)
			assert.Equal(t, prior.Size, state.Size)
			if tc.rejectUpdate {
				assert.Equal(t, prior.Name, state.Name)
				assert.Equal(t, prior.Metadata, state.Metadata)
			} else {
				assert.Equal(t, plan.Name, state.Name)
				assert.Equal(t, plan.Metadata, state.Metadata)
			}
			retry := resource.UpdateResponse{State: response.State}
			r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &retry)
			require.False(t, retry.Diagnostics.HasError(), "%v", retry.Diagnostics)
			final := readModel(t, retry.State)
			assert.Equal(t, plan.Name, final.Name)
			assert.Equal(t, plan.Metadata, final.Metadata)
			assert.Equal(t, plan.Size, final.Size)
			assert.Equal(t, 1, updates, "the applied name and metadata are not sent again")
			assert.Equal(t, 1, extends)
			assert.NotContains(t, current.Metadata, "remove")
			assert.Equal(t, "token", current.Metadata[createTokenKey])
		})
	}
}

// A resize that outlives the update timeout keeps going on the API side. The
// next apply waits for it and sends neither the applied name nor a second
// resize request.
func TestUpdateResumesResizeAfterTimeout(t *testing.T) {
	current := apiVolume()
	// finishing lets the resize end after one more read of the volume.
	finishing := false
	updates, extends := 0, 0
	// The read that the timeout interrupts may still be running when Update returns.
	var cloud sync.Mutex
	r := testResource(testClient(t, func(w http.ResponseWriter, req *http.Request) {
		cloud.Lock()
		defer cloud.Unlock()
		switch req.Method {
		case "GET":
			writeJSON(t, w, 200, map[string]any{"volume": current})
			if finishing {
				current.Status, current.Size = statusAvailable, 20
			}
		case "PUT":
			updates++
			var body map[string]volume.View
			assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			current.Name = body["volume"].Name
			writeJSON(t, w, 200, map[string]any{"volume": current})
		case "POST":
			extends++
			current.Status = "extending"
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected %s request", req.Method)
			w.WriteHeader(400)
		}
	}))
	prior := model()
	plan := prior
	plan.Name = types.StringValue("new")
	plan.Size = types.Int64Value(20)
	response := resource.UpdateResponse{State: stateOf(t, r, prior)}
	r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &response)
	require.True(t, response.Diagnostics.HasError())
	assert.Equal(t, "Update volume", response.Diagnostics.Errors()[0].Summary())
	assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), "wait for resize")
	state := readModel(t, response.State)
	assert.Equal(t, prior.ID, state.ID)
	assert.Equal(t, plan.Name, state.Name)
	assert.Equal(t, prior.Size, state.Size)

	cloud.Lock()
	finishing = true
	cloud.Unlock()
	retry := resource.UpdateResponse{State: response.State}
	r.Update(t.Context(), resource.UpdateRequest{State: response.State, Plan: planOf(t, r, plan)}, &retry)
	require.False(t, retry.Diagnostics.HasError(), "%v", retry.Diagnostics)
	final := readModel(t, retry.State)
	assert.Equal(t, plan.Name, final.Name)
	assert.Equal(t, plan.Size, final.Size)
	cloud.Lock()
	defer cloud.Unlock()
	assert.Equal(t, 1, updates, "the volume is not renamed again")
	assert.Equal(t, 1, extends, "the running resize is awaited, not requested again")
}

// A user who may only read volumes refreshes the resource, but cannot change
// it: the API refuses the change and the state keeps the prior values.
func TestUpdateForbidden(t *testing.T) {
	for name, change := range map[string]func(*volumeModel){
		"rename": func(m *volumeModel) { m.Name = types.StringValue("new") },
		"grow":   func(m *volumeModel) { m.Size = types.Int64Value(20) },
	} {
		t.Run(name, func(t *testing.T) {
			r := testResource(testClient(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method == "GET" {
					writeJSON(t, w, 200, map[string]any{"volume": apiVolume()})
					return
				}
				writeJSON(t, w, 403, map[string]any{"forbidden": map[string]any{"code": 403, "message": "Policy doesn't allow the action"}})
			}))
			prior := model()
			refreshed := resource.ReadResponse{State: stateOf(t, r, prior)}
			r.Read(t.Context(), resource.ReadRequest{State: refreshed.State}, &refreshed)
			require.False(t, refreshed.Diagnostics.HasError(), "%v", refreshed.Diagnostics)

			plan := readModel(t, refreshed.State)
			change(&plan)
			response := resource.UpdateResponse{State: refreshed.State}
			r.Update(t.Context(), resource.UpdateRequest{State: refreshed.State, Plan: planOf(t, r, plan)}, &response)
			assertOnlyError(t, response.Diagnostics, "Update volume", "forbidden: status 403: Policy doesn't allow the action")
			assert.Equal(t, readModel(t, refreshed.State), readModel(t, response.State))
		})
	}
}
