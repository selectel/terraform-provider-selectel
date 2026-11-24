package compute

import (
	"context"
	"fmt"
	"strings"

	sdk "github.com/selectel/compute-go/pkg/v1"
	"github.com/selectel/compute-go/pkg/v1/server"
)

// createTokenKey is the metadata key of the token that the provider writes at
// creation. It finds the cloud server when the API does not confirm the creation.
const createTokenKey = "selectel_tf_create_token" //nolint:gosec // Metadata key name, not a credential.

// pendingPrefix marks a state ID that holds the creation token of a cloud
// server whose creation the API did not confirm.
const pendingPrefix = "pending:"

// recoverServerID resolves a pending ID to the ID of the cloud server that
// carries its creation token. Other IDs are returned as they are.
func recoverServerID(ctx context.Context, client *sdk.Client, id string) (string, error) {
	token, pending := strings.CutPrefix(id, pendingPrefix)
	if !pending {
		return id, nil
	}
	all, err := server.ListDetail(ctx, client, server.ListOpts{})
	if err != nil {
		return "", fmt.Errorf("find the cloud server with creation token %s: %w", token, err)
	}
	var found []string
	for _, candidate := range all {
		if candidate.Metadata[createTokenKey] == token {
			found = append(found, candidate.ID)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("no cloud server with creation token %s is visible yet; check the project and refresh again. "+
			"Keep this resource in the state until the outcome of the creation is known; if no cloud server with this "+
			"token appears, remove the resource from the state with terraform state rm", token)
	default:
		return "", fmt.Errorf("%d cloud servers have creation token %s; import the intended cloud server by its UUID",
			len(found), token)
	}
}

// confirmServerAbsent confirms with the full list of cloud servers that a
// server that the API did not find is absent: a 404 alone may come from a
// server that the project cannot read.
func confirmServerAbsent(ctx context.Context, client *sdk.Client, id string) error {
	all, err := server.ListDetail(ctx, client, server.ListOpts{})
	if err != nil {
		return fmt.Errorf("confirm absence of cloud server %s: %w", id, err)
	}
	for _, candidate := range all {
		if candidate.ID == id && candidate.Status != serverDeleted {
			return fmt.Errorf("cloud server %s is listed but cannot be read; check the project permissions", id)
		}
	}

	return nil
}

// withoutToken is the metadata without the creation token.
func withoutToken(metadata map[string]string) map[string]string {
	if _, ok := metadata[createTokenKey]; !ok {
		return metadata
	}
	kept := make(map[string]string, len(metadata)-1)
	for key, value := range metadata {
		if key != createTokenKey {
			kept[key] = value
		}
	}

	return kept
}
