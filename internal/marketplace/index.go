package marketplace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// PluginMeta is the part of a plugin's .claude-plugin/plugin.json that
// apm shows.
type PluginMeta struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Author      author `json:"author"`
	Version     string `json:"version"`
}

// author is a plain string in older plugins and {"name": ...} in the
// current schema; both decode to the name.
type author string

func (a *author) UnmarshalJSON(data []byte) error {
	var s string
	if json.Unmarshal(data, &s) == nil {
		*a = author(s)
		return nil
	}
	var o struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return err
	}
	*a = author(o.Name)
	return nil
}

// manifest is .claude-plugin/marketplace.json, the marketplace's own list
// of its plugins.
type manifest struct {
	Metadata struct {
		PluginRoot string `json:"pluginRoot"`
	} `json:"metadata"`
	Plugins []Entry `json:"plugins"`
}

// ListEntry is one plugin available in a marketplace.
type ListEntry struct {
	Name        string
	ID          string // "name@marketplace"
	Description string
	Author      string
	Version     string
}

// UpdateResult is returned by EnsureCloned with change details.
type UpdateResult struct {
	LocalPath string
	OldSHA    string // empty if freshly cloned
	NewSHA    string
	Cloned    bool // true if this was a fresh clone vs pull
}

// Index manages a local git clone of a marketplace repo.
type Index struct {
	ID        string // e.g. "claude-plugins-official"
	Repo      string // e.g. "anthropics/claude-plugins-official"
	LocalPath string // e.g. ~/.claude/plugins/marketplaces/claude-plugins-official
}

// New creates an Index for a marketplace.
func New(id, repo, localPath string) *Index {
	return &Index{ID: id, Repo: repo, LocalPath: localPath}
}

// EnsureCloned clones the marketplace repo if not present, or fast-forwards.
// Returns an UpdateResult with before/after SHAs and the local path.
func (idx *Index) EnsureCloned(ctx context.Context) (*UpdateResult, error) {
	res := &UpdateResult{LocalPath: idx.LocalPath}

	if _, err := os.Stat(filepath.Join(idx.LocalPath, ".git")); err == nil {
		res.OldSHA = idx.headSHA(ctx)
		if err := idx.pull(ctx); err != nil {
			return nil, err
		}
		res.NewSHA = idx.headSHA(ctx)
		return res, nil
	}

	// directory exists but has no .git — stale or partial; remove and re-clone
	if _, err := os.Stat(idx.LocalPath); err == nil {
		if err := os.RemoveAll(idx.LocalPath); err != nil {
			return nil, fmt.Errorf("remove stale dir %s: %w", idx.LocalPath, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(idx.LocalPath), 0755); err != nil {
		return nil, err
	}
	url := "https://github.com/" + idx.Repo + ".git"
	cmd := exec.CommandContext(ctx, "git", "clone", "--depth=1", url, idx.LocalPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("clone %s: %s", url, strings.TrimSpace(string(out)))
	}
	res.Cloned = true
	res.NewSHA = idx.headSHA(ctx)
	return res, nil
}

func (idx *Index) pull(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "git", "-C", idx.LocalPath, "pull", "--ff-only")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pull %s: %s", idx.Repo, strings.TrimSpace(string(out)))
	}
	return nil
}

func (idx *Index) headSHA(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "git", "-C", idx.LocalPath, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ListPlugins returns the plugins the marketplace offers, sorted by name.
// It reads .claude-plugin/marketplace.json; only a marketplace without one
// is scanned for plugin folders. The manifest is the source Claude Code
// uses, and it also lists plugins whose files live in other repos.
func (idx *Index) ListPlugins() ([]ListEntry, error) {
	entries, err := idx.entries()
	if err != nil {
		return nil, err
	}
	result := make([]ListEntry, 0, len(entries))
	for _, e := range entries {
		result = append(result, ListEntry{
			Name:        e.Name,
			ID:          e.Name + "@" + idx.ID,
			Description: e.Description,
			Author:      string(e.Author),
			Version:     e.Version,
		})
	}
	slices.SortFunc(result, func(a, b ListEntry) int { return strings.Compare(a.Name, b.Name) })
	return result, nil
}

func (idx *Index) readManifest() (*manifest, error) {
	path := filepath.Join(idx.LocalPath, ".claude-plugin", "marketplace.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &m, nil
}

// scanPluginDirs finds folders holding .claude-plugin/plugin.json, under
// plugins/ or else at the top level.
func (idx *Index) scanPluginDirs() ([]Entry, error) {
	sub := "plugins"
	entries, err := os.ReadDir(filepath.Join(idx.LocalPath, sub))
	if err != nil {
		sub = ""
		if entries, err = os.ReadDir(idx.LocalPath); err != nil {
			return nil, fmt.Errorf("read marketplace dir: %w", err)
		}
	}
	var result []Entry
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		rel := path.Join(sub, e.Name())
		meta, err := readPluginMeta(filepath.Join(idx.LocalPath, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		name := meta.Name
		if name == "" {
			name = e.Name()
		}
		result = append(result, Entry{
			Name: name, Description: meta.Description, Author: meta.Author, Version: meta.Version,
			Source: Source{Kind: KindPath, Path: rel},
		})
	}
	return result, nil
}

// readPluginMeta reads .claude-plugin/plugin.json from a plugin directory.
func readPluginMeta(dir string) (*PluginMeta, error) {
	path := filepath.Join(dir, ".claude-plugin", "plugin.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := &PluginMeta{}
	if err := json.Unmarshal(data, m); err != nil {
		return nil, err
	}
	return m, nil
}
