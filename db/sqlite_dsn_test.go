package db

import (
	"strings"
	"testing"
)

func TestBuildSQLiteDSNPlatformPaths(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		path       string
		wantPrefix string
	}{
		{
			name:       "windows_drive_letter",
			path:       `C:/Users/runner/AppData/Local/Temp/okuri.db`,
			wantPrefix: "file:///C:/Users/runner/AppData/Local/Temp/okuri.db?",
		},
		{
			name:       "unix_absolute",
			path:       "/var/lib/okuri/okuri.db",
			wantPrefix: "file:///var/lib/okuri/okuri.db?",
		},
		{
			name:       "relative_path",
			path:       "data/okuri.db",
			wantPrefix: "file:data/okuri.db?",
		},
		{
			name:       "in_memory",
			path:       ":memory:",
			wantPrefix: ":memory:",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := buildSQLiteDSN(tc.path, 5000, false, tc.path == ":memory:")
			if !strings.HasPrefix(got, tc.wantPrefix) {
				t.Fatalf("buildSQLiteDSN(%q) = %q, want prefix %q", tc.path, got, tc.wantPrefix)
			}
		})
	}
}
