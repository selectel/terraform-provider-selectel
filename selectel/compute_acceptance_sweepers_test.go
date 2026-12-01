package selectel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/resource"
	compute "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/flavor"
	"github.com/selectel/compute-go/pkg/v1/keypair"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/selectel/compute-go/pkg/v1/servergroup"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSweepComputeInstances = "selectel_compute_instance_v2"

func init() {
	resource.AddTestSweepers(testSweepComputeInstances, &resource.Sweeper{
		Name: testSweepComputeInstances,
		F:    testSweepCompute(sweepComputeServers),
	})
	// The cloud servers go first: they use the flavors, the placement groups and the SSH keys.
	for name, sweep := range map[string]func(context.Context, *compute.Client) error{
		"selectel_compute_flavor_v2":      sweepComputeFlavors,
		"selectel_compute_servergroup_v2": sweepComputeServerGroups,
		"selectel_compute_keypair_v2":     sweepComputeKeyPairs,
	} {
		resource.AddTestSweepers(name, &resource.Sweeper{
			Name: name, Dependencies: []string{testSweepComputeInstances}, F: testSweepCompute(sweep),
		})
	}
}

func testSweepCompute(sweep func(context.Context, *compute.Client) error) func(string) error {
	return func(region string) error {
		projectID, err := testSweepProjectID()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), testSweepDeleteTimeout)
		defer cancel()
		client, err := testAccConfigFromEnv().ComputeClient(ctx, projectID, region)
		if err != nil {
			return err
		}

		return sweep(ctx, client)
	}
}

// sweepComputeServers deletes the cloud servers that the tests left behind
// and waits until they are gone: they hold volumes, ports, flavors and
// placement groups that the next sweepers delete. A young server belongs to a
// run in progress and stays.
func sweepComputeServers(ctx context.Context, client *compute.Client) error {
	all, err := server.ListDetail(ctx, client, server.ListOpts{})
	if err != nil {
		return fmt.Errorf("list cloud servers: %w", err)
	}
	var errs []error
	var deleted []server.View
	for _, s := range all {
		if !testSweepName(s.Name) || time.Since(s.Created) <= testSweepMinAge {
			continue
		}
		log.Printf("[INFO] Sweeping cloud server %s (%s)", s.ID, s.Name)
		_, err := server.Delete(ctx, client, s.ID)
		switch {
		case compute.IsKind(err, compute.KindNotFound):
			continue
		case err != nil && !compute.IsKind(err, compute.KindConflict):
			// A conflict is a delete already in progress.
			errs = append(errs, fmt.Errorf("delete cloud server %s (%s): %w", s.ID, s.Name, err))

			continue
		}
		deleted = append(deleted, s)
	}
	for _, s := range deleted {
		if err := sweepComputeServerGone(ctx, client, s.ID); err != nil {
			errs = append(errs, fmt.Errorf("cloud server %s (%s): %w", s.ID, s.Name, err))
		}
	}

	return errors.Join(errs...)
}

