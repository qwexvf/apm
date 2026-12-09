package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/discover"
	"github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/target"
)

// projectRootDepth bounds the walk under each discover.project_roots entry:
// deep enough for ~/projects/<org>/<group>/<repo>, shallow enough to stay fast.
const projectRootDepth = 4

func (r *root) skillsCmd() *cobra.Command {
	var asJSON, expand bool
	c := &cobra.Command{
		Use:   "skills",
		Short: "Show every installed skill, including ones apm did not install",
		Long: `Show every skill found in the tool folders (~/.claude/skills,
~/.agents/skills, ~/.config/opencode/skills), inside installed plugins, in
the current project's .claude/skills, and in the places listed under
[discover] in apm.toml. Nothing is changed.

  [discover]
    paths         = ["~/work/skills"]  # folders holding <name>/SKILL.md
    project_roots = ["~/projects"]     # searched for <repo>/.claude/skills`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			env, err := r.deps.Env()
			if err != nil {
				return err
			}
			managed, disc := loadSkillContext(env)
			skills, err := discover.Scan(skillSources(env, disc), managed)
			if err != nil {
				return err
			}
			collisions := discover.Collisions(skills)
			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				return enc.Encode(struct {
					Skills     []discover.Skill            `json:"skills"`
					Collisions map[string][]discover.Skill `json:"collisions"`
				}{skills, collisions})
			}
			return printSkills(out, skills, collisions, env.Home, expand)
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	c.Flags().BoolVar(&expand, "expand", false, "list each plugin skill instead of one line per plugin")
	return c
}

// loadSkillContext reads every apm manifest and lock that can apply here
// (user scope for each tool, and the current folder's): the paths apm
// installed, and the merged [discover] settings.
func loadSkillContext(env target.Env) ([]string, config.DiscoverConfig) {
	type place struct{ manifestDir, toolDir string }
	places := []place{
		{env.Dir(target.Claude, target.User), env.Dir(target.Claude, target.User)},
		{env.Dir(target.OpenCode, target.User), env.Dir(target.OpenCode, target.User)},
	}
	localTool := target.Claude
	if m, err := config.LoadManifest(env.Cwd); err == nil {
		if t, err := target.ParseTool(m.PluginManager.Target); err == nil {
			localTool = t
		}
	}
	places = append(places, place{env.Cwd, env.Dir(localTool, target.Local)})

	var managed []string
	var disc config.DiscoverConfig
	for _, pl := range places {
		if lock, err := config.LoadLock(pl.manifestDir); err == nil {
			for _, locked := range lock.Skills {
				if s, err := ref.ParseSkillID(locked.ID); err == nil {
					managed = append(managed, filepath.Join(target.SkillsDir(pl.toolDir), s.Name))
				}
			}
			for _, locked := range lock.Plugins {
				for _, rel := range locked.Extracted {
					if !filepath.IsAbs(rel) {
						rel = filepath.Join(pl.toolDir, filepath.FromSlash(rel))
					}
					managed = append(managed, rel)
				}
			}
		}
		if m, err := config.LoadManifest(pl.manifestDir); err == nil {
			disc.Paths = append(disc.Paths, m.Discover.Paths...)
			disc.ProjectRoots = append(disc.ProjectRoots, m.Discover.ProjectRoots...)
		}
	}
	return managed, disc
}

func skillSources(env target.Env, disc config.DiscoverConfig) []discover.Source {
	home := env.Home
	short := func(p string) string { return shortenHome(home, p) }
	claudeDir := env.Dir(target.Claude, target.User)

	var srcs []discover.Source
	for _, d := range []string{
		target.SkillsDir(claudeDir),
		filepath.Join(home, ".agents", "skills"),
		target.SkillsDir(env.Dir(target.OpenCode, target.User)),
	} {
		srcs = append(srcs, discover.Source{Place: short(d), Dir: d})
	}

	project := func(skillsDir string) discover.Source {
		repo := filepath.Dir(filepath.Dir(skillsDir))
		return discover.Source{Place: "project " + short(repo), Dir: skillsDir, Project: true}
	}
	if root := discover.ProjectRoot(env.Cwd, home); root != "" {
		srcs = append(srcs, project(filepath.Join(root, ".claude", "skills")))
	}
	for _, r := range disc.ProjectRoots {
		for _, d := range discover.ProjectSkillDirs(expandHome(home, r), projectRootDepth) {
			srcs = append(srcs, project(d))
		}
	}
	for _, p := range disc.Paths {
		d := expandHome(home, p)
		srcs = append(srcs, discover.Source{Place: short(d), Dir: d})
	}

	if reg, err := claude.LoadRegistry(claudeDir); err == nil {
		listed := marketplaceSkills(claudeDir)
		for _, id := range slices.Sorted(maps.Keys(reg.Plugins)) {
			for _, e := range reg.Plugins[id] {
				var dirs []string
				for _, rel := range marketplace.SkillDirs(e.InstallPath, listed(id)) {
					dirs = append(dirs, filepath.Join(e.InstallPath, filepath.FromSlash(rel)))
				}
				srcs = append(srcs, discover.Source{
					Place: "plugin " + id, Dir: e.InstallPath, Plugin: true, Skills: dirs,
				})
			}
		}
	}
	return srcs
}

