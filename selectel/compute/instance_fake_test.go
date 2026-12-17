package compute

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"
)

const (
	serversPath = "/servers"
	serverPath  = serversPath + "/" + serverID
	actionPath  = serverPath + "/action"
	flavorName  = "SL1.1-1024"
)

// serverFake is a cloud with one flavor, one image, one network and one server
// whose status follows the actions that it receives.
type serverFake struct {
	*fakeAPI
	// view is the server as the API reports it.
	view map[string]any
	// statuses are reported in order before the status of view; the last repeats
	// until an action changes it.
	statuses   []string
	interfaces []map[string]any
	// actions are the names of the received actions, in order.
	actions []string
	// failAction makes the named action fail with the status and the message.
	failAction map[string]int
	// resizeOutcome selects what a resize does; by default the server waits for a confirmation.
	resizeOutcome string
	// confirmConflict makes the confirmation answer with a conflict after the
	// cloud has confirmed the resize itself.
	confirmConflict bool
	// settled is the status of the server after a confirmed resize.
	settled string
	// failTag makes adding the tag fail with the status.
	failTag map[string]int
	// deleted is set by a delete request; the server is then not found.
	deleted bool
	// forbidReads is the number of reads after the preemptible tag is removed
	// before the cloud sets the forbid time; the API shows null until then.
	forbidReads int
	// noForbidPeriod is a pool without a forbid period: the API omits the field.
	noForbidPeriod bool
	// restoreTag is a cloud that fails to take the server out of the
	// preemptible mode and restores the tag.
	restoreTag bool
	// transient is the number of reads after each write of the server that
	// fail with a temporary error, as the API does under load.
	transient int
	// unstable is the number of reads left that fail with a temporary error.
	unstable int
}

// written arms the temporary read errors that follow a write.
func (f *serverFake) written() { f.unstable = f.transient }

func apiInterface(port, net, mac, ip string) map[string]any {
	return map[string]any{
		"port_id": port, "net_id": net, "mac_addr": mac, "port_state": "ACTIVE",
		"fixed_ips": []map[string]string{{"ip_address": ip, "subnet_id": "subnet"}},
	}
}

// forbidTime is the end of the forbid period that the fake cloud sets.
const forbidTime = "2026-11-20T10:00:00+00:00"

