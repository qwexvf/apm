package marketplace

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestListPlugins_Manifest(t *testing.T) {
	dir := t.TempDir()
	// shapes seen in anthropics/claude-plugins-official: author as object,
	// string or missing; source as a path or an object pointing elsewhere
	write(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), `{
  "name": "m",
  "plugins": [
    {"name": "zeta", "description": "z", "author": {"name": "Zed", "email": "z@example.com"}, "source": "./plugins/zeta"},
    {"name": "figma", "source": {"source": "url", "url": "https://github.com/figma/x.git", "sha": "abc"}},
    {"name": "alpha", "author": "Al", "version": "1.2.0", "source": "./"}
  ]
}`)
	got, err := New("m", "o/r", dir).ListPlugins()
	if err != nil {
		t.Fatal(err)
	}
	want := []ListEntry{
		{Name: "alpha", ID: "alpha@m", Author: "Al", Version: "1.2.0"},
		{Name: "figma", ID: "figma@m"},
		{Name: "zeta", ID: "zeta@m", Description: "z", Author: "Zed"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestListPlugins_ScanWithoutManifest(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "plugins", "b", ".claude-plugin", "plugin.json"), `{"name":"b","author":{"name":"B"}}`)
	write(t, filepath.Join(dir, "plugins", "a", ".claude-plugin", "plugin.json"), `{"author":"A"}`)
	write(t, filepath.Join(dir, "plugins", "nojson", "README.md"), "x")

	got, err := New("m", "o/r", dir).ListPlugins()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "a" || got[0].Author != "A" || got[1].Author != "B" {
		t.Errorf("got %+v", got)
	}
}

func TestListPlugins_BadManifestIsAnError(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), `{"plugins": [`)
	if _, err := New("m", "o/r", dir).ListPlugins(); err == nil {
		t.Error("broken marketplace.json accepted")
	}
}
