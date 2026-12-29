package compute

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	gostrings "strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/terraform-providers/terraform-provider-selectel/selectel/internal/schemadoc"
)

const (
	testProject = "a07abc12310546f1b9291ab3013a7d75"
	testRegion  = "ru-9"
)

// fakeAPI serves the routes of one test through the real SDK clients and
// records every request. A route key is "<METHOD> <path>".
type fakeAPI struct {
	t      *testing.T
	mu     sync.Mutex
	routes map[string]func(w http.ResponseWriter, body []byte)
	// prefixes serve the requests without an exact route by the start of their key.
	prefixes map[string]func(w http.ResponseWriter, body []byte)
	calls    []string
	bodies   map[string][]string
	server   *httptest.Server
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{
		t: t, bodies: map[string][]string{},
		routes: map[string]func(http.ResponseWriter, []byte){}, prefixes: map[string]func(http.ResponseWriter, []byte){},
	}
	f.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(req.Body)
		key := req.Method + " " + req.URL.Path
		f.calls = append(f.calls, key)
		f.bodies[key] = append(f.bodies[key], string(body))
		w.Header().Set("Content-Type", "application/json")
		route, ok := f.routes[key]
		for prefix, candidate := range f.prefixes {
			if !ok && gostrings.HasPrefix(key, prefix) {
				route, ok = candidate, true
			}
		}
		if !ok {
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusTeapot)

			return
		}
		route(w, body)
	}))
	t.Cleanup(f.server.Close)

	return f
}

// on sets the handler of a route; a later call replaces it.
func (f *fakeAPI) on(key string, route func(w http.ResponseWriter, body []byte)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[key] = route
}

// answer makes a route reply with a status and a JSON value.
func (f *fakeAPI) answer(key string, status int, value any) {
	f.on(key, func(w http.ResponseWriter, _ []byte) { f.reply(w, status, value) })
}

func (f *fakeAPI) reply(w http.ResponseWriter, status int, value any) {
	w.WriteHeader(status)
	if value != nil && status != http.StatusNoContent {
		assert.NoError(f.t, json.NewEncoder(w).Encode(value))
	}
}

// fault makes a route fail the way the API reports an error.
func (f *fakeAPI) fault(key string, status int, message string) {
	f.answer(key, status, map[string]any{"fault": map[string]any{"code": status, "message": message}})
}

// flaky makes the first requests of a route fail transiently with 503, and the
// rest reply with a status and a JSON value.
func (f *fakeAPI) flaky(key string, failures int, status int, value any) {
	var served atomic.Int32
	f.on(key, func(w http.ResponseWriter, _ []byte) {
		if int(served.Add(1)) <= failures {
			f.reply(w, http.StatusServiceUnavailable, map[string]any{
				"fault": map[string]any{"code": http.StatusServiceUnavailable, "message": "Service Unavailable"},
			})

			return
		}
		f.reply(w, status, value)
	})
}

func (f *fakeAPI) connection() connection {
	return connection{config: fakeConfig{endpoint: f.server.URL, project: testProject, region: testRegion}}
}

// count is the number of requests of a route.
func (f *fakeAPI) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return len(f.bodies[key])
}

// lastBody is the body of the last request of a route.
func (f *fakeAPI) lastBody(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(f.t, f.bodies[key], "no request %s", key)

	return f.bodies[key][len(f.bodies[key])-1]
}

func resourceSchema(r resource.Resource) schema.Schema {
	var s resource.SchemaResponse
	r.Schema(context.Background(), resource.SchemaRequest{}, &s)

	return s.Schema
}

func stateOf[M any](t *testing.T, r resource.Resource, m M) tfsdk.State {
	t.Helper()
	state := tfsdk.State{Schema: resourceSchema(r)}
	require.False(t, state.Set(context.Background(), &m).HasError())

	return state
}

func modelOf[M any](t *testing.T, state tfsdk.State) M {
	t.Helper()
	var m M
	diags := state.Get(context.Background(), &m)
	require.False(t, diags.HasError(), "%v", diags)

	return m
}

