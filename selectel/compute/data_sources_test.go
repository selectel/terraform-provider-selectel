package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// selectorErrors runs the validators of a String selector of a data source
// against the configuration, as Terraform does before a plan.
func selectorErrors[M any](t *testing.T, d datasource.DataSource, config M, name string) bool {
	t.Helper()
	ctx := context.Background()
	var s datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &s)
	state := tfsdk.State{Schema: s.Schema}
	require.False(t, state.Set(ctx, &config).HasError())
	raw := tfsdk.Config(state)
	at := path.Root(name)
	var value types.String
	require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
	var resp validator.StringResponse
	for _, rule := range s.Schema.Attributes[name].(schema.StringAttribute).Validators {
		rule.ValidateString(ctx, validator.StringRequest{
			Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
		}, &resp)
	}

	return resp.Diagnostics.HasError()
}

func listedFlavor(id, name string, vcpus, ram, disk int, public bool) map[string]any {
	return apiFlavor(map[string]any{
		"id": id, "name": name, "vcpus": vcpus, "ram": ram, "disk": disk, "os-flavor-access:is_public": public,
	})["flavor"].(map[string]any)
}

func flavorLookup() flavorDataModel {
	return flavorDataModel{
		ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		ExtraSpecs: types.MapNull(types.StringType), AvailabilityZones: types.ListNull(types.StringType),
	}
}

func TestFlavorDataSourceByID(t *testing.T) {
	config := flavorLookup()
	config.FlavorID = types.StringValue(flavorID)

	t.Run("returns the flavor", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+flavorPath, http.StatusOK, apiFlavor(nil))

		state, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, config)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, flavorID, state.ID.ValueString())
		assert.Equal(t, flavorID, state.FlavorID.ValueString())
		assert.Equal(t, "custom", state.Name.ValueString())
		assert.Equal(t, "", state.Description.ValueString())
		assert.Equal(t, int64(2), state.VCPUs.ValueInt64())
		assert.Equal(t, int64(4096), state.RAM.ValueInt64())
		assert.Equal(t, int64(0), state.Disk.ValueInt64())
		assert.Equal(t, int64(0), state.Swap.ValueInt64())
		assert.InDelta(t, 1.0, state.RxTxFactor.ValueFloat64(), 0)
		assert.False(t, state.IsPublic.ValueBool())
		assert.Equal(t, flavorState().ExtraSpecs, state.ExtraSpecs)
		assert.Equal(t, stringList("ru-9a", "ru-9b"), state.AvailabilityZones)
	})

	t.Run("a flavor that does not match the other selectors is not found", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+flavorPath, http.StatusOK, apiFlavor(nil))
		mismatch := config
		mismatch.VCPUs = types.Int64Value(8)

		_, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, mismatch)
		require.True(t, diags.HasError())
		assert.Equal(t, "Flavor not found", diags[0].Summary())
	})

	t.Run("a missing flavor is not found", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+flavorPath, http.StatusNotFound, "Flavor my-gpu-flavor could not be found.")

		_, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, config)
		require.True(t, diags.HasError())
		assert.Equal(t, "Flavor not found", diags[0].Summary())
	})

	t.Run("an API failure is not reported as a missing flavor", func(t *testing.T) {
		for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
			f := newFakeAPI(t)
			f.fault("GET "+flavorPath, status, "failure")

			_, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, config)
			require.True(t, diags.HasError())
			assert.NotEqual(t, "Flavor not found", diags[0].Summary())
			assert.Contains(t, diags[0].Detail(), "failure")
		}
	})

	t.Run("flavor_id conflicts with name and the lower bounds", func(t *testing.T) {
		d := &flavorDataSource{}
		named := config
		named.Name = types.StringValue("custom")
		assert.True(t, selectorErrors(t, d, named, "name"))
		assert.False(t, selectorErrors(t, d, config, "flavor_id"))
	})
}

