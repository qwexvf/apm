package resolver

import (
	"context"
	"testing"
)

type fakeGH struct {
	tags []string
	head string
}

func (f fakeGH) ListTags(context.Context, string, string) ([]string, error) { return f.tags, nil }
func (f fakeGH) ResolveRef(_ context.Context, _, _, ref string) (string, error) {
	return "sha-of-" + ref + "-0123456789", nil
}
func (f fakeGH) LatestCommitSHA(context.Context, string, string) (string, error) { return f.head, nil }

func TestResolve(t *testing.T) {
	head := "abcdef0123456789abcdef0123456789abcdef01"
	cases := []struct {
		name, constraint string
		tags             []string
		wantVersion      string
	}{
		{"latest picks newest semver", "*", []string{"v1.0.0", "v2.0.0", "nightly"}, "v2.0.0"},
		{"latest without semver tags uses default branch", "latest", []string{"nightly", "stable"}, "abcdef012345"},
		{"latest without tags uses default branch", "", nil, "abcdef012345"},
		{"constraint", "^1.0.0", []string{"v1.0.0", "v1.2.0", "v2.0.0"}, "v1.2.0"},
		{"branch pins its commit", "main", nil, "sha-of-main-"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Resolve(context.Background(), fakeGH{tags: c.tags, head: head}, "o/r", c.constraint)
			if err != nil {
				t.Fatal(err)
			}
			if res.Version != c.wantVersion {
				t.Errorf("version = %q, want %q", res.Version, c.wantVersion)
			}
		})
	}
	if _, err := Resolve(context.Background(), fakeGH{tags: []string{"v1.0.0"}}, "o/r", "^3.0.0"); err == nil {
		t.Error("unmatched constraint resolved")
	}
}
