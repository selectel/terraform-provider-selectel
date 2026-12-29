package compute

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	attachmentsPath = serverPath + "/os-volume_attachments"
	attachmentPath  = attachmentsPath + "/" + volumeID
)

func attachTimeoutsValue(create, remove string) timeouts.Value {
	value := func(text string) attr.Value {
		if text == "" {
			return types.StringNull()
		}

		return types.StringValue(text)
	}

	return timeouts.Value{Object: types.ObjectValueMust(
		map[string]attr.Type{"create": types.StringType, "delete": types.StringType},
		map[string]attr.Value{"create": value(create), "delete": value(remove)},
	)}
}

func volumeAttachPlan() volumeAttachModel {
	return volumeAttachModel{
		ID: types.StringUnknown(), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		InstanceID: types.StringValue(serverID), VolumeID: types.StringValue(volumeID),
		Tag: types.StringValue("data"), Device: types.StringUnknown(), Timeouts: attachTimeoutsValue("", ""),
	}
}

func volumeAttachState() volumeAttachModel {
	state := volumeAttachPlan()
	state.ID, state.Device = types.StringValue(serverID+"/"+volumeID), types.StringValue("/dev/sdb")

	return state
}

func apiAttachment() map[string]any {
	return map[string]any{"volumeAttachment": map[string]any{
		"serverId": serverID, "volumeId": volumeID, "device": "/dev/sdb", "tag": "data", "delete_on_termination": false,
	}}
}

func apiVolume(status string) map[string]any {
	return map[string]any{"volume": map[string]any{"id": volumeID, "status": status, "size": 10}}
}

func volumeAttach(f *fakeAPI) *volumeAttachResource {
	return &volumeAttachResource{connection: f.connection(), pollInterval: time.Millisecond}
}

func TestVolumeAttachCreate(t *testing.T) {
	t.Run("repeats while the server is busy with another task", func(t *testing.T) {
		f := newFakeAPI(t)
		busy := 2
		f.on("POST "+attachmentsPath, func(w http.ResponseWriter, _ []byte) {
			if busy > 0 {
				busy--
				f.reply(w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": 409, "message": "Cannot 'attach_volume' instance while it is in task_state detaching"}})

				return
			}
			f.reply(w, http.StatusOK, apiAttachment())
		})
		f.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
		f.answer("GET /volumes/"+volumeID, http.StatusOK, apiVolume("in-use"))

		_, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		assert.True(t, ok)
		assert.Equal(t, 3, f.count("POST "+attachmentsPath))
	})

	t.Run("waits for the server and the volume", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+attachmentsPath, http.StatusOK, apiAttachment())
		f.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
		reads := 0
		f.on("GET /volumes/"+volumeID, func(w http.ResponseWriter, _ []byte) {
			reads++
			status := "attaching"
			switch {
			case reads == 2:
				// A temporary error continues the wait.
				f.reply(w, http.StatusServiceUnavailable, map[string]any{"error": map[string]any{"message": "busy"}})
				return
			case reads > 3:
				status = "in-use"
			}
			f.reply(w, http.StatusOK, apiVolume(status))
		})

		state, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, volumeAttachState(), state)
		assert.Equal(t, 4, reads, "the attachment is ready only when the volume is in use")
		assert.JSONEq(t, `{"volumeAttachment": {"volumeId": "`+volumeID+`", "tag": "data"}}`, f.lastBody("POST "+attachmentsPath))
	})

	for name, test := range map[string]struct {
		status  int
		message string
	}{
		"a volume that is already attached": {http.StatusBadRequest, "Invalid volume: volume is already attached"},
		"a refusal":                         {http.StatusForbidden, "Policy doesn't allow it."},
	} {
		t.Run(name+" leaves no state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("POST "+attachmentsPath, test.status, test.message)

			_, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
			require.True(t, diags.HasError())
			assert.False(t, ok)
			assert.Contains(t, diags[0].Detail(), test.message)
		})
	}

	t.Run("a lost answer is resolved by reading the attachment, past a failed read", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+attachmentsPath, http.StatusBadGateway, "Bad Gateway")
		f.flaky("GET "+attachmentPath, 1, http.StatusOK, apiAttachment())
		f.answer("GET /volumes/"+volumeID, http.StatusOK, apiVolume("in-use"))

		state, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, volumeAttachState(), state)
		assert.Equal(t, 1, f.count("POST "+attachmentsPath))
	})

	t.Run("a lost answer without an attachment leaves no state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+attachmentsPath, http.StatusBadGateway, "Bad Gateway")
		f.fault("GET "+attachmentPath, http.StatusNotFound, "Volume attachment could not be found")

		_, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "Bad Gateway")
	})

	t.Run("an attachment with another tag is not taken as the created one", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+attachmentsPath, http.StatusBadGateway, "Bad Gateway")
		other := apiAttachment()
		other["volumeAttachment"].(map[string]any)["tag"] = "logs"
		f.answer("GET "+attachmentPath, http.StatusOK, other)

		_, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "Bad Gateway")
		assert.Contains(t, diags[0].Detail(), `already attached to cloud server `+serverID+` with the tag "logs"`)
	})

	t.Run("a volume in error keeps the ID", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+attachmentsPath, http.StatusOK, apiAttachment())
		f.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
		f.answer("GET /volumes/"+volumeID, http.StatusOK, apiVolume("error"))

		state, ok, diags := createResource(t, volumeAttach(f), volumeAttachPlan())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, serverID+"/"+volumeID, state.ID.ValueString())
		assert.Contains(t, diags[0].Detail(), "error status")
	})

	t.Run("a timeout from the timeouts block keeps the ID and reports the last state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+attachmentsPath, http.StatusOK, apiAttachment())
		f.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
		f.answer("GET /volumes/"+volumeID, http.StatusOK, apiVolume("attaching"))
		plan := volumeAttachPlan()
		plan.Timeouts = attachTimeoutsValue("1s", "")

		started := time.Now()
		state, ok, diags := createResource(t, volumeAttach(f), plan)
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Less(t, time.Since(started), 5*time.Second, "the configured timeout bounds the wait")
		assert.Equal(t, serverID+"/"+volumeID, state.ID.ValueString())
		assert.Contains(t, diags[0].Detail(), "attaching")
	})
}

