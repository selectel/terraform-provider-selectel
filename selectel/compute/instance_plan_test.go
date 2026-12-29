package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const (
	imageID    = "33333333-3333-4333-8333-333333333333"
	portID     = "44444444-4444-4444-8444-444444444444"
	networkID  = "55555555-5555-4555-8555-555555555555"
	otherGroup = "66666666-6666-4666-8666-666666666666"
)

var (
	networkObject     = types.ObjectType{AttrTypes: networkTypes}
	blockDeviceObject = types.ObjectType{AttrTypes: blockDeviceTypes}
)

func networks(items ...networkModel) types.List {
	list, d := types.ListValueFrom(context.Background(), networkObject, items)
	if d.HasError() {
		panic(d)
	}

	return list
}

func devices(items ...blockDeviceModel) types.List {
	list, d := types.ListValueFrom(context.Background(), blockDeviceObject, items)
	if d.HasError() {
		panic(d)
	}

	return list
}

func hints(group string) types.Object {
	return types.ObjectValueMust(schedulerHintsTypes, map[string]attr.Value{"group": types.StringValue(group)})
}

// bootVolume is a bootable network volume made from an image.
func bootVolume() blockDeviceModel {
	return blockDeviceModel{
		SourceType: types.StringValue(sourceImage), DestinationType: types.StringValue(destVolume),
		UUID: types.StringValue(imageID), VolumeSize: types.Int64Value(10), BootIndex: types.Int64Value(0),
		DeleteOnTermination: types.BoolValue(false),
	}
}

// instanceConfig is a valid configuration of a server on a port that boots from a network volume.
func instanceConfig() instanceModel {
	return instanceModel{
		ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Name: types.StringValue("web"), FlavorID: types.StringValue("1012"),
		Metadata: types.MapNull(types.StringType), AllMetadata: types.MapNull(types.StringType),
		Tags: types.SetNull(types.StringType), AllTags: types.SetNull(types.StringType),
		Network:        networks(networkModel{Port: types.StringValue(portID)}),
		BlockDevice:    devices(bootVolume()),
		SchedulerHints: types.ObjectNull(schedulerHintsTypes),
		Timeouts: timeouts.Value{Object: types.ObjectNull(map[string]attr.Type{
			"create": types.StringType, "update": types.StringType, "delete": types.StringType,
		})},
	}
}

