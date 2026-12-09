package claude

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const registryFile = "plugins/installed_plugins.json"

// Registry represents installed_plugins.json v2. Claude Code owns this file,
// so keys apm does not model are kept and written back unchanged.
type Registry struct {
	Version int
	Plugins map[string][]InstallEntry
	extra   map[string]json.RawMessage
}

// InstallEntry is one installation record for a plugin (one per scope).
type InstallEntry struct {
	Scope        string    `json:"scope"`
	ProjectPath  string    `json:"projectPath,omitempty"`
	InstallPath  string    `json:"installPath"`
	Version      string    `json:"version"`
	GitCommitSHA string    `json:"gitCommitSha,omitempty"`
	InstalledAt  time.Time `json:"installedAt,omitzero"`
	LastUpdated  time.Time `json:"lastUpdated,omitzero"`
	extra        map[string]json.RawMessage
}

func (r *Registry) UnmarshalJSON(data []byte) error {
	var known struct {
		Version int                       `json:"version"`
		Plugins map[string][]InstallEntry `json:"plugins"`
	}
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	extra, err := unknownKeys(data, "version", "plugins")
	if err != nil {
		return err
	}
	r.Version, r.Plugins, r.extra = known.Version, known.Plugins, extra
	return nil
}

func (r Registry) MarshalJSON() ([]byte, error) {
	return withExtra(struct {
		Version int                       `json:"version"`
		Plugins map[string][]InstallEntry `json:"plugins"`
	}{r.Version, r.Plugins}, r.extra)
}

type installEntryJSON InstallEntry

func (e *InstallEntry) UnmarshalJSON(data []byte) error {
	var known installEntryJSON
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	extra, err := unknownKeys(data, "scope", "projectPath", "installPath", "version", "gitCommitSha", "installedAt", "lastUpdated")
	if err != nil {
		return err
	}
	*e = InstallEntry(known)
	e.extra = extra
	return nil
}

func (e InstallEntry) MarshalJSON() ([]byte, error) {
	return withExtra(installEntryJSON(e), e.extra)
}

// unknownKeys returns the keys of the JSON object data other than known.
func unknownKeys(data []byte, known ...string) (map[string]json.RawMessage, error) {
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &all); err != nil {
		return nil, err
	}
	for _, k := range known {
		delete(all, k)
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all, nil
}

// withExtra marshals v and adds the extra keys. Fields of v win on conflict.
func withExtra(v any, extra map[string]json.RawMessage) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil || len(extra) == 0 {
		return data, err
	}
	merged := map[string]json.RawMessage{}
	maps.Copy(merged, extra)
	if err := json.Unmarshal(data, &merged); err != nil {
		return nil, err
	}
	return json.Marshal(merged)
}

// LoadRegistry reads installed_plugins.json from claudeDir.
func LoadRegistry(claudeDir string) (*Registry, error) {
	path := filepath.Join(claudeDir, registryFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &Registry{Version: 2, Plugins: map[string][]InstallEntry{}}, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	r := &Registry{}
	if err := json.Unmarshal(data, r); err != nil {
		return nil, fmt.Errorf("parse installed_plugins.json: %w", err)
	}
	if r.Plugins == nil {
		r.Plugins = map[string][]InstallEntry{}
	}
	return r, nil
}

// Save writes installed_plugins.json atomically.
func (r *Registry) Save(claudeDir string) error {
	path := filepath.Join(claudeDir, registryFile)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Upsert adds or replaces the entry for a plugin in e's scope. Keys apm does
// not model are carried over from the replaced entry, and LastUpdated
// defaults to InstalledAt.
func (r *Registry) Upsert(id string, e InstallEntry) {
	if e.LastUpdated.IsZero() {
		e.LastUpdated = e.InstalledAt
	}
	entries := r.Plugins[id]
	for i, existing := range entries {
		if existing.Scope == e.Scope && existing.ProjectPath == e.ProjectPath {
			if e.extra == nil {
				e.extra = existing.extra
			}
			entries[i] = e
			r.Plugins[id] = entries
			return
		}
	}
	r.Plugins[id] = append(entries, e)
}

// Remove deletes all entries for a plugin ID (or just the scoped one).
func (r *Registry) Remove(id, scope string) {
	entries := r.Plugins[id]
	kept := entries[:0]
	for _, e := range entries {
		if e.Scope != scope {
			kept = append(kept, e)
		}
	}
	if len(kept) == 0 {
		delete(r.Plugins, id)
	} else {
		r.Plugins[id] = kept
	}
}

// Get returns a copy of the entries for a plugin ID.
func (r *Registry) Get(id string) []InstallEntry {
	return slices.Clone(r.Plugins[id])
}
