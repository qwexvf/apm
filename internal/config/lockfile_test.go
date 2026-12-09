package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEntriesUpsertGetRemove(t *testing.T) {
	var e Entries
	e.Upsert(Locked{ID: "figma@official", Version: "2.1.30"})
	e.Upsert(Locked{ID: "c@d"})
	e.Upsert(Locked{ID: "figma@official", Version: "2.2.0"})

	if got := e.Get("figma@official"); got == nil || got.Version != "2.2.0" {
		t.Fatalf("Get after update = %+v", got)
	}
	if len(e) != 2 {
		t.Errorf("Upsert created duplicate: %+v", e)
	}
	if !e.Remove("figma@official") || e.Get("figma@official") != nil || e.Get("c@d") == nil {
		t.Errorf("Remove: %+v", e)
	}
	if e.Remove("not-there") {
		t.Error("Remove reported a missing id")
	}
}

func TestLockSaveLoad(t *testing.T) {
	dir := t.TempDir()
	l := NewLock()
	l.Plugins.Upsert(Locked{ID: "caveman@caveman", Version: "v1", CommitSHA: "ef60", Integrity: "tree-sha256:abc"})
	l.Skills.Upsert(Locked{ID: "graphify@qwexvf/dotfiles:.claude/skills/graphify", Version: "main", CommitSHA: "ef60"})
	if err := l.Save(dir); err != nil {
		t.Fatal(err)
	}
	l2, err := LoadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p := l2.Plugins.Get("caveman@caveman"); p == nil || p.Integrity != "tree-sha256:abc" {
		t.Errorf("plugin did not round-trip: %+v", p)
	}
	if s := l2.Skills.Get("graphify@qwexvf/dotfiles:.claude/skills/graphify"); s == nil || s.CommitSHA != "ef60" {
		t.Errorf("skill did not round-trip: %+v", s)
	}
}

func TestLockSave_SortedAndStable(t *testing.T) {
	dir := t.TempDir()
	write := func(ids ...string) string {
		l := NewLock()
		for _, id := range ids {
			l.Plugins.Upsert(Locked{ID: id})
		}
		if err := l.Save(dir); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, LockFile))
		return string(b)
	}
	a := write("z@m", "a@m", "k@m")
	b := write("k@m", "z@m", "a@m")
	if a != b {
		t.Errorf("same entries, different files:\n%s\n---\n%s", a, b)
	}
	if strings.Index(a, `"a@m"`) > strings.Index(a, `"z@m"`) {
		t.Errorf("entries not sorted:\n%s", a)
	}
}

func TestLoadLock_DropsLegacyInstallPath(t *testing.T) {
	dir := t.TempDir()
	legacy := `[[plugin]]
  id = "caveman@caveman"
  version = "v1.9.1"
  commit_sha = "0d95"
  resolved_url = "https://github.com/juliusbrussee/caveman"
  install_path = "/home/someone/.claude/plugins/cache/caveman/caveman/v1.9.1"
  integrity = "sha256:147d"
`
	if err := os.WriteFile(filepath.Join(dir, LockFile), []byte(legacy), 0644); err != nil {
		t.Fatal(err)
	}
	l, err := LoadLock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p := l.Plugins.Get("caveman@caveman"); p == nil || p.Version != "v1.9.1" {
		t.Fatalf("legacy lock not read: %+v", l)
	}
	if err := l.Save(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, LockFile))
	if strings.Contains(string(b), "install_path") {
		t.Errorf("install_path kept:\n%s", b)
	}
}

func TestLoadLock_MissingFile(t *testing.T) {
	l, err := LoadLock(t.TempDir())
	if err != nil || len(l.Plugins) != 0 {
		t.Fatalf("missing file: %+v, %v", l, err)
	}
}
