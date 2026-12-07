package blockstorage

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImport(t *testing.T) {
	for scenario, summary := range map[string]string{
		"valid": "", "invalid id": "Invalid volume ID",
		"missing project": "Missing import scope", "missing region": "Missing import scope", "missing scope": "Missing import scope",
	} {
		t.Run(scenario, func(t *testing.T) {
			r := testResource(nil)
			id := volumeID
			switch scenario {
			case "invalid id":
				id = "bad"
			case "missing project":
				r.config = testConfig{region: "ru-1"}
			case "missing region":
				r.config = testConfig{project: "project"}
			case "missing scope":
				r.config = testConfig{}
			}
			response := resource.ImportStateResponse{State: tfsdk.State{Schema: stateOf(t, r, model()).Schema}}
			r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &response)
			if summary != "" {
				require.True(t, response.Diagnostics.HasError())
				failure := response.Diagnostics.Errors()[0]
				assert.Equal(t, summary, failure.Summary())
				if summary == "Missing import scope" {
					assert.Contains(t, failure.Detail(), "Set provider project_id and region")
				}
				assert.True(t, response.State.Raw.IsNull())

				return
			}
			require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
			state := readModel(t, response.State)
			assert.Equal(t, volumeID, state.ID.ValueString())
			assert.Equal(t, "project", state.ProjectID.ValueString())
			assert.Equal(t, "ru-1", state.Region.ValueString())
			assert.True(t, state.ImageID.IsNull())
			assert.False(t, state.OnlineResize.ValueBool())
		})
	}
}

// The refresh after an import fills the state from the API, and the
// configuration that describes the volume plans no change.
func TestImportThenRefresh(t *testing.T) {
	for _, source := range []string{"snapshot", "volume"} {
		t.Run(source, func(t *testing.T) {
			current := apiVolume()
			current.Metadata[createTokenKey] = "token"
			current.Attachments = []volume.Attachment{{ID: volumeID, ServerID: serverID, Device: "/dev/vdb"}}
			if source == "snapshot" {
				current.SnapshotID = typeID
			} else {
				current.SourceVolID = typeID
			}
			r := testResource(testClient(t, func(w http.ResponseWriter, req *http.Request) {
				if req.Method != http.MethodGet || req.URL.Path != "/volumes/"+volumeID {
					t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
					w.WriteHeader(http.StatusBadRequest)

					return
				}
				writeJSON(t, w, http.StatusOK, map[string]any{"volume": current})
			}))
			imported := resource.ImportStateResponse{State: tfsdk.State{Schema: stateOf(t, r, model()).Schema}}
			r.ImportState(context.Background(), resource.ImportStateRequest{ID: volumeID}, &imported)
			require.False(t, imported.Diagnostics.HasError(), "%v", imported.Diagnostics)
			refreshed := resource.ReadResponse{State: imported.State}
			r.Read(context.Background(), resource.ReadRequest{State: imported.State}, &refreshed)
			require.False(t, refreshed.Diagnostics.HasError(), "%v", refreshed.Diagnostics)

			state := readModel(t, refreshed.State)
			assert.Equal(t, int64(10), state.Size.ValueInt64())
			assert.Equal(t, "disk", state.Name.ValueString())
			assert.Equal(t, "description", state.Description.ValueString())
			assert.Equal(t, "ru-1a", state.AvailabilityZone.ValueString())
			// The API reports the type by name, whatever the volume was created with.
			assert.Equal(t, "fast.ru-1a", state.VolumeType.ValueString())
			assert.Equal(t, current.SnapshotID, state.SnapshotID.ValueString())
			assert.Equal(t, current.SourceVolID, state.SourceVolumeID.ValueString())
			assert.Equal(t, metadata(map[string]string{"server": "value"}), state.ServiceMetadata)
			assert.True(t, state.Metadata.IsNull(), "import does not take ownership of metadata")
			assert.Equal(t, types.SetValueMust(types.ObjectType{AttrTypes: attachmentTypes}, []attr.Value{
				types.ObjectValueMust(attachmentTypes, map[string]attr.Value{
					"id":          types.StringValue(volumeID),
					"instance_id": types.StringValue(serverID),
					"device":      types.StringValue("/dev/vdb"),
				}),
			}), state.Attachments)

			config := state
			config.ID = types.StringNull()
			config.ServiceMetadata = types.MapNull(types.StringType)
			config.Attachments = types.SetNull(types.ObjectType{AttrTypes: attachmentTypes})
			if source == "snapshot" {
				config.SourceVolumeID = types.StringNull()
			} else {
				config.SnapshotID = types.StringNull()
			}
			planned, replace := planVolume(t, state, state, config)
			assert.Empty(t, replace)
			assert.True(t, planned.Equal(refreshed.State.Raw), "the plan is empty")
		})
	}
}
