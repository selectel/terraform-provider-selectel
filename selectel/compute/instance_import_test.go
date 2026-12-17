package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const volumeID = "99999999-9999-4999-8999-999999999999"

// dataVolumeID is a volume of the server that it does not boot from.
const dataVolumeID = "88888888-8888-4888-8888-888888888888"

// attachBootVolume gives the server of the fake a bootable network volume.
func (f *serverFake) attachBootVolume(deleteOnTermination bool) {
	f.attachVolumes(map[string]any{"id": volumeID, "delete_on_termination": deleteOnTermination, "device": "/dev/vda"})
}

// attachVolumes attaches network volumes to the server of the fake, in the
// order that the API reports them. The volume volumeID is created from an
// image, and dataVolumeID is blank.
func (f *serverFake) attachVolumes(attached ...map[string]any) {
	listed, attachments := make([]map[string]any, 0, len(attached)), make([]map[string]any, 0, len(attached))
	for _, volume := range attached {
		listed = append(listed, map[string]any{"id": volume["id"], "delete_on_termination": volume["delete_on_termination"]})
		attachments = append(attachments, map[string]any{"serverId": serverID, "volumeId": volume["id"], "device": volume["device"]})
	}
	f.view["os-extended-volumes:volumes_attached"] = listed
	f.answer("GET "+serverPath+"/os-volume_attachments", http.StatusOK, map[string]any{"volumeAttachments": attachments})
	f.answer("GET /volumes/"+volumeID, http.StatusOK, map[string]any{"volume": map[string]any{
		"id": volumeID, "status": "in-use", "size": 10, "volume_type": "fast.ru-9a", "bootable": "true",
		"volume_image_metadata": map[string]string{"image_id": imageID},
	}})
	f.answer("GET /volumes/"+dataVolumeID, http.StatusOK, map[string]any{"volume": map[string]any{
		"id": dataVolumeID, "status": "in-use", "size": 5, "volume_type": "basic.ru-9a", "bootable": "false",
	}})
}

