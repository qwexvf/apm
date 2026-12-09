package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/integrity"
)

// fakeDownloader writes a pre-defined fixture tree into destDir instead of
// hitting the network. Each entry is "relative/path" → "file contents". A
// path ending in "/" creates an empty directory.
type fakeDownloader struct {
	files map[string]string
	refs  []string // refs requested, in order
}

func (f *fakeDownloader) DownloadTarball(_ context.Context, _, _, ref, destDir string) error {
	f.refs = append(f.refs, ref)
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}
	for rel, body := range f.files {
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		if strings.HasSuffix(rel, "/") {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, []byte(body), 0644); err != nil {
			return err
		}
	}
	return nil
}

func src(version string) Source { return Source{Repo: "owner/repo", Version: version} }

func TestInstallSkill_HappyPath_RepoRoot(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		"SKILL.md":  "---\nname: foo\n---\nbody",
		"README.md": "# foo",
	}}

	res, err := InstallSkill(context.Background(), gh, claudeDir, "foo", "", src("v1.0.0"))
	if err != nil {
		t.Fatalf("InstallSkill: %v", err)
	}

	wantPath := filepath.Join(claudeDir, "skills", "foo")
	if res.InstallPath != wantPath {
		t.Errorf("InstallPath = %q, want %q", res.InstallPath, wantPath)
	}
	if _, err := os.Stat(filepath.Join(wantPath, "SKILL.md")); err != nil {
		t.Error("SKILL.md not placed at install path")
	}
	want, _ := integrity.Tree(wantPath)
	if res.Integrity != want {
		t.Errorf("Integrity = %q, want tree hash of install dir %q", res.Integrity, want)
	}
}

func TestInstallSkill_HappyPath_Subpath(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		"skills/foo/SKILL.md": "---\nname: foo\n---",
		"skills/bar/SKILL.md": "---\nname: bar\n---",
		"README.md":           "# repo",
	}}

	res, err := InstallSkill(context.Background(), gh, claudeDir, "foo", "skills/foo", src("main"))
	if err != nil {
		t.Fatalf("InstallSkill: %v", err)
	}
	if _, err := os.Stat(filepath.Join(res.InstallPath, "SKILL.md")); err != nil {
		t.Error("SKILL.md not placed at install path from subpath")
	}
	// sibling subpath should NOT have leaked into install dir
	if _, err := os.Stat(filepath.Join(res.InstallPath, "..", "bar")); err == nil {
		t.Error("sibling subpath leaked alongside install dir")
	}
}

func TestInstallSkill_RejectTraversalSubpath(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{"SKILL.md": "x"}}

	bad := []string{"../etc", "foo/../../etc", "/abs/path"}
	for _, sp := range bad {
		_, err := InstallSkill(context.Background(), gh, claudeDir, "foo", sp, src("v1"))
		if err == nil {
			t.Errorf("subpath %q: expected rejection, got nil", sp)
		}
	}
}

func TestInstallSkill_MissingSKILLMD(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		"README.md": "no skill here",
	}}

	_, err := InstallSkill(context.Background(), gh, claudeDir, "foo", "", src("v1"))
	if err == nil {
		t.Fatal("expected error when SKILL.md absent")
	}
	// final dir should not exist
	if _, err := os.Stat(filepath.Join(claudeDir, "skills", "foo")); err == nil {
		t.Error("install dir created despite missing SKILL.md")
	}
}

func TestInstallSkill_SubpathNotFound(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{"SKILL.md": "x"}}

	_, err := InstallSkill(context.Background(), gh, claudeDir, "foo", "skills/nope", src("v1"))
	if err == nil {
		t.Fatal("expected error for missing subpath")
	}
}

func TestInstall_Plugin_HappyPath(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		".claude-plugin/plugin.json": `{"name":"figma"}`,
		"commands/foo.md":            "body",
	}}

	res, err := Install(context.Background(), gh, claudeDir, "official", "figma", Source{Repo: "anthropics/figma", Version: "v2.1.0"})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}

	want := filepath.Join(claudeDir, "plugins", "cache", "official", "figma", "v2.1.0")
	if res.InstallPath != want {
		t.Errorf("InstallPath = %q, want %q", res.InstallPath, want)
	}
	if _, err := os.Stat(filepath.Join(want, ".claude-plugin", "plugin.json")); err != nil {
		t.Error("plugin.json not at install path")
	}
	if !integrity.IsTree(res.Integrity) || res.Cached {
		t.Errorf("Integrity = %q, Cached = %v, want fresh tree hash", res.Integrity, res.Cached)
	}
}