func TestInstanceValidateConfig(t *testing.T) {
	r := &instanceResource{}
	require.False(t, validateConfig(t, r, instanceConfig()).HasError(), "%v", validateConfig(t, r, instanceConfig()))

	for name, test := range map[string]struct {
		change func(*instanceModel)
		detail string
	}{
		"neither network nor network_mode": {
			func(m *instanceModel) { m.Network = types.ListNull(networkObject) },
			"No attribute specified when one (and only one) of [network,network_mode] is required",
		},
		"both network and network_mode": {
			func(m *instanceModel) { m.NetworkMode = types.StringValue(networkNone) },
			"2 attributes specified when one (and only one) of [network,network_mode] is required",
		},
		"an image with a bootable network volume": {
			func(m *instanceModel) { m.ImageID = types.StringValue(imageID) },
			"To add a data volume to an existing cloud server, use selectel_compute_volume_attach_v2",
		},
		"an image name with a bootable network volume": {
			func(m *instanceModel) { m.ImageName = types.StringValue("Ubuntu 24.04") },
			"set boot_index = -1 on this block device",
		},
		"shelve of a server that boots from an image": {
			func(m *instanceModel) {
				m.ImageID, m.BlockDevice = types.StringValue(imageID), types.ListNull(blockDeviceObject)
				m.PowerState = types.StringValue(powerShelved)
			},
			"available only for a cloud server that boots from a network volume",
		},
		"an availability zone with a host": {
			func(m *instanceModel) { m.AvailabilityZone = types.StringValue("ru-9a:host-1") },
			"pool segment name without a host",
		},
		"the preemptible tag": {
			func(m *instanceModel) {
				m.Tags = types.SetValueMust(types.StringType, []attr.Value{types.StringValue("web"), types.StringValue(preemptibleTag)})
			},
			preemptibleTag,
		},
		"a password version without a password": {
			func(m *instanceModel) { m.AdminPassVersion = types.Int64Value(1) },
			"admin_pass_wo",
		},
		"an unknown power state": {
			func(m *instanceModel) { m.PowerState = types.StringValue("suspended") },
			powerShelved,
		},
		"an unknown network mode": {
			func(m *instanceModel) {
				m.Network, m.NetworkMode = types.ListNull(networkObject), types.StringValue("public")
			},
			networkAuto,
		},
	} {
		t.Run(name, func(t *testing.T) {
			config := instanceConfig()
			test.change(&config)
			diags := validateConfig(t, r, config)
			require.True(t, diags.HasError())
			assert.Contains(t, diags[0].Detail(), test.detail)
		})
	}

	t.Run("a data volume left with the default boot index names its block device", func(t *testing.T) {
		config := instanceConfig()
		extra, data := bootVolume(), bootVolume()
		extra.SourceType, extra.UUID, extra.BootIndex = types.StringValue(sourceBlank), types.StringNull(), types.Int64Value(-1)
		data.SourceType, data.UUID = types.StringValue(sourceBlank), types.StringNull()
		config.ImageID, config.BlockDevice = types.StringValue(imageID), devices(extra, data)
		diags := validateConfig(t, r, config)
		require.True(t, diags.HasError())
		withPath, ok := diags[0].(diag.DiagnosticWithPath)
		require.True(t, ok)
		assert.Equal(t, path.Root("block_device").AtListIndex(1), withPath.Path())
		assert.Contains(t, diags[0].Detail(), "boot_index = -1")
	})

	for name, change := range map[string]func(*instanceModel){
		"network_mode without network": func(m *instanceModel) {
			m.Network, m.NetworkMode = types.ListNull(networkObject), types.StringValue(networkNone)
		},
		"shelve of a server that boots from a network volume": func(m *instanceModel) {
			m.PowerState = types.StringValue(powerShelved)
		},
		"an image to a local disk with an extra network volume": func(m *instanceModel) {
			extra := bootVolume()
			extra.SourceType, extra.UUID, extra.BootIndex = types.StringValue(sourceBlank), types.StringNull(), types.Int64Value(-1)
			m.ImageID, m.BlockDevice = types.StringValue(imageID), devices(extra)
		},
		"a password with its version": func(m *instanceModel) {
			m.AdminPass, m.AdminPassVersion = types.StringValue("secret"), types.Int64Value(1)
		},
		"a password without a version": func(m *instanceModel) { m.AdminPass = types.StringValue("secret") },
	} {
		t.Run(name, func(t *testing.T) {
			config := instanceConfig()
			change(&config)
			diags := validateConfig(t, r, config)
			assert.False(t, diags.HasError(), "%v", diags)
		})
	}

	hint := resourceSchema(r).Attributes["tags"].GetMarkdownDescription()
	assert.Contains(t, hint, "Use the `preemptible` argument")
}

func TestInstanceSchemaRules(t *testing.T) {
	r := &instanceResource{}
	attributes := resourceSchema(r).Attributes
	for _, name := range []string{
		"project_id", "region", "network_mode", "key_pair", "availability_zone", "config_drive", "block_device",
	} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
	for _, name := range []string{"name", "user_data", "metadata", "tags", "preemptible", "power_state", "flavor_id", "image_id"} {
		assert.False(t, replacesOnChange(t, r, name), name)
	}
	// The cloud server has no security groups and no host or scheduler choice of its own.
	for _, name := range []string{"security_groups", "availability_zone_hints", "vendor_options", "force_delete"} {
		assert.NotContains(t, attributes, name)
	}
	assert.Equal(t, []string{"group"}, attributeNames(attributes["scheduler_hints"].(schema.SingleNestedAttribute).Attributes))
	device := attributes["block_device"].(schema.ListNestedAttribute).NestedObject.Attributes
	assert.True(t, device["destination_type"].IsRequired(), "the cloud does not recognize a device without a destination")
	// The API accepts these values and the cloud server fails to build with
	// the ones that KVM does not support, so the plan rejects them first.
	for name, values := range map[string]struct{ supported, unsupported string }{
		"device_type":  {"cdrom", "fs"},
		"disk_bus":     {"virtio", "xen"},
		"guest_format": {"ext4", "ntfs"},
	} {
		at := path.Root("block_device").AtListIndex(0).AtName(name)
		check := func(value string) bool {
			var response validator.StringResponse
			for _, rule := range device[name].(schema.StringAttribute).Validators {
				rule.ValidateString(context.Background(), validator.StringRequest{
					Path: at, PathExpression: at.Expression(), ConfigValue: types.StringValue(value),
				}, &response)
			}

			return !response.Diagnostics.HasError()
		}
		assert.True(t, check(values.supported), name)
		assert.False(t, check(values.unsupported), name)
	}

	password := attributes["admin_pass_wo"].(schema.StringAttribute)
	assert.True(t, password.WriteOnly && password.Sensitive, "the password never reaches the plan or the state")
	assert.True(t, attributes["user_data"].(schema.StringAttribute).Sensitive)

	for _, timeout := range []struct{ name, text string }{
		{"create", "30m"}, {"update", "30m"}, {"delete", "30m"},
	} {
		block := resourceSchema(r).Blocks["timeouts"].(schema.SingleNestedBlock)
		assert.Contains(t, block.Attributes[timeout.name].GetMarkdownDescription(), "`"+timeout.text+"`", timeout.name)
	}
	assert.Equal(t, serverTimeouts.Create, serverTimeouts.Update)
	assert.Equal(t, serverTimeouts.Create, serverTimeouts.Delete)
}

