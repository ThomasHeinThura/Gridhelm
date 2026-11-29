package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "server.yaml")
	var settings struct {
		Address string `yaml:"address"`
	}
	for _, tc := range []struct {
		yaml string
		good bool
	}{
		{"address: localhost\n", true},
		{"adress: localhost\n", false},
		{"address: localhost\n---\naddress: elsewhere\n", false},
	} {
		if err := os.WriteFile(path, []byte(tc.yaml), 0600); err != nil {
			t.Fatal(err)
		}
		if err := Load(path, &settings); (err == nil) != tc.good {
			t.Fatalf("Load(%q) = %v, want success = %t", tc.yaml, err, tc.good)
		}
		if tc.good && settings.Address != "localhost" {
			t.Fatalf("address = %q", settings.Address)
		}
	}
	t.Setenv("GRIDHELM_TEST_ADDRESS", "remote")
	Override(&settings.Address, "GRIDHELM_TEST_ADDRESS")
	if settings.Address != "remote" {
		t.Fatalf("overridden address = %q", settings.Address)
	}
}
