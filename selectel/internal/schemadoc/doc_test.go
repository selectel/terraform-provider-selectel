package schemadoc_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	dsschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/defaults"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

func TestStringContract(t *testing.T) {
	ctx := context.Background()
	docs := schemadoc.Resource{Name: "network volume"}
	attribute := docs.String(schema.StringAttribute{
		Optional: true, Computed: true, Sensitive: true,
		Default:    schemadoc.StaticString("ab"),
		Validators: []validator.String{schemadoc.LengthAtLeast(1), schemadoc.LengthAtMost(4)},
		PlanModifiers: []planmodifier.String{
			schemadoc.RequiresReplace(), stringplanmodifier.UseStateForUnknown(),
		},
	}, schemadoc.Field{
		Definition: "Name of the network volume.",
		Behavior:   "Surrounding whitespace is rejected.",
		Concept:    schemadoc.Link{Title: "names", URL: "https://example.com/names"},
	})
	assert.Equal(t, "Name of the network volume. "+
		"The minimum length is one character. The maximum length is 4 characters. "+
		"Surrounding whitespace is rejected. The default value is `ab`. "+
		"Learn more about [names](https://example.com/names). Changing this creates a new network volume.",
		attribute.MarkdownDescription)
	assert.True(t, attribute.Optional && attribute.Computed && attribute.Sensitive)
	for _, tc := range []struct {
		value string
		valid bool
	}{{"", false}, {"abcd", true}, {"abcde", false}, {"яяяя", true}, {"яяяяя", false}} {
		var response validator.StringResponse
		for _, v := range attribute.Validators {
			v.ValidateString(ctx, validator.StringRequest{ConfigValue: types.StringValue(tc.value)}, &response)
		}
		assert.Equal(t, tc.valid, !response.Diagnostics.HasError(), "value %q", tc.value)
	}
	var defaultResponse defaults.StringResponse
	attribute.Default.DefaultString(ctx, defaults.StringRequest{}, &defaultResponse)
	require.False(t, defaultResponse.Diagnostics.HasError())
	assert.Equal(t, types.StringValue("ab"), defaultResponse.PlanValue)

	// A documented replacement must still replace on change and preserve a no-op plan.
	raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
	for _, value := range []string{"before", "after"} {
		var response planmodifier.StringResponse
		attribute.PlanModifiers[0].PlanModifyString(ctx, planmodifier.StringRequest{
			State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw},
			StateValue: types.StringValue("before"), PlanValue: types.StringValue(value),
		}, &response)
		require.False(t, response.Diagnostics.HasError())
		assert.Equal(t, value != "before", response.RequiresReplace)
	}
}

func TestRangeAndDefaultFollowDeclarations(t *testing.T) {
	ctx := context.Background()
	docs := schemadoc.Resource{Name: "network volume"}
	for _, max := range []int64{10, 20} {
		attribute := docs.Int64(schema.Int64Attribute{
			Optional: true, Computed: true,
			Validators: []validator.Int64{schemadoc.Between(1, max)},
		}, schemadoc.Field{Definition: "Size in GiB."})
		assert.Contains(t, attribute.MarkdownDescription, "The available range is from `1` to `"+types.Int64Value(max).String()+"`.")
		for _, value := range []int64{0, 1, max, max + 1} {
			var response validator.Int64Response
			attribute.Validators[0].ValidateInt64(ctx, validator.Int64Request{ConfigValue: types.Int64Value(value)}, &response)
			assert.Equal(t, value >= 1 && value <= max, !response.Diagnostics.HasError())
		}
	}
	for _, value := range []bool{false, true} {
		attribute := docs.Bool(schema.BoolAttribute{
			Optional: true, Computed: true, Default: schemadoc.StaticBool(value),
		}, schemadoc.Field{Definition: "Enables online resizing."})
		assert.Contains(t, attribute.MarkdownDescription, "The default value is `"+types.BoolValue(value).String()+"`.")
		var response defaults.BoolResponse
		attribute.Default.DefaultBool(ctx, defaults.BoolRequest{}, &response)
		require.False(t, response.Diagnostics.HasError())
		assert.Equal(t, types.BoolValue(value), response.PlanValue)
		assert.False(t, strings.Contains(attribute.MarkdownDescription, "Changing this"))
	}
}

