package compute

import (
	"maps"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	flavorID    = "my-gpu-flavor"
	flavorsPath = "/flavors"
	flavorPath  = flavorsPath + "/" + flavorID
)

// apiFlavor is a flavor as the API shows it. The API lists the zones in no
// particular order, so the fixture lists them out of order.
func apiFlavor(changes map[string]any) map[string]any {
	view := map[string]any{
		"id": flavorID, "name": "custom", "description": nil, "vcpus": 2, "ram": 4096, "disk": 0,
		"OS-FLV-EXT-DATA:ephemeral": 0, "swap": 0, "rxtx_factor": 1.0, "os-flavor-access:is_public": false,
		"extra_specs": map[string]string{"hw:cpu_policy": "dedicated"}, "availability_zones": []string{"ru-9b", "ru-9a"},
	}
	maps.Copy(view, changes)

	return map[string]any{"flavor": view}
}

func flavorPlan() flavorModel {
	return flavorModel{
		ID: types.StringUnknown(), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		FlavorID: types.StringUnknown(), Name: types.StringValue("custom"), Description: types.StringValue(""),
		VCPUs: types.Int64Value(2), RAM: types.Int64Value(4096), Disk: types.Int64Value(0),
		GPU: types.StringNull(), DedicatedCPUs: types.BoolNull(), HighFreq: types.BoolNull(),
		UltraHighFreq: types.BoolNull(), NetworkQoS: types.Int64Null(), AvailabilityZone: types.StringNull(),
		VCPUsVendor: types.StringNull(),
		ExtraSpecs:  types.MapUnknown(types.StringType), AvailabilityZones: types.ListUnknown(types.StringType),
		Swap: types.Int64Unknown(), Ephemeral: types.Int64Unknown(), RxTxFactor: types.Float64Unknown(),
	}
}

func flavorState() flavorModel {
	state := flavorPlan()
	state.ID, state.FlavorID = types.StringValue(flavorID), types.StringValue(flavorID)
	state.ExtraSpecs = types.MapValueMust(types.StringType, map[string]attr.Value{"hw:cpu_policy": types.StringValue("dedicated")})
	state.AvailabilityZones = stringList("ru-9a", "ru-9b")
	state.Swap, state.Ephemeral, state.RxTxFactor = types.Int64Value(0), types.Int64Value(0), types.Float64Value(1)

	return state
}

func TestFlavorCreate(t *testing.T) {
	t.Run("a private flavor with the ID of the cloud", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+flavorsPath, http.StatusOK, apiFlavor(map[string]any{"id": "generated"}))

		state, ok, diags := createResource(t, &flavorResource{f.connection()}, flavorPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, "generated", state.ID.ValueString())
		assert.Equal(t, "generated", state.FlavorID.ValueString())
		assert.Equal(t, flavorState().ExtraSpecs, state.ExtraSpecs)
		assert.Equal(t, flavorState().AvailabilityZones, state.AvailabilityZones)
		assert.Equal(t, types.Float64Value(1), state.RxTxFactor)
		assert.JSONEq(t,
			`{"flavor": {"name": "custom", "vcpus": 2, "ram": 4096, "disk": 0, "os-flavor-access:is_public": false}}`,
			f.lastBody("POST "+flavorsPath))
		assert.Equal(t, []string{"POST " + flavorsPath}, f.calls, "the cloud gives access to the projects of the account itself")
	})

	t.Run("an own ID and line parameters", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+flavorsPath, http.StatusOK, apiFlavor(map[string]any{"availability_zones": []string{"ru-9c", "ru-9b"}}))
		plan := flavorPlan()
		plan.FlavorID = types.StringValue(flavorID)
		plan.GPU = types.StringValue("a100:1")
		plan.HighFreq = types.BoolValue(true)
		plan.DedicatedCPUs = types.BoolValue(false)
		plan.NetworkQoS = types.Int64Value(2)
		plan.AvailabilityZone = types.StringValue("ru-9a")
		plan.VCPUsVendor = types.StringValue("amd")

		state, _, diags := createResource(t, &flavorResource{f.connection()}, plan)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, flavorID, state.ID.ValueString())
		assert.JSONEq(t, `{"flavor": {
			"id": "my-gpu-flavor", "name": "custom", "vcpus": 2, "ram": 4096, "disk": 0,
			"os-flavor-access:is_public": false, "gpu": "a100:1", "highfreq": true, "dedicated_cpus": false,
			"network_qos": 2, "availability_zone": "ru-9a", "vcpus_vendor": "amd"
		}}`, f.lastBody("POST "+flavorsPath))
		// The line parameters come from the configuration, the zones from the answer.
		assert.Equal(t, "a100:1", state.GPU.ValueString())
		assert.True(t, state.HighFreq.ValueBool())
		assert.Equal(t, "ru-9a", state.AvailabilityZone.ValueString())
		assert.Equal(t, stringList("ru-9b", "ru-9c"), state.AvailabilityZones)
	})

	for name, test := range map[string]struct {
		status  int
		message string
	}{
		"a taken ID":           {http.StatusConflict, "Flavor with ID my-gpu-flavor already exists."},
		"an unavailable GPU":   {http.StatusBadRequest, "GPU a100 is not available in the pool."},
		"an unsupported shape": {http.StatusBadRequest, "No product line matches the flavor."},
	} {
		t.Run(name+" leaves no state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("POST "+flavorsPath, test.status, test.message)

			_, ok, diags := createResource(t, &flavorResource{f.connection()}, flavorPlan())
			require.True(t, diags.HasError())
			assert.False(t, ok)
			assert.Contains(t, diags[0].Detail(), test.message)
		})
	}
}

