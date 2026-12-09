package cmd

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwexvf/apm/internal/app"
	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/target"
)

// fakeGH resolves every ref to sha and serves files as every tarball.
type fakeGH struct {
	tags  []string
	sha   string
	files map[string]string
}

func (f *fakeGH) ListTags(context.Context, string, string) ([]string, error) { return f.tags, nil }
func (f *fakeGH) ResolveRef(context.Context, string, string, string) (string, error) {
	return f.sha, nil
}
func (f *fakeGH) LatestCommitSHA(context.Context, string, string) (string, error) { return f.sha, nil }
func (f *fakeGH) DownloadTarball(_ context.Context, _, _, _, destDir string) error {
	for rel, body := range f.files {
		p := filepath.Join(destDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0644); err != nil {
			return err
		}
	}
	return os.MkdirAll(destDir, 0755)
}

// harness runs apm commands against a temp project and home folder.
type harness struct {
	t   *testing.T
	env target.Env
	gh  *fakeGH
}

func newHarness(t *testing.T, gh *fakeGH) *harness {
	home := t.TempDir()
	return &harness{t: t, gh: gh, env: target.Env{Home: home, ConfigDir: filepath.Join(home, ".config"), Cwd: t.TempDir()}}
}

// run executes apm with --local and the given arguments.
func (h *harness) run(args ...string) (string, error) {
	h.t.Helper()
	root := NewRootCmd(Deps{
		NewGitHub: func(io.Writer) app.GitHub { return h.gh },
		Env:       func() (target.Env, error) { return h.env, nil },
	})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs(append([]string{"--local"}, args...))
	err := root.Execute()
	return out.String(), err
}