func TestCollectionsAndInt64Rules(t *testing.T) {
	ctx := context.Background()
	docs := schemadoc.Resource{Name: "image"}
	tags := docs.Set(schema.SetAttribute{
		Optional: true, ElementType: types.StringType,
		Validators: []validator.Set{schemadoc.DescribeSet(setvalidator.SizeAtMost(2), "The maximum number of tags is `2`.")},
	}, schemadoc.Field{Definition: "Set of image tags."})
	assert.Equal(t, "Set of image tags. The maximum number of tags is `2`.", tags.MarkdownDescription)
	properties := docs.Map(schema.MapAttribute{
		Optional: true, ElementType: types.StringType,
		Validators: []validator.Map{schemadoc.DescribeMap(mapvalidator.SizeAtMost(1), "The maximum number of properties is `1`.")},
	}, schemadoc.Field{Definition: "Image properties."})
	assert.Equal(t, "Image properties. The maximum number of properties is `1`.", properties.MarkdownDescription)
	ids := schemadoc.DataSource{Name: "image"}.List(dsschema.ListAttribute{
		Computed: true, ElementType: types.StringType,
	}, schemadoc.Field{Definition: "List of image IDs."})
	assert.Equal(t, "List of image IDs.", ids.MarkdownDescription)

	// A described validator keeps the behavior of the wrapped one.
	three := []attr.Value{types.StringValue("a"), types.StringValue("b"), types.StringValue("c")}
	var setResponse validator.SetResponse
	tags.Validators[0].ValidateSet(ctx, validator.SetRequest{
		ConfigValue: types.SetValueMust(types.StringType, three),
	}, &setResponse)
	assert.True(t, setResponse.Diagnostics.HasError())

	minRAM := docs.Int64(schema.Int64Attribute{
		Optional: true, Computed: true,
		Default:    schemadoc.StaticInt64(0),
		Validators: []validator.Int64{schemadoc.AtLeast(0)},
	}, schemadoc.Field{Definition: "Minimum RAM in MB."})
	assert.Equal(t, "Minimum RAM in MB. The minimum value is `0`. The default value is `0`.", minRAM.MarkdownDescription)
	for _, value := range []int64{-1, 0} {
		var response validator.Int64Response
		minRAM.Validators[0].ValidateInt64(ctx, validator.Int64Request{ConfigValue: types.Int64Value(value)}, &response)
		assert.Equal(t, value >= 0, !response.Diagnostics.HasError())
	}
	var defaultResponse defaults.Int64Response
	minRAM.Default.DefaultInt64(ctx, defaults.Int64Request{}, &defaultResponse)
	assert.Equal(t, types.Int64Value(0), defaultResponse.PlanValue)
}

func TestConditionalReplacement(t *testing.T) {
	ctx := context.Background()
	attribute := schemadoc.Resource{Name: "image"}.String(schema.StringAttribute{
		Optional: true,
		PlanModifiers: []planmodifier.String{schemadoc.RequiresReplaceIf(
			func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
				resp.RequiresReplace = !req.StateValue.IsNull()
			},
			"Setting the URL on an imported image does not replace it.",
		)},
	}, schemadoc.Field{
		Definition: "URL of the image file.",
		Behavior:   "The API downloads the file.",
		Source:     schemadoc.FromResource("selectel_vpc_project_v2", "URL"),
	})
	// The exception follows the behavior, and the replacement sentence stays last.
	assert.Equal(t, "URL of the image file. The API downloads the file. "+
		"Setting the URL on an imported image does not replace it. "+
		schemadoc.FromResource("selectel_vpc_project_v2", "URL")+" Changing this creates a new image.",
		attribute.MarkdownDescription)
	raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
	for _, prior := range []types.String{types.StringNull(), types.StringValue("https://a")} {
		var response planmodifier.StringResponse
		attribute.PlanModifiers[0].PlanModifyString(ctx, planmodifier.StringRequest{
			State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw},
			StateValue: prior, PlanValue: types.StringValue("https://b"),
		}, &response)
		assert.Equal(t, !prior.IsNull(), response.RequiresReplace)
	}
}

