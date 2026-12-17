package selectel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	"github.com/selectel/compute-go/pkg/v1/server"
)

const testAccComputeInstanceName = "selectel_compute_instance_v2.test"

func TestAccSelectelComputeServerGroupV2_Basic(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-group")
	config := fmt.Sprintf(`
resource "selectel_compute_servergroup_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = %[3]q
  policies   = ["anti-affinity"]

  rules = {
    max_server_per_host = 2
  }
}

data "selectel_compute_servergroup_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = selectel_compute_servergroup_v2.test.name
}
`, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"), name)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("selectel_compute_servergroup_v2.test", "id"),
					resource.TestCheckResourceAttr("selectel_compute_servergroup_v2.test", "policies.0", "anti-affinity"),
					resource.TestCheckResourceAttr("selectel_compute_servergroup_v2.test", "rules.max_server_per_host", "2"),
					resource.TestCheckResourceAttr("selectel_compute_servergroup_v2.test", "members.#", "0"),
					resource.TestCheckResourceAttrPair(
						"data.selectel_compute_servergroup_v2.test", "id", "selectel_compute_servergroup_v2.test", "id"),
				),
			},
			{ResourceName: "selectel_compute_servergroup_v2.test", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestAccSelectelComputeKeypairV2_Basic(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-key")
	config := fmt.Sprintf(`
resource "selectel_compute_keypair_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = %[3]q
  public_key = %[4]q
}

data "selectel_compute_keypair_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = selectel_compute_keypair_v2.test.name
}
`, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"), name, testAccComputePublicKey)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr("selectel_compute_keypair_v2.test", "id", name),
					resource.TestCheckResourceAttrSet("selectel_compute_keypair_v2.test", "fingerprint"),
					resource.TestCheckResourceAttr("data.selectel_compute_keypair_v2.test", "public_key", testAccComputePublicKey),
					resource.TestCheckResourceAttrPair(
						"data.selectel_compute_keypair_v2.test", "fingerprint", "selectel_compute_keypair_v2.test", "fingerprint"),
				),
			},
			{ResourceName: "selectel_compute_keypair_v2.test", ImportState: true, ImportStateVerify: true},
		},
	})
}

func TestAccSelectelComputeFlavorV2_Basic(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-flavor")
	// ru-6b offers the highfreq line only with a local disk.
	config := fmt.Sprintf(`
resource "selectel_compute_flavor_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = %[3]q
  vcpus      = 2
  ram        = 4096
  disk       = 8
  highfreq   = true
}

data "selectel_compute_flavor_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
  name       = selectel_compute_flavor_v2.test.name
  vcpus      = 2
  ram        = 4096
  disk       = 8
}

data "selectel_compute_availability_zones_v2" "test" {
  project_id = %[1]q
  region     = %[2]q
}
`, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"), name)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("selectel_compute_flavor_v2.test", "id"),
					resource.TestCheckResourceAttr("selectel_compute_flavor_v2.test", "highfreq", "true"),
					resource.TestCheckResourceAttrPair(
						"data.selectel_compute_flavor_v2.test", "id", "selectel_compute_flavor_v2.test", "id"),
					resource.TestCheckResourceAttr("data.selectel_compute_flavor_v2.test", "is_public", "false"),
					resource.TestCheckResourceAttrSet("data.selectel_compute_availability_zones_v2.test", "names.0"),
				),
			},
			// The line parameters stay as configured, so the same configuration has no changes.
			{Config: config, PlanOnly: true},
			{
				ResourceName: "selectel_compute_flavor_v2.test", ImportState: true, ImportStateVerify: true,
				// The API does not return the line parameters.
				ImportStateVerifyIgnore: []string{"highfreq"},
			},
		},
	})
}

// testAccComputeLifecycleConfig is a server in a placement group that boots
// from a network volume, with an extra blank volume, on a port.
func testAccComputeLifecycleConfig(name, serverName, flavor, powerState string, grouped bool) string {
	group := ""
	if grouped {
		group = `
  scheduler_hints = {
    group = selectel_compute_servergroup_v2.test.id
  }
`
	}

	// The resize adds memory only: ru-6 rejects a resize of the standard line
	// to 4 vCPUs at scheduling.
	return testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_flavor_v2" "large" {
  project_id = local.project_id
  region     = %[1]q
  name       = "%[2]s-large"
  vcpus      = 2
  ram        = 8192
  disk       = 0
}

