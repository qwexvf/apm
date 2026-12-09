package config

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/qwexvf/apm/internal/fsutil"
)

const LockFile = "apm.lock"

// Lock is apm.lock. It is meant to be committed, so it holds nothing
// specific to one machine: install paths are derived from the tool folder
// and the entry's ID and version. Lock files written by apm 0.3 carry an
// install_path key; it is ignored on read and dropped on the next save.
type Lock struct {
	Plugins Entries `toml:"plugin,omitempty"`
	Skills  Entries `toml:"skill,omitempty"`
}

// Locked pins one plugin or skill.
type Locked struct {
	ID          string `toml:"id"`
	Version     string `toml:"version"`
	CommitSHA   string `toml:"commit_sha"`
	ResolvedURL string `toml:"resolved_url"`
	Integrity   string `toml:"integrity"`
	// Source describes where a plugin's files came from, as its marketplace
	// entry says; empty in locks from apm 0.3, which installed every plugin
	// from the root of its marketplace repo.
	Source string `toml:"source,omitempty"`
	// Subdir is the plugin's folder inside the repo at ResolvedURL.
	Subdir string `toml:"subdir,omitempty"`
	// SkillDirs is the skills list of the marketplace entry, relative to
	// the plugin folder.
	SkillDirs []string `toml:"skill_dirs,omitempty"`
	// Extracted lists the skills and agents copied out of a plugin for a
	// target without plugin support, relative to the tool folder.
	Extracted []string `toml:"extracted,omitempty"`
}

// Repo returns the owner/repo of ResolvedURL, or "".
func (l Locked) Repo() string {
	r, ok := strings.CutPrefix(l.ResolvedURL, "https://github.com/")
	if !ok {
		return ""
	}
	return r
}

// Entries is a list of locked items with unique IDs.
type Entries []Locked

// Get returns the entry for id, or nil.
func (e Entries) Get(id string) *Locked {
	for i := range e {
		if e[i].ID == id {
			return &e[i]
		}
	}
	return nil
}

// Upsert adds x or replaces the entry with the same ID.
func (e *Entries) Upsert(x Locked) {
	if cur := e.Get(x.ID); cur != nil {
		*cur = x
		return
	}
	*e = append(*e, x)
}

// Remove deletes the entry for id and reports whether there was one.
func (e *Entries) Remove(id string) bool {
	n := len(*e)
	*e = slices.DeleteFunc(*e, func(x Locked) bool { return x.ID == id })
	return len(*e) != n
}

func NewLock() *Lock {
	return &Lock{Plugins: Entries{}, Skills: Entries{}}
}

// LoadLock reads apm.lock from dir. A missing file is an empty lock.
func LoadLock(dir string) (*Lock, error) {
	path := filepath.Join(dir, LockFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewLock(), nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	l := NewLock()
	if _, err := toml.Decode(string(data), l); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	return l, nil
}

// Save writes the lock to dir/apm.lock with entries sorted by ID, so the
// file only changes when its content does.
func (l *Lock) Save(dir string) error {
	byID := func(a, b Locked) int { return cmp.Compare(a.ID, b.ID) }
	slices.SortFunc(l.Plugins, byID)
	slices.SortFunc(l.Skills, byID)
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(l); err != nil {
		return err
	}
	return fsutil.WriteAtomic(filepath.Join(dir, LockFile), buf.Bytes(), 0644)
}
