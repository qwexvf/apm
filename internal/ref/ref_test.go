package ref

import "testing"

func TestParsePluginArg(t *testing.T) {
	cases := []struct {
		in, name, mkt, constraint string
		bad                       bool
	}{
		{in: "figma@official", name: "figma", mkt: "official", constraint: "*"},
		{in: "figma@official@^2.1.0", name: "figma", mkt: "official", constraint: "^2.1.0"},
		{in: "figma@official@", name: "figma", mkt: "official", constraint: "*"},
		{in: "figma", bad: true},
		{in: "@official", bad: true},
		{in: "figma@", bad: true},
		{in: "x@../../..", bad: true},
		{in: "../x@m", bad: true},
		{in: ".@m", bad: true},
		{in: "a/b@m", bad: true},
	}
	for _, c := range cases {
		p, con, err := ParsePluginArg(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("%q: want error, got %+v", c.in, p)
			}
			continue
		}
		if err != nil || p.Name != c.name || p.Marketplace != c.mkt || con != c.constraint {
			t.Errorf("%q: got %+v %q %v", c.in, p, con, err)
		}
		if p.String() != c.name+"@"+c.mkt {
			t.Errorf("%q: String() = %q", c.in, p.String())
		}
	}
}

func TestParseSkillArg(t *testing.T) {
	cases := []struct {
		in         string
		want       Skill
		constraint string
		bad        bool
	}{
		{in: "foo@o/r", want: Skill{Name: "foo", Repo: "o/r"}, constraint: "*"},
		{in: "foo@o/r:skills/foo@main", want: Skill{Name: "foo", Repo: "o/r", Subpath: "skills/foo"}, constraint: "main"},
		{in: "foo@o/r:.claude/skills/foo", want: Skill{Name: "foo", Repo: "o/r", Subpath: ".claude/skills/foo"}, constraint: "*"},
		{in: "../../../.ssh@o/r", bad: true},
		{in: "foo@o/r:../etc", bad: true},
		{in: "foo@o/r:a/../../b", bad: true},
		{in: "foo@o/r:/abs", bad: true},
		{in: "foo@o/r:a//b", bad: true},
		{in: "foo@noslash", bad: true},
		{in: "foo@o/..", bad: true},
		{in: "foo@o/r/x", bad: true},
	}
	for _, c := range cases {
		s, con, err := ParseSkillArg(c.in)
		if c.bad {
			if err == nil {
				t.Errorf("%q: want error, got %+v", c.in, s)
			}
			continue
		}
		if err != nil || s != c.want || con != c.constraint {
			t.Errorf("%q: got %+v %q %v", c.in, s, con, err)
		}
		if back, err := ParseSkillID(s.String()); err != nil || back != s {
			t.Errorf("%q: round trip got %+v %v", c.in, back, err)
		}
	}
}

func TestIsSkill(t *testing.T) {
	for in, want := range map[string]bool{
		"foo@o/r":            true,
		"foo@o/r:sub@v1":     true,
		"figma@official":     false,
		"figma@official@1.0": false,
		"figma":              false,
	} {
		if IsSkill(in) != want {
			t.Errorf("IsSkill(%q) = %v, want %v", in, !want, want)
		}
	}
}