data "selectel_compute_flavor_v2" "small" {
  project_id = local.project_id
  region     = %[1]q
  flavor_id  = selectel_compute_flavor_v2.small.id
}

resource "selectel_compute_servergroup_v2" "test" {
  project_id = local.project_id
  region     = %[1]q
  name       = %[2]q
  policies   = ["soft-anti-affinity"]
}

resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[3]q
  flavor_id         = %[4]s
  availability_zone = %[5]q
  power_state       = %[6]q

  metadata = {
    purpose = %[3]q
  }
%[7]s
  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
%[8]s
}

data "selectel_compute_instance_v2" "test" {
  project_id = local.project_id
  region     = %[1]q
  id         = selectel_compute_instance_v2.test.id
}
`, os.Getenv("INFRA_REGION"), name, serverName, flavor, testAccComputeZone, powerState, group,
		testAccComputeBootVolume(true, fmt.Sprintf(`
    {
      source_type           = "blank"
      destination_type      = "volume"
      volume_size           = 5
      volume_type           = %q
      boot_index            = -1
      delete_on_termination = true
    }`, testAccComputeVolumeType)))
}

func TestAccSelectelComputeInstanceV2_Lifecycle(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-server")
	small, large := "data.selectel_compute_flavor_v2.small.id", "selectel_compute_flavor_v2.large.id"
	var serverID string
	var volumeIDs []string
	sameServer := func(state *terraform.State) error {
		id, err := testAccComputeInstanceID(state, testAccComputeInstanceName)
		if err == nil && serverID != "" && id != serverID {
			err = fmt.Errorf("the cloud server was replaced: %s became %s", serverID, id)
		}
		serverID = id

		return err
	}
	step := func(serverName, flavor, powerState string, grouped bool, checks ...resource.TestCheckFunc) resource.TestStep {
		return resource.TestStep{
			Config: testAccComputeLifecycleConfig(name, serverName, flavor, powerState, grouped),
			Check: resource.ComposeTestCheckFunc(append([]resource.TestCheckFunc{
				sameServer,
				resource.TestCheckResourceAttr(testAccComputeInstanceName, "name", serverName),
				resource.TestCheckResourceAttr(testAccComputeInstanceName, "power_state", powerState),
			}, checks...)...),
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(state *terraform.State) error {
			if err := testAccCheckComputeDestroy(state); err != nil {
				return err
			}
			client, err := testAccBlockStorageClient(t, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"))
			if err != nil {
				return err
			}
			// Both volumes have delete_on_termination and go with the server.
			var errs []error
			for _, id := range volumeIDs {
				errs = append(errs, testAccWaitVolumeGone(t.Context(), client, id))
			}

			return errors.Join(errs...)
		},
		Steps: []resource.TestStep{
			step(name, small, "active", true,
				resource.TestCheckResourceAttrPair(testAccComputeInstanceName, "flavor_id", "selectel_compute_flavor_v2.small", "id"),
				resource.TestCheckResourceAttrPair(testAccComputeInstanceName, "flavor_name", "selectel_compute_flavor_v2.small", "name"),
				resource.TestCheckResourceAttr(testAccComputeInstanceName, "image_id", ""),
				resource.TestCheckResourceAttr(testAccComputeInstanceName, "network.#", "1"),
				resource.TestCheckResourceAttrPair(
					testAccComputeInstanceName, "network.0.uuid", "selectel_vpc_network_v2.network_tf_acc_test_1", "id"),
				resource.TestCheckResourceAttrSet(testAccComputeInstanceName, "network.0.fixed_ip_v4"),
				resource.TestCheckResourceAttrSet(testAccComputeInstanceName, "network.0.mac"),
				resource.TestCheckResourceAttrSet(testAccComputeInstanceName, "access_ip_v4"),
				resource.TestCheckResourceAttrPair(
					testAccComputeInstanceName, "scheduler_hints.group", "selectel_compute_servergroup_v2.test", "id"),
				resource.TestCheckResourceAttrPair(
					"data.selectel_compute_instance_v2.test", "flavor_id", "selectel_compute_flavor_v2.small", "id"),
				resource.TestCheckResourceAttr("data.selectel_compute_instance_v2.test", "power_state", "active"),
				testAccCheckComputeInstance(testAccComputeInstanceName, func(view *server.View) error {
					if len(view.VolumesAttached) != 2 {
						return fmt.Errorf("expected the boot volume and the extra volume, got %d volumes", len(view.VolumesAttached))
					}
					for _, attached := range view.VolumesAttached {
						volumeIDs = append(volumeIDs, attached.ID)
					}
					if len(view.ServerGroups) != 1 {
						return fmt.Errorf("expected the cloud server in its placement group, got %v", view.ServerGroups)
					}

					return nil
				}),
			),
			step(name+"-renamed", small, "active", true,
				resource.TestCheckResourceAttr(testAccComputeInstanceName, "metadata.purpose", name+"-renamed"),
			),
			step(name+"-renamed", large, "active", true,
				resource.TestCheckResourceAttrPair(testAccComputeInstanceName, "flavor_id", "selectel_compute_flavor_v2.large", "id"),
			),
			step(name+"-renamed", large, "shutoff", true),
			step(name+"-renamed", large, "shelved_offloaded", true),
			step(name+"-renamed", large, "active", true),
			step(name+"-renamed", large, "active", false,
				resource.TestCheckNoResourceAttr(testAccComputeInstanceName, "scheduler_hints.group"),
				testAccCheckComputeInstance(testAccComputeInstanceName, func(view *server.View) error {
					if len(view.ServerGroups) != 0 {
						return fmt.Errorf("the cloud server is still in the placement group %v", view.ServerGroups)
					}

					return nil
				}),
			),
		},
	})
}

func TestAccSelectelComputeInstanceV2_BootVolumeOnLocalDiskFlavor(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-server-local")
	config := testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[2]q
  flavor_name       = %[3]q
  availability_zone = %[4]q

  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
%[5]s
}
`, os.Getenv("INFRA_REGION"), name, testAccComputeLocalFlavor, testAccComputeZone, testAccComputeBootVolume(true, ""))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{{
			Config: config,
			// The cloud rejects the request, so no cloud server reaches the state.
			ExpectError: regexp.MustCompile(`(?i)volume-backed server`),
		}},
	})
}

