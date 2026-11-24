package selectel

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/acctest"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/terraform"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/selectel/compute-go/pkg/v1/volumeattach"
)

// TestAccSelectelComputeVolumeV3_DeleteAttached attaches the volume outside
// Terraform, so its deletion finds an attached volume: a volume attached with
// selectel_compute_volume_attach_v2 is detached by that resource first.
func TestAccSelectelComputeVolumeV3_DeleteAttached(t *testing.T) {
	testAccBlockStorageSetup(t)
	name := acctest.RandomWithPrefix("tf-acc-volume-attached")
	var serverID, volumeID string
	instance := testAccComputeBase(name) + fmt.Sprintf(`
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
`, os.Getenv("INFRA_REGION"), name, testAccBlockStorageZone,
		testAccComputeBootVolumeOfType(testAccBlockStorageType, true, ""))
	data := fmt.Sprintf(`
resource "selectel_compute_volume_v3" "test" {
  project_id        = local.project_id
  region            = %[1]q
  availability_zone = %[2]q
  volume_type       = %[3]q
  name              = %[4]q
  size              = 1
}
`, os.Getenv("INFRA_REGION"), testAccBlockStorageZone, testAccBlockStorageType, name)

	attach := func(state *terraform.State) error {
		ctx, cancel := context.WithTimeout(context.Background(), testAccComputeWait)
		defer cancel()
		var err error
		if serverID, err = testAccComputeInstanceID(state, testAccComputeInstanceName); err != nil {
			return err
		}
		if volumeID, err = testAccComputeInstanceID(state, testAccComputeVolumeV3ResourceName); err != nil {
			return err
		}
		servers, err := testAccComputeClient(ctx)
		if err != nil {
			return err
		}
		volumes, err := testAccBlockStorageClient(t, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"))
		if err != nil {
			return err
		}
		if _, _, err := volumeattach.Create(ctx, servers, serverID, volumeattach.CreateOpts{VolumeID: volumeID}); err != nil {
			return fmt.Errorf("attach volume %s to cloud server %s: %w", volumeID, serverID, err)
		}

		return testAccWaitVolumeStatus(ctx, volumes, volumeID, "in-use")
	}
	deleted := func(_ *terraform.State) error {
		ctx := context.Background()
		volumes, err := testAccBlockStorageClient(t, os.Getenv("INFRA_PROJECT_ID"), os.Getenv("INFRA_REGION"))
		if err != nil {
			return err
		}
		if err := testAccWaitVolumeGone(ctx, volumes, volumeID); err != nil {
			return err
		}
		servers, err := testAccComputeClient(ctx)
		if err != nil {
			return err
		}
		view, _, err := server.Get(ctx, servers, serverID)
		if err != nil {
			return err
		}
		for _, attached := range view.VolumesAttached {
			if attached.ID == volumeID {
				return fmt.Errorf("volume %s is still attached to cloud server %s", volumeID, serverID)
			}
		}

		return nil
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             testAccCheckComputeDestroy,
		Steps: []resource.TestStep{
			{Config: instance + data, Check: attach},
			// The volume leaves the configuration while it is attached.
			{Config: instance, Check: deleted},
		},
	})
}

func testAccWaitVolumeStatus(ctx context.Context, client *blockstorage.Client, id, status string) error {
	for {
		current, _, err := volume.Get(ctx, client, id)
		if err != nil {
			return fmt.Errorf("read volume %s: %w", id, err)
		}
		if current.Status == status {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("volume %s is in the %s status, not %s", id, current.Status, status)
		case <-time.After(5 * time.Second):
		}
	}
}
