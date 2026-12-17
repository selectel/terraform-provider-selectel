package blockstorage

import (
	"cmp"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	sdk "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	compute "github.com/selectel/compute-go/pkg/v1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteSafety(t *testing.T) {
	for name, tc := range map[string]struct {
		volume func(*volume.View)
		// reads are the statuses of the volume reads in order, where 200
		// returns the volume; the last status repeats.
		reads []int
		// listed keeps the volume in the complete list after a 404.
		listed bool
		// deleteStatus answers the delete request; zero is 202.
		deleteStatus int
		deletes      int
		err          string
	}{
		"delete":                  {reads: []int{200, 404}, deletes: 1},
		"transient error in wait": {reads: []int{200, 503, 404}, deletes: 1},
		"already deleting":        {volume: func(v *volume.View) { v.Status = "deleting" }, reads: []int{200, 404}},
		"absent":                  {reads: []int{404}},
		"hidden":                  {reads: []int{404}, listed: true, err: "Confirm volume absence"},
		"forbidden":               {reads: []int{403}, err: "Read volume before deletion"},
		"delete fails":            {reads: []int{200}, deleteStatus: 409, deletes: 1, err: "Delete volume"},
		"wait fails":              {reads: []int{200, 403}, deletes: 1, err: "Wait for deleted volume"},
	} {
		t.Run(name, func(t *testing.T) {
			current := apiVolume()
			if tc.volume != nil {
				tc.volume(&current)
			}
			reads, deletes := 0, 0
			r := testResource(testClient(t, func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.URL.Path == "/volumes/detail":
					all := []volume.View{}
					if tc.listed {
						all = append(all, current)
					}
					writeJSON(t, w, http.StatusOK, map[string]any{"volumes": all})
				case req.Method == http.MethodDelete:
					deletes++
					w.WriteHeader(cmp.Or(tc.deleteStatus, http.StatusAccepted))
				default:
					status := tc.reads[min(reads, len(tc.reads)-1)]
					reads++
					if status != http.StatusOK {
						w.WriteHeader(status)
						return
					}
					writeJSON(t, w, status, map[string]any{"volume": current})
				}
			}))
			prior := model()
			// The default timeouts apply when the configuration has no timeouts block.
			prior.Timeouts = defaultTimeouts()
			state := stateOf(t, r, prior)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			response := resource.DeleteResponse{State: state}
			r.Delete(ctx, resource.DeleteRequest{State: state}, &response)

			assert.Equal(t, tc.deletes, deletes)
			if tc.err == "" {
				require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
				return
			}
			require.True(t, response.Diagnostics.HasError())
			assert.Equal(t, tc.err, response.Diagnostics.Errors()[0].Summary())
			assert.Equal(t, volumeID, readModel(t, response.State).ID.ValueString())
		})
	}
}

const serverID = "33333333-3333-4333-8333-333333333333"

// attachedVolume is a cloud with one volume attached to one server. The volume
// follows the detach requests that the Compute API accepts.
type attachedVolume struct {
	t *testing.T
	// status is the volume status; the statuses before it are reported first.
	status   string
	statuses []string
	// detachStatus answers a detach request with detachMessage; zero accepts
	// it. busyAnswers is the number of 409 answers about a server task first.
	detachStatus  int
	detachMessage string
	busyAnswers   int
	// stuck keeps the volume attached after an accepted detach.
	stuck bool
	// serverGone answers 404 for the server, and serverDeleted shows it in the
	// DELETED status; noAttachments lists none for an attached volume.
	serverGone    bool
	serverDeleted bool
	noAttachments bool
	requests      []string
}