func TestFlavorSchemaRules(t *testing.T) {
	r := &flavorResource{}
	attributes := resourceSchema(r).Attributes
	for _, name := range []string{
		"project_id", "region", "flavor_id", "name", "description", "vcpus", "ram", "disk",
		"gpu", "dedicated_cpus", "highfreq", "ultra_highfreq", "network_qos", "availability_zone", "vcpus_vendor",
	} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
	// A configuration cannot set publicity, extra specs or the read-only sizes.
	assert.NotContains(t, attributes, "is_public")
	for _, name := range []string{"extra_specs", "availability_zones", "swap", "ephemeral", "rx_tx_factor"} {
		attribute := attributes[name]
		assert.True(t, attribute.IsComputed() && !attribute.IsOptional() && !attribute.IsRequired(), name)
	}
	// An omitted description keeps the imported one instead of a default that replaces the flavor.
	description := attributes["description"].(schema.StringAttribute)
	assert.Nil(t, description.Default)
	assert.Contains(t, description.PlanModifiers, stringplanmodifier.UseStateForUnknown())

	valid := flavorPlan()
	valid.ID, valid.FlavorID = types.StringNull(), types.StringValue(flavorID)
	valid.ExtraSpecs, valid.AvailabilityZones = types.MapNull(types.StringType), types.ListNull(types.StringType)
	valid.Swap, valid.Ephemeral, valid.RxTxFactor = types.Int64Null(), types.Int64Null(), types.Float64Null()
	valid.GPU, valid.VCPUsVendor, valid.NetworkQoS = types.StringValue("a100:2"), types.StringValue("intel"), types.Int64Value(1)
	assert.False(t, validateConfig(t, r, valid).HasError())

	for name, change := range map[string]func(*flavorModel){
		"vcpus = 0":                func(m *flavorModel) { m.VCPUs = types.Int64Value(0) },
		"ram = 0":                  func(m *flavorModel) { m.RAM = types.Int64Value(0) },
		"disk = -1":                func(m *flavorModel) { m.Disk = types.Int64Value(-1) },
		"a numeric flavor_id":      func(m *flavorModel) { m.FlavorID = types.StringValue("1012") },
		"a flavor_id with a slash": func(m *flavorModel) { m.FlavorID = types.StringValue("a/b") },
		"gpu without a count":      func(m *flavorModel) { m.GPU = types.StringValue("a100") },
		"gpu with a zero count":    func(m *flavorModel) { m.GPU = types.StringValue("a100:0") },
		"network_qos = 0":          func(m *flavorModel) { m.NetworkQoS = types.Int64Value(0) },
		"an unknown CPU vendor":    func(m *flavorModel) { m.VCPUsVendor = types.StringValue("arm") },
	} {
		config := valid
		change(&config)
		assert.True(t, validateConfig(t, r, config).HasError(), name)
	}

	config := valid
	config.FlavorID = types.StringValue("1012")
	assert.Contains(t, validateConfig(t, r, config)[0].Detail(), "only of digits")
	config = valid
	config.VCPUsVendor = types.StringValue("arm")
	detail := validateConfig(t, r, config)[0].Detail()
	assert.Contains(t, detail, "intel")
	assert.Contains(t, detail, "amd")
}