// createResource runs Create with the plan. The bool tells whether Create left a state.
func createResource[M any](t *testing.T, r resource.Resource, plan M) (M, bool, diag.Diagnostics) {
	t.Helper()
	empty := stateOf(t, r, plan)
	empty.Raw = tftypes.NewValue(empty.Raw.Type(), nil)
	resp := resource.CreateResponse{State: empty}
	// The configuration carries the same values as the plan; write-only values are read from it.
	r.Create(context.Background(), resource.CreateRequest{
		Plan: tfsdk.Plan(stateOf(t, r, plan)), Config: tfsdk.Config(stateOf(t, r, plan)),
	}, &resp)
	if resp.State.Raw.IsNull() {
		var zero M

		return zero, false, resp.Diagnostics
	}
	// Terraform rejects a state with unknown values, also after a failed apply.
	require.True(t, resp.State.Raw.IsFullyKnown(), "Create left unknown values in the state")

	return modelOf[M](t, resp.State), true, resp.Diagnostics
}

// readResource runs Read. The bool tells whether the resource stays in the state.
func readResource[M any](t *testing.T, r resource.Resource, prior M) (M, bool, diag.Diagnostics) {
	t.Helper()
	state := stateOf(t, r, prior)
	resp := resource.ReadResponse{State: state}
	r.Read(context.Background(), resource.ReadRequest{State: state}, &resp)
	if resp.State.Raw.IsNull() {
		var zero M

		return zero, false, resp.Diagnostics
	}

	return modelOf[M](t, resp.State), true, resp.Diagnostics
}

func deleteResource[M any](t *testing.T, r resource.Resource, prior M) diag.Diagnostics {
	t.Helper()
	state := stateOf(t, r, prior)
	resp := resource.DeleteResponse{State: state}
	r.Delete(context.Background(), resource.DeleteRequest{State: state}, &resp)

	return resp.Diagnostics
}

// importResource runs ImportState. The returned state holds only what the import sets.
func importResource(t *testing.T, r resource.ResourceWithImportState, id string) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	s := resourceSchema(r)
	state := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(context.Background()), nil)}
	resp := resource.ImportStateResponse{State: state}
	r.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &resp)

	return resp.State, resp.Diagnostics
}

func stringAt(t *testing.T, state tfsdk.State, name string) string {
	t.Helper()
	var value types.String
	require.False(t, state.GetAttribute(context.Background(), path.Root(name), &value).HasError())

	return value.ValueString()
}

// validateConfig runs what Terraform runs on a configuration before a plan: the
// validators of the root attributes and ValidateConfig of the resource.
func validateConfig[M any](t *testing.T, r resource.Resource, config M) diag.Diagnostics {
	t.Helper()
	ctx := context.Background()
	s := resourceSchema(r)
	raw := tfsdk.Config(stateOf(t, r, config))
	var diags diag.Diagnostics
	for name, attribute := range s.Attributes {
		at := path.Root(name)
		if attribute, ok := attribute.(interface{ StringValidators() []validator.String }); ok {
			var value types.String
			require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
			for _, rule := range attribute.StringValidators() {
				var response validator.StringResponse
				rule.ValidateString(ctx, validator.StringRequest{
					Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
				}, &response)
				diags.Append(response.Diagnostics...)
			}
		}
		if attribute, ok := attribute.(interface{ ListValidators() []validator.List }); ok {
			var value types.List
			require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
			for _, rule := range attribute.ListValidators() {
				var response validator.ListResponse
				rule.ValidateList(ctx, validator.ListRequest{
					Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
				}, &response)
				diags.Append(response.Diagnostics...)
			}
		}
		if attribute, ok := attribute.(interface{ Int64Validators() []validator.Int64 }); ok {
			var value types.Int64
			require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
			for _, rule := range attribute.Int64Validators() {
				var response validator.Int64Response
				rule.ValidateInt64(ctx, validator.Int64Request{
					Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
				}, &response)
				diags.Append(response.Diagnostics...)
			}
		}
		if attribute, ok := attribute.(interface{ SetValidators() []validator.Set }); ok {
			var value types.Set
			require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
			for _, rule := range attribute.SetValidators() {
				var response validator.SetResponse
				rule.ValidateSet(ctx, validator.SetRequest{
					Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
				}, &response)
				diags.Append(response.Diagnostics...)
			}
		}
		if attribute, ok := attribute.(interface{ ListValidators() []validator.List }); ok {
			var value types.List
			require.False(t, raw.GetAttribute(ctx, at, &value).HasError())
			for _, rule := range attribute.ListValidators() {
				var response validator.ListResponse
				rule.ValidateList(ctx, validator.ListRequest{
					Path: at, PathExpression: at.Expression(), ConfigValue: value, Config: raw,
				}, &response)
				diags.Append(response.Diagnostics...)
			}
		}
	}
	if r, ok := r.(resource.ResourceWithValidateConfig); ok {
		var response resource.ValidateConfigResponse
		r.ValidateConfig(ctx, resource.ValidateConfigRequest{Config: raw}, &response)
		diags.Append(response.Diagnostics...)
	}

	return diags
}