func TestBoolRequiresReplace(t *testing.T) {
	attribute := schemadoc.Resource{Name: "cluster"}.Bool(schema.BoolAttribute{
		Optional:      true,
		PlanModifiers: []planmodifier.Bool{schemadoc.BoolRequiresReplace()},
	}, schemadoc.Field{Definition: "Whether the kube-API endpoint has only a private address."})
	assert.Equal(t, "Whether the kube-API endpoint has only a private address. Changing this creates a new cluster.",
		attribute.MarkdownDescription)

	raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
	for _, value := range []bool{false, true} {
		var response planmodifier.BoolResponse
		attribute.PlanModifiers[0].PlanModifyBool(context.Background(), planmodifier.BoolRequest{
			State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw},
			StateValue: types.BoolValue(false), PlanValue: types.BoolValue(value),
		}, &response)
		require.False(t, response.Diagnostics.HasError())
		assert.Equal(t, value, response.RequiresReplace)
	}
}

func TestInt64RequiresReplace(t *testing.T) {
	attribute := schemadoc.Resource{Name: "node group"}.Int64(schema.Int64Attribute{
		Optional:      true,
		PlanModifiers: []planmodifier.Int64{schemadoc.RequiresReplaceInt64()},
	}, schemadoc.Field{Definition: "Number of vCPUs of each node."})
	assert.Equal(t, "Number of vCPUs of each node. Changing this creates a new node group.", attribute.MarkdownDescription)

	raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{}}, map[string]tftypes.Value{})
	for _, value := range []int64{2, 4} {
		var response planmodifier.Int64Response
		attribute.PlanModifiers[0].PlanModifyInt64(context.Background(), planmodifier.Int64Request{
			State: tfsdk.State{Raw: raw}, Plan: tfsdk.Plan{Raw: raw},
			StateValue: types.Int64Value(2), PlanValue: types.Int64Value(value),
		}, &response)
		require.False(t, response.Diagnostics.HasError())
		assert.Equal(t, value != 2, response.RequiresReplace)
	}
}

func TestExactlyOneOfThree(t *testing.T) {
	name := schemadoc.Resource{Name: "image"}.String(schema.StringAttribute{
		Optional:   true,
		Validators: []validator.String{schemadoc.ExactlyOneOf("a", "b", "c")},
	}, schemadoc.Field{Definition: "Source."})
	assert.Equal(t, "Source. Specify exactly one of `a`, `b`, and `c`.", name.MarkdownDescription)
}

func TestNestedExactlyOneOf(t *testing.T) {
	docs := schemadoc.Resource{Name: "node group"}
	flavor := docs.String(schema.StringAttribute{
		Optional:   true,
		Validators: []validator.String{schemadoc.ExactlyOneOf("config.flavor_id", "config.cpus")},
	}, schemadoc.Field{Definition: "Flavor of the nodes."})
	assert.Equal(t, "Flavor of the nodes. Specify either `config.flavor_id` or `config.cpus`, but not both.", flavor.MarkdownDescription)

	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"config": schema.SingleNestedAttribute{Optional: true, Attributes: map[string]schema.Attribute{
			"flavor_id": flavor,
			"cpus":      schema.Int64Attribute{Optional: true},
		}},
	}}
	configType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"flavor_id": tftypes.String, "cpus": tftypes.Number}}
	for _, cpus := range []*int64{nil, new(int64(2))} {
		var cpusValue tftypes.Value
		if cpus == nil {
			cpusValue = tftypes.NewValue(tftypes.Number, nil)
		} else {
			cpusValue = tftypes.NewValue(tftypes.Number, *cpus)
		}
		raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{"config": configType}}, map[string]tftypes.Value{
			"config": tftypes.NewValue(configType, map[string]tftypes.Value{
				"flavor_id": tftypes.NewValue(tftypes.String, "flavor-1"), "cpus": cpusValue,
			}),
		})
		var response validator.StringResponse
		flavor.Validators[0].ValidateString(context.Background(), validator.StringRequest{
			Path: path.Root("config").AtName("flavor_id"), PathExpression: path.MatchRoot("config").AtName("flavor_id"),
			ConfigValue: types.StringValue("flavor-1"), Config: tfsdk.Config{Schema: s, Raw: raw},
		}, &response)
		assert.Equal(t, cpus != nil, response.Diagnostics.HasError(), "%v", response.Diagnostics)
	}
}