func TestAccSelectelComputeInstanceV2_LocalDisk(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-server-local")
	var serverID string
	config := func(image string) string {
		return testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[2]q
  flavor_name       = %[3]q
  image_name        = %[4]q
  availability_zone = %[5]q

  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
}
`, os.Getenv("INFRA_REGION"), name, testAccComputeLocalFlavor, image, testAccComputeZone)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(testAccComputeImage),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrWith(testAccComputeInstanceName, "id", func(id string) error {
						serverID = id

						return nil
					}),
					resource.TestCheckResourceAttrSet(testAccComputeInstanceName, "image_id"),
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "image_name", testAccComputeImage),
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "block_device.#", "0"),
					testAccCheckComputeInstance(testAccComputeInstanceName, func(view *server.View) error {
						if view.Image.ID == "" || len(view.VolumesAttached) != 0 {
							return fmt.Errorf("expected a server on the local disk, got image %q and %d volumes",
								view.Image.ID, len(view.VolumesAttached))
						}

						return nil
					}),
				),
			},
			{
				// A new image rebuilds the cloud server in place.
				Config: config(testAccComputeRebuildImage),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrWith(testAccComputeInstanceName, "id", func(id string) error {
						if id != serverID {
							return fmt.Errorf("expected the rebuild to keep cloud server %s, got %s", serverID, id)
						}

						return nil
					}),
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "image_name", testAccComputeRebuildImage),
				),
			},
			{
				ResourceName: testAccComputeInstanceName, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{Config: config(testAccComputeRebuildImage), PlanOnly: true},
		},
	})
}

func TestAccSelectelComputeInstanceV2_Import(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-server-import")
	var bootVolume string
	config := testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[2]q
  flavor_id         = selectel_compute_flavor_v2.small.id
  availability_zone = %[3]q
  tags              = ["tf-acc"]

  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
%[4]s
}
`, os.Getenv("INFRA_REGION"), name, testAccComputeZone, testAccComputeBootVolume(false, ""))

	t.Cleanup(func() {
		// delete_on_termination = false leaves the boot volume after the server.
		if bootVolume == "" {
			return
		}
		// t.Context() is canceled before the cleanup runs.
		client, err := testAccConfigFromEnv().BlockStorageClient(
			context.Background(), os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"))
		if err != nil {
			t.Errorf("delete the boot volume %s: %v", bootVolume, err)
			return
		}
		if _, err := volume.Delete(context.Background(), client, bootVolume); err != nil {
			t.Errorf("delete the boot volume %s: %v", bootVolume, err)
		}
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: testAccCheckComputeInstance(testAccComputeInstanceName, func(view *server.View) error {
					if len(view.VolumesAttached) != 1 {
						return fmt.Errorf("expected one boot volume, got %d volumes", len(view.VolumesAttached))
					}
					bootVolume = view.VolumesAttached[0].ID

					return nil
				}),
			},
			{
				// The imported state equals the created one, block_device included:
				// the configuration does not replace the imported cloud server.
				ResourceName: testAccComputeInstanceName, ImportState: true, ImportStateVerify: true,
				ImportStateVerifyIgnore: []string{"timeouts"},
			},
			{Config: config, PlanOnly: true},
		},
	})
}

