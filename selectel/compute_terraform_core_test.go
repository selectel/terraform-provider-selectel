package selectel

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/stretchr/testify/assert"
)

const (
	fakeCloudProject = "a07abc12310546f1b9291ab3013a7d75"
	fakeCloudRegion  = "ru-9"
	fakeCloudServer  = "11111111-1111-4111-8111-111111111111"
	fakeCloudGroup   = "22222222-2222-4222-8222-222222222222"
	fakeCloudImage   = "33333333-3333-4333-8333-333333333333"
	fakeCloudPort    = "44444444-4444-4444-8444-444444444444"
	fakeCloudNetwork = "55555555-5555-4555-8555-555555555555"
	fakeCloudVolume  = "66666666-6666-4666-8666-666666666666"
	fakeCloudPort2   = "77777777-7777-4777-8777-777777777777"
	fakeCloudBoot    = "88888888-8888-4888-8888-888888888888"
)

// fakeCloud is a minimal Keystone, Compute, Image and Block Storage API in one
// server. It lets Terraform itself plan, apply, refresh and import the cloud
// server resources, which checks what unit tests of single operations cannot:
// that every plan is valid and every applied state matches its plan.
type fakeCloud struct {
	t   *testing.T
	mu  sync.Mutex
	url string

	server     map[string]any
	interfaces []map[string]any
	attached   map[string]map[string]any
	flavors    map[string]map[string]any
	groups     map[string]map[string]any
	keys       map[string]map[string]any
	// interfaceRequests are the bodies of the interface attach requests.
	interfaceRequests []map[string]any
	// serversCreated counts the create requests: a replacement makes another one.
	serversCreated int
}

func newFakeCloud(t *testing.T) *fakeCloud {
	t.Helper()
	cloud := &fakeCloud{
		t: t, attached: map[string]map[string]any{}, groups: map[string]map[string]any{}, keys: map[string]map[string]any{},
		flavors: map[string]map[string]any{},
	}
	api := httptest.NewServer(http.HandlerFunc(cloud.serve))
	t.Cleanup(api.Close)
	cloud.url = api.URL

	return cloud
}

func (c *fakeCloud) reply(w http.ResponseWriter, status int, value any) {
	w.WriteHeader(status)
	if value != nil {
		assert.NoError(c.t, json.NewEncoder(w).Encode(value))
	}
}

func (c *fakeCloud) notFound(w http.ResponseWriter) {
	c.reply(w, http.StatusNotFound, map[string]any{"itemNotFound": map[string]any{"code": 404, "message": "not found"}})
}

func (c *fakeCloud) token(w http.ResponseWriter, method string) {
	endpoint := func(service, path string) map[string]any {
		return map[string]any{"type": service, "name": service, "endpoints": []any{map[string]string{
			"interface": "public", "region": fakeCloudRegion, "region_id": fakeCloudRegion, "url": c.url + path,
		}}}
	}
	w.Header().Set("X-Subject-Token", "token")
	status := http.StatusOK
	if method == http.MethodPost {
		status = http.StatusCreated
	}
	c.reply(w, status, map[string]any{"token": map[string]any{
		"expires_at": "2099-01-01T00:00:00.000000Z", "issued_at": "2026-01-01T00:00:00.000000Z",
		"methods": []string{"password"}, "project": map[string]string{"id": fakeCloudProject},
		"catalog": []any{
			endpoint("identity", "/v3"), endpoint("compute", "/compute"), endpoint("image", "/image"),
			endpoint("volumev3", "/volume"), endpoint("network", "/network"),
		},
	}})
}

func (c *fakeCloud) serve(w http.ResponseWriter, req *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	body, _ := io.ReadAll(req.Body)
	w.Header().Set("Content-Type", "application/json")
	path := req.URL.Path
	switch {
	case path == "/v3/auth/tokens":
		c.token(w, req.Method)
	case strings.HasPrefix(path, "/compute/"):
		c.compute(w, req.Method, strings.TrimPrefix(path, "/compute/"), body)
	case path == "/image/v2/images/"+fakeCloudImage:
		c.reply(w, http.StatusOK, map[string]any{"id": fakeCloudImage, "name": "image", "status": "active"})
	case strings.HasPrefix(path, "/volume/volumes/"):
		c.volume(w, strings.TrimPrefix(path, "/volume/volumes/"))
	default:
		c.t.Errorf("unexpected request %s %s", req.Method, path)
		w.WriteHeader(http.StatusTeapot)
	}
}