func newServerFake(t *testing.T) *serverFake {
	t.Helper()
	f := &serverFake{fakeAPI: newFakeAPI(t), failAction: map[string]int{}, failTag: map[string]int{}, settled: statusActive}
	f.view = map[string]any{
		"id": serverID, "name": "web", "status": statusActive,
		"flavor": map[string]any{"original_name": flavorName, "vcpus": 1, "ram": 1024, "disk": 0},
		"image":  "", "OS-EXT-AZ:availability_zone": "ru-9a", "key_name": nil, "config_drive": "",
		"addresses": map[string]any{"net": []map[string]any{
			{"addr": "10.0.0.5", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:01"},
		}},
		"accessIPv4": "", "accessIPv6": "", "metadata": map[string]string{}, "tags": []string{},
		"server_groups": []string{}, "os-extended-volumes:volumes_attached": []any{},
		"preemptible_forbidden_until": nil, "fault": nil,
		"created": "2026-11-16T09:00:00Z", "updated": "2026-11-16T09:00:00Z",
	}
	f.interfaces = []map[string]any{apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.5")}
	listed := []map[string]any{
		listedFlavor("1012", flavorName, 1, 1024, 0, true),
		listedFlavor("1013", "SL1.2-2048", 2, 2048, 0, true),
	}
	f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": listed})
	f.answer("GET /flavors/1012", http.StatusOK, map[string]any{"flavor": listed[0]})
	f.answer("GET /flavors/1013", http.StatusOK, map[string]any{"flavor": listed[1]})
	f.answer("GET /v2/images/"+imageID, http.StatusOK, map[string]any{"id": imageID, "name": "Ubuntu 24.04", "status": "active"})
	f.answer("GET /v2/images", http.StatusOK, map[string]any{"images": []map[string]any{
		{"id": imageID, "name": "Ubuntu 24.04", "status": "active"},
	}})
	f.answer("GET /v2.0/networks", http.StatusOK, map[string]any{"networks": []map[string]any{{"id": networkID, "name": "net"}}})
	f.on("POST "+serversPath, func(w http.ResponseWriter, body []byte) {
		var request struct {
			Server map[string]any `json:"server"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			f.t.Errorf("decode create: %v", err)
		}
		f.view["user_data"] = request.Server["user_data"]
		f.written()
		f.reply(w, http.StatusAccepted, map[string]any{"server": map[string]any{"id": serverID}})
	})
	f.on("GET "+serverPath, f.read)
	f.on("GET "+serversPath+"/detail", func(w http.ResponseWriter, _ []byte) {
		servers := []map[string]any{}
		if !f.deleted {
			servers = append(servers, f.view)
		}
		f.reply(w, http.StatusOK, map[string]any{"servers": servers})
	})
	f.on("GET "+serverPath+"/os-interface", func(w http.ResponseWriter, _ []byte) {
		f.reply(w, http.StatusOK, map[string]any{"interfaceAttachments": f.interfaces})
	})
	f.on("POST "+actionPath, f.action)
	f.on("PUT "+serverPath, func(w http.ResponseWriter, body []byte) {
		var request struct {
			Server map[string]any `json:"server"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			f.t.Errorf("decode update: %v", err)
		}
		if name, ok := request.Server["name"]; ok {
			f.view["name"] = name
		}
		if userData, ok := request.Server["user_data"]; ok {
			f.view["user_data"] = userData
		}
		f.reply(w, http.StatusOK, map[string]any{"server": f.view})
	})
	f.on("POST "+serverPath+"/metadata", func(w http.ResponseWriter, body []byte) {
		var request struct {
			Metadata map[string]string `json:"metadata"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			f.t.Errorf("decode metadata: %v", err)
		}
		metadata := f.view["metadata"].(map[string]string)
		maps.Copy(metadata, request.Metadata)
		f.reply(w, http.StatusOK, map[string]any{"metadata": metadata})
	})
	f.prefixes["DELETE "+serverPath+"/metadata/"] = func(w http.ResponseWriter, _ []byte) {
		last := f.calls[len(f.calls)-1]
		delete(f.view["metadata"].(map[string]string), last[len("DELETE "+serverPath+"/metadata/"):])
		w.WriteHeader(http.StatusNoContent)
	}
	f.prefixes["PUT "+serverPath+"/tags/"] = func(w http.ResponseWriter, _ []byte) {
		tag := f.calls[len(f.calls)-1][len("PUT "+serverPath+"/tags/"):]
		if status, fails := f.failTag[tag]; fails {
			f.reply(w, status, map[string]any{"forbidden": map[string]any{"code": status, "message": "Setting instance to preemptible is forbidden until 2026-11-20"}})
			return
		}
		f.view["tags"] = append(f.view["tags"].([]string), tag)
		w.WriteHeader(http.StatusCreated)
	}
	f.prefixes["DELETE "+serverPath+"/tags/"] = func(w http.ResponseWriter, _ []byte) {
		f.written()
		tag := f.calls[len(f.calls)-1][len("DELETE "+serverPath+"/tags/"):]
		kept := []string{}
		for _, candidate := range f.view["tags"].([]string) {
			if candidate != tag {
				kept = append(kept, candidate)
			}
		}
		f.view["tags"] = kept
		switch {
		case tag != preemptibleTag:
		case f.restoreTag:
			f.view["tags"] = append(kept, preemptibleTag)
		case f.noForbidPeriod:
			delete(f.view, "preemptible_forbidden_until")
		case f.forbidReads == 0:
			f.view["preemptible_forbidden_until"] = forbidTime
		}
		w.WriteHeader(http.StatusNoContent)
	}
	f.on("DELETE "+serverPath, func(w http.ResponseWriter, _ []byte) {
		f.written()
		f.deleted = true
		w.WriteHeader(http.StatusNoContent)
	})

	return f
}

// read answers a read of the server as the API reports it.
func (f *serverFake) read(w http.ResponseWriter, _ []byte) {
	if f.unstable > 0 {
		f.unstable--
		f.reply(w, http.StatusServiceUnavailable, map[string]any{"fault": map[string]any{"code": 503, "message": "busy"}})
		return
	}
	if f.deleted {
		f.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "gone"}})
		return
	}
	view := map[string]any{}
	maps.Copy(view, f.view)
	if len(f.statuses) != 0 {
		view["status"] = f.statuses[0]
		f.statuses = f.statuses[1:]
	}
	if f.forbidReads > 0 && !slices.Contains(f.view["tags"].([]string), preemptibleTag) {
		if f.forbidReads--; f.forbidReads == 0 {
			f.view["preemptible_forbidden_until"] = forbidTime
		}
	}
	f.reply(w, http.StatusOK, map[string]any{"server": view})
}

// action applies the effect of a server action to the reported status.
func (f *serverFake) action(w http.ResponseWriter, body []byte) {
	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		f.t.Errorf("decode action: %v", err)
	}
	f.written()
	for name := range request {
		f.actions = append(f.actions, name)
		if status, fails := f.failAction[name]; fails {
			f.reply(w, status, map[string]any{"fault": map[string]any{"code": status, "message": name + " is not allowed"}})
			return
		}
		switch name {
		case "resize":
			f.resize()
		case "confirmResize":
			if f.view["status"] != statusVerifyResize {
				f.reply(w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": 409, "message": "Cannot 'confirmResize' instance"}})
				return
			}
			f.view["status"] = f.settled
			if f.confirmConflict {
				f.reply(w, http.StatusConflict, map[string]any{"conflictingRequest": map[string]any{"code": 409, "message": "Cannot 'confirmResize' instance"}})
				return
			}
			w.WriteHeader(http.StatusNoContent)

			return
		case "rebuild":
			var rebuild struct {
				Rebuild struct {
					ImageRef string `json:"imageRef"`
				} `json:"rebuild"`
			}
			if err := json.Unmarshal(body, &rebuild); err != nil {
				f.t.Errorf("decode rebuild: %v", err)
			}
			f.view["image"] = map[string]any{"id": rebuild.Rebuild.ImageRef}
			f.statuses = []string{statusRebuild}
		case "leaveServerGroup":
			f.view["server_groups"] = []string{}
			w.WriteHeader(http.StatusOK)

			return
		case "os-stop":
			f.view["status"] = statusShutoff
		case "os-start", "unpause", "unshelve":
			f.view["status"] = statusActive
		case "pause":
			f.view["status"] = statusPaused
		case "shelve":
			f.view["status"] = statusOffloaded
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

// resize applies the configured outcome of a flavor change.
func (f *serverFake) resize() {
	resized := map[string]any{"original_name": "SL1.2-2048", "vcpus": 2, "ram": 2048, "disk": 0}
	switch f.resizeOutcome {
	case "confirmed by the cloud":
		f.view["flavor"] = resized
		f.statuses = []string{statusResize}
	case "reverted":
		f.statuses = []string{statusResize}
		f.view["fault"] = map[string]any{"code": 400, "message": "Flavor's disk type does not match"}
	case "error":
		f.view["status"] = statusError
		f.view["fault"] = map[string]any{"code": 500, "message": "No valid host was found."}
	default:
		f.view["flavor"] = resized
		f.statuses = []string{statusResize}
		f.view["status"] = statusVerifyResize
	}
}

func (f *serverFake) resource() *instanceResource {
	return &instanceResource{connection: f.connection(), pollInterval: time.Millisecond}
}

// createBody is the server object of the create request.
func (f *serverFake) createBody() map[string]any {
	var request struct {
		Server map[string]any `json:"server"`
		Hints  map[string]any `json:"os:scheduler_hints"`
	}
	if err := json.Unmarshal([]byte(f.lastBody("POST "+serversPath)), &request); err != nil {
		f.t.Fatalf("decode create request: %v", err)
	}
	if request.Hints != nil {
		request.Server["os:scheduler_hints"] = request.Hints
	}
	// The creation token is new on every request; createToken checks it.
	if metadata, ok := request.Server["metadata"].(map[string]any); ok {
		delete(metadata, createTokenKey)
		if len(metadata) == 0 {
			delete(request.Server, "metadata")
		}
	}

	return request.Server
}

// createToken is the creation token of the last create request.
func (f *serverFake) createToken() string {
	var request struct {
		Server struct {
			Metadata map[string]string `json:"metadata"`
		} `json:"server"`
	}
	if err := json.Unmarshal([]byte(f.lastBody("POST "+serversPath)), &request); err != nil {
		f.t.Fatalf("decode create request: %v", err)
	}

	return request.Server.Metadata[createTokenKey]
}
