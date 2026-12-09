package marketplace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Source kinds a marketplace entry can name. Claude Code documents more
// (npm, archive, command); apm reports those as unsupported.
const (
	KindPath      = "path" // a folder of the marketplace repo
	KindGitHub    = "github"
	KindURL       = "url"
	KindGitSubdir = "git-subdir"
)

// Source says where a plugin's files are. For KindPath, Path is relative
// to the marketplace root; for the git kinds it is a folder of that repo.
// Paths are slash-separated, cleaned, and "" for the root.
type Source struct {
	Kind string
	Path string
	Repo string // github: owner/repo
	URL  string // url, git-subdir
	Ref  string // branch or tag
	SHA  string // full commit; wins over Ref
}

func (s *Source) UnmarshalJSON(data []byte) error {
	var str string
	if json.Unmarshal(data, &str) == nil {
		*s = Source{Kind: KindPath, Path: str}
		return nil
	}
	var o struct {
		Source string `json:"source"`
		Path   string `json:"path"`
		Repo   string `json:"repo"`
		URL    string `json:"url"`
		Ref    string `json:"ref"`
		SHA    string `json:"sha"`
	}
	if err := json.Unmarshal(data, &o); err != nil {
		return err
	}
	*s = Source{Kind: o.Source, Path: o.Path, Repo: o.Repo, URL: o.URL, Ref: o.Ref, SHA: o.SHA}
	return nil
}

// String describes the source for messages and the lock.
func (s Source) String() string {
	var b strings.Builder
	switch s.Kind {
	case KindPath:
		b.WriteString("./" + s.Path)
	case KindGitHub:
		b.WriteString("github " + s.Repo)
	default:
		b.WriteString(s.Kind + " " + s.URL)
	}
	if s.Kind != KindPath && s.Path != "" {
		b.WriteString(" " + s.Path)
	}
	if s.Ref != "" {
		b.WriteString(" ref " + s.Ref)
	}
	return b.String()
}

// Entry is one plugin in .claude-plugin/marketplace.json.
type Entry struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Author      author   `json:"author"`
	Version     string   `json:"version"`
	Skills      []string `json:"skills"`
	Source      Source   `json:"source"`
}

// cleanRel checks a relative path from a manifest and returns it cleaned,
// slash-separated, "" for the root. Like Claude Code, it refuses "..".
func cleanRel(what, p string) (string, error) {
	if strings.Contains(p, `\`) || path.IsAbs(p) {
		return "", fmt.Errorf("%s %q: must be a relative path", what, p)
	}
	c := path.Clean(strings.TrimPrefix(p, "./"))
	if c == "." {
		return "", nil
	}
	if !filepath.IsLocal(c) || slices.Contains(strings.Split(c, "/"), "..") {
		return "", fmt.Errorf("%s %q: leaves the repository", what, p)
	}
	return c, nil
}

// normalize resolves a bare name under pluginRoot and checks every path.
func (e *Entry) normalize(pluginRoot string) error {
	s := &e.Source
	if s.Kind == KindPath {
		p := s.Path
		bare := p != "." && !strings.HasPrefix(p, "./") && !strings.Contains(p, "/")
		if bare && pluginRoot != "" {
			p = path.Join(pluginRoot, p)
		} else if p != "." && !strings.HasPrefix(p, "./") {
			return fmt.Errorf("plugin %q: source %q must start with ./", e.Name, p)
		}
		s.Path = p
	}
	var err error
	if s.Path, err = cleanRel("plugin "+e.Name+" source path", s.Path); err != nil {
		return err
	}
	for i, sk := range e.Skills {
		if e.Skills[i], err = cleanRel("plugin "+e.Name+" skill", sk); err != nil {
			return err
		}
	}
	return nil
}

// Entry returns the marketplace entry for a plugin. A marketplace without
// marketplace.json is scanned for plugin folders, as before.
func (idx *Index) Entry(name string) (*Entry, error) {
	entries, err := idx.entries()
	if err != nil {
		return nil, err
	}
	for i := range entries {
		if entries[i].Name == name {
			return &entries[i], nil
		}
	}
	return nil, fmt.Errorf("plugin %q not found in marketplace %q (try: apm marketplace update)", name, idx.ID)
}

// entries lists every plugin; entries with invalid paths are dropped here
// and reported by Entry only when asked for by name.
func (idx *Index) entries() ([]Entry, error) {
	m, err := idx.readManifest()
	if errors.Is(err, os.ErrNotExist) {
		return idx.scanPluginDirs()
	}
	if err != nil {
		return nil, err
	}
	root := ""
	if m.Metadata.PluginRoot != "" {
		if root, err = cleanRel("metadata.pluginRoot", m.Metadata.PluginRoot); err != nil {
			return nil, err
		}
	}
	out := make([]Entry, 0, len(m.Plugins))
	for _, e := range m.Plugins {
		if e.Name == "" {
			continue
		}
		if err := e.normalize(root); err != nil {
			e.Source = Source{Kind: "invalid: " + err.Error()}
		}
		out = append(out, e)
	}
	return out, nil
}

// SkillDirs lists a plugin's skill folders, relative to its folder and
// slash-separated. A skills list in the marketplace entry or in plugin.json
// replaces the default skills/*/ (Claude Code shows only the listed ones);
// a listed folder without SKILL.md is searched one level down.
func SkillDirs(pluginDir string, declared []string) []string {
	declared = append(slices.Clone(declared), pluginJSONSkills(pluginDir)...)
	if len(declared) == 0 {
		declared = []string{"skills"}
	}
	var out []string
	for _, d := range declared {
		d, err := cleanRel("skill", d)
		if err != nil {
			continue
		}
		abs := filepath.Join(pluginDir, filepath.FromSlash(d))
		if isSkill(abs) {
			out = append(out, d)
			continue
		}
		children, err := os.ReadDir(abs)
		if err != nil {
			continue
		}
		for _, c := range children {
			if !strings.HasPrefix(c.Name(), ".") && isSkill(filepath.Join(abs, c.Name())) {
				out = append(out, path.Join(d, c.Name()))
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func isSkill(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, "SKILL.md"))
	return err == nil && !info.IsDir()
}

// pluginJSONSkills reads the skills paths of .claude-plugin/plugin.json,
// a string or a list.
func pluginJSONSkills(pluginDir string) []string {
	data, err := os.ReadFile(filepath.Join(pluginDir, ".claude-plugin", "plugin.json"))
	if err != nil {
		return nil
	}
	var m struct {
		Skills json.RawMessage `json:"skills"`
	}
	if json.Unmarshal(data, &m) != nil || len(m.Skills) == 0 {
		return nil
	}
	var one string
	if json.Unmarshal(m.Skills, &one) == nil {
		return []string{one}
	}
	var list []string
	json.Unmarshal(m.Skills, &list)
	return list
}

// PluginVersion is the version Claude Code names a plugin's cache folder
// after: plugin.json's version, else the marketplace entry's, else
// fallback (the commit cut to 12 characters).
func PluginVersion(pluginDir, entryVersion, fallback string) string {
	if meta, err := readPluginMeta(pluginDir); err == nil && meta.Version != "" {
		return meta.Version
	}
	if entryVersion != "" {
		return entryVersion
	}
	return fallback
}
