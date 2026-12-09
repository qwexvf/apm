package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRegistryUpsertGet(t *testing.T) {
	r := &Registry{Version: 2, Plugins: map[string][]InstallEntry{}}
	r.Upsert("figma@official", InstallEntry{
		Scope:       "user",
		InstallPath: "/p1",
		Version:     "2.1.0",
		InstalledAt: time.Now().UTC(),
	})
	if got := r.Get("figma@official"); len(got) != 1 || got[0].Version != "2.1.0" {
		t.Fatalf("Get after Upsert failed: %+v", got)
	}

	// upsert same scope = replace
	r.Upsert("figma@official", InstallEntry{Scope: "user", InstallPath: "/p2", Version: "2.2.0"})
	got := r.Get("figma@official")
	if len(got) != 1 || got[0].Version != "2.2.0" {
		t.Errorf("Upsert did not replace same-scope entry: %+v", got)
	}

	// upsert different scope = append
	r.Upsert("figma@official", InstallEntry{Scope: "local", InstallPath: "/p3", Version: "2.0.0"})
	got = r.Get("figma@official")
	if len(got) != 2 {
		t.Errorf("Upsert different scope did not append, got %d entries", len(got))
	}
}

func TestRegistryRemoveByScope(t *testing.T) {
	r := &Registry{Version: 2, Plugins: map[string][]InstallEntry{}}
	r.Upsert("p@m", InstallEntry{Scope: "user", InstallPath: "/u"})
	r.Upsert("p@m", InstallEntry{Scope: "local", InstallPath: "/l"})

	r.Remove("p@m", "user")
	got := r.Get("p@m")
	if len(got) != 1 || got[0].Scope != "local" {
		t.Errorf("remove user-scope left wrong state: %+v", got)
	}

	r.Remove("p@m", "local")
	if got := r.Get("p@m"); len(got) != 0 {
		t.Errorf("expected empty after removing last scope, got %+v", got)
	}
	if _, ok := r.Plugins["p@m"]; ok {
		t.Error("empty key should be deleted")
	}
}

func TestRegistrySaveLoad(t *testing.T) {
	dir := t.TempDir()
	r := &Registry{Version: 2, Plugins: map[string][]InstallEntry{}}
	r.Upsert("caveman@caveman", InstallEntry{
		Scope:        "user",
		InstallPath:  "/cache/caveman/main",
		Version:      "main",
		GitCommitSHA: "ef6050c5",
	})
	if err := r.Save(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "installed_plugins.json")); err != nil {
		t.Error("registry file not created")
	}

	r2, err := LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := r2.Get("caveman@caveman")
	if len(got) != 1 || got[0].GitCommitSHA != "ef6050c5" {
		t.Errorf("registry did not round-trip: %+v", got)
	}
}

func TestLoadRegistry_MissingFile(t *testing.T) {
	r, err := LoadRegistry(t.TempDir())
	if err != nil {
		t.Fatalf("expected empty registry, got: %v", err)
	}
	if r.Version != 2 {
		t.Errorf("default version = %d, want 2", r.Version)
	}
	if r.Plugins == nil {
		t.Error("Plugins map should be initialized")
	}
}

func TestRegistryKeepsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, registryFile)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	in := `{
  "version": 2,
  "futureTop": {"a": 1},
  "plugins": {
    "other@m": [{"scope": "user", "installPath": "/o", "version": "1.0.0",
      "installedAt": "2026-07-27T06:23:39Z", "lastUpdated": "2026-11-10T19:15:50.617Z",
      "isLocal": true}],
    "mine@m": [{"scope": "user", "installPath": "/x", "version": "1.0.0", "futureEntry": "keep"}]
  }
}`
	if err := os.WriteFile(path, []byte(in), 0644); err != nil {
		t.Fatal(err)
	}

	r, err := LoadRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	r.Upsert("mine@m", InstallEntry{Scope: "user", InstallPath: "/y", Version: "2.0.0", InstalledAt: now})
	r.Upsert("new@m", InstallEntry{Scope: "user", InstallPath: "/n", Version: "1.0.0"})
	if err := r.Save(dir); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	plugins := out["plugins"].(map[string]any)
	other := plugins["other@m"].([]any)[0].(map[string]any)
	mine := plugins["mine@m"].([]any)[0].(map[string]any)
	fresh := plugins["new@m"].([]any)[0].(map[string]any)

	if out["futureTop"] == nil {
		t.Error("unknown top-level key dropped")
	}
	if other["lastUpdated"] != "2026-11-10T19:15:50.617Z" || other["isLocal"] != true {
		t.Errorf("untouched entry changed: %v", other)
	}
	if mine["futureEntry"] != "keep" || mine["installPath"] != "/y" {
		t.Errorf("upserted entry lost unknown key or update: %v", mine)
	}
	if mine["lastUpdated"] != "2026-12-09T00:00:00Z" {
		t.Errorf("lastUpdated = %v, want install time", mine["lastUpdated"])
	}
	if _, ok := fresh["installedAt"]; ok {
		t.Errorf("zero installedAt written: %v", fresh)
	}
}