// replacesOnChange reports whether a change of the root attribute replaces the resource.
func replacesOnChange(t *testing.T, r resource.Resource, name string) bool {
	t.Helper()
	attribute, ok := resourceSchema(r).Attributes[name]
	require.True(t, ok, "no attribute %s", name)
	modifiers := reflect.ValueOf(attribute).FieldByName("PlanModifiers")
	for i := range modifiers.Len() {
		if rule, ok := modifiers.Index(i).Interface().(schemadoc.Documented); ok && rule.Documentation().ReplacesResource {
			return true
		}
	}

	return false
}

func stringList(values ...string) types.List {
	elements := make([]types.String, len(values))
	for i, value := range values {
		elements[i] = types.StringValue(value)
	}
	list, d := types.ListValueFrom(context.Background(), types.StringType, elements)
	if d.HasError() {
		panic(d)
	}

	return list
}

// readDataSource runs Read of a data source with the configuration.
func readDataSource[M any](t *testing.T, d datasource.DataSource, config M) (M, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	var s datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &s)
	state := tfsdk.State{Schema: s.Schema}
	require.False(t, state.Set(ctx, &config).HasError())
	resp := datasource.ReadResponse{State: state}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config(state)}, &resp)
	var m M
	require.False(t, resp.State.Get(ctx, &m).HasError())

	return m, resp.Diagnostics
}

// planUpdate runs ModifyPlan for a change of an existing resource. It returns
// the modified plan and the attributes that require a replacement.
func planUpdate[M any](t *testing.T, r resource.ResourceWithModifyPlan, config, plan, prior M) (M, []string, diag.Diagnostics) {
	t.Helper()
	ctx := context.Background()
	resp := resource.ModifyPlanResponse{Plan: tfsdk.Plan(stateOf(t, r, plan))}
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{
		Config: tfsdk.Config(stateOf(t, r, config)),
		Plan:   tfsdk.Plan(stateOf(t, r, plan)),
		State:  stateOf(t, r, prior),
	}, &resp)
	replaced := make([]string, 0, len(resp.RequiresReplace))
	for _, at := range resp.RequiresReplace {
		replaced = append(replaced, at.String())
	}
	var m M
	require.False(t, resp.Plan.Get(ctx, &m).HasError())

	return m, replaced, resp.Diagnostics
}

// updateResource runs Update. The configuration carries the values of the plan.
func updateResource[M any](t *testing.T, r resource.Resource, plan, prior M) (M, diag.Diagnostics) {
	t.Helper()
	resp := resource.UpdateResponse{State: stateOf(t, r, prior)}
	r.Update(context.Background(), resource.UpdateRequest{
		Plan: tfsdk.Plan(stateOf(t, r, plan)), Config: tfsdk.Config(stateOf(t, r, plan)), State: stateOf(t, r, prior),
	}, &resp)

	require.True(t, resp.State.Raw.IsFullyKnown(), "Update left unknown values in the state")

	return modelOf[M](t, resp.State), resp.Diagnostics
}
