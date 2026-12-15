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