func TestObjectExactlyOneOf(t *testing.T) {
	docs := schemadoc.Resource{Name: "node group"}
	choice := schemadoc.ExactlyOneOf("cloud", "dedicated")
	block := func(definition string) schema.SingleNestedAttribute {
		return docs.Object(schema.SingleNestedAttribute{
			Optional:   true,
			Validators: []validator.Object{choice},
			Attributes: map[string]schema.Attribute{"size": schema.Int64Attribute{Optional: true}},
		}, schemadoc.Field{Definition: definition})
	}
	cloud := block("Configuration of the cloud servers.")
	assert.Equal(t, "Configuration of the cloud servers. Specify either `cloud` or `dedicated`, but not both.", cloud.MarkdownDescription)

	s := schema.Schema{Attributes: map[string]schema.Attribute{"cloud": cloud, "dedicated": block("Configuration of the dedicated servers.")}}
	blockType := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"size": tftypes.Number}}
	objectType := types.ObjectType{AttrTypes: map[string]attr.Type{"size": types.Int64Type}}
	set := tftypes.NewValue(blockType, map[string]tftypes.Value{"size": tftypes.NewValue(tftypes.Number, 1)})
	unset := tftypes.NewValue(blockType, nil)
	for _, tt := range []struct {
		name      string
		cloud     tftypes.Value
		dedicated tftypes.Value
		wantErr   bool
	}{
		{name: "one block is accepted", cloud: set, dedicated: unset},
		{name: "both blocks are rejected", cloud: set, dedicated: set, wantErr: true},
		{name: "neither block is rejected", cloud: unset, dedicated: unset, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{"cloud": blockType, "dedicated": blockType}},
				map[string]tftypes.Value{"cloud": tt.cloud, "dedicated": tt.dedicated})
			value := types.ObjectNull(objectType.AttrTypes)
			if !tt.cloud.IsNull() {
				value = types.ObjectValueMust(objectType.AttrTypes, map[string]attr.Value{"size": types.Int64Value(1)})
			}
			var response validator.ObjectResponse
			cloud.Validators[0].ValidateObject(context.Background(), validator.ObjectRequest{
				Path: path.Root("cloud"), PathExpression: path.MatchRoot("cloud"), ConfigValue: value, Config: tfsdk.Config{Schema: s, Raw: raw},
			}, &response)
			assert.Equal(t, tt.wantErr, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		})
	}
}

