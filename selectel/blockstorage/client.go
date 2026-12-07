// Package blockstorage implements the Block Storage Terraform Framework resources.
package blockstorage

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	sdk "github.com/selectel/blockstorage-go/pkg/v1"
	"github.com/selectel/blockstorage-go/pkg/v1/volume"
	compute "github.com/selectel/compute-go/pkg/v1"
)

// ProviderConfig is the authentication boundary shared by resources and data sources.
// API operations use the concrete service SDK so tests exercise the actual wire contract.
type ProviderConfig interface {
	BlockStorageClient(ctx context.Context, projectID, region string) (*sdk.Client, error)
	// ComputeClient detaches a volume from its cloud servers before deletion.
	ComputeClient(ctx context.Context, projectID, region string) (*compute.Client, error)
	BlockStorageDefaults() (projectID, region string)
}

type connection struct{ config ProviderConfig }

// configure stores the configuration that the provider passes to Configure.
// Data is nil while Terraform validates the configuration before Configure.
func (c *connection) configure(data any) diag.Diagnostics {
	if data == nil {
		return nil
	}
	config, ok := data.(ProviderConfig)
	if !ok {
		return diag.Diagnostics{diag.NewErrorDiagnostic(
			"Invalid provider configuration", "Expected Block Storage provider configuration.",
		)}
	}
	c.config = config

	return nil
}

func (c connection) client(ctx context.Context, projectID, region string) (*sdk.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.config == nil {
		return nil, fmt.Errorf("block storage provider is not configured")
	}
	client, err := c.config.BlockStorageClient(ctx, projectID, region)
	if err != nil {
		return nil, fmt.Errorf("connect to Block Storage (project_id=%s, region=%s): %w", projectID, region, err)
	}

	return client, nil
}

func (c connection) computeClient(ctx context.Context, projectID, region string) (*compute.Client, error) {
	client, err := c.config.ComputeClient(ctx, projectID, region)
	if err != nil {
		return nil, fmt.Errorf("connect to the Compute service (project_id=%s, region=%s): %w", projectID, region, err)
	}

	return client, nil
}

// waitVolumeReady waits until the volume is available or attached.
func waitVolumeReady(ctx context.Context, client *sdk.Client, id string, interval time.Duration) (*volume.View, error) {
	ready, err := waitVolume(ctx, client, id, interval,
		[]string{"creating", "downloading", "restoring-backup", "extending"}, []string{"available", "in-use"})
	if err != nil {
		return nil, err
	}

	return ready.(*volume.View), nil
}

// waitVolumeDeleted waits until the volume is gone and a complete list confirms it.
func waitVolumeDeleted(ctx context.Context, client *sdk.Client, id string, interval time.Duration) error {
	if _, err := waitVolume(ctx, client, id, interval, []string{"available", "deleting"}, []string{statusGone}); err != nil {
		return err
	}

	return confirmVolumeAbsent(ctx, client, id)
}

// isTransient reports whether a failed read may succeed when repeated. Such an
// error does not end a wait: the volume keeps changing on the service side.
func isTransient(err error) bool {
	for _, kind := range []sdk.Kind{sdk.KindRateLimited, sdk.KindServerError, sdk.KindTransport, sdk.KindTimeout} {
		if sdk.IsKind(err, kind) {
			return true
		}
	}

	return false
}

// statusGone is the status of a volume that the API no longer finds. A wait
// that accepts the volume disappearing lists it in its target; any other wait
// ends with an error when the volume disappears.
const statusGone = "gone"

// waitVolume polls the volume status until the operation deadline, which every
// caller sets.
func waitVolume(
	ctx context.Context,
	client *sdk.Client,
	id string,
	interval time.Duration,
	pending, target []string,
) (any, error) {
	deadline, _ := ctx.Deadline()
	// The last observed volume answers a poll that failed with a transient
	// error: a nil result would count as a missing volume.
	last := &volume.View{ID: id, Status: pending[0]}
	wait := retry.StateChangeConf{
		Pending:      pending,
		Target:       target,
		Timeout:      time.Until(deadline),
		PollInterval: interval,
		Refresh: func() (any, string, error) {
			current, _, err := volume.Get(ctx, client, id)
			switch {
			case sdk.IsKind(err, sdk.KindNotFound):
				return &volume.View{ID: id, Status: statusGone}, statusGone, nil
			case isTransient(err):
				return last, last.Status, nil
			case err != nil:
				return nil, "", fmt.Errorf("observe volume %s: %w", id, err)
			}
			last = current

			return current, current.Status, nil
		},
	}
	current, err := wait.WaitForStateContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("wait for volume %s: %w", id, err)
	}

	return current, nil
}

// A scoped GET may return 404 for a volume hidden from the token. Requiring a
// complete, successful list avoids dropping state on permission/pagination errors.
func confirmVolumeAbsent(ctx context.Context, client *sdk.Client, id string) error {
	all, err := volume.ListDetail(ctx, client, volume.ListOpts{})
	if err != nil {
		return fmt.Errorf("confirm absence of volume %s: %w", id, err)
	}
	for _, item := range all {
		if item.ID == id {
			return fmt.Errorf("volume %s is listed but cannot be read; check project permissions", id)
		}
	}

	return nil
}
