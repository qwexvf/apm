package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/discover"
	"github.com/qwexvf/apm/internal/target"
)

// projectRootDepth bounds the walk under each discover.project_roots entry:
// deep enough for ~/projects/<org>/<group>/<repo>, shallow enough to stay fast.
const projectRootDepth = 4

var (
	skillsJSON   bool
	skillsExpand bool
)

var skillsCmd = &cobra.Command{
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
	RunE: func(cmd *cobra.Command, args []string) error {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		cwd, _ := os.Getwd()

		managed, disc := loadSkillContext(cwd)
		sources := skillSources(home, cwd, disc)
		skills, err := discover.Scan(sources, managed)
		if err != nil {
			return err
		}
		collisions := discover.Collisions(skills)

		if skillsJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(struct {
				Skills     []discover.Skill            `json:"skills"`
				Collisions map[string][]discover.Skill `json:"collisions"`
			}{skills, collisions})
		}
		return printSkills(skills, collisions, home)
	},
}

func init() {
	skillsCmd.Flags().BoolVar(&skillsJSON, "json", false, "print JSON")
	skillsCmd.Flags().BoolVar(&skillsExpand, "expand", false, "list each plugin skill instead of one line per plugin")
}

// loadSkillContext reads every apm manifest and lock that can apply here
// (user scope for each tool, and the current folder's): the install paths
// apm manages, and the merged [discover] settings.
func loadSkillContext(cwd string) ([]string, config.DiscoverConfig) {
	var managed []string
	var disc config.DiscoverConfig
	dirs := []string{
		target.Dir(target.Claude, "user"),
		target.Dir(target.OpenCode, "user"),
		cwd,
	}
	for _, d := range dirs {
		if lock, err := config.LoadLock(d); err == nil {
			for _, s := range lock.Skills {
				managed = append(managed, s.InstallPath)
			}
			for _, p := range lock.Plugins {
				managed = append(managed, p.Extracted...)
			}
		}
		if m, err := config.LoadManifest(d); err == nil {
			disc.Paths = append(disc.Paths, m.Discover.Paths...)
			disc.ProjectRoots = append(disc.ProjectRoots, m.Discover.ProjectRoots...)
		}
	}
	return managed, disc
}

func skillSources(home, cwd string, disc config.DiscoverConfig) []discover.Source {
	short := func(p string) string { return shortenHome(home, p) }
	claudeDir := target.Dir(target.Claude, "user")

	var srcs []discover.Source
	for _, d := range []string{
		target.SkillsDir(claudeDir),
		filepath.Join(home, ".agents", "skills"),
		target.SkillsDir(target.Dir(target.OpenCode, "user")),
	} {
		srcs = append(srcs, discover.Source{Place: short(d), Dir: d})
	}

	project := func(skillsDir string) discover.Source {
		repo := filepath.Dir(filepath.Dir(skillsDir))
		return discover.Source{Place: "project " + short(repo), Dir: skillsDir, Project: true}
	}
	if root := discover.ProjectRoot(cwd, home); root != "" {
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
		ids := make([]string, 0, len(reg.Plugins))
		for id := range reg.Plugins {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		for _, id := range ids {
			for _, e := range reg.Plugins[id] {
				srcs = append(srcs, discover.Source{
					Place: "plugin " + id, Dir: filepath.Join(e.InstallPath, "skills"), Plugin: true,
				})
			}
		}
	}
	return srcs
}

func printSkills(skills []discover.Skill, collisions map[string][]discover.Skill, home string) error {
	if len(skills) == 0 {
		fmt.Println("no skills found")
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

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SKILL\tKIND\tPLACE\tPATH")
	counts := map[discover.Kind]int{}
	pluginCount := map[string]int{}
	var pluginOrder []string
	for _, s := range skills {
		counts[s.Kind]++
		if s.Kind == discover.Plugin && !skillsExpand {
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
	fmt.Printf("\n%d skills: %s\n", len(skills), strings.Join(summary, ", "))

	if len(collisions) > 0 {
		names := make([]string, 0, len(collisions))
		for n := range collisions {
			names = append(names, n)
		}
		slices.Sort(names)
		fmt.Println("\n(!) same name, different files:")
		for _, n := range names {
			var places []string
			for _, s := range collisions[n] {
				places = append(places, s.Place)
			}
			fmt.Printf("  %s: %s\n", n, strings.Join(places, ", "))
		}
	}
	return nil
}

func shortenHome(home, p string) string {
	if home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && filepath.IsLocal(rel) {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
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
