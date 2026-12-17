package compute

import (
	"context"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	keyName      = "deploy key"
	keysPath     = "/os-keypairs"
	keyPath      = keysPath + "/" + keyName
	publicKey    = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample deploy"
	fingerprint  = "SHA256:abc"
	keyNotFound  = "Keypair deploy key not found for user"
	keyOwnerUser = "user-1"
)

func apiKey() map[string]any {
	return map[string]any{"keypair": map[string]any{
		"name": keyName, "public_key": publicKey, "fingerprint": fingerprint, "type": "ssh", "user_id": keyOwnerUser,
	}}
}

func keyPlan() keyPairModel {
	return keyPairModel{
		ID: types.StringUnknown(), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		Name: types.StringValue(keyName), PublicKey: types.StringValue(publicKey), Fingerprint: types.StringUnknown(),
	}
}

func keyState() keyPairModel {
	state := keyPlan()
	state.ID = types.StringValue(keyName)
	state.Fingerprint = types.StringValue(fingerprint)

	return state
}

func TestKeyPairCreate(t *testing.T) {
	t.Run("uploads the public key", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("POST "+keysPath, http.StatusCreated, apiKey())

		state, ok, diags := createResource(t, &keyPairResource{f.connection()}, keyPlan())
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, keyState(), state)
		assert.JSONEq(t, `{"keypair": {"name": "deploy key", "public_key": "`+publicKey+`"}}`, f.lastBody("POST "+keysPath))
	})

	for name, test := range map[string]struct {
		status  int
		message string
	}{
		"a taken name":   {http.StatusConflict, "Key pair 'deploy key' already exists."},
		"an invalid key": {http.StatusBadRequest, "Keypair data is invalid: failed to generate fingerprint"},
		"a quota":        {http.StatusForbidden, "Quota exceeded, too many key pairs."},
	} {
		t.Run(name+" leaves no state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("POST "+keysPath, test.status, test.message)

			_, ok, diags := createResource(t, &keyPairResource{f.connection()}, keyPlan())
			require.True(t, diags.HasError())
			assert.False(t, ok)
			assert.Contains(t, diags[0].Detail(), test.message)
		})
	}

	t.Run("a taken name points to the import", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+keysPath, http.StatusConflict, "Key pair 'deploy key' already exists.")

		_, _, diags := createResource(t, &keyPairResource{f.connection()}, keyPlan())
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Import the SSH key with the ID deploy key")
	})

	t.Run("a lost answer is resolved by reading the key", func(t *testing.T) {
		for name, test := range map[string]struct {
			stored       string
			readFailures int
			created      bool
		}{
			"the same public key":                {publicKey, 0, true},
			"the same key after a failed read":   {publicKey, 2, true},
			"the public key with another ending": {publicKey + "\n", 0, false},
			"another public key":                 {"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOther", 0, false},
		} {
			f := newFakeAPI(t)
			f.fault("POST "+keysPath, http.StatusBadGateway, "Bad Gateway")
			key := apiKey()
			key["keypair"].(map[string]any)["public_key"] = test.stored
			f.flaky("GET "+keyPath, test.readFailures, http.StatusOK, key)

			state, ok, diags := createResource(t, &keyPairResource{f.connection()}, keyPlan())
			assert.Equal(t, test.created, ok, name)
			assert.Equal(t, !test.created, diags.HasError(), name)
			if test.created {
				assert.Equal(t, keyName, state.ID.ValueString(), name)
			} else {
				assert.Contains(t, diags[0].Detail(), "already exists with another public key", name)
			}
			assert.Equal(t, 1, f.count("POST "+keysPath), name)
			assert.Equal(t, test.readFailures+1, f.count("GET "+keyPath), name)
		}
	})

	t.Run("a key that stays unreadable keeps the error of the request", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("POST "+keysPath, http.StatusBadGateway, "Bad Gateway")
		f.fault("GET "+keyPath, http.StatusNotFound, keyNotFound)

		_, ok, diags := createResource(t, &keyPairResource{f.connection()}, keyPlan())
		assert.False(t, ok)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "Bad Gateway")
		assert.Equal(t, 1, f.count("GET "+keyPath), "a missing key is final")
	})
}

func TestKeyPairSchemaRules(t *testing.T) {
	r := &keyPairResource{}
	attributes := resourceSchema(r).Attributes
	assert.True(t, attributes["public_key"].(schema.StringAttribute).Required, "a configuration without public_key is rejected")
	for _, name := range []string{"project_id", "region", "name", "public_key"} {
		assert.True(t, replacesOnChange(t, r, name), name)
	}
	// The resource never generates a key pair, so it has no private key attribute.
	assert.NotContains(t, attributes, "private_key")

	config := keyPlan()
	config.ID, config.Fingerprint = types.StringNull(), types.StringNull()
	assert.False(t, validateConfig(t, r, config).HasError())
	for _, name := range []string{"a_b-c.d@e f", "k", "0"} {
		config.Name = types.StringValue(name)
		assert.False(t, validateConfig(t, r, config).HasError(), name)
	}
	for _, name := range []string{"", " key", "key ", "key/1", "ключ", "a:b"} {
		config.Name = types.StringValue(name)
		diags := validateConfig(t, r, config)
		require.True(t, diags.HasError(), name)
		assert.Contains(t, diags[0].Detail(), "@ . _ -", "the error lists the available characters")
	}

	rule := attributes["name"].(schema.StringAttribute).Validators[0]
	var resp validator.StringResponse
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	rule.ValidateString(context.Background(), validator.StringRequest{ConfigValue: types.StringValue(string(long))}, &resp)
	assert.True(t, resp.Diagnostics.HasError(), "256 characters")
}

