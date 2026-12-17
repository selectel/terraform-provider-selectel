package compute

import (
	"context"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-sdk/v2/helper/retry"
	blockstorage "github.com/selectel/blockstorage-go/pkg/v1"
	sdk "github.com/selectel/compute-go/pkg/v1"
	images "github.com/selectel/images-go/pkg/v1"
	vpc "github.com/selectel/vpc-go/pkg/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeConfig is a ProviderConfig whose clients talk to a test server.
type fakeConfig struct {
	endpoint        string
	project, region string
	err             error
}

func (f fakeConfig) ComputeClient(context.Context, string, string) (*sdk.Client, error) {
	if f.err != nil {
		return nil, f.err
	}

	return sdk.NewClient(sdk.Config{Endpoint: f.endpoint, Token: "token"})
}

func (f fakeConfig) ImagesClient(context.Context, string, string) (*images.Client, error) {
	if f.err != nil {
		return nil, f.err
	}

	return images.NewClient(images.Config{Endpoint: f.endpoint, Token: "token"})
}

func (f fakeConfig) VPCClient(context.Context, string, string) (*vpc.Client, error) {
	if f.err != nil {
		return nil, f.err
	}

	return vpc.NewClient(vpc.Config{Endpoint: f.endpoint, Token: "token"})
}

func (f fakeConfig) BlockStorageClient(context.Context, string, string) (*blockstorage.Client, error) {
	if f.err != nil {
		return nil, f.err
	}

	return blockstorage.NewClient(blockstorage.Config{Endpoint: f.endpoint, Token: "token"})
}

func (f fakeConfig) ComputeDefaults() (string, string) { return f.project, f.region }

func TestConnectionConfigure(t *testing.T) {
	var c connection
	assert.False(t, c.configure(nil).HasError(), "no data during validation")
	assert.Nil(t, c.config)

	diags := c.configure("not a config")
	require.True(t, diags.HasError())
	assert.Contains(t, diags[0].Detail(), "cloud server provider configuration")

	assert.False(t, c.configure(fakeConfig{endpoint: "https://api.example.com"}).HasError())
	assert.NotNil(t, c.config)
}

func TestConnectionClients(t *testing.T) {
	ctx := context.Background()

	_, err := connection{}.client(ctx, "project", "ru-9")
	require.ErrorContains(t, err, "not configured")

	configured := connection{config: fakeConfig{endpoint: "https://api.example.com"}}
	computeClient, err := configured.client(ctx, "project", "ru-9")
	require.NoError(t, err)
	assert.NotNil(t, computeClient)
	imagesClient, err := configured.imagesClient(ctx, "project", "ru-9")
	require.NoError(t, err)
	assert.NotNil(t, imagesClient)
	vpcClient, err := configured.vpcClient(ctx, "project", "ru-9")
	require.NoError(t, err)
	assert.NotNil(t, vpcClient)
	volumeClient, err := configured.blockStorageClient(ctx, "project", "ru-9")
	require.NoError(t, err)
	assert.NotNil(t, volumeClient)

	failing := connection{config: fakeConfig{err: errors.New("no endpoint")}}
	_, err = failing.client(ctx, "project", "ru-9")
	require.ErrorContains(t, err, "connect to the Compute service (project_id=project, region=ru-9): no endpoint")
	_, err = failing.blockStorageClient(ctx, "project", "ru-9")
	require.ErrorContains(t, err, "connect to Block Storage")

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = configured.client(canceled, "project", "ru-9")
	require.ErrorIs(t, err, context.Canceled)
}

func TestConnectionImportScope(t *testing.T) {
	for name, test := range map[string]struct {
		connection connection
		detail     string
	}{
		"not configured": {connection{}, "Configure the provider before importing."},
		"no scope":       {connection{config: fakeConfig{}}, "project_id and region"},
		"no project":     {connection{config: fakeConfig{region: "ru-9"}}, "Set provider project_id or INFRA_PROJECT_ID."},
		"no region":      {connection{config: fakeConfig{project: "project"}}, "Set provider region or INFRA_REGION."},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, diags := test.connection.importScope()
			require.True(t, diags.HasError())
			assert.Contains(t, diags[0].Detail(), test.detail)
		})
	}

	project, region, diags := connection{config: fakeConfig{project: "project", region: "ru-9"}}.importScope()
	assert.False(t, diags.HasError())
	assert.Equal(t, "project", project)
	assert.Equal(t, "ru-9", region)
}

func TestErrorClasses(t *testing.T) {
	kind := func(k sdk.Kind) error { return &sdk.Error{Kind: k} }

	for _, k := range []sdk.Kind{sdk.KindRateLimited, sdk.KindServerError, sdk.KindTransport, sdk.KindTimeout} {
		assert.True(t, isTransient(kind(k)), k)
	}
	for _, k := range []sdk.Kind{sdk.KindNotFound, sdk.KindForbidden, sdk.KindConflict, sdk.KindInvalidRequest} {
		assert.False(t, isTransient(kind(k)), k)
		assert.False(t, createOutcomeUncertain(kind(k)), k)
	}
	for _, k := range []sdk.Kind{sdk.KindServerError, sdk.KindTransport, sdk.KindTimeout, sdk.KindUnexpected} {
		assert.True(t, createOutcomeUncertain(kind(k)), k)
	}
	assert.False(t, createOutcomeUncertain(kind(sdk.KindRateLimited)))
	assert.False(t, createOutcomeUncertain(kind(sdk.KindCanceled)))

	assert.True(t, timedOut(&retry.TimeoutError{}))
	assert.True(t, timedOut(context.DeadlineExceeded))
	assert.False(t, timedOut(errors.New("other")))
}

func TestAPIError(t *testing.T) {
	cause := &sdk.Error{Kind: sdk.KindForbidden, StatusCode: 403, Message: "Policy doesn't allow it."}
	wrapped := &sdk.Error{Kind: sdk.KindIncompleteList, Message: "the listing failed on page 1", Err: cause}
	detail := apiError("List flavors", "ru-9", wrapped).Detail()
	assert.Contains(t, detail, "the listing failed on page 1")
	assert.Contains(t, detail, "Policy doesn't allow it.")

	unsupported := apiError("Read server", "ru-1", &sdk.Error{Kind: sdk.KindMicroversion, StatusCode: 406})
	assert.Contains(t, unsupported.Detail(), "pool ru-1 do not support API microversion "+sdk.Microversion)
}