func TestListExactlyOneOf(t *testing.T) {
	choice := schemadoc.ExactlyOneOf("network", "network_mode")
	network := schemadoc.Resource{Name: "cloud server"}.List(schema.ListAttribute{
		Optional: true, ElementType: types.StringType, Validators: []validator.List{choice},
	}, schemadoc.Field{Definition: "Networks."})
	assert.Equal(t, "Networks. Specify either `network` or `network_mode`, but not both.", network.MarkdownDescription)

	s := schema.Schema{Attributes: map[string]schema.Attribute{"network": network, "network_mode": schema.StringAttribute{Optional: true}}}
	listType := tftypes.List{ElementType: tftypes.String}
	for name, tt := range map[string]struct {
		network types.List
		mode    any
		wantErr bool
	}{
		"only the list is accepted":            {network: types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net")})},
		"both are rejected":                    {network: types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net")}), mode: "auto", wantErr: true},
		"neither is rejected":                  {network: types.ListNull(types.StringType), wantErr: true},
		"an unknown value delays the decision": {network: types.ListValueMust(types.StringType, []attr.Value{types.StringValue("net")}), mode: tftypes.UnknownValue},
	} {
		t.Run(name, func(t *testing.T) {
			list, err := tt.network.ToTerraformValue(context.Background())
			require.NoError(t, err)
			raw := tftypes.NewValue(tftypes.Object{AttributeTypes: map[string]tftypes.Type{"network": listType, "network_mode": tftypes.String}},
				map[string]tftypes.Value{"network": list, "network_mode": tftypes.NewValue(tftypes.String, tt.mode)})
			var response validator.ListResponse
			network.Validators[0].ValidateList(context.Background(), validator.ListRequest{
				Path: path.Root("network"), PathExpression: path.MatchRoot("network"), ConfigValue: tt.network, Config: tfsdk.Config{Schema: s, Raw: raw},
			}, &response)
			assert.Equal(t, tt.wantErr, response.Diagnostics.HasError(), "%v", response.Diagnostics)
		})
	}
}

func TestMostRecent(t *testing.T) {
	attribute := schemadoc.DataSource{Name: "snapshot"}.MostRecent()
	assert.True(t, attribute.Optional)
	assert.False(t, attribute.Computed)
	assert.Equal(t, "Specifies if the most recently created matching snapshot is selected. If omitted or `false`, multiple matches cause an error. "+
		"If multiple snapshots share the most recent timestamp, the snapshot with the lexicographically smallest UUID is selected.", attribute.MarkdownDescription)
}

func TestEnumInDataSource(t *testing.T) {
	// Adding a format changes both the accepted configuration and its documentation.
	for _, formats := range [][]string{{"raw"}, {"raw", "qcow2"}, {"raw", "qcow2", "vmdk"}} {
		attribute := schemadoc.DataSource{Name: "image"}.String(dsschema.StringAttribute{
			Optional: true, Validators: []validator.String{schemadoc.OneOf(formats...)},
		}, schemadoc.Field{Definition: "Image format."})
		if len(formats) == 1 {
			assert.Contains(t, attribute.MarkdownDescription, "The only available value is `raw`.")
		}
		if len(formats) == 3 {
			assert.Contains(t, attribute.MarkdownDescription, "`raw`, `qcow2`, and `vmdk`.")
		}
		var response validator.StringResponse
		attribute.Validators[0].ValidateString(context.Background(), validator.StringRequest{
			ConfigValue: types.StringValue("qcow2"),
		}, &response)
		assert.Equal(t, len(formats) >= 2, !response.Diagnostics.HasError())
		assert.Equal(t, len(formats) >= 2, strings.Contains(attribute.MarkdownDescription, "`qcow2`"))
	}
}

func TestSourceLinks(t *testing.T) {
	assert.Equal(t, "You can retrieve the ID with the [selectel_compute_volume_v3]"+
		"(https://registry.terraform.io/providers/selectel/selectel/latest/docs/data-sources/compute_volume_v3) data source.",
		schemadoc.FromDataSource("selectel_compute_volume_v3", "ID"))
	assert.Equal(t, "You can retrieve the ID from the [selectel_vpc_project_v2]"+
		"(https://registry.terraform.io/providers/selectel/selectel/latest/docs/resources/vpc_project_v2) resource.",
		schemadoc.FromResource("selectel_vpc_project_v2", "ID"))
}

func TestTimeoutsDocumentDefaults(t *testing.T) {
	block := schemadoc.Resource{Name: "network volume"}.Timeouts(context.Background(), schemadoc.Timeouts{
		Create: 10 * time.Minute, Delete: 90 * time.Minute,
	}).(schema.SingleNestedBlock)
	assert.ElementsMatch(t, []string{"create", "delete"}, slices.Collect(maps.Keys(block.Attributes)))
	assert.Contains(t, block.Attributes["create"].GetMarkdownDescription(), "If omitted, the timeout is `10m`.")
	assert.Contains(t, block.Attributes["delete"].GetMarkdownDescription(), "If omitted, the timeout is `1h30m`.")
	assert.Empty(t, schemadoc.Lint(schema.Schema{Blocks: map[string]schema.Block{"timeouts": block}}))
}

func TestComputedAndTimestamps(t *testing.T) {
	resource := schemadoc.Resource{Name: "cloud server"}
	dataSource := schemadoc.DataSource{Name: "cloud server"}

	// Only a value that stays until replacement keeps the state in the plan.
	changing := resource.Computed("Address.")
	assert.True(t, changing.Computed && !changing.Optional)
	assert.Empty(t, changing.PlanModifiers)
	assert.Equal(t, "Address.", changing.MarkdownDescription)
	stable := resource.ComputedStable("MAC address.")
	assert.Len(t, stable.PlanModifiers, 1)
	assert.Equal(t, "MAC address.", stable.MarkdownDescription)
	found := dataSource.Computed("Address.")
	assert.True(t, found.Computed && !found.Optional)

	created := "Time when the cloud server was created in the RFC 3339 format."
	updated := "Time when the cloud server was last updated in the RFC 3339 format."
	assert.Equal(t, created, resource.Created().MarkdownDescription)
	assert.Len(t, resource.Created().PlanModifiers, 1)
	assert.Equal(t, updated, resource.Updated().MarkdownDescription)
	assert.Empty(t, resource.Updated().PlanModifiers)
	assert.Equal(t, created, dataSource.Created().MarkdownDescription)
	assert.Equal(t, updated, dataSource.Updated().MarkdownDescription)
}

func TestFilter(t *testing.T) {
	docs := schemadoc.DataSource{Name: "network volume"}
	attribute := docs.Filter("status", schemadoc.Field{
		Definition: "Exact status to search for.",
		Behavior:   "Use a lowercase value.",
		Source:     "Source.",
	}, schemadoc.LengthAtLeast(1))
	assert.True(t, attribute.Optional && attribute.Computed)
	assert.Len(t, attribute.Validators, 1)
	assert.Equal(t, "Exact status to search for. The minimum length is one character. Use a lowercase value. "+
		"If omitted, the data source returns the status of the selected network volume. Source.",
		attribute.MarkdownDescription)
	assert.Empty(t, schemadoc.Lint(dsschema.Schema{Attributes: map[string]dsschema.Attribute{"status": attribute}}))

	bare := docs.Filter("name", schemadoc.Field{Definition: "Exact name."})
	assert.Nil(t, bare.Validators)
	assert.Equal(t, "Exact name. If omitted, the data source returns the name of the selected network volume.",
		bare.MarkdownDescription)
}

func TestLint(t *testing.T) {
	docs := schemadoc.Resource{Name: "network volume"}
	documented := docs.String(schema.StringAttribute{
		Required:   true,
		Validators: []validator.String{schemadoc.LengthAtMost(255)},
		PlanModifiers: []planmodifier.String{
			schemadoc.RequiresReplace(),
			stringplanmodifier.UseStateForUnknown(),
			stringplanmodifier.UseNonNullStateForUnknown(),
		},
	}, schemadoc.Field{Definition: "Name."})
	stale := documented
	stale.Validators = []validator.String{schemadoc.LengthAtMost(128)}
	plain := schema.StringAttribute{
		Optional: true, Description: "Name.",
		Validators: []validator.String{schemadoc.OneOf("a")},
	}
	undocumented := docs.String(schema.StringAttribute{
		Optional: true, Validators: []validator.String{stringvalidator.LengthAtMost(1)},
	}, schemadoc.Field{Definition: "Name."})
	withoutException := schema.StringAttribute{
		Optional: true, Description: "URL. Changing this creates a new network volume.",
		PlanModifiers: []planmodifier.String{schemadoc.RequiresReplaceIf(
			func(context.Context, planmodifier.StringRequest, *stringplanmodifier.RequiresReplaceIfFuncResponse) {},
			"Setting the URL does not replace the network volume.",
		)},
	}
	nested := schema.SetNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{
		Attributes: map[string]schema.Attribute{"inner": undocumented},
	}}

	assert.Equal(t, []string{
		"nested.inner: stringvalidator.lengthAtMostValidator has no documentation facts; use a schemadoc rule or DescribeString",
		"plain: description lacks \"The only available value is `a`.\"",
		"stale: description lacks \"The maximum length is 128 characters.\"",
		"undocumented: stringvalidator.lengthAtMostValidator has no documentation facts; use a schemadoc rule or DescribeString",
		"withoutException: description lacks \"Setting the URL does not replace the network volume.\"",
	}, schemadoc.Lint(schema.Schema{Attributes: map[string]schema.Attribute{
		"documented": documented, "stale": stale, "plain": plain, "undocumented": undocumented, "nested": nested,
		"withoutException": withoutException,
	}}))
}

func TestLintSkipsSchemaWithoutSchemadoc(t *testing.T) {
	assert.Empty(t, schemadoc.Lint(schema.Schema{Attributes: map[string]schema.Attribute{
		"name": schema.StringAttribute{
			Required: true, Description: "Name.",
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
	}}))
}

func TestReplacementOfEveryAttributeKind(t *testing.T) {
	docs := schemadoc.Resource{Name: "server group"}
	const replacement = "Changing this creates a new server group."
	field := schemadoc.Field{Definition: "Value."}
	for kind, description := range map[string]string{
		"int64": docs.Int64(schema.Int64Attribute{
			PlanModifiers: []planmodifier.Int64{schemadoc.RequiresReplaceInt64()},
		}, field).MarkdownDescription,
		"bool": docs.Bool(schema.BoolAttribute{
			PlanModifiers: []planmodifier.Bool{schemadoc.BoolRequiresReplace()},
		}, field).MarkdownDescription,
		"list": docs.List(schema.ListAttribute{
			ElementType:   types.StringType,
			PlanModifiers: []planmodifier.List{schemadoc.RequiresReplaceList()},
		}, field).MarkdownDescription,
		"set": docs.Set(schema.SetAttribute{
			ElementType:   types.StringType,
			PlanModifiers: []planmodifier.Set{schemadoc.RequiresReplaceSet()},
		}, field).MarkdownDescription,
		"map": docs.Map(schema.MapAttribute{
			ElementType:   types.StringType,
			PlanModifiers: []planmodifier.Map{schemadoc.RequiresReplaceMap()},
		}, field).MarkdownDescription,
		"object": docs.Object(schema.SingleNestedAttribute{
			PlanModifiers: []planmodifier.Object{schemadoc.RequiresReplaceObject()},
		}, field).MarkdownDescription,
	} {
		assert.Equal(t, "Value. "+replacement, description, kind)
	}
}

func TestListRuleIsDocumentedAndLinted(t *testing.T) {
	docs := schemadoc.Resource{Name: "server group"}
	rule := schemadoc.DescribeList(listvalidator.SizeBetween(1, 1), "The list has exactly one item.")
	attribute := docs.List(schema.ListAttribute{
		Required: true, ElementType: types.StringType, Validators: []validator.List{rule},
	}, schemadoc.Field{Definition: "Policies."})
	assert.Equal(t, "Policies. The list has exactly one item.", attribute.MarkdownDescription)
	assert.Empty(t, schemadoc.Lint(schema.Schema{Attributes: map[string]schema.Attribute{"policies": attribute}}))

	attribute.MarkdownDescription = "Policies."
	assert.NotEmpty(t, schemadoc.Lint(schema.Schema{Attributes: map[string]schema.Attribute{"policies": attribute}}))
}

func TestIPAddressAcceptsTheStoredForm(t *testing.T) {
	check := func(rule validator.String, value string) bool {
		var resp validator.StringResponse
		rule.ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue(value)}, &resp)

		return !resp.Diagnostics.HasError()
	}
	for value, valid := range map[string]bool{
		"10.0.0.5": true, "2001:db8::5": true,
		"2001:DB8::5": false, "2001:db8:0:0::5": false, "010.0.0.5": false, "fe80::1%eth0": false, "": false, "host": false,
	} {
		assert.Equal(t, valid, check(schemadoc.IPAddress(), value), value)
	}
	assert.True(t, check(schemadoc.IPv4Address(), "10.0.0.5"))
	assert.False(t, check(schemadoc.IPv4Address(), "2001:db8::5"))
}

func TestProjectIDOf(t *testing.T) {
	docs := schemadoc.Resource{Name: "image access"}
	common := docs.ProjectID()
	owner := docs.ProjectIDOf("project that owns the image")

	assert.True(t, strings.HasPrefix(common.MarkdownDescription, "Unique identifier of the associated project, for example, "))
	assert.True(t, strings.HasPrefix(owner.MarkdownDescription, "Unique identifier of the project that owns the image, for example, "))
	assert.Equal(t,
		strings.TrimPrefix(common.MarkdownDescription, "Unique identifier of the associated project"),
		strings.TrimPrefix(owner.MarkdownDescription, "Unique identifier of the project that owns the image"),
		"only the role of the project differs")
	assert.Equal(t, common.Required, owner.Required)
	assert.Equal(t, common.Validators, owner.Validators)
	assert.Len(t, owner.PlanModifiers, len(common.PlanModifiers))
}