func TestFlavorDataSourceBySelectors(t *testing.T) {
	flavors := []map[string]any{
		listedFlavor("1311", "SL1.1-1024-8", 1, 1024, 8, true),
		listedFlavor("private-1", "custom", 2, 4096, 0, false),
		listedFlavor("1312", "SL1.2-4096-0", 2, 4096, 0, true),
	}
	lookup := func(t *testing.T, change func(*flavorDataModel)) (flavorDataModel, error) {
		t.Helper()
		f := newFakeAPI(t)
		f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": flavors})
		config := flavorLookup()
		change(&config)
		state, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, config)
		if diags.HasError() {
			return state, assert.AnError
		}

		return state, nil
	}

	t.Run("a private flavor of the account by name", func(t *testing.T) {
		state, err := lookup(t, func(m *flavorDataModel) { m.Name = types.StringValue("custom") })
		require.NoError(t, err)
		assert.Equal(t, "private-1", state.ID.ValueString())
		assert.False(t, state.IsPublic.ValueBool())
	})

	t.Run("a single match by sizes", func(t *testing.T) {
		state, err := lookup(t, func(m *flavorDataModel) {
			m.VCPUs, m.RAM, m.Disk = types.Int64Value(1), types.Int64Value(1024), types.Int64Value(8)
		})
		require.NoError(t, err)
		assert.Equal(t, "1311", state.ID.ValueString())
	})

	t.Run("is_public keeps only public flavors", func(t *testing.T) {
		state, err := lookup(t, func(m *flavorDataModel) {
			m.VCPUs, m.RAM, m.Disk = types.Int64Value(2), types.Int64Value(4096), types.Int64Value(0)
			m.IsPublic = types.BoolValue(true)
		})
		require.NoError(t, err)
		assert.Equal(t, "1312", state.ID.ValueString())
	})

	t.Run("lower bounds", func(t *testing.T) {
		state, err := lookup(t, func(m *flavorDataModel) {
			m.MinRAM, m.MinDisk = types.Int64Value(1024), types.Int64Value(1)
		})
		require.NoError(t, err)
		assert.Equal(t, "1311", state.ID.ValueString())
	})

	for name, test := range map[string]struct {
		change  func(*flavorDataModel)
		summary string
		detail  string
	}{
		"no match": {
			func(m *flavorDataModel) { m.Name = types.StringValue("absent") },
			"Flavor not found", "Change the search criteria",
		},
		"several matches": {
			func(m *flavorDataModel) { m.VCPUs = types.Int64Value(2) },
			"Multiple flavors found", "Refine the search criteria",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAPI(t)
			f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": flavors})
			config := flavorLookup()
			test.change(&config)

			_, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, config)
			require.True(t, diags.HasError())
			assert.Equal(t, test.summary, diags[0].Summary())
			assert.Contains(t, diags[0].Detail(), test.detail)
		})
	}

	t.Run("a failed list is not reported as no match", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET /flavors/detail", http.StatusForbidden, "Policy doesn't allow it.")

		_, diags := readDataSource(t, &flavorDataSource{dataConnection{f.connection()}}, flavorLookup())
		require.True(t, diags.HasError())
		assert.Equal(t, "List flavors", diags[0].Summary())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
	})
}

func groupLookup() serverGroupDataModel {
	return serverGroupDataModel{
		ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Policies: types.ListNull(types.StringType), Rules: types.ObjectNull(serverGroupRulesTypes),
		Members: types.ListNull(types.StringType),
	}
}

