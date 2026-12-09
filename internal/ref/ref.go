// Package ref parses and validates what the user names on the command line
// and what apm.toml and apm.lock store: plugins (name@marketplace) and
// skills (name@owner/repo[:subpath]).
//
// Names, marketplaces and repo parts become path segments on disk, and the
// manifest and lock may come from a cloned repo, so every part is checked
// here before any path is built from it.
package ref

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

var segmentRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Segment checks that s can be used as a single path segment: no
// separators, not "." or "..". what names s in the error.
func Segment(what, s string) error {
	if s == "" {
		return fmt.Errorf("%s is empty", what)
	}
	if s == "." || s == ".." || !segmentRe.MatchString(s) {
		return fmt.Errorf("invalid %s %q: use letters, digits, '.', '_' and '-' only", what, s)
	}
	return nil
}

// Plugin names a plugin in a marketplace.
type Plugin struct {
	Name        string
	Marketplace string
}

// String returns the ID form, name@marketplace.
func (p Plugin) String() string { return p.Name + "@" + p.Marketplace }

func (p Plugin) validate() error {
	if err := Segment("plugin name", p.Name); err != nil {
		return err
	}
	return Segment("marketplace", p.Marketplace)
}

// ParsePluginID parses name@marketplace, as stored in apm.toml and apm.lock.
func ParsePluginID(id string) (Plugin, error) {
	name, mkt, ok := strings.Cut(id, "@")
	if !ok {
		return Plugin{}, fmt.Errorf("invalid plugin %q: want name@marketplace", id)
	}
	p := Plugin{Name: name, Marketplace: mkt}
	if err := p.validate(); err != nil {
		return Plugin{}, fmt.Errorf("plugin %q: %w", id, err)
	}
	return p, nil
}

// ParsePluginArg parses name@marketplace[@constraint]. The constraint
// defaults to "*".
func ParsePluginArg(arg string) (Plugin, string, error) {
	id, constraint := splitConstraint(arg)
	p, err := ParsePluginID(id)
	return p, constraint, err
}

// Skill names a skill folder in a GitHub repo.
type Skill struct {
	Name    string
	Repo    string // owner/repo
	Subpath string // slash-separated folder inside the repo, "" for the root
}

// String returns the ID form, name@owner/repo[:subpath].
func (s Skill) String() string {
	if s.Subpath == "" {
		return s.Name + "@" + s.Repo
	}
	return s.Name + "@" + s.Repo + ":" + s.Subpath
}

func (s Skill) validate() error {
	if err := Segment("skill name", s.Name); err != nil {
		return err
	}
	if err := Repo(s.Repo); err != nil {
		return err
	}
	if s.Subpath != "" {
		if strings.HasPrefix(s.Subpath, "/") || path.Clean(s.Subpath) != s.Subpath {
			return fmt.Errorf("invalid subpath %q: want a clean relative path", s.Subpath)
		}
		for part := range strings.SplitSeq(s.Subpath, "/") {
			if err := Segment("subpath part", part); err != nil {
				return err
			}
		}
	}
	return nil
}

// Repo checks owner/repo.
func Repo(repo string) error {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return fmt.Errorf("invalid repo %q: want owner/repo", repo)
	}
	if err := Segment("repo owner", owner); err != nil {
		return err
	}
	return Segment("repo name", name)
}

// ParseSkillID parses name@owner/repo[:subpath], as stored in apm.toml and
// apm.lock.
func ParseSkillID(id string) (Skill, error) {
	name, src, ok := strings.Cut(id, "@")
	if !ok {
		return Skill{}, fmt.Errorf("invalid skill %q: want name@owner/repo[:subpath]", id)
	}
	repo, sub, _ := strings.Cut(src, ":")
	s := Skill{Name: name, Repo: repo, Subpath: sub}
	if err := s.validate(); err != nil {
		return Skill{}, fmt.Errorf("skill %q: %w", id, err)
	}
	return s, nil
}

// ParseSkillArg parses name@owner/repo[:subpath][@constraint]. The
// constraint defaults to "*".
func ParseSkillArg(arg string) (Skill, string, error) {
	id, constraint := splitConstraint(arg)
	s, err := ParseSkillID(id)
	return s, constraint, err
}

// IsSkill reports whether arg names a skill rather than a plugin: the part
// after the first @ is a repo (has a "/"), which a marketplace ID never has.
func IsSkill(arg string) bool {
	_, src, ok := strings.Cut(arg, "@")
	if !ok {
		return false
	}
	src, _, _ = strings.Cut(src, "@")
	src, _, _ = strings.Cut(src, ":")
	return strings.Contains(src, "/")
}

// splitConstraint splits a trailing @constraint off an argument that has at
// least one @ before it.
func splitConstraint(arg string) (id, constraint string) {
	first := strings.Index(arg, "@")
	if first < 0 {
		return arg, "*"
	}
	if last := strings.LastIndex(arg, "@"); last > first {
		if c := arg[last+1:]; c != "" {
			return arg[:last], c
		}
		return arg[:last], "*"
	}
	return arg, "*"
}
