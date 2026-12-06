package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The release version constant is the application's only source of its
// release version: the part before the pre-release separator must equal the
// version mygo.json carries, because the packaged bundle's
// CFBundleShortVersionString comes from there. A release forgetting to move
// one of the two fails here instead of shipping a build that cannot tell
// its own version.
func TestReleaseVersionCoreMatchesMygoJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var cfg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("parse mygo.json: %v", err)
	}
	if cfg.Version == "" {
		t.Fatal("mygo.json carries no version")
	}
	core, _, _ := strings.Cut(releaseVersion, "-")
	if core != cfg.Version {
		t.Fatalf("releaseVersion core %q does not match mygo.json version %q", core, cfg.Version)
	}
	if strings.HasPrefix(releaseVersion, "v") {
		t.Fatalf("releaseVersion %q carries a leading v; the constant spells the version without one", releaseVersion)
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		t.Fatalf("releaseVersion core %q is not major.minor.patch", core)
	}
	for _, part := range parts {
		if part == "" {
			t.Fatalf("releaseVersion core %q has an empty part", core)
		}
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				t.Fatalf("releaseVersion core part %q is not numeric", part)
			}
		}
	}
}
