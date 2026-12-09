package integrity

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, dir, rel, body string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func hash(t *testing.T, dir string) string {
	t.Helper()
	h, err := Tree(dir)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestTree_SameContentSameHash(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		write(t, d, "SKILL.md", "x", 0644)
		write(t, d, "sub/run.sh", "echo", 0755)
	}
	if hash(t, a) != hash(t, b) {
		t.Error("identical trees hash differently")
	}
	if !IsTree(hash(t, a)) {
		t.Error("missing prefix")
	}
}

func TestTree_DetectsChanges(t *testing.T) {
	base := func() string {
		d := t.TempDir()
		write(t, d, "SKILL.md", "x", 0644)
		return d
	}
	ref := hash(t, base())

	changed := base()
	write(t, changed, "SKILL.md", "y", 0644)

	added := base()
	write(t, added, "extra", "", 0644)

	renamed := t.TempDir()
	write(t, renamed, "skill.md", "x", 0644)

	exec := t.TempDir()
	write(t, exec, "SKILL.md", "x", 0755)

	linked := base()
	if err := os.Symlink("SKILL.md", filepath.Join(linked, "l")); err != nil {
		t.Fatal(err)
	}

	for name, d := range map[string]string{
		"content": changed, "added": added, "renamed": renamed, "exec bit": exec, "symlink": linked,
	} {
		if hash(t, d) == ref {
			t.Errorf("%s change not detected", name)
		}
	}
}