func attributeNames(attributes map[string]schema.Attribute) []string {
	names := make([]string, 0, len(attributes))
	for name := range attributes {
		names = append(names, name)
	}

	return names
}

// instanceState is the state of the server of instanceConfig.
func instanceState() instanceModel {
	state := instanceConfig()
	state.ID = types.StringValue(serverID)
	state.FlavorName = types.StringValue("SL1.1-1024")
	state.ImageID, state.ImageName = types.StringValue(""), types.StringValue("")
	state.AvailabilityZone, state.KeyPair = types.StringValue("ru-9a"), types.StringValue("")
	state.ConfigDrive = types.BoolValue(false)
	state.AllMetadata = types.MapValueMust(types.StringType, map[string]attr.Value{})
	state.AllTags = types.SetValueMust(types.StringType, []attr.Value{})
	state.Preemptible, state.PreemptibleForbiddenUntil = types.BoolValue(false), types.StringValue("")
	state.PowerState = types.StringValue(powerActive)
	state.Network = networks(networkModel{
		UUID: types.StringValue(networkID), Name: types.StringValue("net"), Port: types.StringValue(portID),
		FixedIPv4: types.StringValue("10.0.0.5"), FixedIPv6: types.StringValue(""), MAC: types.StringValue("fa:16:3e:00:00:01"),
		AccessNetwork: types.BoolValue(false),
	})
	state.AccessIPv4, state.AccessIPv6 = types.StringValue("10.0.0.5"), types.StringValue("")
	state.StopBeforeDestroy = types.BoolValue(false)
	state.Created, state.Updated = types.StringValue("2026-11-16T09:00:00Z"), types.StringValue("2026-11-16T09:00:00Z")

	return state
}