func sweepComputeServerGone(ctx context.Context, client *compute.Client, id string) error {
	for {
		_, _, err := server.Get(ctx, client, id)
		if compute.IsKind(err, compute.KindNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if err := testSweepPause(ctx); err != nil {
			return fmt.Errorf("wait for the delete: %w", err)
		}
	}
}

// The API does not return the creation time of a flavor, a placement group or
// an SSH key in its lists, so these have no age check: the acceptance resource
// group keeps runs from overlapping.
func sweepComputeFlavors(ctx context.Context, client *compute.Client) error {
	all, err := flavor.ListDetail(ctx, client, flavor.ListOpts{})
	if err != nil {
		return fmt.Errorf("list flavors: %w", err)
	}
	var errs []error
	for _, f := range all {
		if f.IsPublic || !testSweepName(f.Name) {
			continue
		}
		log.Printf("[INFO] Sweeping flavor %s (%s)", f.ID, f.Name)
		if _, err := flavor.Delete(ctx, client, f.ID); err != nil && !compute.IsKind(err, compute.KindNotFound) {
			errs = append(errs, fmt.Errorf("delete flavor %s (%s): %w", f.ID, f.Name, err))
		}
	}

	return errors.Join(errs...)
}

func sweepComputeServerGroups(ctx context.Context, client *compute.Client) error {
	all, _, err := servergroup.List(ctx, client)
	if err != nil {
		return fmt.Errorf("list placement groups: %w", err)
	}
	var errs []error
	for _, g := range all {
		// A group with members belongs to cloud servers that are not swept yet.
		if !testSweepName(g.Name) || len(g.Members) != 0 {
			continue
		}
		log.Printf("[INFO] Sweeping placement group %s (%s)", g.ID, g.Name)
		if _, err := servergroup.Delete(ctx, client, g.ID); err != nil && !compute.IsKind(err, compute.KindNotFound) {
			errs = append(errs, fmt.Errorf("delete placement group %s (%s): %w", g.ID, g.Name, err))
		}
	}

	return errors.Join(errs...)
}

func sweepComputeKeyPairs(ctx context.Context, client *compute.Client) error {
	all, err := keypair.List(ctx, client)
	if err != nil {
		return fmt.Errorf("list SSH keys: %w", err)
	}
	var errs []error
	for _, k := range all {
		if !testSweepName(k.Name) {
			continue
		}
		log.Printf("[INFO] Sweeping SSH key %s", k.Name)
		if _, err := keypair.Delete(ctx, client, k.Name); err != nil && !compute.IsKind(err, compute.KindNotFound) {
			errs = append(errs, fmt.Errorf("delete SSH key %s: %w", k.Name, err))
		}
	}

	return errors.Join(errs...)
}

func TestComputeSweepersKeepForeignAndYoungObjects(t *testing.T) {
	old := time.Now().Add(-2 * testSweepMinAge).UTC().Format(time.RFC3339)
	young := time.Now().UTC().Format(time.RFC3339)
	var deleted []string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if req.Method == http.MethodDelete {
			deleted = append(deleted, strings.TrimPrefix(req.URL.Path, "/"))
			status := http.StatusNoContent
			if strings.HasPrefix(req.URL.Path, "/flavors/") {
				status = http.StatusAccepted
			}
			w.WriteHeader(status)

			return
		}
		if req.Method == http.MethodGet && strings.HasPrefix(req.URL.Path, "/servers/") && req.URL.Path != "/servers/detail" {
			w.WriteHeader(http.StatusNotFound)

			return
		}
		lists := map[string]any{
			"/servers/detail": map[string]any{"servers": []map[string]any{
				{"id": "old-test", "name": "tf-acc-server-1", "created": old},
				{"id": "young-test", "name": "tf-acc-server-2", "created": young},
				{"id": "old-foreign", "name": "production", "created": old},
			}},
			"/flavors/detail": map[string]any{"flavors": []map[string]any{
				{"id": "private-test", "name": "tf-acc-flavor", "os-flavor-access:is_public": false},
				{"id": "private-foreign", "name": "custom", "os-flavor-access:is_public": false},
				{"id": "public", "name": "tf-acc-public", "os-flavor-access:is_public": true},
			}},
			"/os-server-groups": map[string]any{"server_groups": []map[string]any{
				{"id": "empty-test", "name": "tf-acc-group", "members": []string{}},
				{"id": "used-test", "name": "tf-acc-group-used", "members": []string{"young-test"}},
				{"id": "empty-foreign", "name": "production", "members": []string{}},
			}},
			"/os-keypairs": map[string]any{"keypairs": []map[string]any{
				{"keypair": map[string]any{"name": "tf-acc-key"}},
				{"keypair": map[string]any{"name": "deploy"}},
			}},
		}
		list, ok := lists[req.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
		}
		assert.NoError(t, json.NewEncoder(w).Encode(list))
	}))
	t.Cleanup(api.Close)
	client, err := compute.NewClient(compute.Config{Endpoint: api.URL, Token: "token"})
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, sweepComputeServers(ctx, client))
	require.NoError(t, sweepComputeFlavors(ctx, client))
	require.NoError(t, sweepComputeServerGroups(ctx, client))
	require.NoError(t, sweepComputeKeyPairs(ctx, client))

	assert.Equal(t, []string{
		"servers/old-test", "flavors/private-test", "os-server-groups/empty-test", "os-keypairs/tf-acc-key",
	}, deleted)
}