func (a *attachedVolume) resource() *volumeResource {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		key := req.Method + " " + req.URL.Path
		if req.URL.Path != "/volumes/"+volumeID || req.Method != http.MethodGet {
			a.requests = append(a.requests, key)
		}
		switch key {
		case "GET /volumes/" + volumeID:
			status := a.status
			if len(a.statuses) != 0 {
				status, a.statuses = a.statuses[0], a.statuses[1:]
			}
			if status == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			current := apiVolume()
			current.Status = status
			if status != statusAvailable && status != statusDeleting && !a.noAttachments {
				current.Attachments = []volume.Attachment{{ID: volumeID, ServerID: serverID}}
			}
			writeJSON(a.t, w, http.StatusOK, map[string]any{"volume": current})
		case "DELETE /servers/" + serverID + "/os-volume_attachments/" + volumeID:
			if a.busyAnswers > 0 {
				a.busyAnswers--
				message := "Cannot 'detach_volume' instance " + serverID + " while it is in task_state resize_migrating"
				writeJSON(a.t, w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": http.StatusConflict, "message": message}})

				return
			}
			if a.detachStatus != 0 {
				message := cmp.Or(a.detachMessage, "detach refused")
				writeJSON(a.t, w, a.detachStatus, map[string]any{"fault": map[string]any{"code": a.detachStatus, "message": message}})
				return
			}
			if !a.stuck {
				a.status = statusAvailable
			}
			w.WriteHeader(http.StatusAccepted)
		case "GET /servers/" + serverID:
			if a.serverGone {
				writeJSON(a.t, w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "Instance could not be found."}})
				return
			}
			status := "ACTIVE"
			if a.serverDeleted {
				status = "DELETED"
			}
			writeJSON(a.t, w, http.StatusOK, map[string]any{"server": map[string]any{"id": serverID, "status": status}})
		case "DELETE /volumes/" + volumeID:
			a.status = ""
			w.WriteHeader(http.StatusAccepted)
		case "GET /volumes/detail":
			writeJSON(a.t, w, http.StatusOK, map[string]any{"volumes": []volume.View{}})
		default:
			a.t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	a.t.Cleanup(server.Close)
	volumes, err := sdk.NewClient(sdk.Config{Endpoint: server.URL, Token: "token"})
	require.NoError(a.t, err)
	servers, err := compute.NewClient(compute.Config{Endpoint: server.URL, Token: "token"})
	require.NoError(a.t, err)

	return &volumeResource{
		connection:   connection{config: testConfig{client: volumes, compute: servers, project: "project", region: "ru-1"}},
		pollInterval: time.Millisecond,
	}
}

func (a *attachedVolume) delete(timeout string) resource.DeleteResponse {
	r := a.resource()
	prior := model()
	prior.Timeouts = timeouts.Value{Object: types.ObjectValueMust(
		map[string]attr.Type{"create": types.StringType, "update": types.StringType, "delete": types.StringType},
		map[string]attr.Value{"create": types.StringNull(), "update": types.StringNull(), "delete": types.StringValue(timeout)},
	)}
	state := stateOf(a.t, r, prior)
	response := resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)

	return response
}

