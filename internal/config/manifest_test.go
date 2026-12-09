package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManifestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	m := NewManifest()
	m.PluginManager.Scope = "user"
	m.AddPlugin("caveman@caveman", "*")
	m.AddSkill("frontend-design@vercel-labs/skills", "^1.0.0")
	m.Marketplaces["caveman"] = MarketplaceSource{Source: "github", Repo: "JuliusBrussee/caveman"}

	if err := m.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := os.Stat(dir + "/apm.toml"); err != nil {
		t.Fatal("apm.toml not created")
	}

	m2, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if m2.Plugins["caveman@caveman"] != "*" {
		t.Error("plugin not round-tripped")
	}
	if m2.Skills["frontend-design@vercel-labs/skills"] != "^1.0.0" {
		t.Error("skill not round-tripped")
	}
	if m2.Marketplaces["caveman"].Repo != "JuliusBrussee/caveman" {
		t.Error("marketplace not round-tripped")
	}
}

func TestManifestTargetRoundTrip(t *testing.T) {
	dir := t.TempDir()
	m := NewManifest()
	m.PluginManager.Target = "opencode"
	if err := m.Save(dir); err != nil {
		t.Fatalf("Save: %v", err)
	}

	m2, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}
	if got := m2.PluginManager.TargetOrDefault(); got != "opencode" {
		t.Errorf("target = %q, want opencode", got)
	}
}

func TestTargetOrDefault(t *testing.T) {
	var c PluginManagerConfig
	if got := c.TargetOrDefault(); got != "claude" {
		t.Errorf("empty target = %q, want claude", got)
	}
	c.Target = "opencode"
	if got := c.TargetOrDefault(); got != "opencode" {
		t.Errorf("target = %q, want opencode", got)
	}
}

func TestManifestDiscoverRoundTrip(t *testing.T) {
	dir := t.TempDir()
	m := NewManifest()
	if err := m.Save(dir); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, ManifestFile))
	if strings.Contains(string(data), "discover") {
		t.Errorf("empty discover section written:\n%s", data)
	}

	m.Discover.Paths = []string{"~/x/skills"}
	m.Discover.ProjectRoots = []string{"~/projects"}
	if err := m.Save(dir); err != nil {
		t.Fatal(err)
	}
	got, err := LoadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Discover.Paths) != 1 || got.Discover.ProjectRoots[0] != "~/projects" {
		t.Errorf("discover not kept: %+v", got.Discover)
	}
}
