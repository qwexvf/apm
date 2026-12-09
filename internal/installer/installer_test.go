package installer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/integrity"
	"github.com/qwexvf/apm/internal/ref"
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

func inst(gh Downloader, dir string) *Installer { return &Installer{GH: gh, ToolDir: dir} }

var (
	figma = ref.Plugin{Name: "figma", Marketplace: "official"}
	foo   = ref.Skill{Name: "foo", Repo: "owner/repo"}
)

func TestInstallSkill_HappyPath_RepoRoot(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		"SKILL.md":  "---\nname: foo\n---\nbody",
		"README.md": "# foo",
	}}

	res, err := inst(gh, claudeDir).Skill(context.Background(), ref.Skill{Name: "foo", Repo: "owner/repo"}, src("v1.0.0"))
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

	res, err := inst(gh, claudeDir).Skill(context.Background(), ref.Skill{Name: "foo", Repo: "owner/repo", Subpath: "skills/foo"}, src("main"))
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

func TestRemoveWithin(t *testing.T) {
	base := t.TempDir()
	inside := filepath.Join(base, "skills", "foo")
	os.MkdirAll(inside, 0755)
	outside := t.TempDir()

	for _, p := range []string{outside, base, filepath.Join(base, "..")} {
		if err := RemoveWithin(base, p); err == nil {
			t.Errorf("RemoveWithin(%q) allowed", p)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Error("outside folder was deleted")
	}
	if err := RemoveWithin(base, inside); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inside); err == nil {
		t.Error("inside folder not deleted")
	}
}

