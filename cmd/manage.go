package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/resolver"
	"github.com/qwexvf/apm/pkg/version"
)

func (r *root) initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Scaffold an apm.toml manifest",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			path := filepath.Join(a.ManifestDir, config.ManifestFile)
			if a.HasManifest {
				return fmt.Errorf("%s already exists", path)
			}
			// marketplaces are a Claude Code concept
			if a.IsClaude() {
				a.Manifest.Marketplaces[claude.OfficialMarketplace] = config.MarketplaceSource{
					Source: "github", Repo: claude.OfficialMarketplaceRepo,
				}
			}
			if err := os.MkdirAll(a.ManifestDir, 0755); err != nil {
				return err
			}
			if err := a.Manifest.Save(a.ManifestDir); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "created %s  (scope: %s, target: %s)\n", path, a.Scope, a.Tool)
			fmt.Fprintln(out, "\nNext steps:")
			fmt.Fprintln(out, "  apm add <plugin>@<marketplace>   # add a plugin")
			fmt.Fprintln(out, "  apm install                       # install from lockfile")
			return nil
		},
	}
}

func (r *root) addCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <name@marketplace[@constraint]> | <name@owner/repo[:subpath][@constraint]>",
		Short: "Add a plugin or skill to the manifest and install it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			ctx, cancel := networkContext(cmd)
			defer cancel()
			return a.Add(ctx, args[0])
		},
	}
}

func (r *root) removeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name@marketplace> | <name@owner/repo[:subpath]>",
		Short: "Remove a plugin or skill from the manifest and uninstall it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			return a.Remove(args[0])
		},
	}
}

func (r *root) installCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "install",
		Short: "Install everything in apm.lock at the locked commits",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			ctx, cancel := networkContext(cmd)
			defer cancel()
			return a.Install(ctx)
		},
	}
}

func (r *root) updateCmd() *cobra.Command {
	var dryRun, yes bool
	c := &cobra.Command{
		Use:   "update [name@marketplace | name@owner/repo[:subpath]]...",
		Short: "Update plugins and skills to the newest version their constraint allows",
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if err := requireManifest(a); err != nil {
				return err
			}
			ctx, cancel := networkContext(cmd)
			defer cancel()
			updates, failed, err := a.PlanUpdates(ctx, args)
			if err != nil {
				return err
			}
			// each failure was printed as it happened
			var checkErr error
			if len(failed) > 0 {
				checkErr = fmt.Errorf("%d item(s) could not be checked", len(failed))
			}
			out := cmd.OutOrStdout()
			if len(updates) == 0 {
				if checkErr != nil {
					return checkErr
				}
				fmt.Fprintln(out, "all items up to date")
				return nil
			}
			fmt.Fprintln(out, "\nupdates available:")
			for _, u := range updates {
				from := u.From
				if from == "" {
					from = "(not installed)"
				}
				fmt.Fprintf(out, "  %s  %s → %s  (%s)\n", u.ID, from, describeTarget(u.To), u.Constraint)
			}
			if dryRun {
				return checkErr
			}
			if !yes && !confirm(cmd, "\napply updates? [y/N]: ") {
				fmt.Fprintln(out, "aborted")
				return checkErr
			}
			return errors.Join(a.ApplyUpdates(ctx, updates), checkErr)
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "show updates without applying")
	c.Flags().BoolVarP(&yes, "yes", "y", false, "skip confirmation prompt")
	return c
}

func (r *root) lockCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "lock",
		Short: "Regenerate apm.lock from the manifest constraints",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			ctx, cancel := networkContext(cmd)
			defer cancel()
			return a.Relock(ctx)
		},
	}
}

func (r *root) syncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Repair tool state from apm.lock (no downloads)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			return a.Sync()
		},
	}
}

func (r *root) pruneCmd() *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "prune",
		Short: "Remove unused cached versions of apm-managed plugins",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if err := requireManifest(a); err != nil {
				return err
			}
			orphans, err := a.Orphans()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(orphans) == 0 {
				fmt.Fprintln(out, "nothing to prune")
				return nil
			}
			fmt.Fprintf(out, "%d orphaned dir(s):\n", len(orphans))
			var total int64
			for _, p := range orphans {
				size := dirSize(p)
				total += size
				fmt.Fprintf(out, "  %s  (%s)\n", p, formatBytes(size))
			}
			fmt.Fprintf(out, "total: %s\n", formatBytes(total))
			if !force && !confirm(cmd, "\nremove? [y/N]: ") {
				fmt.Fprintln(out, "aborted")
				return nil
			}
			return a.RemoveOrphans(orphans)
		},
	}
	c.Flags().BoolVarP(&force, "force", "f", false, "remove without confirmation")
	return c
}

// describeTarget describes what an update resolved to. A plugin's installed version
// is only known after download (it comes from its plugin.json), so this
// names the tag or commit instead of guessing it.
func describeTarget(r resolver.Result) string {
	short := version.ShortSHA(r.CommitSHA)
	if r.Version == short {
		return "commit " + short
	}
	return "tag " + r.Version + " (" + short + ")"
}

// confirm asks a yes/no question on the command's input.
func confirm(cmd *cobra.Command, prompt string) bool {
	fmt.Fprint(cmd.OutOrStdout(), prompt)
	line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	answer := strings.TrimSpace(line)
	return answer == "y" || answer == "Y"
}

func dirSize(path string) int64 {
	var size int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}
