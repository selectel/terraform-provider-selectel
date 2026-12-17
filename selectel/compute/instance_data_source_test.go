package compute

import (
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func instanceLookup() instanceDataModel {
	return instanceDataModel{
		ID: types.StringValue(serverID), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Metadata: types.MapNull(types.StringType), Tags: types.SetNull(types.StringType),
		Network: types.ListNull(types.ObjectType{AttrTypes: instanceDataNetworkTypes}),
	}
}

func TestInstanceDataSource(t *testing.T) {
	source := func(f *serverFake) datasource.DataSource {
		return &instanceDataSource{dataConnection{f.connection()}}
	}

	t.Run("reads the server", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.view["key_name"] = "deploy"
		f.view["metadata"] = map[string]string{"owner": "team"}
		f.view["tags"] = []string{"web", preemptibleTag}
		f.view["preemptible_forbidden_until"] = "2026-11-20T10:00:00+00:00"

		state, diags := readDataSource(t, source(f), instanceLookup())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "web", state.Name.ValueString())
		assert.Equal(t, imageID, state.ImageID.ValueString())
		assert.Equal(t, "Ubuntu 24.04", state.ImageName.ValueString())
		assert.Equal(t, "1012", state.FlavorID.ValueString())
		assert.Equal(t, flavorName, state.FlavorName.ValueString())
		assert.Equal(t, "ru-9a", state.AvailabilityZone.ValueString())
		assert.Equal(t, "deploy", state.KeyPair.ValueString())
		assert.Equal(t, stringMap(map[string]string{"owner": "team"}), state.Metadata)
		assert.True(t, stringSet("web").Equal(state.Tags), "tags do not show the preemptible tag")
		assert.True(t, state.Preemptible.ValueBool())
		assert.Equal(t, "2026-11-20T10:00:00+00:00", state.PreemptibleForbiddenUntil.ValueString())
		assert.Equal(t, "10.0.0.5", state.AccessIPv4.ValueString())
		assert.Equal(t, "2026-11-16T09:00:00Z", state.Created.ValueString())
		assert.Equal(t, "2026-11-16T09:00:00Z", state.Updated.ValueString())
		var interfaces []instanceDataNetwork
		require.False(t, state.Network.ElementsAs(t.Context(), &interfaces, false).HasError())
		assert.Equal(t, []instanceDataNetwork{{
			UUID: types.StringValue(networkID), Name: types.StringValue("net"), Port: types.StringValue(portID),
			FixedIPv4: types.StringValue("10.0.0.5"), FixedIPv6: types.StringValue(""), MAC: types.StringValue("fa:16:3e:00:00:01"),
		}}, interfaces)
		assert.Equal(t, 1, f.count("GET "+serverPath))
	})

	t.Run("interfaces are sorted by network and port whatever the API order", func(t *testing.T) {
		f := newServerFake(t)
		const (
			firstNetwork = "11111111-0000-4000-8000-000000000000"
			otherPort    = "00000000-0000-4000-8000-000000000001"
		)
		f.interfaces = []map[string]any{
			apiInterface(portID, networkID, "fa:16:3e:00:00:01", "10.0.0.5"),
			apiInterface(portID, firstNetwork, "fa:16:3e:00:00:02", "10.0.1.5"),
			apiInterface(otherPort, networkID, "fa:16:3e:00:00:03", "10.0.0.6"),
		}

		state, diags := readDataSource(t, source(f), instanceLookup())
		require.False(t, diags.HasError(), "%v", diags)
		var interfaces []instanceDataNetwork
		require.False(t, state.Network.ElementsAs(t.Context(), &interfaces, false).HasError())
		addresses := make([]string, 0, len(interfaces))
		for _, item := range interfaces {
			addresses = append(addresses, item.FixedIPv4.ValueString())
		}
		assert.Equal(t, []string{"10.0.1.5", "10.0.0.6", "10.0.0.5"}, addresses)
		assert.Equal(t, "10.0.1.5", state.AccessIPv4.ValueString(), "the access address follows the sorted list")
	})

	t.Run("a server that boots from a network volume and lost its flavor", func(t *testing.T) {
		f := newServerFake(t)
		f.view["flavor"] = map[string]any{"original_name": "deleted-flavor"}

		state, diags := readDataSource(t, source(f), instanceLookup())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "", state.ImageID.ValueString())
		assert.Equal(t, "", state.ImageName.ValueString())
		assert.Equal(t, "", state.FlavorID.ValueString())
		assert.Equal(t, "", state.FlavorName.ValueString())
		assert.Empty(t, state.Tags.Elements())
		assert.False(t, state.Preemptible.ValueBool())
	})

	t.Run("a deleted image has no name", func(t *testing.T) {
		f := newServerFake(t)
		f.view["image"] = map[string]any{"id": imageID}
		f.fault("GET /v2/images/"+imageID, http.StatusNotFound, "No image found")

		state, diags := readDataSource(t, source(f), instanceLookup())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, imageID, state.ImageID.ValueString())
		assert.Equal(t, "", state.ImageName.ValueString())
	})

	t.Run("the power state is the status in lower case", func(t *testing.T) {
		for status, want := range map[string]string{
			statusShutoff: "shutoff", statusActive: "active", "REBOOT": "reboot", statusVerifyResize: "verify_resize", statusError: "error",
		} {
			f := newServerFake(t)
			f.view["status"] = status

			state, diags := readDataSource(t, source(f), instanceLookup())
			require.False(t, diags.HasError(), "%s: %v", status, diags)
			assert.Equal(t, want, state.PowerState.ValueString())
		}
	})

	t.Run("a missing server is not found", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath, http.StatusNotFound, "Instance could not be found.")

		_, diags := readDataSource(t, source(f), instanceLookup())
		require.True(t, diags.HasError())
		assert.Equal(t, "Cloud server not found", diags[0].Summary())
	})

	t.Run("a server that the API still shows as deleted is not found", func(t *testing.T) {
		f := newServerFake(t)
		f.view["status"] = "DELETED"

		_, diags := readDataSource(t, source(f), instanceLookup())
		require.True(t, diags.HasError())
		assert.Equal(t, "Cloud server not found", diags[0].Summary())
	})

	t.Run("an API failure is not reported as a missing server", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath, http.StatusForbidden, "Policy doesn't allow it.")

		_, diags := readDataSource(t, source(f), instanceLookup())
		require.True(t, diags.HasError())
		assert.NotEqual(t, "Cloud server not found", diags[0].Summary())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
	})

	t.Run("the data source has no security groups", func(t *testing.T) {
		var s datasource.SchemaResponse
		(&instanceDataSource{}).Schema(t.Context(), datasource.SchemaRequest{}, &s)
		assert.NotContains(t, s.Schema.Attributes, "security_groups")
	})
}