func TestInstallSkill_MissingSKILLMD(t *testing.T) {
	claudeDir := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		"README.md": "no skill here",
	}}

	_, err := inst(gh, claudeDir).Skill(context.Background(), ref.Skill{Name: "foo", Repo: "owner/repo"}, src("v1"))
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

	_, err := inst(gh, claudeDir).Skill(context.Background(), ref.Skill{Name: "foo", Repo: "owner/repo", Subpath: "skills/nope"}, src("v1"))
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

	res, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "figma", Marketplace: "official"}, Source{Repo: "anthropics/figma", Version: "v2.1.0"})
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
	first, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "figma", Marketplace: "official"}, s)
	if err != nil {
		t.Fatal(err)
	}

	// second call with the recorded hash should skip the download
	s.Integrity = first.Integrity
	second, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "figma", Marketplace: "official"}, s)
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
	if _, err := inst(gh, t.TempDir()).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, Source{Repo: "nopath", Version: "v1"}); err == nil {
		t.Error("expected error for repo without /")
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
	if _, err := inst(gh, claudeDir).Skill(context.Background(), ref.Skill{Name: "foo", Repo: "owner/repo"}, src("v2")); err != nil {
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
	if _, err := inst(gh, t.TempDir()).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, s); err != nil {
		t.Fatal(err)
	}
	if _, err := inst(&fakeDownloader{files: map[string]string{"SKILL.md": "x"}}, t.TempDir()).Skill(context.Background(), ref.Skill{Name: "s", Repo: "o/r"}, s); err != nil {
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
	if _, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, s); err == nil {
		t.Fatal("expected integrity mismatch")
	}
	if _, err := os.Stat(mustPath(t, claudeDir, ref.Plugin{Name: "p", Marketplace: "m"}, "v1")); err == nil {
		t.Error("mismatched content left at install path")
	}

	skillDir := t.TempDir()
	sgh := &fakeDownloader{files: map[string]string{"SKILL.md": "x"}}
	if _, err := inst(sgh, skillDir).Skill(context.Background(), ref.Skill{Name: "s", Repo: "owner/repo"}, s); err == nil {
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
	first, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, s)
	if err != nil {
		t.Fatal(err)
	}

	// simulate an interrupted older install: a file is missing
	if err := os.Remove(filepath.Join(first.InstallPath, "commands", "a.md")); err != nil {
		t.Fatal(err)
	}
	s.Integrity = first.Integrity
	second, err := inst(gh, claudeDir).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, s)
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
	res, err := inst(gh, t.TempDir()).Plugin(context.Background(), ref.Plugin{Name: "p", Marketplace: "m"}, s)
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

	got, err := inst(nil, tool).ExtractComponents(cache, []string{"skills/mine", "skills/theirs"}, []string{"skills/mine"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "skills/mine" {
		t.Errorf("extracted %q, want only skills/mine", got)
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

func mustPath(t *testing.T, dir string, p ref.Plugin, v string) string {
	t.Helper()
	path, err := claude.PluginInstallPath(dir, p, v)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlugin_Subdir(t *testing.T) {
	tool := t.TempDir()
	gh := &fakeDownloader{files: map[string]string{
		".claude-plugin/marketplace.json":          `{}`,
		"plugins/figma/.claude-plugin/plugin.json": `{"name":"figma","version":"2.2.0"}`,
		"plugins/figma/skills/use/SKILL.md":        "x",
		"plugins/other/.claude-plugin/plugin.json": `{"name":"other"}`,
	}}
	res, err := inst(gh, tool).Plugin(context.Background(), figma, Source{
		Repo: "o/r", Subdir: "plugins/figma", CommitSHA: "0123456789abcdef0123",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Version != "2.2.0" || filepath.Base(res.InstallPath) != "2.2.0" {
		t.Errorf("version %q, path %s: want plugin.json's 2.2.0", res.Version, res.InstallPath)
	}
	for _, p := range []string{".claude-plugin/plugin.json", "skills/use/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(res.InstallPath, p)); err != nil {
			t.Errorf("%s missing", p)
		}
	}
	if _, err := os.Stat(filepath.Join(res.InstallPath, "plugins")); err == nil {
		t.Error("installed the whole repo, not the plugin folder")
	}
	want, _ := integrity.Tree(res.InstallPath)
	if res.Integrity != want {
		t.Error("integrity is not over the plugin folder")
	}
}

func TestPlugin_VersionFallbacks(t *testing.T) {
	cases := []struct {
		name, pluginJSON, entry, want string
	}{
		{"plugin.json wins", `{"version":"1.0.1"}`, "9.9.9", "1.0.1"},
		{"entry version", `{"name":"x"}`, "1.0.0", "1.0.0"},
		{"commit", ``, "", "0123456789ab"},
		{"unsafe version falls back to commit", `{"version":"../../x"}`, "", "0123456789ab"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"README.md": "x"}
			if c.pluginJSON != "" {
				files[".claude-plugin/plugin.json"] = c.pluginJSON
			}
			res, err := inst(&fakeDownloader{files: files}, t.TempDir()).Plugin(context.Background(), figma, Source{
				Repo: "o/r", CommitSHA: "0123456789abcdef0123", EntryVersion: c.entry,
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Version != c.want {
				t.Errorf("version %q, want %q", res.Version, c.want)
			}
		})
	}
}

func TestPlugin_SubdirMissing(t *testing.T) {
	gh := &fakeDownloader{files: map[string]string{"README.md": "x"}}
	_, err := inst(gh, t.TempDir()).Plugin(context.Background(), figma, Source{Repo: "o/r", Subdir: "plugins/nope", CommitSHA: "abc"})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("got %v", err)
	}
}

func TestSubdir_SymlinkedFolder(t *testing.T) {
	tree, outside := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(tree, "real"), 0755)
	os.Symlink(filepath.Join(tree, "real"), filepath.Join(tree, "inside"))
	os.Symlink(outside, filepath.Join(tree, "escape"))

	got, err := subdir(tree, "inside")
	if err != nil || got != filepath.Join(tree, "real") {
		t.Errorf("in-tree link: got %q, %v; want the real folder", got, err)
	}
	if _, err := subdir(tree, "escape"); err == nil {
		t.Error("link out of the tree accepted")
	}
}

// linkDownloader writes files, then symlinks (path → target).
type linkDownloader struct {
	files, links map[string]string
}

func (l *linkDownloader) DownloadTarball(ctx context.Context, owner, repo, ref, destDir string) error {
	if err := (&fakeDownloader{files: l.files}).DownloadTarball(ctx, owner, repo, ref, destDir); err != nil {
		return err
	}
	for p, target := range l.links {
		full := filepath.Join(destDir, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(full), 0755)
		if err := os.Symlink(target, full); err != nil {
			return err
		}
	}
	return nil
}

// A link that stays in the repo but leaves the chosen folder would point
// at the user's files once the folder is moved: ~/.claude/skills/x/leak
// -> ../../../.ssh/id_ed25519 is ~/.ssh/id_ed25519.
func TestSubdirLinksLeavingTheFolderAreRemoved(t *testing.T) {
	gh := &linkDownloader{
		files: map[string]string{
			"a/b/x/SKILL.md":   "x",
			"a/b/x/ok.md":      "x",
			".ssh/id_ed25519":  "repo file",
			"plugins/p/README": "x",
		},
		links: map[string]string{
			"a/b/x/leak":       "../../../.ssh/id_ed25519",
			"a/b/x/inside":     "ok.md",
			"plugins/p/leak":   "../../.ssh/id_ed25519",
			"plugins/p/inside": "README",
		},
	}
	tool := t.TempDir()
	res, err := inst(gh, tool).Skill(context.Background(), ref.Skill{Name: "x", Repo: "o/r", Subpath: "a/b/x"}, src("v1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(res.InstallPath, "leak")); err == nil {
		t.Error("skill: link leaving the folder kept")
	}
	if _, err := os.Stat(filepath.Join(res.InstallPath, "inside")); err != nil {
		t.Error("skill: link inside the folder removed")
	}

	pres, err := inst(gh, tool).Plugin(context.Background(), figma, Source{Repo: "o/r", Subdir: "plugins/p", CommitSHA: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(pres.InstallPath, "leak")); err == nil {
		t.Error("plugin: link leaving the folder kept")
	}
	if _, err := os.Stat(filepath.Join(pres.InstallPath, "inside")); err != nil {
		t.Error("plugin: link inside the folder removed")
	}
}