func TestKeyPairRead(t *testing.T) {
	t.Run("a missing key leaves the state", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+keyPath, http.StatusNotFound, keyNotFound)

		_, ok, diags := readResource(t, &keyPairResource{f.connection()}, keyState())
		assert.False(t, diags.HasError())
		assert.False(t, ok)
	})

	t.Run("refresh follows the API", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+keyPath, http.StatusOK, apiKey())
		prior := keyState()
		prior.Fingerprint = types.StringValue("stale")

		state, ok, diags := readResource(t, &keyPairResource{f.connection()}, prior)
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, keyState(), state)
	})

	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server error": http.StatusInternalServerError} {
		t.Run(name+" keeps the state", func(t *testing.T) {
			f := newFakeAPI(t)
			f.fault("GET "+keyPath, status, "failure")

			state, ok, diags := readResource(t, &keyPairResource{f.connection()}, keyState())
			require.True(t, diags.HasError())
			require.True(t, ok)
			assert.Equal(t, keyState(), state)
		})
	}
}

func TestKeyPairDelete(t *testing.T) {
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
			f.fault("DELETE "+keyPath, test.status, "Policy doesn't allow it.")

			diags := deleteResource(t, &keyPairResource{f.connection()}, keyState())
			assert.Equal(t, test.fails, diags.HasError())
			assert.Equal(t, 1, f.count("DELETE "+keyPath))
			if test.fails {
				assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
			}
		})
	}
}

func TestKeyPairImport(t *testing.T) {
	t.Run("by name with the scope of the provider", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+keyPath, http.StatusOK, apiKey())
		r := &keyPairResource{f.connection()}

		state, diags := importResource(t, r, keyName)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, keyName, stringAt(t, state, "id"))
		assert.Equal(t, testProject, stringAt(t, state, "project_id"))
		assert.Equal(t, testRegion, stringAt(t, state, "region"))

		read, ok, diags := readResource(t, r, keyPairModel{
			ID: types.StringValue(keyName), ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion),
		})
		require.False(t, diags.HasError(), "%v", diags)
		require.True(t, ok)
		assert.Equal(t, keyState(), read, "a matching configuration has no changes")
	})

	t.Run("a missing key is an error", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+keyPath, http.StatusNotFound, keyNotFound)

		state, diags := importResource(t, &keyPairResource{f.connection()}, keyName)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Summary(), "not found")
		assert.True(t, state.Raw.IsNull())
	})

	t.Run("a missing scope names the value", func(t *testing.T) {
		state, diags := importResource(t, &keyPairResource{connection{config: fakeConfig{project: testProject}}}, keyName)
		require.True(t, diags.HasError())
		assert.Contains(t, diags[0].Detail(), "region")
		assert.True(t, state.Raw.IsNull())
	})
}

func TestKeyPairDataSource(t *testing.T) {
	config := keyPairDataModel{
		ProjectID: types.StringValue(testProject), Region: types.StringValue(testRegion), Name: types.StringValue(keyName),
	}

	t.Run("finds the key by name", func(t *testing.T) {
		f := newFakeAPI(t)
		f.answer("GET "+keyPath, http.StatusOK, apiKey())

		state, diags := readDataSource(t, &keyPairDataSource{dataConnection{f.connection()}}, config)
		require.False(t, diags.HasError(), "%v", diags)
		assert.Equal(t, keyName, state.ID.ValueString())
		assert.Equal(t, publicKey, state.PublicKey.ValueString())
		assert.Equal(t, fingerprint, state.Fingerprint.ValueString())
		assert.Equal(t, keyOwnerUser, state.UserID.ValueString())
	})

	t.Run("a missing key is not found", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+keyPath, http.StatusNotFound, keyNotFound)

		_, diags := readDataSource(t, &keyPairDataSource{dataConnection{f.connection()}}, config)
		require.True(t, diags.HasError())
		assert.Equal(t, "SSH key not found", diags[0].Summary())
	})

	t.Run("an API failure is reported with its cause", func(t *testing.T) {
		f := newFakeAPI(t)
		f.fault("GET "+keyPath, http.StatusForbidden, "Policy doesn't allow it.")

		_, diags := readDataSource(t, &keyPairDataSource{dataConnection{f.connection()}}, config)
		require.True(t, diags.HasError())
		assert.NotEqual(t, "SSH key not found", diags[0].Summary())
		assert.Contains(t, diags[0].Detail(), "Policy doesn't allow it.")
	})
}
