package compute

import (
	"context"
	"math"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	groupID    = "11111111-1111-4111-8111-111111111111"
	serverID   = "22222222-2222-4222-8222-222222222222"
	groupsPath = "/os-server-groups"
	groupPath  = groupsPath + "/" + groupID
)

func apiGroup(policy string, limit int, members ...string) map[string]any {
	rules := map[string]any{}
	if limit > 0 {
		rules["max_server_per_host"] = limit
	}
	if members == nil {
		members = []string{}
	}

	return map[string]any{"server_group": map[string]any{
		"id": groupID, "name": "web", "policy": policy, "rules": rules, "members": members,
		"project_id": testProject, "user_id": "user",
	}}
}

func groupRules(limit types.Int64) types.Object {
	return types.ObjectValueMust(serverGroupRulesTypes, map[string]attr.Value{"max_server_per_host": limit})
}

func groupPlan(policy string, rules types.Object) serverGroupModel {
	return serverGroupModel{
		ID: types.StringUnknown(), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Name: types.StringValue("web"), Policies: stringList(policy), Rules: rules,
		Members: types.ListUnknown(types.StringType),
	}
}

func groupState() serverGroupModel {
	state := groupPlan(policyAntiAffinity, groupRules(types.Int64Null()))
	state.ID = types.StringValue(groupID)
	state.Members = stringList()

	return state
}

func groupResource(f *fakeAPI) *serverGroupResource { return &serverGroupResource{f.connection()} }

func TestServerGroupCreate(t *testing.T) {
	t.Run("anti-affinity without rules", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+groupsPath, http.StatusOK, apiGroup(policyAntiAffinity, 0))

		state, ok, diags := createResource(t, groupResource(f), groupPlan(policyAntiAffinity, types.ObjectUnknown(serverGroupRulesTypes)))
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, groupID, state.ID.ValueString())
		assert.Equal(t, stringList(policyAntiAffinity), state.Policies)
		assert.Equal(t, groupRules(types.Int64Null()), state.Rules, "the rules stay a known object")
		assert.Equal(t, stringList(), state.Members)
		assert.JSONEq(t, `{"server_group": {"name": "web", "policy": "anti-affinity"}}`, f.lastBody("POST "+groupsPath))
	})

	t.Run("anti-affinity with a rule", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+groupsPath, http.StatusOK, apiGroup(policyAntiAffinity, 2))

		state, _, diags := createResource(t, groupResource(f), groupPlan(policyAntiAffinity, groupRules(types.Int64Value(2))))
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, groupRules(types.Int64Value(2)), state.Rules)
		assert.JSONEq(t,
			`{"server_group": {"name": "web", "policy": "anti-affinity", "rules": {"max_server_per_host": 2}}}`,
			f.lastBody("POST "+groupsPath))
	})

	t.Run("values unknown at plan are checked before the request", func(t *testing.T) {
		for name, plan := range map[string]serverGroupModel{
			"no policy": func() serverGroupModel {
				plan := groupPlan(policyAntiAffinity, types.ObjectUnknown(serverGroupRulesTypes))
				plan.Policies = stringList()
				return plan
			}(),
			"rules with soft-anti-affinity": groupPlan(policySoftAntiAffinity, groupRules(types.Int64Value(2))),
		} {
			f := newFakeAPI(t)
			_, ok, diags := createResource(t, groupResource(f), plan)
			require.True(t, diags.HasError(), name)
			assert.False(t, ok, name)
			assert.Zero(t, f.count("POST "+groupsPath), name)
		}
	})

	t.Run("API rejection leaves no state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+groupsPath, http.StatusForbidden, "Quota exceeded, too many server groups.")

		_, ok, diags := createResource(t, groupResource(f), groupPlan(policyAntiAffinity, types.ObjectUnknown(serverGroupRulesTypes)))
		require.True(t, diags.HasError())
		assert.False(t, ok)
		assert.Contains(t, diags[0].Detail(), "too many server groups")
	})
}

func TestServerGroupValidation(t *testing.T) {
	r := &serverGroupResource{}
	valid := groupPlan(policyAntiAffinity, groupRules(types.Int64Value(2)))
	valid.ID = types.StringNull()
	valid.Members = types.ListNull(types.StringType)
	assert.False(t, validateConfig(t, r, valid).HasError())

	for _, policy := range []string{"affinity", "soft-affinity", "other"} {
		config := valid
		config.Policies = stringList(policy)
		config.Rules = types.ObjectNull(serverGroupRulesTypes)
		diags := validateConfig(t, r, config)
		require.True(t, diags.HasError(), policy)
		assert.Contains(t, diags[0].Detail(), policyAntiAffinity, "the error lists the available policies")
		assert.Contains(t, diags[0].Detail(), policySoftAntiAffinity)
	}

	two := valid
	two.Policies = stringList(policyAntiAffinity, policySoftAntiAffinity)
	assert.True(t, validateConfig(t, r, two).HasError(), "exactly one policy")

	soft := valid
	soft.Policies = stringList(policySoftAntiAffinity)
	diags := validateConfig(t, r, soft)
	require.True(t, diags.HasError())
	assert.Contains(t, diags[0].Detail(), `supported only with the "anti-affinity" policy`)

	soft.Rules = types.ObjectNull(serverGroupRulesTypes)
	assert.False(t, validateConfig(t, r, soft).HasError())
}

