// Package discover finds skills wherever they are installed, including ones
// apm did not install. It only reads.
package discover

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qwexvf/apm/internal/integrity"
)

// Kind says who looks after a skill.
type Kind string

const (
	Managed   Kind = "managed"   // in apm.lock
	Symlink   Kind = "symlink"   // a link into some other folder, often a repo
	Plugin    Kind = "plugin"    // shipped inside an installed plugin
	Unmanaged Kind = "unmanaged" // a plain folder nobody tracks
	Broken    Kind = "broken"    // a link whose target is gone
)

// Source is one folder that holds skills as <name>/SKILL.md.
type Source struct {
	Place   string // label shown to the user
	Dir     string
	Plugin  bool
	Project bool // a repo's .claude/skills, loaded only inside that repo
	// Skills, when set, are the only skill folders of the source (a
	// plugin whose manifest lists them); Dir is not read.
	Skills []string
}

// Skill is one skill folder found in a Source.
type Skill struct {
	Name    string `json:"name"`
	Kind    Kind   `json:"kind"`
	Place   string `json:"place"`
	Path    string `json:"path"`
	Target  string `json:"target,omitempty"` // resolved path when Path is a symlink
	Project bool   `json:"project,omitempty"`
}

// Scan lists the skills in every source. managed holds the install paths
// from apm.lock; a skill counts as managed when its path or its resolved
// path is one of them. Missing source folders are skipped.
func Scan(sources []Source, managed []string) ([]Skill, error) {
	own := map[string]bool{}
	for _, p := range managed {
		own[filepath.Clean(p)] = true
		if real, err := filepath.EvalSymlinks(p); err == nil {
			own[real] = true
		}
	}

	var out []Skill
	seen := map[string]bool{}
	for _, src := range sources {
		entries, err := sourceEntries(src)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := e.path
			if seen[p] {
				continue // the same folder reached through two sources
			}
			s, ok := inspect(src, p, e, own)
			if ok {
				seen[p] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

type entry struct {
	fs.DirEntry
	path string
}

// sourceEntries lists the candidate skill folders of a source. A missing
// or unreadable folder has none.
func sourceEntries(src Source) ([]entry, error) {
	if src.Skills != nil {
		var out []entry
		for _, p := range src.Skills {
			if info, err := os.Lstat(p); err == nil {
				out = append(out, entry{fs.FileInfoToDirEntry(info), p})
			}
		}
		return out, nil
	}
	des, err := os.ReadDir(src.Dir)
	if err != nil {
		if os.IsNotExist(err) || os.IsPermission(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]entry, len(des))
	for i, e := range des {
		out[i] = entry{e, filepath.Join(src.Dir, e.Name())}
	}
	return out, nil
}

func inspect(src Source, p string, e fs.DirEntry, own map[string]bool) (Skill, bool) {
	s := Skill{Name: e.Name(), Place: src.Place, Path: p, Project: src.Project}
	isLink := e.Type()&fs.ModeSymlink != 0
	if isLink {
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			s.Kind = Broken
			s.Target, _ = os.Readlink(p)
			return s, true
		}
		s.Target = real
	} else if !e.IsDir() {
		return s, false
	}
	if _, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil {
		return s, false
	}
	switch {
	case own[filepath.Clean(p)] || (s.Target != "" && own[s.Target]):
		s.Kind = Managed
	case src.Plugin:
		s.Kind = Plugin
	case isLink:
		s.Kind = Symlink
	default:
		s.Kind = Unmanaged
	}
	return s, true
}

// Collisions returns, per name, the skills that share it while holding
// different files. The same skill copied into several folders is not
// listed. Skills of two different projects never load together, so a
// project skill only counts against the shared folders, not against other
// projects. Plugin skills are left out: Claude Code prefixes them with the
// plugin name, so they do not clash.
func Collisions(skills []Skill) map[string][]Skill {
	byName := map[string][]Skill{}
	for _, s := range skills {
		if s.Kind != Plugin && s.Kind != Broken {
			byName[s.Name] = append(byName[s.Name], s)
		}
	}
	out := map[string][]Skill{}
	for name, group := range byName {
		shared := map[string]bool{}
		var clash []Skill
		for _, s := range group {
			if !s.Project {
				shared[treeSum(s)] = true
				clash = append(clash, s)
			}
		}
		differs := len(shared) > 1
		for _, s := range group {
			if s.Project && len(shared) > 0 && !shared[treeSum(s)] {
				clash = append(clash, s)
				differs = true
			}
		}
		if differs {
			out[name] = clash
		}
	}
	return out
}

func treeSum(s Skill) string {
	sum, err := integrity.Tree(cmpPath(s))
	if err != nil {
		return "unreadable:" + cmpPath(s)
	}
	return sum
}

func cmpPath(s Skill) string {
	if s.Target != "" {
		return s.Target
	}
	return s.Path
}

// ProjectSkillDirs walks root for .claude/skills folders, at most depth
// levels below root. It does not descend into hidden folders (other than
// .claude) or node_modules, which keeps a scan of ~/projects quick.
func ProjectSkillDirs(root string, depth int) []string {
	var found []string
	base := strings.Count(filepath.Clean(root), string(os.PathSeparator))
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if strings.Count(p, string(os.PathSeparator))-base > depth {
			return filepath.SkipDir
		}
		name := d.Name()
		if p != root && (name == "node_modules" || (strings.HasPrefix(name, ".") && name != ".claude")) {
			return filepath.SkipDir
		}
		if name == ".claude" {
			if info, err := os.Stat(filepath.Join(p, "skills")); err == nil && info.IsDir() {
				found = append(found, filepath.Join(p, "skills"))
			}
			return filepath.SkipDir
		}
		return nil
	})
	slices.Sort(found)
	return found
}

// ProjectRoot returns the nearest folder at or above dir that has
// .claude/skills, stopping at stop (normally the home folder, whose
// .claude/skills is the user folder, not a project). Empty if none.
func ProjectRoot(dir, stop string) string {
	dir, stop = filepath.Clean(dir), filepath.Clean(stop)
	for {
		if dir == stop {
			return ""
		}
		if info, err := os.Stat(filepath.Join(dir, ".claude", "skills")); err == nil && info.IsDir() {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}
