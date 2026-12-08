package blockstorage

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCreateRequestAndState(t *testing.T) {
	for _, source := range []string{
		"empty", "snapshot", "volume", "image", "backup", "type and zone from api", "regional type alias", "type uuid",
	} {
		t.Run(source, func(t *testing.T) {
			var posted map[string]any
			gets := 0
			current := apiVolume()
			client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.Path {
				case "POST /volumes":
					var body map[string]map[string]any
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					posted = body["volume"]
					if source == "backup" {
						assert.Contains(t, req.Header.Get("OpenStack-API-Version"), "3.47")
					}
					writeJSON(t, w, 202, map[string]any{"volume": map[string]any{"id": volumeID, "status": "creating"}})
				case "GET /volumes/" + volumeID:
					gets++
					v := current
					if gets == 1 {
						v.Status = "creating"
					}
					// The API reports all metadata of the request, the creation token too.
					v.Metadata = maps.Clone(current.Metadata)
					v.Metadata[createTokenKey] = posted["metadata"].(map[string]any)[createTokenKey].(string)
					writeJSON(t, w, 200, map[string]any{"volume": v})
				case "GET /types/" + typeID:
					writeJSON(t, w, 200, map[string]any{"volume_type": map[string]any{"id": typeID, "name": current.VolumeType}})
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
					w.WriteHeader(400)
				}
			})
			r := testResource(client)
			plan := model()
			plan.Metadata = metadata(map[string]string{"team": "infra"})
			current.Metadata["team"] = "infra"
			// The API reports the type by name; a configured alias or UUID stays in state.
			wantType := "fast.ru-1a"
			// The request has the configured zone and type; nil is no field at all.
			var postedZone, postedType any = "ru-1a", "fast.ru-1a"
			switch source {
			case "type and zone from api":
				plan.AvailabilityZone, plan.VolumeType = types.StringUnknown(), types.StringUnknown()
				postedZone, postedType = nil, nil
			case "regional type alias":
				wantType, postedType = "fast.ru-1", "fast.ru-1"
				plan.VolumeType = types.StringValue(wantType)
			case "type uuid":
				wantType, postedType = typeID, typeID
				plan.VolumeType = types.StringValue(wantType)
			case "snapshot":
				plan.SnapshotID = types.StringValue(typeID)
				current.SnapshotID = typeID
				plan.Size = types.Int64Unknown()
			case "volume":
				plan.SourceVolumeID = types.StringValue(typeID)
				current.SourceVolID = typeID
				plan.Size = types.Int64Unknown()
			case "image":
				plan.ImageID = types.StringValue(typeID)
			case "backup":
				plan.BackupID = types.StringValue(typeID)
				plan.Size = types.Int64Unknown()
			}
			if source == "empty" {
				plan.Timeouts = defaultTimeouts()
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			response := resource.CreateResponse{State: stateOf(t, r, plan)}
			r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, plan)}, &response)
			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			assert.Equal(t, "disk", posted["name"])
			assert.Equal(t, "description", posted["description"])
			assert.Equal(t, postedZone, posted["availability_zone"])
			assert.Equal(t, postedType, posted["volume_type"])
			assert.Equal(t, "infra", posted["metadata"].(map[string]any)["team"])
			assert.NotEmpty(t, posted["metadata"].(map[string]any)[createTokenKey])
			if plan.Size.IsUnknown() {
				assert.NotContains(t, posted, "size")
			} else {
				assert.Equal(t, float64(10), posted["size"])
			}
			key := map[string]string{"snapshot": "snapshot_id", "volume": "source_volid", "image": "imageRef", "backup": "backup_id"}[source]
			if key != "" {
				assert.Equal(t, typeID, posted[key])
			}
			state := readModel(t, response.State)
			assert.Equal(t, volumeID, state.ID.ValueString())
			assert.Equal(t, int64(10), state.Size.ValueInt64())
			assert.Equal(t, "ru-1a", state.AvailabilityZone.ValueString())
			assert.Equal(t, wantType, state.VolumeType.ValueString())
			assert.Equal(t, plan.Metadata, state.Metadata)
			assert.Equal(t, metadata(current.Metadata), state.ServiceMetadata)
			assert.NotContains(t, state.ServiceMetadata.Elements(), createTokenKey)
			assert.Equal(t, 2, gets)
		})
	}
}