func TestDeleteAttachedVolume(t *testing.T) {
	detach := "DELETE /servers/" + serverID + "/os-volume_attachments/" + volumeID
	remove := "DELETE /volumes/" + volumeID
	list := "GET /volumes/detail"
	readServer := "GET /servers/" + serverID

	t.Run("detaches the volume, then deletes it", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, remove, list}, cloud.requests)
	})

	t.Run("waits for an attachment in progress", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse, statuses: []string{statusAttaching, statusAttaching, statusAttaching}}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, remove, list}, cloud.requests, "the detach comes after the attachment is over")
	})

	t.Run("a volume that the cloud is deleting is only awaited", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: "", statuses: []string{statusDeleting, statusDeleting}}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{list}, cloud.requests, "no detach and no second delete")
	})

	t.Run("a missing attachment does not stop the deletion", func(t *testing.T) {
		// The server operation that caused the answer detached the volume itself.
		cloud := &attachedVolume{t: t, status: statusAvailable, statuses: []string{statusInUse}, detachStatus: http.StatusNotFound}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, readServer, remove, list}, cloud.requests)
	})

	t.Run("a stale attachment of a deleted server fails at once", func(t *testing.T) {
		for name, cloud := range map[string]*attachedVolume{
			"a missing server":                     {t: t, status: statusInUse, detachStatus: http.StatusNotFound, serverGone: true},
			"a server shown in the DELETED status": {t: t, status: statusInUse, detachStatus: http.StatusNotFound, serverDeleted: true},
		} {
			response := cloud.delete("5s")
			require.True(t, response.Diagnostics.HasError(), name)
			assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), "attached to cloud servers that are not found: "+serverID, name)
			assert.Equal(t, []string{detach, readServer}, cloud.requests, "%s: the volume is not deleted", name)
		}
	})

	t.Run("an attachment that the deleted server released does not stop the deletion", func(t *testing.T) {
		cloud := &attachedVolume{
			t: t, status: statusAvailable, statuses: []string{statusInUse},
			detachStatus: http.StatusNotFound, serverGone: true,
		}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, readServer, remove, list}, cloud.requests)
	})

	t.Run("an in-use volume without attachments fails at once", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse, noAttachments: true}

		response := cloud.delete("5s")
		require.True(t, response.Diagnostics.HasError())
		assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), "without attachments")
		assert.Empty(t, cloud.requests, "no detach and no deletion")
	})

	t.Run("a volume that disappears during the wait is deleted", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: "", statuses: []string{statusInUse, statusDetaching}, stuck: true}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, remove, list}, cloud.requests, "the delete of a missing volume is a success")
	})

	t.Run("a server busy with a task is detached once the task ends", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse, busyAnswers: 2}

		response := cloud.delete("5s")
		require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		assert.Equal(t, []string{detach, detach, detach, remove, list}, cloud.requests)
	})

	t.Run("a locked server stops the deletion with the cause", func(t *testing.T) {
		cloud := &attachedVolume{
			t: t, status: statusInUse,
			detachStatus: http.StatusConflict, detachMessage: "Instance " + serverID + " is locked",
		}

		response := cloud.delete("5s")
		require.True(t, response.Diagnostics.HasError())
		assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), "is locked")
		assert.Equal(t, []string{detach}, cloud.requests, "the detach is not repeated and the volume is not deleted")
	})

	t.Run("a refused detach keeps the volume and the resource", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse, detachStatus: http.StatusForbidden}

		response := cloud.delete("5s")
		require.True(t, response.Diagnostics.HasError())
		assert.Equal(t, "Detach volume before deletion", response.Diagnostics.Errors()[0].Summary())
		assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), "detach refused")
		assert.Equal(t, []string{detach}, cloud.requests, "the volume is not deleted")
		assert.Equal(t, volumeID, readModel(t, response.State).ID.ValueString())
	})

	t.Run("the delete timeout bounds the wait for the detach", func(t *testing.T) {
		cloud := &attachedVolume{t: t, status: statusInUse, stuck: true}

		started := time.Now()
		response := cloud.delete("100ms")
		require.True(t, response.Diagnostics.HasError())
		assert.Less(t, time.Since(started), 5*time.Second)
		assert.Contains(t, response.Diagnostics.Errors()[0].Detail(), volumeID, "the error names the volume")
		assert.Equal(t, []string{detach}, cloud.requests)
		assert.Equal(t, volumeID, readModel(t, response.State).ID.ValueString())
	})
}

func TestDeleteDetachedVolumeDoesNotCallCompute(t *testing.T) {
	// testResource has no Compute client: asking for it would fail the deletion.
	deleted := false
	r := testResource(testClient(t, func(w http.ResponseWriter, req *http.Request) {
		switch {
		case req.URL.Path == "/volumes/detail":
			writeJSON(t, w, http.StatusOK, map[string]any{"volumes": []volume.View{}})
		case req.Method == http.MethodDelete:
			deleted = true
			w.WriteHeader(http.StatusAccepted)
		case deleted:
			w.WriteHeader(http.StatusNotFound)
		default:
			writeJSON(t, w, http.StatusOK, map[string]any{"volume": apiVolume()})
		}
	}))
	prior := model()
	prior.Timeouts = defaultTimeouts()
	state := stateOf(t, r, prior)
	response := resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)

	require.False(t, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	assert.True(t, deleted)
}