func (c *fakeCloud) volume(w http.ResponseWriter, id string) {
	status, bootable := "available", "false"
	if _, ok := c.attached[id]; ok {
		status = "in-use"
	}
	if id == fakeCloudBoot {
		status, bootable = "in-use", "true"
	}
	c.reply(w, http.StatusOK, map[string]any{"volume": map[string]any{
		"id": id, "status": status, "size": 10, "volume_type": "fast.ru-9a", "bootable": bootable,
		"volume_image_metadata": map[string]string{"image_id": fakeCloudImage},
	}})
}

// collection serves create, read and delete of the objects of one collection.
func (c *fakeCloud) collection(
	w http.ResponseWriter, method, id string, body []byte, items map[string]map[string]any, envelope, key string,
	created int, complete func(map[string]any),
) {
	switch {
	case method == http.MethodPost:
		var request map[string]map[string]any
		assert.NoError(c.t, json.Unmarshal(body, &request))
		item := request[envelope]
		complete(item)
		items[fmt.Sprint(item[key])] = item
		c.reply(w, created, map[string]any{envelope: item})
	case method == http.MethodGet && id == "":
		all := make([]map[string]any, 0, len(items))
		for _, item := range items {
			all = append(all, item)
		}
		c.reply(w, http.StatusOK, map[string]any{envelope + "s": all})
	case items[id] == nil:
		c.notFound(w)
	case method == http.MethodGet:
		c.reply(w, http.StatusOK, map[string]any{envelope: items[id]})
	case method == http.MethodDelete:
		delete(items, id)
		w.WriteHeader(http.StatusNoContent)
	}
}

func (c *fakeCloud) compute(w http.ResponseWriter, method, path string, body []byte) {
	collection, rest, _ := strings.Cut(path, "/")
	switch {
	case collection == "os-server-groups":
		c.collection(w, method, rest, body, c.groups, "server_group", "id", http.StatusOK, func(group map[string]any) {
			group["id"], group["members"] = fakeCloudGroup, []string{}
			if group["rules"] == nil {
				group["rules"] = map[string]any{}
			}
		})
	case collection == "os-keypairs":
		c.collection(w, method, rest, body, c.keys, "keypair", "name", http.StatusCreated, func(key map[string]any) {
			key["fingerprint"], key["type"], key["user_id"] = "SHA256:abc", "ssh", "user"
		})
	case collection == "flavors" && rest == "detail":
		all := make([]map[string]any, 0, len(c.flavors))
		for _, item := range c.flavors {
			all = append(all, item)
		}
		c.reply(w, http.StatusOK, map[string]any{"flavors": all})
	case collection == "flavors" && method == http.MethodDelete && c.flavors[rest] != nil:
		delete(c.flavors, rest)
		w.WriteHeader(http.StatusAccepted)
	case collection == "flavors":
		c.collection(w, method, rest, body, c.flavors, "flavor", "id", http.StatusOK, func(flavor map[string]any) {
			if flavor["id"] == nil {
				flavor["id"] = "generated-" + fmt.Sprint(flavor["name"])
			}
			flavor["extra_specs"], flavor["availability_zones"] = map[string]string{}, []string{"ru-9a"}
			flavor["swap"], flavor["OS-FLV-EXT-DATA:ephemeral"], flavor["rxtx_factor"] = 0, 0, 1.0
		})
	case collection == "servers":
		c.servers(w, method, rest, body)
	default:
		c.t.Errorf("unexpected Compute request %s %s", method, path)
		w.WriteHeader(http.StatusTeapot)
	}
}