func TestCreateFailureKeepsRecoverableIdentity(t *testing.T) {
	for _, tc := range []struct {
		name       string
		postStatus int    // 0 accepts the request
		postFault  string // the name of the API fault in a rejection
		postNoID   bool   // accepted, but the response lacks an ID
		postHang   bool   // no response before the deadline
		getStatus  string
		timeout    bool
		want       string // "nothing", "pending" or "id" in state
	}{
		{name: "rejected", postStatus: 400, postFault: "badRequest", want: "nothing"},
		{name: "missing source", postStatus: 404, postFault: "itemNotFound", want: "nothing"},
		{name: "quota", postStatus: 413, postFault: "overLimit", want: "nothing"},
		{name: "rate limited", postStatus: 429, postFault: "overLimit", want: "nothing"},
		{name: "uncertain", postStatus: 500, want: "pending"},
		{name: "missing id", postNoID: true, want: "pending"},
		{name: "no response", postHang: true, timeout: true, want: "pending"},
		{name: "terminal", getStatus: "error", want: "id"},
		{name: "timeout", getStatus: "creating", timeout: true, want: "id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The handler of a request that never answers may still run when
			// Create returns, so what it records is read under the lock.
			var mu sync.Mutex
			posts := 0
			var token string
			recorded := func() (int, string) {
				mu.Lock()
				defer mu.Unlock()

				return posts, token
			}
			current := apiVolume()
			client := testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.Method == "POST":
					var body map[string]map[string]any
					assert.NoError(t, json.NewDecoder(req.Body).Decode(&body))
					mu.Lock()
					posts++
					token, _ = body["volume"]["metadata"].(map[string]any)[createTokenKey].(string)
					mu.Unlock()
					switch {
					case tc.postStatus != 0:
						writeJSON(t, w, tc.postStatus, map[string]any{
							tc.postFault: map[string]any{"code": tc.postStatus, "message": "the reason of " + tc.name},
						})
					case tc.postHang:
						<-req.Context().Done()
					case tc.postNoID:
						writeJSON(t, w, 202, map[string]any{"volume": map[string]any{"status": "creating"}})
					default:
						writeJSON(t, w, 202, map[string]any{"volume": current})
					}
				case req.URL.Path == "/volumes/detail":
					// The volume that the uncertain POST created is found by its token.
					found := current
					_, created := recorded()
					found.Metadata = map[string]string{createTokenKey: created}
					writeJSON(t, w, 200, map[string]any{"volumes": []volume.View{found}})
				default:
					v := current
					if tc.getStatus != "" {
						v.Status = tc.getStatus
					}
					writeJSON(t, w, 200, map[string]any{"volume": v})
				}
			})
			r := testResource(client)
			plan := model()
			plan.ID = types.StringUnknown()
			plan.VolumeType = types.StringValue("fast.ru-1") // a regional alias of fast.ru-1a
			response := resource.CreateResponse{State: tfsdk.State{Schema: stateOf(t, r, plan).Schema}}
			ctx := context.Background()
			if tc.timeout {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 20*time.Millisecond)
				defer cancel()
			}
			r.Create(ctx, resource.CreateRequest{Plan: planOf(t, r, plan)}, &response)
			require.True(t, response.Diagnostics.HasError())
			sent, sentToken := recorded()
			assert.Equal(t, 1, sent)
			failure := response.Diagnostics.Errors()[0]
			if tc.want == "nothing" {
				assert.Equal(t, "Create volume", failure.Summary())
				assert.Contains(t, failure.Detail(), "the reason of "+tc.name)
				assert.True(t, response.State.Raw.IsNull())

				return
			}
			state := readModel(t, response.State)
			// The configured type is kept until Read verifies it against the API name.
			assert.Equal(t, "fast.ru-1", state.VolumeType.ValueString())
			if tc.want == "id" {
				assert.Equal(t, "Wait for created volume", failure.Summary())
				assert.Contains(t, failure.Detail(), volumeID, "the error names the volume")
				assert.Equal(t, volumeID, state.ID.ValueString())

				return
			}
			require.NotEmpty(t, sentToken)
			assert.Equal(t, "pending:"+sentToken, state.ID.ValueString())
			// The token identifies the volume only in the temporary ID.
			assert.Equal(t, plan.Metadata, state.Metadata)
			assert.Empty(t, state.ServiceMetadata.Elements())

			read := resource.ReadResponse{State: response.State}
			r.Read(context.Background(), resource.ReadRequest{State: response.State}, &read)
			require.False(t, read.Diagnostics.HasError(), "%v", read.Diagnostics)
			recovered := readModel(t, read.State)
			assert.Equal(t, volumeID, recovered.ID.ValueString())
			assert.Equal(t, "fast.ru-1", recovered.VolumeType.ValueString())
			sent, _ = recorded()
			assert.Equal(t, 1, sent)
		})
	}
}
