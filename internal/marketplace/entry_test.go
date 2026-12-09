package marketplace

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEntry_Sources(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, ".claude-plugin", "marketplace.json"), `{
  "metadata": {"pluginRoot": "./plugins"},
  "plugins": [
    {"name": "root", "source": "./", "skills": ["./skills/xlsx", "./skills/pdf"]},
    {"name": "bare", "source": "bare"},
    {"name": "ext", "source": "./external_plugins/ext"},
    {"name": "sub", "source": {"source": "git-subdir", "url": "https://github.com/o/r.git", "path": "plugins/sub", "ref": "main", "sha": "abc"}},
    {"name": "up", "source": "./../x"},
    {"name": "noslash", "source": "a/b"}
  ]}`)
	idx := New("m", "o/m", dir)
	cases := map[string]Source{
		"root": {Kind: KindPath, Path: ""},
		"bare": {Kind: KindPath, Path: "plugins/bare"},
		"ext":  {Kind: KindPath, Path: "external_plugins/ext"},
		"sub":  {Kind: KindGitSubdir, Path: "plugins/sub", URL: "https://github.com/o/r.git", Ref: "main", SHA: "abc"},
	}
	for name, want := range cases {
		e, err := idx.Entry(name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if e.Source != want {
			t.Errorf("%s: source %+v, want %+v", name, e.Source, want)
		}
	}
	if e, _ := idx.Entry("root"); !slices.Equal(e.Skills, []string{"skills/xlsx", "skills/pdf"}) {
		t.Errorf("skills = %q", e.Skills)
	}
	for _, name := range []string{"up", "noslash"} {
		e, err := idx.Entry(name)
		if err != nil || !strings.HasPrefix(e.Source.Kind, "invalid") {
			t.Errorf("%s: got %+v, %v; want an invalid source", name, e, err)
		}
	}
	if _, err := idx.Entry("missing"); err == nil {
		t.Error("missing plugin found")
	}
}

func TestSkillDirs(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"skills/a/SKILL.md", "skills/b/SKILL.md", "extra/c/SKILL.md", "one/SKILL.md"} {
		write(t, filepath.Join(dir, p), "x")
	}
	if got := SkillDirs(dir, nil); !slices.Equal(got, []string{"skills/a", "skills/b"}) {
		t.Errorf("default = %q", got)
	}
	if got := SkillDirs(dir, []string{"skills/a", "./extra", "../x"}); !slices.Equal(got, []string{"extra/c", "skills/a"}) {
		t.Errorf("listed = %q", got)
	}
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"skills": "./one"}`)
	if got := SkillDirs(dir, nil); !slices.Equal(got, []string{"one"}) {
		t.Errorf("plugin.json skills = %q", got)
	}
}