func TestFlavorRead(t *testing.T) {
	t.Run("refresh keeps the line parameters and has no changes", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+flavorPath, http.StatusOK, apiFlavor(nil))
		prior := flavorState()
		prior.HighFreq = types.BoolValue(true)
		prior.GPU = types.StringValue("a100:1")

		state, ok, diags := readResource(t, &flavorResource{f.connection()}, prior)
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, prior, state)
	})

	t.Run("refresh follows the API", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+flavorPath, http.StatusOK, apiFlavor(map[string]any{
			"name": "renamed", "description": "new", "vcpus": 4, "extra_specs": map[string]string{}, "availability_zones": []string{},
		}))

		state, _, diags := readResource(t, &flavorResource{f.connection()}, flavorState())
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, "renamed", state.Name.ValueString())
		assert.Equal(t, "new", state.Description.ValueString())
		assert.Equal(t, int64(4), state.VCPUs.ValueInt64())
		assert.Empty(t, state.ExtraSpecs.Elements())
		assert.Empty(t, state.AvailabilityZones.Elements())
	})

	t.Run("a missing flavor leaves the state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+flavorPath, http.StatusNotFound, "Flavor my-gpu-flavor could not be found.")
		f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []any{}})

		_, ok, diags := readResource(t, &flavorResource{f.connection()}, flavorState())
		assert.False(t, diags.HasError())
		assert.False(t, ok)
	})

	t.Run("a 404 is not an absence until the list confirms it", func(t *testing.T) {
		for name, list := range map[string]func(*fakeAPI){
			"listed": func(f *fakeAPI) {
				f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []map[string]any{
					listedFlavor(flavorState().ID.ValueString(), "my-gpu-flavor", 1, 1024, 0, false),
				}})
			},
			"failed list": func(f *fakeAPI) { f.fault("GET /flavors/detail", http.StatusInternalServerError, "failure") },
		} {
			f := newFakeAPI(t)
			f.fault("GET "+flavorPath, http.StatusNotFound, "Flavor my-gpu-flavor could not be found.")
			list(f)

			state, ok, diags := readResource(t, &flavorResource{f.connection()}, flavorState())
			require.True(t, diags.HasError(), name)
			require.True(t, ok, name)
			assert.Equal(t, flavorState(), state, name)
		}
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("GET "+flavorPath, status, "failure")

			state, ok, diags := readResource(t, &flavorResource{f.connection()}, flavorState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, flavorState(), state)
		})
	}
}

func TestFlavorDelete(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		fails  bool
	}{
		"deleted":      {http.StatusAccepted, false},
		"already gone": {http.StatusNotFound, false},
		"rejected":     {http.StatusForbidden, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("DELETE "+flavorPath, test.status, "The flavor is protected.")
			f.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []any{}})

			diags := deleteResource(t, &flavorResource{f.connection()}, flavorState())
			assert.Equal(t, test.fails, diags.HasError())
			assert.Equal(t, 1, f.count("DELETE "+flavorPath))
			if test.fails {
				assert.Contains(t, diags[0].Detail(), "The flavor is protected.")
			}
		})
	}
}

func TestFlavorImport(t *testing.T) {
	t.Run("leaves the line parameters empty", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+flavorPath, http.StatusOK, apiFlavor(nil))
		r := &flavorResource{f.connection()}

		state, diags := importResource(t, r, flavorID)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, flavorID, stringAt(t, state, "id"))
		assert.Equal(t, testProject, stringAt(t, state, "project_id"))
		assert.Equal(t, testRegion, stringAt(t, state, "region"))

		read, ok, diags := readResource(t, r, modelOf[flavorModel](t, state))
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, flavorState(), read, "a matching configuration without line parameters has no changes")
		// A line parameter in the configuration differs from the empty state and replaces the flavor.
		assert.True(t, read.GPU.IsNull() && read.HighFreq.IsNull() && read.AvailabilityZone.IsNull())
		assert.True(t, replacesOnChange(t, r, "gpu"))
	})

	t.Run("a missing flavor is an error", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+flavorPath, http.StatusNotFound, "Flavor my-gpu-flavor could not be found.")

		state, diags := importResource(t, &flavorResource{f.connection()}, flavorID)
		require.True(t, diags.HasError())
		assert.Equal(t, "Flavor not found", diags[0].Summary())
		assert.True(t, state.Raw.IsNull())
	})

	t.Run("a missing scope names the value", func(t *testing.T) {
		state, diags := importResource(t, &flavorResource{connection{config: fakeConfig{region: testRegion}}}, flavorID)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "project_id")
		assert.True(t, state.Raw.IsNull())
	})
}

func TestBoolPointer(t *testing.T) {
	assert.Nil(t, boolPointer(types.BoolNull()))
	assert.Nil(t, boolPointer(types.BoolUnknown()))
	assert.False(t, *boolPointer(types.BoolValue(false)))
	assert.True(t, *boolPointer(types.BoolValue(true)))
}