func TestInstanceModifyPlan(t *testing.T) {
	f := newServerFake(t)
	r := f.resource()
	plan := func(change func(config, prior *instanceModel)) (instanceModel, []string) {
		t.Helper()
		config, prior := instanceConfig(), instanceState()
		change(&config, &prior)
		// Terraform proposes the prior state with the configured values on top.
		proposed := prior
		proposed.Name, proposed.SchedulerHints, proposed.PowerState = config.Name, config.SchedulerHints, config.PowerState
		if proposed.PowerState.IsNull() {
			proposed.PowerState = types.StringValue(powerActive)
		}
		planned, replaced, diags := planUpdate(t, r, config, proposed, prior)
		require.False(t, diags.HasError(), "%v", diags)

		return planned, replaced
	}

	t.Run("no change keeps the flavor and the image", func(t *testing.T) {
		planned, replaced := plan(func(_, _ *instanceModel) {})
		assert.Empty(t, replaced)
		assert.Equal(t, instanceState().FlavorID, planned.FlavorID)
		assert.Equal(t, instanceState().FlavorName, planned.FlavorName)
		assert.Equal(t, instanceState().ImageID, planned.ImageID)
		assert.Equal(t, instanceState().ImageName, planned.ImageName)
	})

	t.Run("a new flavor ID makes the flavor name unknown and resizes in place", func(t *testing.T) {
		planned, replaced := plan(func(config, _ *instanceModel) { config.FlavorID = types.StringValue("1013") })
		assert.Empty(t, replaced)
		assert.Equal(t, "1013", planned.FlavorID.ValueString())
		assert.True(t, planned.FlavorName.IsUnknown())
	})

	t.Run("a new flavor name makes the flavor ID unknown", func(t *testing.T) {
		planned, _ := plan(func(config, _ *instanceModel) {
			config.FlavorID, config.FlavorName = types.StringNull(), types.StringValue("SL1.2-2048")
		})
		assert.True(t, planned.FlavorID.IsUnknown())
		assert.Equal(t, "SL1.2-2048", planned.FlavorName.ValueString())
	})

	t.Run("a flavor change of a server with a deleted flavor replaces the server", func(t *testing.T) {
		deleted := newServerFake(t)
		deleted.fault("GET /flavors/1012", http.StatusNotFound, "Flavor 1012 could not be found.")
		deleted.answer("GET /flavors/detail", http.StatusOK, map[string]any{"flavors": []map[string]any{
			listedFlavor("1013", "SL1.2-2048", 2, 2048, 0, true),
		}})
		config, prior := instanceConfig(), instanceState()
		config.FlavorID = types.StringValue("1013")
		_, replaced, diags := planUpdate(t, deleted.resource(), config, prior, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, []string{"flavor_id"}, replaced)

		_, replaced = plan(func(config, prior *instanceModel) {
			prior.FlavorID = types.StringValue("")
			config.FlavorID = types.StringValue("1013")
		})
		assert.Equal(t, []string{"flavor_id"}, replaced, "an imported server on a deleted flavor of another name has no flavor ID")
	})

	t.Run("an image for a server that boots from a network volume", func(t *testing.T) {
		// An omitted block_device keeps the bootable network volume of the
		// state, so the image cannot apply: the server would keep booting
		// from the volume.
		config, prior := instanceConfig(), instanceState()
		config.BlockDevice, config.ImageID = types.ListNull(blockDeviceObject), types.StringValue(imageID)
		proposed := prior
		proposed.ImageID = config.ImageID
		_, _, diags := planUpdate(t, r, config, proposed, prior)
		require.True(t, diags.HasError())
		withPath, ok := diags[0].(diag.DiagnosticWithPath)
		require.True(t, ok)
		assert.Equal(t, path.Root("block_device").AtListIndex(0), withPath.Path())
		assert.Contains(t, diags[0].Detail(), "set block_device = []")

		// Without the devices, the server is created anew from the image.
		config.BlockDevice = devices()
		proposed.BlockDevice = config.BlockDevice
		_, replaced, diags := planUpdate(t, r, config, proposed, prior)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Empty(t, replaced, "the replacement comes from the schema rule of block_device")
	})

	t.Run("a network volume for a server that boots from an image", func(t *testing.T) {
		// The configuration drops the image, which the plan keeps from the
		// state until Terraform plans the new cloud server anew.
		for name, power := range map[string]types.String{"active": types.StringNull(), "shelved": types.StringValue(powerShelved)} {
			config, prior := instanceConfig(), instanceState()
			config.PowerState = power
			prior.BlockDevice, prior.ImageID, prior.ImageName = devices(), types.StringValue(imageID), types.StringValue("Ubuntu 24.04")
			proposed := prior
			proposed.BlockDevice = config.BlockDevice
			if !power.IsNull() {
				proposed.PowerState = power
			}
			_, _, diags := planUpdate(t, r, config, proposed, prior)
			assert.False(t, diags.HasError(), "%s: %v", name, diags)
		}
	})

	t.Run("shelving a server that boots from an image", func(t *testing.T) {
		// The configuration omits the image, which the plan keeps from the state.
		config, prior := instanceConfig(), instanceState()
		config.BlockDevice, config.PowerState = types.ListNull(blockDeviceObject), types.StringValue(powerShelved)
		prior.BlockDevice, prior.ImageID, prior.ImageName = devices(), types.StringValue(imageID), types.StringValue("Ubuntu 24.04")
		proposed := prior
		proposed.PowerState = config.PowerState
		_, _, diags := planUpdate(t, r, config, proposed, prior)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "boots from a network volume")
	})

	t.Run("an unchanged flavor is not read", func(t *testing.T) {
		before := f.count("GET /flavors/1012")
		_, replaced := plan(func(_, _ *instanceModel) {})
		assert.Empty(t, replaced)
		assert.Equal(t, before, f.count("GET /flavors/1012"))
	})

	t.Run("a flavor that is listed but not found is an error, not a replacement", func(t *testing.T) {
		hidden := newServerFake(t)
		hidden.fault("GET /flavors/1012", http.StatusNotFound, "Flavor 1012 could not be found.")
		config, prior := instanceConfig(), instanceState()
		config.FlavorID = types.StringValue("1013")
		_, replaced, diags := planUpdate(t, hidden.resource(), config, prior, prior)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "listed but cannot be read")
		assert.Empty(t, replaced)
	})

	t.Run("a failed flavor read is an error", func(t *testing.T) {
		failing := newServerFake(t)
		failing.fault("GET /flavors/1012", http.StatusInternalServerError, "failure")
		config, prior := instanceConfig(), instanceState()
		config.FlavorID = types.StringValue("1013")
		_, _, diags := planUpdate(t, failing.resource(), config, prior, prior)
		assert.True(t, diags.HasError())
	})

	t.Run("placement group", func(t *testing.T) {
		_, replaced := plan(func(config, _ *instanceModel) { config.SchedulerHints = hints(groupID) })
		assert.Equal(t, []string{"scheduler_hints"}, replaced, "joining a group")

		_, replaced = plan(func(config, prior *instanceModel) {
			config.SchedulerHints, prior.SchedulerHints = hints(otherGroup), hints(groupID)
		})
		assert.Equal(t, []string{"scheduler_hints"}, replaced, "changing the group")

		planned, replaced := plan(func(_, prior *instanceModel) { prior.SchedulerHints = hints(groupID) })
		assert.Empty(t, replaced, "leaving the group")
		assert.True(t, planned.SchedulerHints.IsNull())

		_, replaced = plan(func(config, prior *instanceModel) {
			config.SchedulerHints, prior.SchedulerHints = hints(groupID), hints(groupID)
		})
		assert.Empty(t, replaced, "the same group")
	})

	t.Run("observed power states that are not settable are kept with a warning", func(t *testing.T) {
		for _, observed := range []string{"error", "migrating"} {
			config, prior := instanceConfig(), instanceState()
			prior.PowerState = types.StringValue(observed)
			proposed := prior
			proposed.PowerState = types.StringValue(powerActive)
			planned, _, diags := planUpdate(t, r, config, proposed, prior)
			require.False(t, diags.HasError(), "%v", diags)
			assert.Equal(t, observed, planned.PowerState.ValueString())
			require.Len(t, diags.Warnings(), 1, observed)
			assert.Contains(t, diags.Warnings()[0].Detail(), `power_state = "active" is applied after the cloud server leaves this state`)
		}
		planned, _ := plan(func(_, prior *instanceModel) { prior.PowerState = types.StringValue(powerShutoff) })
		assert.Equal(t, powerActive, planned.PowerState.ValueString(), "a stopped server is started")
	})
}

