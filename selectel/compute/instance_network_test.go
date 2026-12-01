package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanNetworks(t *testing.T) {
	const otherPort = "77777777-7777-4777-8777-777777777777"
	prior := instanceState()
	var current []networkModel
	require.False(t, prior.Network.ElementsAs(context.Background(), &current, false).HasError())
	second := current[0]
	second.UUID, second.Name, second.Port = types.StringValue(otherGroup), types.StringValue("other"), types.StringValue(otherPort)
	second.FixedIPv4, second.MAC = types.StringValue("10.1.0.5"), types.StringValue("fa:16:3e:00:00:02")
	prior.Network = networks(current[0], second)
	plan := func(f *serverFake, items ...networkModel) (types.List, bool) {
		t.Helper()
		planned, replaced, diags := f.resource().planNetworks(context.Background(), networks(items...), prior)
		require.False(t, diags.HasError(), "%v", diags)

		return planned, replaced
	}

	t.Run("the items stand for the interfaces they describe, in the configured order", func(t *testing.T) {
		f := newServerFake(t)
		planned, replaced := plan(f, networkModel{Name: types.StringValue("other")}, networkModel{Port: types.StringValue(portID)})
		assert.False(t, replaced)
		assert.Equal(t, networks(second, current[0]), planned)
		assert.Zero(t, f.count("GET "+serverPath+"/os-interface"), "the state answers without a read")
	})

	t.Run("an interface that the configuration leaves out is not planned", func(t *testing.T) {
		planned, replaced := plan(newServerFake(t), networkModel{UUID: types.StringValue(otherGroup), FixedIPv4: types.StringValue("10.1.0.5")})
		assert.False(t, replaced)
		assert.Equal(t, networks(second), planned)
	})

	t.Run("the access network comes from the configuration", func(t *testing.T) {
		planned, replaced := plan(newServerFake(t), networkModel{Port: types.StringValue(otherPort), AccessNetwork: types.BoolValue(true)})
		assert.False(t, replaced)
		access := second
		access.AccessNetwork = types.BoolValue(true)
		assert.Equal(t, networks(access), planned)
	})

	t.Run("an interface of the server that the state does not list is found", func(t *testing.T) {
		const extra = "99999999-9999-4999-8999-999999999999"
		f := newServerFake(t)
		f.interfaces = append(f.interfaces, apiInterface(extra, otherGroup, "fa:16:3e:00:00:03", "10.1.0.9"))
		planned, replaced := plan(f, networkModel{Port: types.StringValue(portID)}, networkModel{Port: types.StringValue(extra)})
		assert.False(t, replaced)
		var items []networkModel
		require.False(t, planned.ElementsAs(context.Background(), &items, false).HasError())
		require.Len(t, items, 2)
		assert.Equal(t, portID, items[0].Port.ValueString())
		assert.Equal(t, extra, items[1].Port.ValueString())
		assert.Equal(t, otherGroup, items[1].UUID.ValueString())
		assert.Equal(t, "10.1.0.9", items[1].FixedIPv4.ValueString())
	})

	for name, item := range map[string]networkModel{
		"another network":                {UUID: types.StringValue(imageID)},
		"another address in the network": {UUID: types.StringValue(networkID), FixedIPv4: types.StringValue("10.0.0.9")},
		"a network not known yet":        {UUID: types.StringUnknown()},
	} {
		t.Run(name+" replaces the server", func(t *testing.T) {
			planned, replaced := plan(newServerFake(t), networkModel{Port: types.StringValue(portID)}, item)
			assert.True(t, replaced)
			var items []networkModel
			require.False(t, planned.ElementsAs(context.Background(), &items, false).HasError())
			require.Len(t, items, 2)
			assert.Equal(t, portID, items[0].Port.ValueString(), "a configured value stays")
			assert.True(t, items[1].Port.IsUnknown(), "what the configuration does not set is not known yet")
			assert.True(t, items[1].MAC.IsUnknown())
		})
	}

	t.Run("two items do not stand for one interface", func(t *testing.T) {
		_, replaced := plan(newServerFake(t), networkModel{UUID: types.StringValue(networkID)}, networkModel{Name: types.StringValue("net")})
		assert.True(t, replaced)
	})

	t.Run("a failed interface list is an error, not a replacement", func(t *testing.T) {
		f := newServerFake(t)
		f.fault("GET "+serverPath+"/os-interface", http.StatusInternalServerError, "broken")
		_, replaced, diags := f.resource().planNetworks(context.Background(), networks(networkModel{UUID: types.StringValue(imageID)}), prior)
		require.True(t, diags.HasError())
		assert.False(t, replaced)
		assert.Equal(t, "Read the network interfaces of the cloud server", diags.Errors()[0].Summary())
	})

	t.Run("a network list not known yet replaces the server", func(t *testing.T) {
		planned, replaced, diags := newServerFake(t).resource().planNetworks(context.Background(), types.ListUnknown(networkObject), prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.True(t, replaced)
		assert.True(t, planned.IsUnknown())
	})
}

func TestInstanceModifyPlanNetworks(t *testing.T) {
	r := newServerFake(t).resource()
	prior := instanceState()

	t.Run("the configured network keeps the server", func(t *testing.T) {
		planned, replaced, diags := planUpdate(t, r, instanceConfig(), prior, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Empty(t, replaced)
		assert.Equal(t, prior.Network, planned.Network)
	})

	t.Run("a network that matches no interface replaces the server", func(t *testing.T) {
		config := instanceConfig()
		config.Network = networks(networkModel{UUID: types.StringValue(otherGroup)})
		_, replaced, diags := planUpdate(t, r, config, prior, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"network"}, replaced)
	})

	t.Run("an empty network list is rejected", func(t *testing.T) {
		config := instanceConfig()
		config.Network = networks()
		diags := validateConfig(t, &instanceResource{}, config)
		require.True(t, diags.HasError())
	})
}