// marketplaceSkills returns a lookup of the skills list a plugin's
// marketplace entry declares, read from the marketplace copies Claude Code
// keeps. Nothing is fetched; an unknown plugin has no list.
func marketplaceSkills(claudeDir string) func(id string) []string {
	km, _ := claude.LoadKnownMarketplaces(claudeDir)
	indexes := map[string]*marketplace.Index{}
	return func(id string) []string {
		p, err := ref.ParsePluginID(id)
		if err != nil {
			return nil
		}
		idx, ok := indexes[p.Marketplace]
		if !ok {
			if rec, found := km[p.Marketplace]; found && rec.InstallLocation != "" {
				idx = marketplace.New(p.Marketplace, rec.Source.Repo, rec.InstallLocation)
			}
			indexes[p.Marketplace] = idx
		}
		if idx == nil {
			return nil
		}
		e, err := idx.Entry(p.Name)
		if err != nil {
			return nil
		}
		return e.Skills
	}
}

func printSkills(out io.Writer, skills []discover.Skill, collisions map[string][]discover.Skill, home string, expand bool) error {
	if len(skills) == 0 {
		fmt.Fprintln(out, "no skills found")
		return nil
	}
	kindColor := map[discover.Kind]func(...any) string{
		discover.Managed:   color.New(color.FgGreen).SprintFunc(),
		discover.Symlink:   color.New(color.FgCyan).SprintFunc(),
		discover.Plugin:    color.New(color.Faint).SprintFunc(),
		discover.Unmanaged: color.New(color.FgYellow).SprintFunc(),
		discover.Broken:    color.New(color.FgRed).SprintFunc(),
	}
	short := func(p string) string { return shortenHome(home, p) }

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SKILL\tKIND\tPLACE\tPATH")
	counts := map[discover.Kind]int{}
	pluginCount := map[string]int{}
	var pluginOrder []string
	for _, s := range skills {
		counts[s.Kind]++
		if s.Kind == discover.Plugin && !expand {
			if pluginCount[s.Place] == 0 {
				pluginOrder = append(pluginOrder, s.Place)
			}
			pluginCount[s.Place]++
			continue
		}
		path := short(s.Path)
		if s.Target != "" {
			path += " -> " + short(s.Target)
		}
		name := s.Name
		if _, ok := collisions[s.Name]; ok {
			name += " (!)"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", name, kindColor[s.Kind](string(s.Kind)), s.Place, path)
	}
	for _, place := range pluginOrder {
		fmt.Fprintf(w, "%d skills\t%s\t%s\t%s\n", pluginCount[place], kindColor[discover.Plugin]("plugin"), place, "(--expand to list)")
	}
	if err := w.Flush(); err != nil {
		return err
	}

	var summary []string
	for _, k := range []discover.Kind{discover.Managed, discover.Symlink, discover.Unmanaged, discover.Plugin, discover.Broken} {
		if counts[k] > 0 {
			summary = append(summary, fmt.Sprintf("%d %s", counts[k], k))
		}
	}
	fmt.Fprintf(out, "\n%d skills: %s\n", len(skills), strings.Join(summary, ", "))

	if len(collisions) > 0 {
		names := make([]string, 0, len(collisions))
		for n := range collisions {
			names = append(names, n)
		}
		slices.Sort(names)
		fmt.Fprintln(out, "\n(!) same name, different files:")
		for _, n := range names {
			var places []string
			for _, s := range collisions[n] {
				places = append(places, s.Place)
			}
			fmt.Fprintf(out, "  %s: %s\n", n, strings.Join(places, ", "))
		}
	}
	return nil
}

func expandHome(home, p string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