func TestVolumeAttachSchemaRules(t *testing.T) {
	r := &volumeAttachResource{}
	for _, name := range []string{"project_id", "region", "instance_id", "volume_id", "tag"} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
	attributes := resourceSchema(r).Attributes
	assert.True(t, attributes["device"].IsComputed() && !attributes["device"].IsOptional(), "the cloud selects the device")
	for _, name := range []string{"multiattach", "vendor_options"} {
		assert.NotContains(t, attributes, name)
	}
	assert.Equal(t, 10*time.Minute, attachTimeouts.Create)
	assert.Equal(t, 10*time.Minute, attachTimeouts.Delete)
	block := resourceSchema(r).Blocks["timeouts"].(schema.SingleNestedBlock)
	for _, name := range []string{"create", "delete"} {
		assert.Contains(t, block.Attributes[name].GetMarkdownDescription(), "`10m`", name)
	}
}

func TestVolumeAttachRead(t *testing.T) {
	t.Run("follows the API", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+attachmentPath, http.StatusOK, map[string]any{"volumeAttachment": map[string]any{
			"serverId": serverID, "volumeId": volumeID, "device": "/dev/sdc", "tag": nil,
		}})

		state, ok, diags := readResource(t, volumeAttach(f), volumeAttachState())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, "/dev/sdc", state.Device.ValueString())
		assert.True(t, state.Tag.IsNull())
	})

	t.Run("a detached volume or a deleted server leaves the state", func(t *testing.T) {
		for _, message := range []string{"volume_id not found: " + volumeID, "Instance " + serverID + " could not be found."} {
			f := newFakeAPI(t)
			f.fault("GET "+attachmentPath, http.StatusNotFound, message)

			_, ok, diags := readResource(t, volumeAttach(f), volumeAttachState())
			assert.False(t, diags.HasError())
			assert.False(t, ok)
		}
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("GET "+attachmentPath, status, "failure")

			state, ok, diags := readResource(t, volumeAttach(f), volumeAttachState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, volumeAttachState(), state)
		})
	}
}

func TestVolumeAttachDelete(t *testing.T) {
	// detaching serves a detach that the API rejects as invalid a few times
	// and then accepts; the attachment disappears after the accepted request.
	detaching := func(f *fakeAPI, rejections int) {
		accepted := false
		f.on("DELETE "+attachmentPath, func(w http.ResponseWriter, _ []byte) {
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
		served := false
		f.on("GET "+attachmentPath, func(w http.ResponseWriter, _ []byte) {
			if accepted && !served {
				// A temporary error continues the wait.
				served = true
				f.reply(w, http.StatusServiceUnavailable, map[string]any{"computeFault": map[string]any{"code": 503, "message": "busy"}})
				return
			}
			if accepted {
				f.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "gone"}})
				return
			}
			f.reply(w, http.StatusOK, apiAttachment())
		})
	}

	t.Run("detaches and waits", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 0)

		diags := deleteResource(t, volumeAttach(f), volumeAttachState())
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 1, f.count("DELETE "+attachmentPath))
	})

	t.Run("a boot volume is detached without a local refusal", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 0)
		imported := volumeAttachState()
		imported.Tag, imported.Device = types.StringNull(), types.StringValue("/dev/sda")

		diags := deleteResource(t, volumeAttach(f), imported)
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 1, f.count("DELETE "+attachmentPath), "the request is sent; the cloud decides")
	})

	t.Run("repeats while the API rejects the request as invalid or the server is busy", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 3)

		diags := deleteResource(t, volumeAttach(f), volumeAttachState())
		assert.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, 4, f.count("DELETE "+attachmentPath))
	})

	t.Run("an attachment that is already gone", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("DELETE "+attachmentPath, http.StatusNotFound, "volume_id not found")

		assert.False(t, deleteResource(t, volumeAttach(f), volumeAttachState()).HasError())
	})

	t.Run("another refusal keeps the resource", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("DELETE "+attachmentPath, http.StatusForbidden, "Policy doesn't allow it.")

		diags := deleteResource(t, volumeAttach(f), volumeAttachState())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
		assert.Equal(t, 1, f.count("DELETE "+attachmentPath))
	})

	t.Run("the delete timeout from the timeouts block ends the repeats", func(t *testing.T) {
		f := newFakeAPI(t)
		detaching(f, 1_000_000)
		state := volumeAttachState()
		state.Timeouts = attachTimeoutsValue("", "200ms")

		started := time.Now()
		diags := deleteResource(t, volumeAttach(f), state)
		require.True(t, diags.HasError())
		assert.Less(t, time.Since(started), 5*time.Second)
		assert.Contains(t, diags[0].Detail(), "still attached")
		assert.Contains(t, diags[0].Detail(), "the last detach request was refused", "the error tells why the request never passed")
		assert.Regexp(t, "task_state (detaching|rebooting)", diags[0].Detail())
	})
}