func TestServerGroupRuleRange(t *testing.T) {
	rules := resourceSchema(&serverGroupResource{}).Attributes["rules"].(schema.SingleNestedAttribute)
	limit := rules.Attributes["max_server_per_host"].(schema.Int64Attribute)
	at := path.Root("rules").AtName("max_server_per_host")
	for value, valid := range map[int64]bool{0: false, 1: true, 2: true, math.MaxInt32: true, math.MaxInt32 + 1: false} {
		var resp validator.Int64Response
		for _, rule := range limit.Validators {
			rule.ValidateInt64(context.Background(), validator.Int64Request{
				Path: at, PathExpression: at.Expression(), ConfigValue: types.Int64Value(value),
			}, &resp)
		}
		assert.Equal(t, !valid, resp.Diagnostics.HasError(), value)
	}
}

func TestServerGroupReplacement(t *testing.T) {
	r := &serverGroupResource{}
	for _, name := range []string{"project_id", "region", "name", "policies", "rules"} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
}

func TestServerGroupRead(t *testing.T) {
	t.Run("members follow the API", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupPath, http.StatusOK, apiGroup(policyAntiAffinity, 0, serverID))

		state, ok, diags := readResource(t, groupResource(f), groupState())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, stringList(serverID), state.Members)
		// Every configured argument keeps its value, so the next plan has no changes.
		prior := groupState()
		assert.Equal(t, prior.Name, state.Name)
		assert.Equal(t, prior.Policies, state.Policies)
		assert.Equal(t, prior.Rules, state.Rules)
	})

	t.Run("a missing group leaves the state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+groupPath, http.StatusNotFound, "Instance group could not be found.")
		f.answer("GET /os-server-groups", http.StatusOK, map[string]any{"server_groups": []any{}})

		_, ok, diags := readResource(t, groupResource(f), groupState())
		assert.False(t, diags.HasError())
		assert.False(t, ok)
	})

	t.Run("a 404 is not an absence until the list confirms it", func(t *testing.T) {
		for name, list := range map[string]func(*fakeAPI){
			"listed": func(f *fakeAPI) {
				f.answer("GET /os-server-groups", http.StatusOK, map[string]any{"server_groups": []map[string]any{{"id": groupID, "name": "web"}}})
			},
			"failed list": func(f *fakeAPI) { f.fault("GET /os-server-groups", http.StatusInternalServerError, "failure") },
		} {
			f := newFakeAPI(t)
			f.fault("GET "+groupPath, http.StatusNotFound, "Instance group could not be found.")
			list(f)

			state, ok, diags := readResource(t, groupResource(f), groupState())
			require.True(t, diags.HasError(), name)
			require.True(t, ok, name)
			assert.Equal(t, groupID, state.ID.ValueString(), name)
		}
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("GET "+groupPath, status, "failure")

			state, ok, diags := readResource(t, groupResource(f), groupState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, groupID, state.ID.ValueString())
		})
	}
}

func TestServerGroupDelete(t *testing.T) {
	for name, test := range map[string]struct {
		status int
		fails  bool
	}{
		"deleted":      {http.StatusNoContent, false},
		"already gone": {http.StatusNotFound, false},
		"rejected":     {http.StatusForbidden, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("DELETE "+groupPath, test.status, "Policy doesn't allow it.")
			f.answer("GET /os-server-groups", http.StatusOK, map[string]any{"server_groups": []any{}})

			diags := deleteResource(t, groupResource(f), groupState())
			assert.Equal(t, test.fails, diags.HasError())
			assert.Equal(t, 1, f.count("DELETE "+groupPath))
			if test.fails {
				// The framework keeps the state of a failed Delete.
				assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
			}
		})
	}
}

func TestServerGroupImport(t *testing.T) {
	t.Run("sets the scope from the provider", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+groupPath, http.StatusOK, apiGroup(policyAntiAffinity, 2, serverID))
		r := groupResource(f)

		state, diags := importResource(t, r, groupID)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, groupID, stringAt(t, state, "id"))
		assert.Equal(t, testProject, stringAt(t, state, "project_id"))
		assert.Equal(t, testRegion, stringAt(t, state, "region"))

		// The read that follows an import fills every argument and attribute.
		imported := serverGroupModel{
			ID: types.StringValue(groupID), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
			Name: types.StringNull(), Policies: types.ListNull(types.StringType),
			Rules: types.ObjectNull(serverGroupRulesTypes), Members: types.ListNull(types.StringType),
		}
		read, ok, diags := readResource(t, r, imported)
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, "web", read.Name.ValueString())
		assert.Equal(t, stringList(policyAntiAffinity), read.Policies)
		assert.Equal(t, groupRules(types.Int64Value(2)), read.Rules)
		assert.Equal(t, stringList(serverID), read.Members)
	})

	t.Run("a missing group is an error", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+groupPath, http.StatusNotFound, "Instance group could not be found.")

		state, diags := importResource(t, groupResource(f), groupID)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Summary(), "not found")
		assert.True(t, state.Raw.IsNull())
	})

	t.Run("a missing scope names the value", func(t *testing.T) {
		r := &serverGroupResource{connection{config: fakeConfig{region: testRegion}}}

		state, diags := importResource(t, r, groupID)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "project_id")
		assert.True(t, state.Raw.IsNull())
	})

	t.Run("an ID that is not a UUID is rejected", func(t *testing.T) {
		_, diags := importResource(t, &serverGroupResource{}, "web")
		assert.True(t, diags.HasError())
	})
}