func (c *fakeCloud) servers(w http.ResponseWriter, method, path string, body []byte) {
	if method == http.MethodPost && path == "" {
		c.createServer(w, body)
		return
	}
	if method == http.MethodGet && path == "detail" {
		servers := []map[string]any{}
		if c.server != nil {
			servers = append(servers, c.server)
		}
		c.reply(w, http.StatusOK, map[string]any{"servers": servers})

		return
	}
	_, sub, _ := strings.Cut(path, "/")
	if c.server == nil {
		c.notFound(w)
		return
	}
	tags := func() []string { return c.server["tags"].([]string) }
	switch {
	case sub == "" && method == http.MethodGet:
		c.reply(w, http.StatusOK, map[string]any{"server": c.server})
	case sub == "" && method == http.MethodPut:
		var request map[string]map[string]any
		assert.NoError(c.t, json.Unmarshal(body, &request))
		if name, ok := request["server"]["name"]; ok {
			c.server["name"] = name
		}
		c.reply(w, http.StatusOK, map[string]any{"server": c.server})
	case sub == "" && method == http.MethodDelete:
		c.server = nil
		w.WriteHeader(http.StatusNoContent)
	case sub == "os-interface" || strings.HasPrefix(sub, "os-interface/"):
		c.interfaceAttachments(w, method, strings.TrimPrefix(strings.TrimPrefix(sub, "os-interface"), "/"), body)
	case sub == "metadata" && method == http.MethodPost:
		var request map[string]map[string]string
		assert.NoError(c.t, json.Unmarshal(body, &request))
		metadata := c.server["metadata"].(map[string]string)
		maps.Copy(metadata, request["metadata"])
		c.reply(w, http.StatusOK, map[string]any{"metadata": metadata})
	case strings.HasPrefix(sub, "tags/") && method == http.MethodPut:
		c.server["tags"] = append(tags(), strings.TrimPrefix(sub, "tags/"))
		w.WriteHeader(http.StatusCreated)
	case strings.HasPrefix(sub, "tags/") && method == http.MethodDelete:
		kept := []string{}
		for _, tag := range tags() {
			if tag != strings.TrimPrefix(sub, "tags/") {
				kept = append(kept, tag)
			}
		}
		c.server["tags"] = kept
		w.WriteHeader(http.StatusNoContent)
	case sub == "os-volume_attachments" || strings.HasPrefix(sub, "os-volume_attachments/"):
		c.volumeAttachments(w, method, strings.TrimPrefix(strings.TrimPrefix(sub, "os-volume_attachments"), "/"))
	default:
		c.t.Errorf("unexpected server request %s %s", method, path)
		w.WriteHeader(http.StatusTeapot)
	}
}

// interfaceAttachments serves the interface attachments of the cloud server;
// id is empty for the list and the attach request. The attached interface gets
// the second port and the requested fixed address, if any.
func (c *fakeCloud) interfaceAttachments(w http.ResponseWriter, method, id string, body []byte) {
	switch {
	case id != "":
		c.attachment(w, method, id)
	case method == http.MethodGet:
		c.reply(w, http.StatusOK, map[string]any{"interfaceAttachments": c.interfaces})
	case method == http.MethodPost:
		var request map[string]map[string]any
		assert.NoError(c.t, json.Unmarshal(body, &request))
		c.interfaceRequests = append(c.interfaceRequests, request["interfaceAttachment"])
		address := "10.0.0.6"
		if fixed, ok := request["interfaceAttachment"]["fixed_ips"].([]any); ok && len(fixed) == 1 {
			address = fixed[0].(map[string]any)["ip_address"].(string)
		}
		attached := fakeInterface(fakeCloudPort2, "fa:16:3e:00:00:02", address)
		c.interfaces = append(c.interfaces, attached)
		c.reply(w, http.StatusOK, map[string]any{"interfaceAttachment": attached})
	default:
		c.t.Errorf("unexpected interface request %s %s", method, id)
		w.WriteHeader(http.StatusTeapot)
	}
}

// volumeAttachments serves the volume attachments of the cloud server; id is
// empty for the collection.
func (c *fakeCloud) volumeAttachments(w http.ResponseWriter, method, id string) {
	switch {
	case id == "" && method == http.MethodGet:
		all := make([]map[string]any, 0, 1+len(c.attached))
		all = append(all, map[string]any{"serverId": fakeCloudServer, "volumeId": fakeCloudBoot, "device": "/dev/vda"})
		for _, attachment := range c.attached {
			all = append(all, attachment)
		}
		c.reply(w, http.StatusOK, map[string]any{"volumeAttachments": all})
	case id == "" && method == http.MethodPost:
		c.attached[fakeCloudVolume] = map[string]any{"serverId": fakeCloudServer, "volumeId": fakeCloudVolume, "device": "/dev/sdb"}
		c.reply(w, http.StatusOK, map[string]any{"volumeAttachment": c.attached[fakeCloudVolume]})
	case c.attached[id] == nil:
		c.notFound(w)
	case method == http.MethodDelete:
		delete(c.attached, id)
		w.WriteHeader(http.StatusAccepted)
	default:
		c.reply(w, http.StatusOK, map[string]any{"volumeAttachment": c.attached[id]})
	}
}

