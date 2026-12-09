package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/qwexvf/apm/internal/fsutil"
)

const ManifestFile = "apm.toml"

type MarketplaceSource struct {
	Source string `toml:"source"` // "github"
	Repo   string `toml:"repo"`   // "org/repo"
}

type Manifest struct {
	PluginManager PluginManagerConfig          `toml:"plugin_manager"`
	Plugins       map[string]string            `toml:"plugins"`
	Skills        map[string]string            `toml:"skills,omitempty"`
	Marketplaces  map[string]MarketplaceSource `toml:"marketplaces"`
	Discover      DiscoverConfig               `toml:"discover,omitempty"`
}

// DiscoverConfig adds places for apm skills to search, on top of the tool
// folders, plugins and the current project. A leading ~ means the home folder.
type DiscoverConfig struct {
	// Paths are extra folders that hold skills as <name>/SKILL.md.
	Paths []string `toml:"paths,omitempty"`
	// ProjectRoots are searched for <repo>/.claude/skills, a few levels deep.
	ProjectRoots []string `toml:"project_roots,omitempty"`
}

type PluginManagerConfig struct {
	Scope  string `toml:"scope"`            // "user" or "local"
	Target string `toml:"target,omitempty"` // "claude" (default) or "opencode"
}

// TargetOrDefault returns the configured target tool, defaulting to "claude".
func (c PluginManagerConfig) TargetOrDefault() string {
	if c.Target == "" {
		return "claude"
	}
	return c.Target
}

func NewManifest() *Manifest {
	return &Manifest{
		PluginManager: PluginManagerConfig{Scope: "user"},
		Plugins:       map[string]string{},
		Skills:        map[string]string{},
		Marketplaces:  map[string]MarketplaceSource{},
	}
}

// LoadManifest reads apm.toml from dir.
func LoadManifest(dir string) (*Manifest, error) {
	path := filepath.Join(dir, ManifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	m := NewManifest()
	if _, err := toml.Decode(string(data), m); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return m, nil
}

// Save writes the manifest to dir/apm.toml.
func (m *Manifest) Save(dir string) error {
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(m); err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(dir, ManifestFile), buf.Bytes(), 0644)
}

// AddPlugin adds or updates a plugin entry. An empty constraint means "*".
func (m *Manifest) AddPlugin(id, constraint string) { m.Plugins[id] = orAny(constraint) }

// AddSkill adds or updates a skill entry. An empty constraint means "*".
func (m *Manifest) AddSkill(id, constraint string) { m.Skills[id] = orAny(constraint) }

func orAny(c string) string {
	if c == "" {
		return "*"
	}
	return c
}
