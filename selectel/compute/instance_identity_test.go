package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/selectel/compute-go/pkg/v1/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const token = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"

func pendingState() instanceModel {
	state := instanceState()
	state.ID = types.StringValue(pendingPrefix + token)

	return state
}

func TestInstancePendingID(t *testing.T) {
	t.Run("a read finds the server by its creation token", func(t *testing.T) {
		f := newServerFake(t)
		f.view["metadata"] = map[string]string{createTokenKey: token, "owner": "team"}

		state, ok, diags := readResource(t, f.resource(), pendingState())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, serverID, state.ID.ValueString())
		assert.Equal(t, stringMap(map[string]string{"owner": "team"}), state.AllMetadata, "the token is not shown")
	})

	t.Run("a read without the server keeps the token", func(t *testing.T) {
		f := newServerFake(t)

		state, ok, diags := readResource(t, f.resource(), pendingState())
		require.True(t, diags.HasError())
		require.True(t, ok, "the resource stays until the outcome is known")
		assert.Equal(t, pendingState(), state)
		assert.Contains(t, diags[0].Detail(), "terraform state rm")
	})

	t.Run("two servers with the token are an error", func(t *testing.T) {
		f := newServerFake(t)
		f.view["metadata"] = map[string]string{createTokenKey: token}
		twin := map[string]any{"id": otherGroup, "metadata": map[string]string{createTokenKey: token}}
		f.answer("GET "+serversPath+"/detail", http.StatusOK, map[string]any{"servers": []map[string]any{f.view, twin}})

		_, ok, diags := readResource(t, f.resource(), pendingState())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Contains(t, diags[0].Detail(), "2 cloud servers have creation token")
	})

	t.Run("a delete removes the server with the token", func(t *testing.T) {
		f := newServerFake(t)
		f.view["metadata"] = map[string]string{createTokenKey: token}

		require.False(t, deleteResource(t, f.resource(), pendingState()).HasError())
		assert.True(t, f.deleted)
		assert.Equal(t, 1, f.count("DELETE "+serverPath))
	})

	t.Run("a delete without the server keeps the resource", func(t *testing.T) {
		f := newServerFake(t)

		diags := deleteResource(t, f.resource(), pendingState())
		require.True(t, diags.HasError())
		assert.Zero(t, f.count("DELETE "+serverPath))
	})

	t.Run("a canceled create request is uncertain", func(t *testing.T) {
		f := newServerFake(t)
		client, err := f.resource().client(context.Background(), testProject, testRegion)
		require.NoError(t, err)
		canceled, cancel := context.WithCancel(context.Background())
		cancel()

		_, _, err = server.Create(canceled, client, server.CreateOpts{Name: "web", FlavorID: "1012", NetworkMode: "none"})
		require.Error(t, err)
		assert.True(t, createUnresolved(err), "%v", err)
	})
}

func TestInstanceAbsenceConfirmedByList(t *testing.T) {
	t.Run("a server that the list still shows is not removed", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath, http.StatusNotFound, "Instance could not be found.")

		state, ok, diags := readResource(t, f.resource(), instanceState())
		require.True(t, diags.HasError())
		require.True(t, ok)
		assert.Equal(t, instanceState(), state)
		assert.Contains(t, diags[0].Detail(), "listed but cannot be read")
	})

	t.Run("a failed list keeps the state", func(t *testing.T) {
		f := newServerFake(t)
		f.deleted = true
		f.fault("GET "+serversPath+"/detail", http.StatusInternalServerError, "failure")

		_, ok, diags := readResource(t, f.resource(), instanceState())
		require.True(t, diags.HasError())
		require.True(t, ok)
	})

	t.Run("a deleted status needs no list", func(t *testing.T) {
		f := newServerFake(t)
		f.view["status"] = serverDeleted

		_, ok, diags := readResource(t, f.resource(), instanceState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.False(t, ok)
		assert.Zero(t, f.count("GET "+serversPath+"/detail"))
	})
}

func TestInstanceCreationToken(t *testing.T) {
	t.Run("a created server carries a new token", func(t *testing.T) {
		f := newServerFake(t)

		_, _, diags := createResource(t, f.resource(), instancePlan())
		require.False(t, diags.HasError(), "%v", diags)
		first := f.createToken()
		_, _, diags = createResource(t, f.resource(), instancePlan())
		require.False(t, diags.HasError(), "%v", diags)
		assert.NotEmpty(t, first)
		assert.NotEqual(t, first, f.createToken())
	})

	t.Run("the token key is reserved", func(t *testing.T) {
		config := instanceConfig()
		config.Metadata = types.MapValueMust(types.StringType, map[string]attr.Value{createTokenKey: types.StringValue("x")})

		diags := validateConfig(t, &instanceResource{}, config)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), createTokenKey)
	})

	t.Run("an import does not manage the token", func(t *testing.T) {
		f := newServerFake(t)
		f.attachBootVolume(false)
		f.view["metadata"] = map[string]string{createTokenKey: token}

		raw, diags := importResource(t, f.resource(), serverID)
		require.False(t, diags.HasError(), "%v", diags)
		state := modelOf[instanceModel](t, raw)
		assert.True(t, state.Metadata.IsNull())
		assert.Empty(t, state.AllMetadata.Elements())
	})
}