func TestInstall_Plugin_CachedSkip(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		".claude-plugin/plugin.json": `{}`,
	}}

	s := Source{Repo: "anthropics/figma", Version: "v2.1.0"}
	first, err := Install(context.Background(), gh, claudeDir, "official", "figma", s)
	if err != nil {
		t.Fatal(err)
	}

	// second call with the recorded hash should skip the download
	s.Integrity = first.Integrity
	second, err := Install(context.Background(), gh, claudeDir, "official", "figma", s)
	if err != nil {
		t.Fatal(err)
	}
	if first.InstallPath != second.InstallPath {
		t.Error("cached call returned different path")
	}
	if !second.Cached || second.Integrity != first.Integrity || len(gh.refs) != 1 {
		t.Errorf("cached = %v, integrity = %q, downloads = %d; want cached, same hash, 1 download", second.Cached, second.Integrity, len(gh.refs))
	}
}

func TestInstall_Plugin_InvalidRepo(t *testing.T) {
	gh := &fakeDownloader{files: map[string]string{".claude-plugin/plugin.json": "{}"}}
	if _, err := Install(context.Background(), gh, t.TempDir(), "m", "p", Source{Repo: "nopath", Version: "v1"}); err == nil {
		t.Error("expected error for repo without /")
	}
}

func TestUninstall(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "to-remove")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(target); err != nil {
		t.Errorf("Uninstall existing: %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("Uninstall did not remove dir")
	}
	if err := Uninstall(target); err != nil {
		t.Errorf("Uninstall missing path: %v", err)
	}
	if err := Uninstall(""); err != nil {
		t.Errorf("Uninstall empty path: %v", err)
	}
}

func TestInstallSkill_OverwritesExisting(t *testing.T) {
	claudeDir := t.TempDir()
	final := filepath.Join(claudeDir, "skills", "foo")
	if err := os.MkdirAll(final, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(final, "stale.txt"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}

	gh := &fakeDownloader{files: map[string]string{
		"SKILL.md": "fresh",
	}}
	if _, err := InstallSkill(context.Background(), gh, claudeDir, "foo", "", src("v2")); err != nil {
		t.Fatalf("InstallSkill: %v", err)
	}

	if _, err := os.Stat(filepath.Join(final, "stale.txt")); err == nil {
		t.Error("stale file from previous install survived")
	}
	body, _ := os.ReadFile(filepath.Join(final, "SKILL.md"))
	if string(body) != "fresh" {
		t.Errorf("SKILL.md = %q, want %q", body, "fresh")
	}
}

func TestInstall_DownloadsLockedCommitNotTag(t *testing.T) {
	gh := &fakeDownloader{files: map[string]string{".claude-plugin/plugin.json": "{}"}}
	s := Source{Repo: "o/r", Version: "v1.0.0", CommitSHA: "0123456789abcdef0123456789abcdef01234567"}
	if _, err := Install(context.Background(), gh, t.TempDir(), "m", "p", s); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSkill(context.Background(), &fakeDownloader{files: map[string]string{"SKILL.md": "x"}}, t.TempDir(), "s", "", s); err != nil {
		t.Fatal(err)
	}
	if len(gh.refs) != 1 || gh.refs[0] != s.CommitSHA {
		t.Errorf("downloaded refs %q, want the locked commit", gh.refs)
	}
}

func TestInstall_IntegrityMismatchFailsAndKeepsNothing(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{".claude-plugin/plugin.json": "{}"}}
	s := Source{Repo: "o/r", Version: "v1", Integrity: integrity.Prefix + "00"}
	if _, err := Install(context.Background(), gh, claudeDir, "m", "p", s); err == nil {
		t.Fatal("expected integrity mismatch")
	}
	if _, err := os.Stat(claude.PluginInstallPath(claudeDir, "m", "p", "v1")); err == nil {
		t.Error("mismatched content left at install path")
	}

	skillDir := t.TempDir()
	sgh := &fakeDownloader{files: map[string]string{"SKILL.md": "x"}}
	if _, err := InstallSkill(context.Background(), sgh, skillDir, "s", "", s); err == nil {
		t.Fatal("expected skill integrity mismatch")
	}
	if _, err := os.Stat(filepath.Join(skillDir, "skills", "s")); err == nil {
		t.Error("mismatched skill left in place")
	}
}