func TestAccSelectelComputeInstanceV2_Preemptible(t *testing.T) {
	testAccComputeSetupIn(t, testAccComputePreemptibleRegion)
	name := acctest.RandomWithPrefix("tf-acc-server-preemptible")
	config := func(preemptible bool) string {
		return testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[2]q
  flavor_id         = selectel_compute_flavor_v2.small.id
  availability_zone = %[3]q
  preemptible       = %[4]t
  tags              = ["tf-acc"]

  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
%[5]s
}
`, os.Getenv("INFRA_REGION"), name, testAccComputePreemptibleZone, preemptible,
			testAccComputeBootVolumeOfType(testAccComputePreemptibleVolumeType, true, ""))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{
			{
				Config: config(true),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "preemptible", "true"),
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "tags.#", "1"),
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "all_tags.#", "2"),
				),
			},
			{
				Config: config(false),
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttr(testAccComputeInstanceName, "preemptible", "false"),
					resource.TestMatchResourceAttr(testAccComputeInstanceName, "preemptible_forbidden_until", regexp.MustCompile(`^\d{4}-`)),
				),
			},
			{
				// The cloud refuses to make the server preemptible again before that time.
				Config:      config(true),
				ExpectError: regexp.MustCompile(`(?i)forbidden`),
			},
		},
	})
}

func TestAccSelectelComputeAttachV2_VolumeAndInterface(t *testing.T) {
	testAccComputeSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-server-attach")
	config := testAccComputeBase(name) + fmt.Sprintf(`
resource "selectel_compute_instance_v2" "test" {
  project_id        = local.project_id
  region            = %[1]q
  name              = %[2]q
  flavor_id         = selectel_compute_flavor_v2.small.id
  availability_zone = %[3]q

  network = [
    {
      port = selectel_vpc_port_v2.port_tf_acc_test_1.id
    }
  ]
%[4]s
}

resource "selectel_compute_volume_v3" "test" {
  project_id        = local.project_id
  region            = %[1]q
  availability_zone = %[3]q
  volume_type       = %[5]q
  name              = %[2]q
  size              = 5
}

resource "selectel_compute_volume_attach_v2" "test" {
  project_id  = local.project_id
  region      = %[1]q
  instance_id = selectel_compute_instance_v2.test.id
  volume_id   = selectel_compute_volume_v3.test.id
}

resource "selectel_vpc_port_v2" "extra" {
  project_id = local.project_id
  region     = %[1]q
  network_id = selectel_vpc_network_v2.network_tf_acc_test_1.id

  depends_on = [selectel_vpc_network_subnet_v2.subnet_tf_acc_test_1]
}

resource "selectel_compute_interface_attach_v2" "test" {
  project_id  = local.project_id
  region      = %[1]q
  instance_id = selectel_compute_instance_v2.test.id
  port_id     = selectel_vpc_port_v2.extra.id
}
`, os.Getenv("INFRA_REGION"), name, testAccComputeZone, testAccComputeBootVolume(true, ""), testAccComputeVolumeType)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeTestCheckFunc(
					resource.TestCheckResourceAttrSet("selectel_compute_volume_attach_v2.test", "device"),
					resource.TestCheckResourceAttrPair(
						"selectel_compute_interface_attach_v2.test", "network_id", "selectel_vpc_network_v2.network_tf_acc_test_1", "id"),
					resource.TestCheckResourceAttrSet("selectel_compute_interface_attach_v2.test", "fixed_ip"),
				),
			},
			// The attached port is not a network item of the cloud server, so
			// the cloud server has no changes.
			{Config: config, PlanOnly: true},
			{ResourceName: "selectel_compute_volume_attach_v2.test", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
			{ResourceName: "selectel_compute_interface_attach_v2.test", ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
		},
	})
}
