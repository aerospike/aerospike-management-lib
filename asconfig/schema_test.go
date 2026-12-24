package asconfig

import (
	"testing"

	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSchemaLookupExactKeyBeforeBaseVersion(t *testing.T) {
	saved := schemas

	t.Cleanup(func() { schemas = saved })

	InitFromMap(logr.Discard(), map[string]string{
		"8.2.1":                 "built-in 8.2.1",
		"8.2.1.0-97-gd676a6e0e": "build 8.2.1.0-97",
		"8.3.0.0-17-gaaaaaaa":   "build 8.3.0.0-17",
		"8.3.0.0-42-gbbbbbbb":   "build 8.3.0.0-42",
	})

	tests := []struct {
		ver       string
		want      string
		supported bool
	}{
		{ver: "8.2.1.0-97-gd676a6e0e", want: "build 8.2.1.0-97", supported: true},
		{ver: "8.2.1.1", want: "built-in 8.2.1", supported: true},
		{ver: "8.2.1", want: "built-in 8.2.1", supported: true},
		{ver: "8.3.0.0-17-gaaaaaaa", want: "build 8.3.0.0-17", supported: true},
		{ver: "8.3.0.0-42-gbbbbbbb", want: "build 8.3.0.0-42", supported: true},
		// A build-keyed schema never stands in for another build of its version.
		{ver: "8.3.0.0-50-gccccccc", supported: false},
		{ver: "8.3.0.0", supported: false},
	}

	for _, tc := range tests {
		t.Run(tc.ver, func(t *testing.T) {
			supported, err := IsSupportedVersion(tc.ver)
			require.NoError(t, err)
			assert.Equal(t, tc.supported, supported)

			got, err := getSchema(tc.ver)
			if !tc.supported {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}

	// The upgrade check accepts two builds of the same version.
	assert.NoError(t, IsValidUpgrade("8.3.0.0-17-gaaaaaaa", "8.3.0.0-42-gbbbbbbb"))
	assert.Error(t, IsValidUpgrade("8.3.0.0-17-gaaaaaaa", "8.3.0.0-50-gccccccc"))
}

func TestAddSchemaOpaqueKey(t *testing.T) {
	savedSchemas, savedBases := schemas, schemaBaseVersions

	t.Cleanup(func() { schemas, schemaBaseVersions = savedSchemas, savedBases })

	InitFromMap(logr.Discard(), map[string]string{"8.2.1": `{"built-in":"8.2.1"}`})

	// A key that holds no server version for the lib to parse.
	key := "image:SERVER-3024-legacy-schema-image_20261223T093035Z"
	require.NoError(t, AddSchema(key, "8.2.2.0", `{"image":"8.2.2"}`))

	got, err := getSchema(key)
	require.NoError(t, err)
	assert.Equal(t, `{"image":"8.2.2"}`, got)

	supported, err := IsSupportedVersion(key)
	require.NoError(t, err)
	assert.True(t, supported)

	base, err := BaseVersion(key)
	require.NoError(t, err)
	assert.Equal(t, "8.2.2", base)

	assert.NoError(t, IsValidUpgrade("8.2.1.0", key))
	assert.NoError(t, IsValidUpgrade(key, "8.2.1.0"))

	upgrade, err := IsUpgrade("8.2.1.0", key)
	require.NoError(t, err)
	assert.True(t, upgrade)

	upgrade, err = IsUpgrade(key, "8.2.1.0")
	require.NoError(t, err)
	assert.False(t, upgrade)

	// A key compares as its a.b.c: equal to that a.b.c, older than any patch after it.
	upgrade, err = IsUpgrade(key, "8.2.2")
	require.NoError(t, err)
	assert.False(t, upgrade)

	upgrade, err = IsUpgrade(key, "8.2.2.1")
	require.NoError(t, err)
	assert.True(t, upgrade)

	_, err = GetDynamic(key)
	assert.NoError(t, err)

	// A version never resolves to the added schema.
	supported, err = IsSupportedVersion("8.2.2.0")
	require.NoError(t, err)
	assert.False(t, supported)

	assert.Error(t, AddSchema(key, "8.2.2.0", "{}"), "duplicate key")
	assert.Error(t, AddSchema("8.2.1", "8.2.1.0", "{}"), "key of an existing schema")
	assert.Error(t, AddSchema("", "8.2.2.0", "{}"), "empty key")
	assert.Error(t, AddSchema("image:other", "latest", "{}"), "not a version")

	// InitFromMap drops added schemas.
	InitFromMap(logr.Discard(), map[string]string{"8.2.1": "{}"})

	supported, err = IsSupportedVersion(key)
	assert.False(t, supported && err == nil)
}
