package compute

import (
	"context"
	"fmt"

	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/servergroup"
)

// A 404 alone may come from an object that the project cannot read. These
// checks confirm the absence with the full list before the state forgets the
// object, so a permission or pagination error never drops it.

// confirmFlavorAbsent confirms that the flavor is not in the list of flavors.
func confirmFlavorAbsent(ctx context.Context, client *sdk.Client, id string) error {
	all, err := flavor.ListDetail(ctx, client, flavor.ListOpts{})
	if err != nil {
		return fmt.Errorf("confirm absence of flavor %s: %w", id, err)
	}
	for _, candidate := range all {
		if candidate.ID == id {
			return fmt.Errorf("flavor %s is listed but cannot be read; check the project permissions", id)
		}
	}

	return nil
}

// confirmServerGroupAbsent confirms that the placement group is not in the
// list of placement groups of the project.
func confirmServerGroupAbsent(ctx context.Context, client *sdk.Client, id string) error {
	all, _, err := servergroup.List(ctx, client)
	if err != nil {
		return fmt.Errorf("confirm absence of placement group %s: %w", id, err)
	}
	for _, candidate := range all {
		if candidate.ID == id {
			return fmt.Errorf("placement group %s is listed but cannot be read; check the project permissions", id)
		}
	}

	return nil
}