func TestInstall_ReplacesPartialCacheDir(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{".claude-plugin/plugin.json": "{}", "commands/a.md": "a"}}
	s := Source{Repo: "o/r", Version: "v1"}
	first, err := Install(context.Background(), gh, claudeDir, "m", "p", s)
	if err != nil {
		t.Fatal(err)
	}

	// simulate an interrupted older install: a file is missing
	if err := os.Remove(filepath.Join(first.InstallPath, "commands", "a.md")); err != nil {
		t.Fatal(err)
	}
	s.Integrity = first.Integrity
	second, err := Install(context.Background(), gh, claudeDir, "m", "p", s)
	if err != nil {
		t.Fatal(err)
	}
	if second.Cached || len(gh.refs) != 2 {
		t.Errorf("damaged cache reused (cached=%v, downloads=%d)", second.Cached, len(gh.refs))
	}
	if _, err := os.Stat(filepath.Join(second.InstallPath, "commands", "a.md")); err != nil {
		t.Error("reinstall did not restore missing file")
	}
	if entries, _ := os.ReadDir(filepath.Join(claudeDir, "plugins", ".apm-staging")); len(entries) != 0 {
		t.Errorf("staging not cleaned: %v", entries)
	}
}

func TestInstall_LegacyHashIsReplacedNotChecked(t *testing.T) {
	gh := &fakeDownloader{files: map[string]string{".claude-plugin/plugin.json": "{}"}}
	s := Source{Repo: "o/r", Version: "v1", Integrity: "sha256:147da4ed"}
	res, err := Install(context.Background(), gh, t.TempDir(), "m", "p", s)
	if err != nil {
		t.Fatalf("legacy hash rejected: %v", err)
	}
	if !integrity.IsTree(res.Integrity) {
		t.Errorf("Integrity = %q, want tree hash", res.Integrity)
	}
}

func TestReplaceDir_RestoresOldOnFailure(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	if err := os.MkdirAll(dst, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dst, "keep"), []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	err := replaceDir(filepath.Join(dir, "missing-src"), dst, filepath.Join(dir, "backup"))
	if err == nil {
		t.Fatal("expected failure for missing src")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "keep")); string(b) != "old" {
		t.Error("old dir not restored after failed move")
	}
}

func TestExtractComponents_KeepsForeignFiles(t *testing.T) {
	cache, tool := t.TempDir(), t.TempDir()
	for rel, body := range map[string]string{
		"skills/mine/SKILL.md":   "plugin",
		"skills/theirs/SKILL.md": "plugin",
		"agents/a.md":            "plugin",
	} {
		p := filepath.Join(cache, rel)
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte(body), 0644)
	}
	// "theirs" and agent a.md already exist and belong to someone else;
	// "mine" was extracted by this plugin before
	mine := filepath.Join(tool, "skills", "mine")
	theirs := filepath.Join(tool, "skills", "theirs")
	agent := filepath.Join(tool, "agent", "a.md")
	for _, p := range []string{filepath.Join(mine, "SKILL.md"), filepath.Join(theirs, "SKILL.md"), agent} {
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte("user"), 0644)
	}

	got, err := ExtractComponents(cache, tool, []string{mine})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != mine {
		t.Errorf("extracted %q, want only %q", got, mine)
	}
	if b, _ := os.ReadFile(filepath.Join(mine, "SKILL.md")); string(b) != "plugin" {
		t.Error("owned skill not updated")
	}
	if b, _ := os.ReadFile(filepath.Join(theirs, "SKILL.md")); string(b) != "user" {
		t.Error("foreign skill overwritten")
	}
	if b, _ := os.ReadFile(agent); string(b) != "user" {
		t.Error("foreign agent overwritten")
	}
}