func fakeInterface(port, mac, address string) map[string]any {
	return map[string]any{
		"port_id": port, "net_id": fakeCloudNetwork, "mac_addr": mac, "port_state": "ACTIVE",
		"fixed_ips": []map[string]string{{"ip_address": address, "subnet_id": "subnet"}},
	}
}

func (c *fakeCloud) attachment(w http.ResponseWriter, method, port string) {
	for index, attached := range c.interfaces {
		if attached["port_id"] != port {
			continue
		}
		if method == http.MethodDelete {
			c.interfaces = append(c.interfaces[:index], c.interfaces[index+1:]...)
			w.WriteHeader(http.StatusAccepted)

			return
		}
		c.reply(w, http.StatusOK, map[string]any{"interfaceAttachment": attached})

		return
	}
	c.notFound(w)
}

func (c *fakeCloud) createServer(w http.ResponseWriter, body []byte) {
	c.serversCreated++
	var request struct {
		Server struct {
			Name      string            `json:"name"`
			FlavorRef string            `json:"flavorRef"`
			Metadata  map[string]string `json:"metadata"`
			Tags      []string          `json:"tags"`
		} `json:"server"`
		Hints map[string]string `json:"os:scheduler_hints"`
	}
	assert.NoError(c.t, json.Unmarshal(body, &request))
	groups := []string{}
	if group := request.Hints["group"]; group != "" {
		groups = append(groups, group)
	}
	metadata, tags := request.Server.Metadata, request.Server.Tags
	if metadata == nil {
		metadata = map[string]string{}
	}
	if tags == nil {
		tags = []string{}
	}
	c.server = map[string]any{
		"id": fakeCloudServer, "name": request.Server.Name, "status": "ACTIVE",
		"flavor": map[string]any{"original_name": c.flavors[request.Server.FlavorRef]["name"]},
		"image":  "", "OS-EXT-AZ:availability_zone": "ru-9a", "key_name": nil, "config_drive": "",
		"addresses": map[string]any{"net": []map[string]any{
			{"addr": "10.0.0.5", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:01"},
			{"addr": "10.0.0.6", "version": 4, "OS-EXT-IPS-MAC:mac_addr": "fa:16:3e:00:00:02"},
		}},
		"accessIPv4": "", "accessIPv6": "", "metadata": metadata, "tags": tags, "server_groups": groups,
		"os-extended-volumes:volumes_attached": []map[string]any{{"id": fakeCloudBoot, "delete_on_termination": true}},
		"preemptible_forbidden_until":          nil, "fault": nil,
		"created": "2026-11-16T09:00:00Z", "updated": "2026-11-16T09:00:00Z",
	}
	c.interfaces = []map[string]any{fakeInterface(fakeCloudPort, "fa:16:3e:00:00:01", "10.0.0.5")}
	c.reply(w, http.StatusAccepted, map[string]any{"server": map[string]any{"id": fakeCloudServer}})
}

func fakeCloudConfig(serverName, purpose, tag string) string {
	return fakeCloudConfigAttached(serverName, purpose, tag, fmt.Sprintf("port_id = %q", fakeCloudPort2))
}

// fakeCloudConfigAttached is the configuration with an interface attachment
// that the argument selects: a port or a network.
func fakeCloudConfigAttached(serverName, purpose, tag, argument string) string {
	return fakeCloudConfigWithoutAttachedPort(serverName, purpose, tag) + fmt.Sprintf(`
resource "selectel_compute_interface_attach_v2" "test" {
  project_id  = %q
  region      = %q
  instance_id = selectel_compute_instance_v2.test.id
  %s
}
`, fakeCloudProject, fakeCloudRegion, argument)
}

// created checks how many cloud servers were created.
func (c *fakeCloud) created(want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if c.serversCreated != want {
			return fmt.Errorf("created %d cloud servers, want %d", c.serversCreated, want)
		}

		return nil
	}
}

// fakeCloudNetworkItem is the second configuration with the network item of
// the cloud server described by the argument instead of its port.
func fakeCloudNetworkItem(argument string) string {
	return strings.Replace(fakeCloudConfig("web-2", "second", "two"), fmt.Sprintf("port = %q", fakeCloudPort), argument, 1)
}

