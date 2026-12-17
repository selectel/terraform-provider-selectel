package selectel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	compute "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/server"
)

const (
	// The cloud server tests run in the pool of the block storage tests, which
	// has flavors with a local disk.
	testAccComputeRegion = "ru-6"
	testAccComputeZone   = "ru-6b"
	// testAccComputeVolumeType is a network volume type of the zone.
	testAccComputeVolumeType = "fast2.ru-6b"
	// testAccComputeLocalFlavor is the smallest public flavor with a local disk
	// in the zone.
	testAccComputeLocalFlavor = "SL2.2-4096-32-AMD"
	testAccComputeImage       = "Ubuntu 24.04 LTS 64-bit"
	// testAccComputeRebuildImage is another public image for the rebuild step.
	testAccComputeRebuildImage = "Ubuntu 22.04 LTS 64-bit"
	// The preemptible server test runs in ru-9: ru-6 does not place
	// preemptible cloud servers, and ru-9 sets the period in which a server
	// cannot become preemptible again.
	testAccComputePreemptibleRegion     = "ru-9"
	testAccComputePreemptibleZone       = "ru-9a"
	testAccComputePreemptibleVolumeType = "fast.ru-9a"
	testAccComputePublicKey             = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIPwO3KRWezgcjfD7dSP4/msk9WZ5NUbEHPzEWdqnKZbh tf-acc"
	testAccComputeWait                  = 10 * time.Minute
)

// testAccComputeSetup skips the cloud server tests outside their pool: they
// share INFRA_REGION with the tests of the other services, which use other pools.
func testAccComputeSetup(t *testing.T) {
	t.Helper()
	testAccComputeSetupIn(t, testAccComputeRegion)
}

func testAccComputeSetupIn(t *testing.T, pool string) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("TF_ACC must be set for acceptance tests")
	}
	if region := os.Getenv("INFRA_REGION"); region != pool {
		t.Skipf("INFRA_REGION must be %s for this cloud server acceptance test, got %q", pool, region)
	}
	testAccSelectelPreCheckWithAuth(t)
	testAccSelectelPreCheckWithProjectID(t)
}

func testAccComputeClient(ctx context.Context) (*compute.Client, error) {
	return testAccConfigFromEnv().ComputeClient(ctx, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"))
}

// testAccComputeBase is the network, the port, the image and a private flavor
// without a local disk that the cloud server tests share.
func testAccComputeBase(name string) string {
	projectID, region := os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION")

	return testAccVPCPortV2Basic(projectID, region) + fmt.Sprintf(`
data "selectel_compute_image_v2" "image" {
  project_id  = local.project_id
  region      = %[1]q
  name        = %[3]q
  visibility  = "public"
  most_recent = true
}

resource "selectel_compute_flavor_v2" "small" {
  project_id = local.project_id
  region     = %[1]q
  name       = "%[2]s-small"
  vcpus      = 2
  ram        = 4096
  disk       = 0
}
`, region, name, testAccComputeImage)
}

// testAccComputeBootVolume is a block_device list with a bootable network volume
// made from the image.
func testAccComputeBootVolume(deleteOnTermination bool, extra string) string {
	return testAccComputeBootVolumeOfType(testAccComputeVolumeType, deleteOnTermination, extra)
}

func testAccComputeBootVolumeOfType(volumeType string, deleteOnTermination bool, extra string) string {
	return fmt.Sprintf(`
  block_device = [
    {
      source_type           = "image"
      destination_type      = "volume"
      uuid                  = data.selectel_compute_image_v2.image.id
      volume_size           = 10
      volume_type           = %q
      boot_index            = 0
      delete_on_termination = %t
    },%s
  ]
`, volumeType, deleteOnTermination, extra)
}

func testAccComputeInstanceID(state *terraform.State, name string) (string, error) {
	rs, ok := state.RootModule().Resources[name]
	if !ok || rs.Primary.ID == "" {
		return "", fmt.Errorf("resource %s has no ID in the state", name)
	}

	return rs.Primary.ID, nil
}

// testAccCheckComputeInstance reads the server of the resource and passes it to check.
func testAccCheckComputeInstance(name string, check func(*server.View) error) resource.TestCheckFunc {
	return func(state *terraform.State) error {
		id, err := testAccComputeInstanceID(state, name)
		if err != nil {
			return err
		}
		client, err := testAccComputeClient(context.Background())
		if err != nil {
			return err
		}
		view, _, err := server.Get(context.Background(), client, id)
		if err != nil {
			return fmt.Errorf("read cloud server %s: %w", id, err)
		}

		return check(view)
	}
}

// testAccCheckComputeDestroy verifies that no cloud server, flavor, placement
// group or SSH key of the state is left in the cloud.
func testAccCheckComputeDestroy(state *terraform.State) error {
	ctx := context.Background()
	client, err := testAccComputeClient(ctx)
	if err != nil {
		return err
	}
	for name, rs := range state.RootModule().Resources {
		if rs.Type != "selectel_compute_instance_v2" {
			continue
		}
		view, _, err := server.Get(ctx, client, rs.Primary.ID)
		if err == nil && view.Status == "DELETED" {
			// The API still shows a deleted server for a while.
			continue
		}
		if err == nil {
			return fmt.Errorf("cloud server %s (%s) still exists in the %s status", rs.Primary.ID, name, view.Status)
		}
		if !compute.IsKind(err, compute.KindNotFound) {
			return fmt.Errorf("read cloud server %s: %w", rs.Primary.ID, err)
		}
	}

	return nil
}

// testAccWaitVolumeGone waits until the volume no longer exists, as a volume
// deleted together with its server disappears a little later than the server.
// A failed read is repeated until the deadline, which then reports it.
func testAccWaitVolumeGone(ctx context.Context, client *blockstorage.Client, id string) error {
	ctx, cancel := context.WithTimeout(ctx, testAccComputeWait)
	defer cancel()
	for {
		_, _, err := volume.Get(ctx, client, id)
		if blockstorage.IsKind(err, blockstorage.KindNotFound) {
			return nil
		}
		select {
		case <-ctx.Done():
			if err != nil {
				return fmt.Errorf("read volume %s: %w", id, err)
			}

			return errors.New("volume " + id + " still exists")
		case <-time.After(5 * time.Second):
		}
	}
}
