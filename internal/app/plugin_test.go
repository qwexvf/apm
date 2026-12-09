package app

import "testing"

func TestGithubRepo(t *testing.T) {
	ok := map[string]string{
		"https://github.com/figma/mcp-server-guide.git": "figma/mcp-server-guide",
		"https://github.com/o/r":                        "o/r",
		"git@github.com:o/r.git":                        "o/r",
		"o/r":                                           "o/r",
	}
	for in, want := range ok {
		if got, found := githubRepo(in); !found || got != want {
			t.Errorf("githubRepo(%q) = %q, %v", in, got, found)
		}
	}
	for _, in := range []string{"https://gitlab.com/o/r.git", "https://github.com/o/r/tree/x", "o", "https://github.com/../r"} {
		if got, found := githubRepo(in); found {
			t.Errorf("githubRepo(%q) = %q, want refused", in, got)
		}
	}
}