// expiringContext expires in two steps: Err reports the deadline at once, and
// Done closes later. A real deadline does both at the same moment, so whether
// the wait sees the request that the deadline cut off is a matter of chance.
type expiringContext struct {
	context.Context
	expired atomic.Bool
	done    chan struct{}
}

func (c *expiringContext) Done() <-chan struct{} { return c.done }

func (c *expiringContext) Err() error {
	if c.expired.Load() {
		return context.DeadlineExceeded
	}

	return nil
}

func TestDetachReportsTheLastRefusal(t *testing.T) {
	parent, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	ctx := &expiringContext{Context: parent, done: make(chan struct{})}
	requests := 0
	finish := sync.OnceFunc(func() { close(ctx.done) })

	err := detach(ctx, time.Millisecond, "port", func() error {
		requests++
		switch requests {
		case 1:
			return &sdk.Error{Kind: sdk.KindInvalidRequest, StatusCode: http.StatusBadRequest, Message: "Instance is in task_state rebooting"}
		case 2:
			ctx.expired.Store(true)
		default:
			// The result of the second request is recorded by now.
			finish()
		}

		return &sdk.Error{Kind: sdk.KindTimeout, Message: "the request timed out", Err: context.DeadlineExceeded}
	}, func() error { return nil })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "the last detach request was refused")
	assert.Contains(t, err.Error(), "task_state rebooting")
	assert.NotContains(t, err.Error(), "deadline exceeded", "a request that the deadline cut off is not a refusal")
}

func TestVolumeAttachImport(t *testing.T) {
	existing := newFakeAPI(t)
	existing.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
	r := volumeAttach(existing)

	state, diags := importResource(t, r, serverID+"/"+volumeID)
	require.False(t, diags.HasError(), "%v", diags)
	assert.Equal(t, serverID+"/"+volumeID, stringAt(t, state, "id"))
	assert.Equal(t, serverID, stringAt(t, state, "instance_id"))
	assert.Equal(t, volumeID, stringAt(t, state, "volume_id"))
	assert.Equal(t, testProject, stringAt(t, state, "project_id"))
	assert.Equal(t, testRegion, stringAt(t, state, "region"))

	// The read that follows fills the remaining arguments and attributes.
	f := newFakeAPI(t)
	f.answer("GET "+attachmentPath, http.StatusOK, apiAttachment())
	imported := volumeAttachState()
	imported.Tag, imported.Device = types.StringNull(), types.StringNull()
	read, ok, diags := readResource(t, volumeAttach(f), imported)
	require.False(t, diags.HasError(), "%v", diags)
	require.True(t, ok)
	assert.Equal(t, volumeAttachState(), read)

	for _, id := range []string{serverID, serverID + "/" + volumeID + "/x", "web/data", serverID + "/"} {
		raw, diags := importResource(t, r, id)
		require.True(t, diags.HasError(), id)
		assert.True(t, raw.Raw.IsNull())
	}

	missing := newFakeAPI(t)
	missing.fault("GET "+attachmentPath, http.StatusNotFound, "Volume attachment could not be found")
	raw, diags := importResource(t, volumeAttach(missing), serverID+"/"+volumeID)
	require.True(t, diags.HasError())
	assert.Equal(t, "Network volume attachment not found", diags[0].Summary())
	assert.Contains(t, diags[0].Detail(), "project "+testProject+", pool "+testRegion, "the error names the scope")
	assert.True(t, raw.Raw.IsNull())

	unscoped := &volumeAttachResource{connection: connection{config: fakeConfig{region: testRegion}}}
	raw, diags = importResource(t, unscoped, serverID+"/"+volumeID)
	require.True(t, diags.HasError())
	assert.Contains(t, diags[0].Detail(), "project_id")
	assert.True(t, raw.Raw.IsNull())
}
