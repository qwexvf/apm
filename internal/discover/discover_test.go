package discover

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func skill(t *testing.T, dir, body string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func byName(skills []Skill) map[string]Skill {
	m := map[string]Skill{}
	for _, s := range skills {
		m[s.Place+"/"+s.Name] = s
	}
	return m
}

func TestScan_Kinds(t *testing.T) {
	root := t.TempDir()
	user := filepath.Join(root, "user")
	repo := skill(t, filepath.Join(root, "repo", "skill"), "linked")
	managedReal := skill(t, filepath.Join(root, "apm-store", "m"), "managed")

	skill(t, filepath.Join(user, "plain"), "x")
	skill(t, filepath.Join(user, ".staging", "hidden"), "x")
	if err := os.MkdirAll(filepath.Join(user, "no-skill-md"), 0755); err != nil {
		t.Fatal(err)
	}
	os.Symlink(repo, filepath.Join(user, "linked"))
	os.Symlink(managedReal, filepath.Join(user, "managed-link"))
	os.Symlink(filepath.Join(root, "gone"), filepath.Join(user, "broken"))
	plugin := filepath.Join(root, "plugin", "skills")
	skill(t, filepath.Join(plugin, "p"), "x")

	got, err := Scan([]Source{
		{Place: "user", Dir: user},
		{Place: "user-again", Dir: user}, // same folder twice: listed once
		{Place: "missing", Dir: filepath.Join(root, "nope")},
		{Place: "plugin", Dir: plugin, Plugin: true},
	}, []string{managedReal})
	if err != nil {
		t.Fatal(err)
	}
	m := byName(got)
	want := map[string]Kind{
		"user/plain":        Unmanaged,
		"user/linked":       Symlink,
		"user/managed-link": Managed,
		"user/broken":       Broken,
		"plugin/p":          Plugin,
	}
	if len(got) != len(want) {
		t.Errorf("got %d skills, want %d: %+v", len(got), len(want), got)
	}
	for k, kind := range want {
		if m[k].Kind != kind {
			t.Errorf("%s: kind %q, want %q", k, m[k].Kind, kind)
		}
	}
	if m["user/linked"].Target != repo {
		t.Errorf("symlink target = %q, want %q", m["user/linked"].Target, repo)
	}
}

func TestCollisions_OnlyDifferentContent(t *testing.T) {
	root := t.TempDir()
	same1 := skill(t, filepath.Join(root, "a", "same"), "x")
	same2 := skill(t, filepath.Join(root, "b", "same"), "x")
	diff1 := skill(t, filepath.Join(root, "a", "diff"), "x")
	diff2 := skill(t, filepath.Join(root, "b", "diff"), "y")
	plug := skill(t, filepath.Join(root, "p", "diff"), "z")

	got := Collisions([]Skill{
		{Name: "same", Kind: Unmanaged, Path: same1},
		{Name: "same", Kind: Unmanaged, Path: same2},
		{Name: "diff", Kind: Unmanaged, Path: diff1},
		{Name: "diff", Kind: Symlink, Path: "/link", Target: diff2},
		{Name: "diff", Kind: Plugin, Path: plug},
	})
	if _, ok := got["same"]; ok {
		t.Error("identical copies reported as a collision")
	}
	if len(got["diff"]) != 2 {
		t.Errorf("diff collision = %+v, want the two non-plugin skills", got["diff"])
	}
}

func TestProjectSkillDirs(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{
		"a/.claude/skills",
		"org/group/b/.claude/skills",
		"org/group/deep/er/c/.claude/skills", // too deep for depth 4
		"x/node_modules/pkg/.claude/skills",
		"x/.hidden/.claude/skills",
		"plain/.claude", // no skills dir
	} {
		if err := os.MkdirAll(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	got := ProjectSkillDirs(root, 4)
	want := []string{
		filepath.Join(root, "a", ".claude", "skills"),
		filepath.Join(root, "org", "group", "b", ".claude", "skills"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestProjectRoot_StopsAtHome(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0755)
	repo := filepath.Join(home, "projects", "r")
	os.MkdirAll(filepath.Join(repo, ".claude", "skills"), 0755)
	sub := filepath.Join(repo, "src", "pkg")
	os.MkdirAll(sub, 0755)
	other := filepath.Join(home, "elsewhere")
	os.MkdirAll(other, 0755)

	if got := ProjectRoot(sub, home); got != repo {
		t.Errorf("from subdir: %q, want %q", got, repo)
	}
	if got := ProjectRoot(other, home); got != "" {
		t.Errorf("outside any project: %q, want empty (home's own skills are not a project)", got)
	}
}

func TestCollisions_ProjectsOnlyAgainstShared(t *testing.T) {
	root := t.TempDir()
	user := skill(t, filepath.Join(root, "user", "s"), "x")
	sameAsUser := skill(t, filepath.Join(root, "p1", "s"), "x")
	differs := skill(t, filepath.Join(root, "p2", "s"), "y")
	onlyProjA := skill(t, filepath.Join(root, "p1", "t"), "a")
	onlyProjB := skill(t, filepath.Join(root, "p2", "t"), "b")

	got := Collisions([]Skill{
		{Name: "s", Kind: Unmanaged, Path: user},
		{Name: "s", Kind: Unmanaged, Path: sameAsUser, Project: true},
		{Name: "s", Kind: Unmanaged, Path: differs, Project: true},
		{Name: "t", Kind: Unmanaged, Path: onlyProjA, Project: true},
		{Name: "t", Kind: Unmanaged, Path: onlyProjB, Project: true},
	})
	if _, ok := got["t"]; ok {
		t.Error("two projects' skills reported as a collision")
	}
	if len(got["s"]) != 2 || got["s"][1].Path != differs {
		t.Errorf("s = %+v, want the user skill and the differing project skill", got["s"])
	}
}