func TestPlanPair(t *testing.T) {
	null, unknown := types.StringNull(), types.StringUnknown()
	value := types.StringValue
	for name, test := range map[string]struct {
		configID, configName, priorID, priorName, wantID, wantName types.String
	}{
		"neither set keeps the state": {null, null, value("1"), value("a"), value("1"), value("a")},
		"same name keeps the ID":      {null, value("a"), value("1"), value("a"), value("1"), value("a")},
		"new name":                    {null, value("b"), value("1"), value("a"), unknown, value("b")},
		"same ID keeps the name":      {value("1"), null, value("1"), value("a"), value("1"), value("a")},
		"new ID":                      {value("2"), null, value("1"), value("a"), value("2"), unknown},
		"both set":                    {value("2"), value("b"), value("1"), value("a"), value("2"), value("b")},
	} {
		id, pairName := planPair(test.configID, test.configName, test.priorID, test.priorName)
		assert.Equal(t, test.wantID, id, name)
		assert.Equal(t, test.wantName, pairName, name)
	}
}

func TestInstanceZoneReplacement(t *testing.T) {
	attribute := resourceSchema(&instanceResource{}).Attributes["availability_zone"].(schema.StringAttribute)
	replaces := func(prior string) bool {
		exists := tftypes.NewValue(tftypes.Object{}, map[string]tftypes.Value{})
		req := planmodifier.StringRequest{
			State:       tfsdk.State{Raw: exists},
			Plan:        tfsdk.Plan{Raw: exists},
			StateValue:  types.StringValue(prior),
			PlanValue:   types.StringValue("ru-9a"),
			ConfigValue: types.StringValue("ru-9a"),
		}
		resp := planmodifier.StringResponse{PlanValue: req.PlanValue}
		for _, modifier := range attribute.PlanModifiers {
			modifier.PlanModifyString(context.Background(), req, &resp)
		}

		return resp.RequiresReplace
	}
	assert.True(t, replaces("ru-9b"), "another pool segment replaces the cloud server")
	assert.False(t, replaces(""), "an imported shelved and offloaded server reports no pool segment")
}

func TestInstanceSchemaIsDocumented(t *testing.T) {
	assert.Empty(t, schemadoc.Lint(resourceSchema(&instanceResource{})))
}