func TestInstanceImport(t *testing.T) {
	t.Run("fills the state from the cloud", func(t *testing.T) {
		f := newServerFake(t)
		f.attachBootVolume(false)
		f.view["key_name"] = "deploy"
		f.view["metadata"] = map[string]string{"owner": "team"}
		f.view["tags"] = []string{"web", preemptibleTag}
		f.view["server_groups"] = []string{groupID}
		second := "77777777-7777-4777-8777-777777777777"
		f.interfaces = append(f.interfaces, apiInterface(second, otherGroup, "fa:16:3e:00:00:02", "192.168.0.7"))
		r := f.resource()

		raw, diags := importResource(t, r, serverID)
		require.False(t, diags.HasError(), "%v", diags)
		state := modelOf[instanceModel](t, raw)

		assert.Equal(t, serverID, state.ID.ValueString())
		assert.Equal(t, testProject, state.ProjectID.ValueString())
		assert.Equal(t, testRegion, state.Region.ValueString())
		assert.Equal(t, "web", state.Name.ValueString())
		assert.Equal(t, "1012", state.FlavorID.ValueString())
		assert.Equal(t, flavorName, state.FlavorName.ValueString())
		assert.Equal(t, "ru-9a", state.AvailabilityZone.ValueString())
		assert.Equal(t, "deploy", state.KeyPair.ValueString())
		assert.Equal(t, powerActive, state.PowerState.ValueString())
		assert.Equal(t, stringMap(map[string]string{"owner": "team"}), state.Metadata, "every visible key")
		assert.Equal(t, state.Metadata, state.AllMetadata)
		assert.True(t, stringSet("web").Equal(state.Tags), "every tag except the preemptible one")
		assert.True(t, stringSet("web", preemptibleTag).Equal(state.AllTags))
		assert.True(t, state.Preemptible.ValueBool())
		assert.Equal(t, hints(groupID), state.SchedulerHints, "a configuration with this group does not replace the server")

		items := networkItems(t, state)
		require.Len(t, items, 2, "both interfaces are listed")
		assert.Equal(t, portID, items[0].Port.ValueString())
		assert.Equal(t, second, items[1].Port.ValueString())
		assert.Equal(t, otherGroup, items[1].UUID.ValueString())
		listed, replaced, diags := r.planNetworks(context.Background(), networks(networkModel{UUID: types.StringValue(otherGroup)}), state)
		require.False(t, diags.HasError(), "%v", diags)
		assert.False(t, replaced, "a configuration that lists only one of them does not replace the server")
		assert.Equal(t, networks(items[1]), listed)

		// A configuration that describes the boot volume with the type name of
		// the cloud equals the state, so it does not replace the server.
		described := bootVolume()
		described.VolumeType = types.StringValue("fast.ru-9a")
		assert.Equal(t, devices(described), state.BlockDevice)

		read, ok, diags := readResource(t, r, state)
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, state, read, "the read after the import changes nothing")
	})

	t.Run("delete_on_termination follows the attachment", func(t *testing.T) {
		f := newServerFake(t)
		f.attachBootVolume(true)

		raw, diags := importResource(t, f.resource(), serverID)
		require.False(t, diags.HasError(), "%v", diags)
		var imported []blockDeviceModel
		require.False(t, modelOf[instanceModel](t, raw).BlockDevice.ElementsAs(t.Context(), &imported, false).HasError())
		require.Len(t, imported, 1)
		assert.True(t, imported[0].DeleteOnTermination.ValueBool())
	})

	t.Run("a server that boots from an image has no block devices", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.attachVolumes(
			map[string]any{"id": volumeID, "delete_on_termination": false, "device": "/dev/vdb"},
			map[string]any{"id": dataVolumeID, "delete_on_termination": false, "device": "/dev/vdc"},
		)

		raw, diags := importResource(t, f.resource(), serverID)
		require.False(t, diags.HasError(), "%v", diags)
		state := modelOf[instanceModel](t, raw)
		assert.Equal(t, imageID, state.ImageID.ValueString())
		assert.Equal(t, "Ubuntu 24.04", state.ImageName.ValueString())
		assert.False(t, state.BlockDevice.IsNull())
		assert.Empty(t, state.BlockDevice.Elements(), "a volume made from an image is not a boot device here")
		assert.True(t, state.Tags.IsNull())
		assert.True(t, state.Metadata.IsNull())
		assert.True(t, state.SchedulerHints.IsNull())
	})

	t.Run("the boot volume is the first disk, wherever the API lists it", func(t *testing.T) {
		for name, device := range map[string]string{"virtio": "/dev/vda", "scsi": "/dev/sda"} {
			f := newServerFake(t)
			f.attachVolumes(
				map[string]any{"id": dataVolumeID, "delete_on_termination": false, "device": "/dev/vdb"},
				map[string]any{"id": volumeID, "delete_on_termination": true, "device": device},
			)

			raw, diags := importResource(t, f.resource(), serverID)
			require.False(t, diags.HasError(), "%s: %v", name, diags)
			var imported []blockDeviceModel
			require.False(t, modelOf[instanceModel](t, raw).BlockDevice.ElementsAs(t.Context(), &imported, false).HasError())
			require.Len(t, imported, 1, "%s: only the boot volume is a block device", name)
			assert.Equal(t, int64(0), imported[0].BootIndex.ValueInt64(), name)
			assert.Equal(t, destVolume, imported[0].DestinationType.ValueString(), "a required argument is restored")
			assert.Equal(t, imageID, imported[0].UUID.ValueString(), name)
			assert.Equal(t, int64(10), imported[0].VolumeSize.ValueInt64(), name)
			assert.True(t, imported[0].DeleteOnTermination.ValueBool(), name)
		}
	})

	t.Run("a server without one first disk is an error", func(t *testing.T) {
		f := newServerFake(t)
		f.attachVolumes(
			map[string]any{"id": volumeID, "delete_on_termination": false, "device": "/dev/vda"},
			map[string]any{"id": dataVolumeID, "delete_on_termination": false, "device": "/dev/sda"},
		)

		raw, diags := importResource(t, f.resource(), serverID)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "2 volumes are attached as the first disk")
		assert.True(t, raw.Raw.IsNull())
	})

	t.Run("a missing server is an error", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath, http.StatusNotFound, "Instance could not be found.")

		raw, diags := importResource(t, f.resource(), serverID)
		require.True(t, diags.HasError())
		assert.Equal(t, "Cloud server not found", diags[0].Summary())
		assert.True(t, raw.Raw.IsNull())
	})

	t.Run("a missing scope names the value", func(t *testing.T) {
		for scope, missing := range map[fakeConfig]string{
			{region: testRegion}:   "project_id",
			{project: testProject}: "region",
		} {
			raw, diags := importResource(t, &instanceResource{connection: connection{config: scope}}, serverID)
			require.True(t, diags.HasError())
			assert.Contains(t, diags[0].Detail(), missing)
			assert.True(t, raw.Raw.IsNull())
		}
	})

	t.Run("an API failure is not a missing server", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath, http.StatusForbidden, "Policy doesn't allow it.")

		raw, diags := importResource(t, f.resource(), serverID)
		require.True(t, diags.HasError())
		assert.NotEqual(t, "Cloud server not found", diags[0].Summary())
		assert.True(t, raw.Raw.IsNull())
	})

	t.Run("an ID that is not a UUID is rejected", func(t *testing.T) {
		_, diags := importResource(t, &instanceResource{}, "web")
		assert.True(t, diags.HasError())
	})
}