func TestServerGroupDataSource(t *testing.T) {
	other := "33333333-3333-4333-8333-333333333333"
	group := func(id, name string, members ...string) map[string]any {
		view := apiGroup(policyAntiAffinity, 2, members...)["server_group"].(map[string]any)
		view["id"], view["name"] = id, name

		return view
	}
	byName := groupLookup()
	byName.Name = types.StringValue("web")
	byID := groupLookup()
	byID.ServerGroupID = types.StringValue(groupID)

	t.Run("a single group by name", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupsPath, http.StatusOK, map[string]any{"server_groups": []any{
			group(groupID, "web", serverID, other), group(other, "db"),
		}})

		state, diags := readDataSource(t, &serverGroupDataSource{dataConnection{f.connection()}}, byName)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, groupID, state.ID.ValueString())
		assert.Equal(t, groupID, state.ServerGroupID.ValueString())
		assert.Equal(t, "user", state.UserID.ValueString())
		assert.Equal(t, stringList(policyAntiAffinity), state.Policies)
		assert.Equal(t, groupRules(types.Int64Value(2)), state.Rules)
		assert.Equal(t, stringList(serverID, other), state.Members)
	})

	t.Run("by UUID", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupPath, http.StatusOK, apiGroup(policySoftAntiAffinity, 0))

		state, diags := readDataSource(t, &serverGroupDataSource{dataConnection{f.connection()}}, byID)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "web", state.Name.ValueString())
		assert.Equal(t, stringList(policySoftAntiAffinity), state.Policies)
		assert.Equal(t, groupRules(types.Int64Null()), state.Rules)
		assert.Equal(t, stringList(), state.Members)
	})

	t.Run("two groups with one name", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupsPath, http.StatusOK, map[string]any{"server_groups": []any{
			group(groupID, "web"), group(other, "web"),
		}})

		_, diags := readDataSource(t, &serverGroupDataSource{dataConnection{f.connection()}}, byName)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Set servergroup_id")
	})

	t.Run("no group", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupsPath, http.StatusOK, map[string]any{"server_groups": []any{}})
		f.fault("GET "+groupPath, http.StatusNotFound, "Instance group could not be found.")
		d := &serverGroupDataSource{dataConnection{f.connection()}}

		for _, config := range []serverGroupDataModel{byName, byID} {
			_, diags := readDataSource(t, d, config)
			require.True(t, diags.HasError())
			assert.Equal(t, "Placement group not found", diags[0].Summary())
		}
	})

	t.Run("an API failure is not reported as a missing group", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+groupsPath, http.StatusInternalServerError, "failure")
		f.fault("GET "+groupPath, http.StatusForbidden, "failure")
		d := &serverGroupDataSource{dataConnection{f.connection()}}

		for _, config := range []serverGroupDataModel{byName, byID} {
			_, diags := readDataSource(t, d, config)
			require.True(t, diags.HasError())
			assert.NotEqual(t, "Placement group not found", diags[0].Summary())
		}
	})

	t.Run("exactly one selector", func(t *testing.T) {
		d := &serverGroupDataSource{}
		both := byName
		both.ServerGroupID = types.StringValue(groupID)
		assert.True(t, selectorErrors(t, d, both, "name"))
		assert.True(t, selectorErrors(t, d, groupLookup(), "name"))
		assert.False(t, selectorErrors(t, d, byName, "name"))
		assert.False(t, selectorErrors(t, d, byID, "servergroup_id"))
	})
}

func TestAvailabilityZonesDataSource(t *testing.T) {
	zones := map[string]any{"availabilityZoneInfo": []any{
		map[string]any{"zoneName": "ru-9b", "zoneState": map[string]bool{"available": true}},
		map[string]any{"zoneName": "ru-9c", "zoneState": map[string]bool{"available": false}},
		map[string]any{"zoneName": "ru-9a", "zoneState": map[string]bool{"available": true}},
	}}
	config := availabilityZonesDataModel{
		ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Names: types.ListNull(types.StringType),
	}

	t.Run("available zones by default, sorted", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET /os-availability-zone", http.StatusOK, zones)

		state, diags := readDataSource(t, &availabilityZonesDataSource{dataConnection{f.connection()}}, config)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, stringList("ru-9a", "ru-9b"), state.Names)
		assert.Equal(t, zoneAvailable, state.State.ValueString())
		assert.Equal(t, testRegion, state.ID.ValueString())
	})

	t.Run("unavailable zones", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET /os-availability-zone", http.StatusOK, zones)
		unavailable := config
		unavailable.State = types.StringValue(zoneUnavailable)

		state, diags := readDataSource(t, &availabilityZonesDataSource{dataConnection{f.connection()}}, unavailable)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, stringList("ru-9c"), state.Names)
	})

	t.Run("an unknown state is rejected with the available values", func(t *testing.T) {
		d := &availabilityZonesDataSource{}
		invalid := config
		invalid.State = types.StringValue("down")
		assert.True(t, selectorErrors(t, d, invalid, "state"))
		assert.False(t, selectorErrors(t, d, config, "state"))
		var s datasource.SchemaResponse
		d.Schema(context.Background(), datasource.SchemaRequest{}, &s)
		description := s.Schema.Attributes["state"].GetMarkdownDescription()
		assert.Contains(t, description, "`available` and `unavailable`")
	})

	t.Run("an API failure is an error", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET /os-availability-zone", http.StatusForbidden, "Policy doesn't allow it.")

		_, diags := readDataSource(t, &availabilityZonesDataSource{dataConnection{f.connection()}}, config)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
	})
}