// fakeCloudImageBoot is the configuration with the image of the cloud server
// in place of its block devices.
func fakeCloudImageBoot(config string) string {
	start := strings.Index(config, "  block_device = [")
	end := strings.Index(config[start:], "\n  ]\n") + start + len("\n  ]\n")

	return config[:start] + fmt.Sprintf("  image_id = %q\n", fakeCloudImage) + config[end:]
}

// fakeCloudConfigWithoutAttachedPort is fakeCloudConfig without the interface attachment.
func fakeCloudConfigWithoutAttachedPort(serverName, purpose, tag string) string {
	return fmt.Sprintf(`
locals {
  project_id = %[1]q
  region     = %[2]q
}

resource "selectel_compute_servergroup_v2" "test" {
  project_id = local.project_id
  region     = local.region
  name       = "group"
  policies   = ["soft-anti-affinity"]
}

resource "selectel_compute_keypair_v2" "test" {
  project_id = local.project_id
  region     = local.region
  name       = "key"
  public_key = %[3]q
}

resource "selectel_compute_flavor_v2" "test" {
  project_id = local.project_id
  region     = local.region
  name       = "flavor"
  vcpus      = 1
  ram        = 1024
  disk       = 0
  highfreq   = true
}

data "selectel_compute_flavor_v2" "test" {
  project_id = local.project_id
  region     = local.region
  flavor_id  = selectel_compute_flavor_v2.test.id
}

resource "selectel_compute_instance_v2" "test" {
  project_id = local.project_id
  region     = local.region
  name       = %[4]q
  flavor_id  = data.selectel_compute_flavor_v2.test.id
  tags       = [%[6]q]

  metadata = {
    purpose = %[5]q
  }

  scheduler_hints = {
    group = selectel_compute_servergroup_v2.test.id
  }

  network = [
    {
      port = %[7]q
    }
  ]

  block_device = [
    {
      source_type           = "image"
      destination_type      = "volume"
      uuid                  = %[8]q
      volume_size           = 10
      volume_type           = "fast.ru-9a"
      delete_on_termination = true
    }
  ]
}

data "selectel_compute_instance_v2" "test" {
  project_id = local.project_id
  region     = local.region
  id         = selectel_compute_instance_v2.test.id
}

resource "selectel_compute_volume_attach_v2" "test" {
  project_id  = local.project_id
  region      = local.region
  instance_id = selectel_compute_instance_v2.test.id
  volume_id   = %[9]q
}
`, fakeCloudProject, fakeCloudRegion, testAccComputePublicKey, serverName, purpose, tag,
		fakeCloudPort, fakeCloudImage, fakeCloudVolume)
}

