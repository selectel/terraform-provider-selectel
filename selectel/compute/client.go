// Package compute implements the cloud server Terraform Framework resources and data sources.
package compute

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	sdk "github.com/selectel/compute-go/pkg/v1"
	images "github.com/selectel/images-go/pkg/v1"
	vpc "github.com/selectel/vpc-go/pkg/v2"
)

// ProviderConfig is the authentication boundary shared by resources and data sources.
// API operations use the concrete service SDK so tests exercise the actual wire contract.
// A server refers to images, networks and volumes, so the boundary also gives the clients
// of those services.
type ProviderConfig interface {
	ComputeClient(ctx context.Context, projectID, region string) (*sdk.Client, error)
	ImagesClient(ctx context.Context, projectID, region string) (*images.Client, error)
	VPCClient(ctx context.Context, projectID, region string) (*vpc.Client, error)
	BlockStorageClient(ctx context.Context, projectID, region string) (*blockstorage.Client, error)
	ComputeDefaults() (projectID, region string)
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
			"Invalid provider configuration", "Expected cloud server provider configuration.",
		)}
	}
	c.config = config

	return nil
}

func (c connection) client(ctx context.Context, projectID, region string) (*sdk.Client, error) {
	return connect(ctx, c, "the Compute service", projectID, region, ProviderConfig.ComputeClient)
}

func (c connection) imagesClient(ctx context.Context, projectID, region string) (*images.Client, error) {
	return connect(ctx, c, "the Image service", projectID, region, ProviderConfig.ImagesClient)
}

func (c connection) vpcClient(ctx context.Context, projectID, region string) (*vpc.Client, error) {
	return connect(ctx, c, "the Network service", projectID, region, ProviderConfig.VPCClient)
}

func (c connection) blockStorageClient(ctx context.Context, projectID, region string) (*blockstorage.Client, error) {
	return connect(ctx, c, "Block Storage", projectID, region, ProviderConfig.BlockStorageClient)
}

func connect[T any](
	ctx context.Context,
	c connection,
	service, projectID, region string,
	build func(ProviderConfig, context.Context, string, string) (*T, error),
) (*T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.config == nil {
		return nil, fmt.Errorf("cloud server provider is not configured")
	}
	client, err := build(c.config, ctx, projectID, region)
	if err != nil {
		return nil, fmt.Errorf("connect to %s (project_id=%s, region=%s): %w", service, projectID, region, err)
	}

	return client, nil
}

// importScope is the project and region of an imported object. They come from
// the provider configuration.
func (c connection) importScope() (string, string, diag.Diagnostics) {
	var diags diag.Diagnostics
	if c.config == nil {
		diags.AddError("Missing provider configuration", "Configure the provider before importing.")
		return "", "", diags
	}
	project, region := c.config.ComputeDefaults()
	switch {
	case project == "" && region == "":
		diags.AddError("Missing import scope",
			"Set provider project_id and region, or INFRA_PROJECT_ID and INFRA_REGION.")
	case project == "":
		diags.AddError("Missing import scope", "Set provider project_id or INFRA_PROJECT_ID.")
	case region == "":
		diags.AddError("Missing import scope", "Set provider region or INFRA_REGION.")
	}

	return project, region, diags
}

// importTarget is an object that an import names. noun names the object in
// messages, such as "placement group"; missing is the detail of an object that
// the scope does not have; read reads the object.
type importTarget struct {
	noun    string
	missing func(project, region string) string
	read    func(ctx context.Context, client *sdk.Client) error
}

// importExisting starts the state of an imported object: the ID and the scope
// of the provider. The object is read first, so a missing one is reported with
// the scope at once: Terraform reports it only after the following read, and
// without the scope. ok is false when the import has failed.
func (c connection) importExisting(
	ctx context.Context, id string, target importTarget, resp *resource.ImportStateResponse,
) (ok bool) {
	project, region, diags := c.importScope()
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	client, err := c.client(ctx, project, region)
	if err != nil {
		resp.Diagnostics.AddError("Connect to the Compute service", err.Error())
		return false
	}
	if err := target.read(ctx, client); err != nil {
		if sdk.IsKind(err, sdk.KindNotFound) {
			noun := []rune(target.noun)
			resp.Diagnostics.AddError(string(unicode.ToUpper(noun[0]))+string(noun[1:])+" not found", target.missing(project, region))

			return false
		}
		resp.Diagnostics.Append(apiError("Read "+target.noun, region, err))

		return false
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("project_id"), project)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("region"), region)...)

	return !resp.Diagnostics.HasError()
}

