package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
)

func TestFindOrphans_OnlyApmManaged(t *testing.T) {
	toolDir := t.TempDir()
	cache := claude.CacheDir(toolDir)
	mk := func(parts ...string) string {
		p := filepath.Join(append([]string{toolDir}, parts...)...)
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
		return p
	}

	locked := mk("plugins", "cache", "m", "mine", "v2")
	oldMine := mk("plugins", "cache", "m", "mine", "v1")
	liveMine := mk("plugins", "cache", "m", "mine", "v3") // Claude Code updated it outside apm
	foreign := mk("plugins", "cache", "official", "vercel", "0.45.1")
	handSkill := mk("skills", "my-own-skill")
	staging := mk("skills", ".staging")

	lock := config.NewLock()
	lock.Upsert(config.LockedPlugin{ID: "mine@m", Version: "v2", InstallPath: locked})
	reg := &claude.Registry{Version: 2, Plugins: map[string][]claude.InstallEntry{
		"mine@m":          {{Scope: "user", InstallPath: liveMine}},
		"vercel@official": {{Scope: "user", InstallPath: foreign}},
	}}

	got, err := findOrphans(lock, toolDir, reg)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{oldMine, staging}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("orphans = %q, want %q", got, want)
	}
	for _, keep := range []string{locked, liveMine, foreign, handSkill, cache} {
		if slices.Contains(got, keep) {
			t.Errorf("%s must not be pruned", keep)
		}
	}
}