// TestComputeResourcesWithTerraform runs the cloud server resources through
// Terraform itself against the fake cloud.
func TestComputeResourcesWithTerraform(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("the terraform binary is not found")
	}
	cloud := newFakeCloud(t)
	for name, value := range map[string]string{
		"OS_AUTH_URL": cloud.url + "/v3", "OS_REGION_NAME": fakeCloudRegion, "OS_DOMAIN_NAME": "domain",
		"OS_USERNAME": "user", "OS_PASSWORD": "test-password",
		"INFRA_PROJECT_ID": fakeCloudProject, "INFRA_REGION": fakeCloudRegion,
	} {
		t.Setenv(name, value)
	}
	instance := "selectel_compute_instance_v2.test"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fakeCloudConfig("web", "first", "one"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(instance, "id", fakeCloudServer),
					resource.TestCheckResourceAttr(instance, "power_state", "active"),
					resource.TestCheckResourceAttr(instance, "network.0.uuid", fakeCloudNetwork),
					resource.TestCheckResourceAttr(instance, "network.0.fixed_ip_v4", "10.0.0.5"),
					resource.TestCheckResourceAttr(instance, "scheduler_hints.group", fakeCloudGroup),
					resource.TestCheckResourceAttr(instance, "flavor_name", "flavor"),
					resource.TestCheckResourceAttr("data.selectel_compute_instance_v2.test", "name", "web"),
					resource.TestCheckResourceAttr("selectel_compute_interface_attach_v2.test", "network_id", fakeCloudNetwork),
					resource.TestCheckResourceAttr("selectel_compute_volume_attach_v2.test", "device", "/dev/sdb"),
				),
			},
			// The second plan is empty: the attached port is not a network item
			// of the cloud server, and no computed value keeps changing.
			{Config: fakeCloudConfig("web", "first", "one"), PlanOnly: true},
			{
				Config: fakeCloudConfig("web-2", "second", "two"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(instance, "id", fakeCloudServer),
					resource.TestCheckResourceAttr(instance, "name", "web-2"),
					resource.TestCheckResourceAttr(instance, "metadata.purpose", "second"),
					resource.TestCheckResourceAttr(instance, "tags.0", "two"),
				),
			},
			{Config: fakeCloudConfig("web-2", "second", "two"), PlanOnly: true},
			// An item that names the network of the interface instead of its
			// port stands for the same interface: the plan stays empty.
			{Config: fakeCloudNetworkItem("uuid = " + strconv.Quote(fakeCloudNetwork)), PlanOnly: true},
			// An item for the interface that the attachment manages is found
			// on the cloud server, although the state does not list it: the
			// items are updated in place, in the configured order.
			{
				Config: fakeCloudNetworkItem(fmt.Sprintf("port = %q\n    },\n    {\n      port = %q", fakeCloudPort2, fakeCloudPort)),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(instance, "network.#", "2"),
					resource.TestCheckResourceAttr(instance, "network.0.port", fakeCloudPort2),
					resource.TestCheckResourceAttr(instance, "network.1.port", fakeCloudPort),
					cloud.created(1),
				),
			},
			// Removing the item keeps the interface attached.
			{
				Config: fakeCloudConfig("web-2", "second", "two"),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(instance, "network.#", "1"),
					resource.TestCheckResourceAttr(instance, "network.0.port", fakeCloudPort),
					cloud.created(1),
					func(*terraform.State) error {
						if len(cloud.interfaces) != 2 {
							return fmt.Errorf("interfaces: %v", cloud.interfaces)
						}

						return nil
					},
				),
			},
			{
				// The attachment is replaced: a second attach request is sent,
				// and it carries only the new configuration, not the port of
				// the replaced attachment.
				Config: fakeCloudConfigAttached("web-2", "second", "two",
					fmt.Sprintf("network_id = %q\n  fixed_ip = \"10.0.0.7\"", fakeCloudNetwork)),
				Check: func(*terraform.State) error {
					last := cloud.interfaceRequests[len(cloud.interfaceRequests)-1]
					if len(cloud.interfaceRequests) != 2 || len(last) != 2 || last["net_id"] != fakeCloudNetwork {
						return fmt.Errorf("interface attach requests: %v", cloud.interfaceRequests)
					}

					return nil
				},
			},
			{Config: fakeCloudConfig("web-2", "second", "two")},
			// Without block_device in the configuration, the plan keeps the
			// bootable network volume of the cloud server, which an image
			// cannot replace in place.
			{
				Config:      fakeCloudImageBoot(fakeCloudConfig("web-2", "second", "two")),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Conflicting boot sources`),
			},
			{ResourceName: "selectel_compute_servergroup_v2.test", ImportState: true, ImportStateVerify: true},
			{ResourceName: "selectel_compute_keypair_v2.test", ImportState: true, ImportStateVerify: true},
			{
				ResourceName: "selectel_compute_flavor_v2.test", ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"highfreq"},
			},
			{ResourceName: "selectel_compute_volume_attach_v2.test", ImportState: true, ImportStateVerify: true},
			{ResourceName: "selectel_compute_interface_attach_v2.test", ImportState: true, ImportStateVerify: true},
			{
				// An import lists every interface of the cloud server, also the
				// one that the interface attachment resource manages.
				ResourceName: instance, ImportState: true,
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d states", len(states))
					}
					attributes := states[0].Attributes
					if attributes["network.#"] != "2" || attributes["network.0.port"] != fakeCloudPort ||
						attributes["network.1.port"] != fakeCloudPort2 {
						return fmt.Errorf("imported networks: %v", attributes)
					}

					return nil
				},
			},
			// Without the attached port, the import restores the state that
			// the creation left.
			{Config: fakeCloudConfigWithoutAttachedPort("web-2", "second", "two")},
			{ResourceName: instance, ImportState: true, ImportStateVerify: true},
		},
	})
}