func (h *harness) mustRun(args ...string) string {
	h.t.Helper()
	out, err := h.run(args...)
	if err != nil {
		h.t.Fatalf("apm %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

func (h *harness) seedManifest(tool string, mkts map[string]string) {
	h.t.Helper()
	m := config.NewManifest()
	m.PluginManager.Scope = "local"
	m.PluginManager.Target = tool
	for id, repo := range mkts {
		m.Marketplaces[id] = config.MarketplaceSource{Source: "github", Repo: repo}
	}
	if err := m.Save(h.env.Cwd); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) lock() *config.Lock {
	h.t.Helper()
	l, err := config.LoadLock(h.env.Cwd)
	if err != nil {
		h.t.Fatal(err)
	}
	return l
}

func (h *harness) claudeDir() string { return h.env.Dir(target.Claude, target.Local) }

func (h *harness) pluginPath(name, mkt, version string) string {
	h.t.Helper()
	p, err := claude.PluginInstallPath(h.claudeDir(), ref.Plugin{Name: name, Marketplace: mkt}, version)
	if err != nil {
		h.t.Fatal(err)
	}
	return p
}

var figmaGH = func() *fakeGH {
	return &fakeGH{
		tags:  []string{"v2.1.0", "v2.0.0"},
		sha:   "deadbeefcafe1234567890abcdef1234567890ab",
		files: map[string]string{".claude-plugin/plugin.json": `{"name":"figma"}`},
	}
}

func TestAddPlugin(t *testing.T) {
	h := newHarness(t, figmaGH())
	h.seedManifest("", map[string]string{"official": "anthropics/claude-plugins-official"})
	h.mustRun("add", "figma@official@^2.1.0")

	m, _ := config.LoadManifest(h.env.Cwd)
	if m.Plugins["figma@official"] != "^2.1.0" {
		t.Errorf("manifest constraint = %q", m.Plugins["figma@official"])
	}
	locked := h.lock().Plugins.Get("figma@official")
	if locked == nil || locked.CommitSHA != h.gh.sha || locked.Version != "v2.1.0" {
		t.Fatalf("lock entry = %+v", locked)
	}
	if _, err := os.Stat(filepath.Join(h.pluginPath("figma", "official", "v2.1.0"), ".claude-plugin", "plugin.json")); err != nil {
		t.Errorf("plugin not installed: %v", err)
	}
	reg, _ := claude.LoadRegistry(h.claudeDir())
	if len(reg.Get("figma@official")) == 0 {
		t.Error("plugin not in registry")
	}
	lockText, _ := os.ReadFile(filepath.Join(h.env.Cwd, config.LockFile))
	if strings.Contains(string(lockText), h.env.Cwd) || strings.Contains(string(lockText), "install_path") {
		t.Errorf("lock holds machine paths:\n%s", lockText)
	}
}

func TestAddPlugin_UnknownMarketplace(t *testing.T) {
	h := newHarness(t, &fakeGH{})
	_, err := h.run("add", "figma@nope@^2.0.0")
	if err == nil || !strings.Contains(err.Error(), "unknown marketplace") {
		t.Errorf("got %v", err)
	}
}

func TestAdd_RejectsTraversal(t *testing.T) {
	h := newHarness(t, &fakeGH{sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.seedManifest("", map[string]string{"official": "o/r"})
	for _, arg := range []string{"../../../.ssh@o/r", "x@../../..", "s@o/r:../../etc"} {
		if _, err := h.run("add", arg); err == nil {
			t.Errorf("add %q accepted", arg)
		}
	}
}

func TestAddSkill(t *testing.T) {
	h := newHarness(t, &fakeGH{tags: []string{"v1.0.0"}, sha: "abcdef0123456789abcdef0123456789abcdef01", files: map[string]string{"SKILL.md": "---\nname: frontend\n---"}})
	h.mustRun("add", "frontend@vercel-labs/skills@*")

	m, _ := config.LoadManifest(h.env.Cwd)
	if m.Skills["frontend@vercel-labs/skills"] != "*" {
		t.Errorf("skill not in manifest: %+v", m.Skills)
	}
	if h.lock().Skills.Get("frontend@vercel-labs/skills") == nil {
		t.Error("skill not in lockfile")
	}
	if _, err := os.Stat(filepath.Join(h.claudeDir(), "skills", "frontend", "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not installed: %v", err)
	}
}

func TestAddSkill_OpenCodeTarget(t *testing.T) {
	h := newHarness(t, &fakeGH{tags: []string{"v1.0.0"}, sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.seedManifest("opencode", nil)
	h.mustRun("add", "frontend@vercel-labs/skills@*")
	if _, err := os.Stat(filepath.Join(h.env.Cwd, ".opencode", "skills", "frontend", "SKILL.md")); err != nil {
		t.Errorf("SKILL.md not at opencode path: %v", err)
	}
}

func TestAddPlugin_OpenCodeExtractsComponents(t *testing.T) {
	h := newHarness(t, &fakeGH{
		tags: []string{"v1.0.0"},
		sha:  "aaabbbcccdddeeefff1112223334445556667778",
		files: map[string]string{
			"skills/myskill/SKILL.md": "---\nname: myskill\n---",
			"agents/myagent.md":       "---\nname: myagent\n---",
		},
	})
	h.seedManifest("opencode", map[string]string{"myplug": "test/repo"})
	h.mustRun("add", "myplug@myplug@^1.0.0")

	for _, p := range []string{".opencode/skills/myskill/SKILL.md", ".opencode/agent/myagent.md"} {
		if _, err := os.Stat(filepath.Join(h.env.Cwd, p)); err != nil {
			t.Errorf("%s not extracted: %v", p, err)
		}
	}
	locked := h.lock().Plugins.Get("myplug@myplug")
	if locked == nil || len(locked.Extracted) != 2 || filepath.IsAbs(locked.Extracted[0]) {
		t.Errorf("Extracted = %+v, want 2 relative paths", locked)
	}

	h.mustRun("remove", "myplug@myplug")
	if _, err := os.Stat(filepath.Join(h.env.Cwd, ".opencode", "skills", "myskill")); err == nil {
		t.Error("extracted skill not removed")
	}
}

func TestRemovePlugin(t *testing.T) {
	h := newHarness(t, figmaGH())
	h.seedManifest("", map[string]string{"official": "anthropics/claude-plugins-official"})
	h.mustRun("add", "figma@official@^2.1.0")
	h.mustRun("remove", "figma@official")

	m, _ := config.LoadManifest(h.env.Cwd)
	if _, ok := m.Plugins["figma@official"]; ok {
		t.Error("plugin still in manifest")
	}
	if h.lock().Plugins.Get("figma@official") != nil {
		t.Error("plugin still in lockfile")
	}
	if _, err := os.Stat(h.pluginPath("figma", "official", "v2.1.0")); err == nil {
		t.Error("install dir still exists")
	}
}

func TestRemove_LegacyLockPathOutsideIsNotDeleted(t *testing.T) {
	h := newHarness(t, figmaGH())
	h.seedManifest("opencode", map[string]string{"m": "o/r"})
	victim := t.TempDir()
	os.WriteFile(filepath.Join(victim, "keep"), []byte("x"), 0644)

	l := config.NewLock()
	l.Plugins.Upsert(config.Locked{ID: "p@m", Version: "v1", Extracted: []string{victim}})
	if err := l.Save(h.env.Cwd); err != nil {
		t.Fatal(err)
	}
	m, _ := config.LoadManifest(h.env.Cwd)
	m.AddPlugin("p@m", "*")
	m.Save(h.env.Cwd)

	if _, err := h.run("remove", "p@m"); err == nil {
		t.Error("remove with an outside path succeeded")
	}
	if _, err := os.Stat(filepath.Join(victim, "keep")); err != nil {
		t.Error("folder outside the tool folder was deleted")
	}
}

func TestRemoveSkill(t *testing.T) {
	h := newHarness(t, &fakeGH{tags: []string{"v1.0.0"}, sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.mustRun("add", "frontend@vercel-labs/skills")
	h.mustRun("remove", "frontend@vercel-labs/skills")
	if h.lock().Skills.Get("frontend@vercel-labs/skills") != nil {
		t.Error("skill still in lockfile")
	}
	if _, err := os.Stat(filepath.Join(h.claudeDir(), "skills", "frontend")); err == nil {
		t.Error("skill dir still exists")
	}
}

func TestLockThenInstall(t *testing.T) {
	h := newHarness(t, &fakeGH{
		tags:  []string{"v2.1.0"},
		sha:   "deadbeef",
		files: map[string]string{".claude-plugin/plugin.json": `{}`, "SKILL.md": "x"},
	})
	h.seedManifest("", map[string]string{"official": "anthropics/claude-plugins-official"})
	m, _ := config.LoadManifest(h.env.Cwd)
	m.AddPlugin("figma@official", "^2.0.0")
	m.AddSkill("frontend@vercel-labs/skills", "*")
	m.Save(h.env.Cwd)

	h.mustRun("lock")
	if h.lock().Plugins.Get("figma@official") == nil || h.lock().Skills.Get("frontend@vercel-labs/skills") == nil {
		t.Fatal("not locked")
	}
	h.mustRun("install")
	if _, err := os.Stat(filepath.Join(h.pluginPath("figma", "official", "v2.1.0"), ".claude-plugin", "plugin.json")); err != nil {
		t.Error("plugin not installed from lockfile")
	}
	if _, err := os.Stat(filepath.Join(h.claudeDir(), "skills", "frontend", "SKILL.md")); err != nil {
		t.Error("skill not installed from lockfile")
	}
	if got := h.lock().Plugins.Get("figma@official").Integrity; !strings.HasPrefix(got, "tree-sha256:") {
		t.Errorf("install did not record integrity: %q", got)
	}
}

func TestInstall_InvalidLockEntryTouchesNothing(t *testing.T) {
	h := newHarness(t, &fakeGH{sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.seedManifest("", nil)
	os.WriteFile(filepath.Join(h.env.Cwd, config.LockFile), []byte(`[[skill]]
  id = "../../../victim@o/r"
  version = "v1"
  commit_sha = "abc"
`), 0644)
	victim := filepath.Join(h.env.Cwd, "..", "victim")
	if _, err := h.run("install"); err == nil {
		t.Error("install accepted a traversal skill name")
	}
	if _, err := os.Stat(victim); err == nil {
		t.Error("something was written outside the tool folder")
	}
}

func TestPrune_OnlyApmManaged(t *testing.T) {
	h := newHarness(t, figmaGH())
	h.seedManifest("", map[string]string{"official": "o/r"})
	h.mustRun("add", "figma@official@^2.1.0")

	old := h.pluginPath("figma", "official", "v1.0.0")
	foreign := filepath.Join(claude.CacheDir(h.claudeDir()), "other", "vercel", "0.45.1")
	handSkill := filepath.Join(h.claudeDir(), "skills", "my-own-skill")
	for _, d := range []string{old, foreign, handSkill} {
		os.MkdirAll(d, 0755)
	}

	out := h.mustRun("prune", "-f")
	if _, err := os.Stat(old); err == nil {
		t.Errorf("old version kept:\n%s", out)
	}
	for _, keep := range []string{foreign, handSkill, h.pluginPath("figma", "official", "v2.1.0")} {
		if _, err := os.Stat(keep); err != nil {
			t.Errorf("%s was pruned", keep)
		}
	}
}

func TestUpdate_DryRunListsSorted(t *testing.T) {
	h := newHarness(t, figmaGH())
	h.seedManifest("", map[string]string{"official": "o/r"})
	m, _ := config.LoadManifest(h.env.Cwd)
	m.AddPlugin("zeta@official", "*")
	m.AddPlugin("alpha@official", "*")
	m.Save(h.env.Cwd)

	out := h.mustRun("update", "--dry-run")
	if strings.Index(out, "alpha@official") > strings.Index(out, "zeta@official") {
		t.Errorf("updates not sorted:\n%s", out)
	}
	if h.lock().Plugins.Get("alpha@official") != nil {
		t.Error("dry run wrote the lock")
	}
}

func TestRemove_UnmanagedFails(t *testing.T) {
	h := newHarness(t, &fakeGH{})
	h.seedManifest("", nil)
	if _, err := h.run("remove", "nope@x"); err == nil || !strings.Contains(err.Error(), "not managed") {
		t.Errorf("got %v", err)
	}
}

func TestRemove_LastEntryLeavesCleanLock(t *testing.T) {
	h := newHarness(t, &fakeGH{tags: []string{"v1.0.0"}, sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.mustRun("add", "frontend@vercel-labs/skills")
	h.mustRun("remove", "frontend@vercel-labs/skills")
	data, _ := os.ReadFile(filepath.Join(h.env.Cwd, config.LockFile))
	if strings.TrimSpace(string(data)) != "" {
		t.Errorf("lock after removing everything:\n%s", data)
	}
}

func TestPrune_EmptyStagingIsNotListed(t *testing.T) {
	h := newHarness(t, &fakeGH{tags: []string{"v1.0.0"}, sha: "abc", files: map[string]string{"SKILL.md": "x"}})
	h.mustRun("add", "frontend@vercel-labs/skills")
	if out := h.mustRun("prune", "-f"); !strings.Contains(out, "nothing to prune") {
		t.Errorf("prune after a clean install:\n%s", out)
	}
}
