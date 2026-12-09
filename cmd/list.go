package cmd

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"text/tabwriter"

	"github.com/fatih/color"
	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/ref"
)

var (
	green  = color.New(color.FgGreen).SprintFunc()
	yellow = color.New(color.FgYellow).SprintFunc()
	orange = color.New(color.FgYellow, color.Bold).SprintFunc()
	dim    = color.New(color.Faint).SprintFunc()
)

func (r *root) listCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the plugins and skills in apm.toml and their state",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if err := requireManifest(a); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			m := a.Manifest
			if len(m.Plugins) == 0 && len(m.Skills) == 0 {
				fmt.Fprintln(out, "nothing in manifest")
				return nil
			}
			var reg *claude.Registry
			if a.IsClaude() {
				if reg, err = claude.LoadRegistry(a.ToolDir); err != nil {
					return err
				}
			}
			short := func(p string) string { return shortenHome(a.Env.Home, p) }

			if len(m.Plugins) > 0 {
				w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "PLUGIN\tVERSION\tCONSTRAINT\tSTATUS\tPATH")
				for _, id := range slices.Sorted(maps.Keys(m.Plugins)) {
					locked := a.Lock.Plugins.Get(id)
					version, status, path := "-", yellow("not installed"), dim("-")

					var entries []claude.InstallEntry
					if reg != nil {
						entries = reg.Get(id)
					}
					p, perr := ref.ParsePluginID(id)
					switch {
					case perr != nil:
						status = yellow("invalid: " + perr.Error())
					case len(entries) > 0:
						version, status, path = entries[0].Version, green("installed"), short(entries[0].InstallPath)
						// Claude Code's own updater changed it after apm locked it
						if locked != nil && locked.Version != version {
							status = orange("drift (lock " + locked.Version + ")")
						}
					case locked != nil:
						version = locked.Version
						if p2, err := a.Installer().PluginPath(p, locked.Version); err == nil && exists(p2) {
							status, path = orange("on disk"), short(p2)
						} else if !a.IsClaude() && len(locked.Extracted) > 0 {
							status = green("extracted")
						}
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", id, version, m.Plugins[id], status, path)
					if locked != nil {
						for _, rel := range locked.Extracted {
							fmt.Fprintf(w, "  ↳ component\t\t\t\t%s\n", rel)
						}
					}
				}
				if err := w.Flush(); err != nil {
					return err
				}
			}

			if len(m.Skills) > 0 {
				if len(m.Plugins) > 0 {
					fmt.Fprintln(out)
				}
				w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "SKILL\tVERSION\tCONSTRAINT\tSTATUS\tPATH")
				for _, id := range slices.Sorted(maps.Keys(m.Skills)) {
					version, status, path := "-", yellow("not installed"), dim("-")
					if locked := a.Lock.Skills.Get(id); locked != nil {
						version = locked.Version
					}
					if s, err := ref.ParseSkillID(id); err != nil {
						status = yellow("invalid: " + err.Error())
					} else if dir := a.Installer().SkillPath(s); exists(filepath.Join(dir, "SKILL.md")) {
						status, path = green("installed"), short(dir)
					}
					fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", id, version, m.Skills[id], status, path)
				}
				return w.Flush()
			}
			return nil
		},
	}
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// shortenHome shows paths under the home folder as ~/...
func shortenHome(home, p string) string {
	if home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && filepath.IsLocal(rel) {
		return "~/" + filepath.ToSlash(rel)
	}
	return p
}
