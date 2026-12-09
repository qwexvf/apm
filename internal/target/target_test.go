package target

import (
	"path/filepath"
	"testing"
)

func TestParse(t *testing.T) {
	if tl, err := ParseTool("opencode"); err != nil || tl != OpenCode {
		t.Errorf("ParseTool: %q %v", tl, err)
	}
	if _, err := ParseTool("cursor"); err == nil {
		t.Error("unknown tool accepted")
	}
	if s, err := ParseScope(""); err != nil || s != User {
		t.Errorf("empty scope: %q %v", s, err)
	}
	if _, err := ParseScope("global"); err == nil {
		t.Error("unknown scope accepted")
	}
}

func TestDir(t *testing.T) {
	e := Env{Home: "/h", ConfigDir: "/h/.cfg", Cwd: "/p"}
	for _, c := range []struct {
		t    Tool
		s    Scope
		want string
	}{
		{Claude, User, "/h/.claude"},
		{OpenCode, User, "/h/.cfg/opencode"},
		{Claude, Local, "/p/.claude"},
		{OpenCode, Local, "/p/.opencode"},
	} {
		if got := e.Dir(c.t, c.s); got != filepath.FromSlash(c.want) {
			t.Errorf("Dir(%s, %s) = %q, want %q", c.t, c.s, got, c.want)
		}
	}
}