// isTransient reports whether a failed read may succeed when repeated. Such an
// error does not end a wait: the object keeps changing on the service side.
func isTransient(err error) bool {
	for _, kind := range []sdk.Kind{sdk.KindRateLimited, sdk.KindServerError, sdk.KindTransport, sdk.KindTimeout} {
		if sdk.IsKind(err, kind) {
			return true
		}
	}

	return false
}

// createOutcomeUncertain reports whether a failed create request may still
// have made the object: the API may have accepted it, but no definite answer
// came back. A rate limit is excluded: the API rejected the request. A canceled
// request is excluded too: any read that resolves the outcome uses the same
// context and fails as well.
func createOutcomeUncertain(err error) bool {
	for _, kind := range []sdk.Kind{sdk.KindServerError, sdk.KindTransport, sdk.KindTimeout, sdk.KindUnexpected} {
		if sdk.IsKind(err, kind) {
			return true
		}
	}

	return false
}

// createUnresolved reports whether a failed create request may still have made
// the object and a later read can tell. Unlike createOutcomeUncertain, a
// canceled request counts too: the read that resolves it runs on its own
// context, in this run or the next one.
func createUnresolved(err error) bool {
	return createOutcomeUncertain(err) || sdk.IsKind(err, sdk.KindCanceled)
}

// recoverCreated returns the result of a create request. A request without a
// definite answer is resolved by reading the object that it addresses: the
// object is either found and made by this request, absent or made by another
// request, or unknown while the reads fail transiently, which are repeated.
// The reads have their own short deadline, so a canceled request is resolved
// too. Unless the object is found and is this request's, the original error
// stays; an object of another request adds the reason to it.
func recoverCreated[T any](
	ctx context.Context, created *T, err error,
	read func(context.Context) (*T, error), ours func(*T) error,
) (*T, error) {
	if !createUnresolved(err) {
		return created, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryTimeout)
	defer cancel()
	for interval := recoveryInterval; ; interval = min(2*interval, maxRecoveryInterval) {
		found, readErr := read(ctx)
		switch {
		case readErr == nil && ours == nil:
			return found, nil
		case readErr == nil:
			if other := ours(found); other != nil {
				return nil, errors.Join(err, other)
			}

			return found, nil
		case !isTransient(readErr):
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(interval):
		}
	}
}

// The reads that resolve a create request are short: the request has already
// spent its time, and an unresolved outcome is reported with the original error.
const (
	recoveryTimeout     = time.Minute
	recoveryInterval    = 200 * time.Millisecond
	maxRecoveryInterval = 5 * time.Second
)

// timedOut reports whether a wait ended at the operation deadline.
func timedOut(err error) bool {
	var timeout *retry.TimeoutError

	return errors.As(err, &timeout) || errors.Is(err, context.DeadlineExceeded)
}

// apiError is the diagnostic of a failed API operation. A pool whose API
// does not serve the SDK microversion rejects every request the same way, so
// that error names the pool and the version instead of the raw API answer.
func apiError(summary, region string, err error) diag.Diagnostic {
	if sdk.IsKind(err, sdk.KindMicroversion) {
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"Cloud servers in pool %s do not support API microversion %s, which the provider requires: %s",
			region, sdk.Microversion, withCauses(err),
		))
	}

	return diag.NewErrorDiagnostic(summary, withCauses(err))
}

// withCauses is the error text followed by its causes. An SDK error names its
// own failure, such as an incomplete list, and keeps the API answer that caused
// it as the wrapped error.
func withCauses(err error) string {
	var text strings.Builder
	text.WriteString(err.Error())
	for cause := errors.Unwrap(err); cause != nil; cause = errors.Unwrap(cause) {
		text.WriteString(": " + cause.Error())
	}

	return text.String()
}

// readTimeout bounds the operations that have no configurable timeout.
const readTimeout = 10 * time.Minute
