package cmd

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/app"
	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/pkg/version"
)

func (r *root) infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info <name@marketplace> | <name@owner/repo[:subpath]>",
		Short: "Show plugin or skill details",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if ref.IsSkill(args[0]) {
				s, _, err := ref.ParseSkillArg(args[0])
				if err != nil {
					return err
				}
				return skillInfo(cmd.OutOrStdout(), a, s)
			}
			p, _, err := ref.ParsePluginArg(args[0])
			if err != nil {
				return err
			}
			return pluginInfo(cmd.OutOrStdout(), a, p)
		},
	}
}

func pluginInfo(out io.Writer, a *app.App, p ref.Plugin) error {
	if err := a.RequireClaude("marketplace plugins"); err != nil {
		return err
	}
	repo, err := a.MarketplaceRepo(p.Marketplace)
	if err != nil {
		return err
	}
	km, err := claude.LoadKnownMarketplaces(a.ToolDir)
	if err != nil {
		return err
	}
	localPath := filepath.Join(claude.MarketplaceCacheDir(a.ToolDir), p.Marketplace)
	if rec, ok := km[p.Marketplace]; ok && rec.InstallLocation != "" {
		localPath = rec.InstallLocation
	}
	plugins, err := marketplace.New(p.Marketplace, repo, localPath).ListPlugins()
	if err != nil {
		return fmt.Errorf("read marketplace %q: %w", p.Marketplace, err)
	}
	var entry *marketplace.ListEntry
	for i := range plugins {
		if plugins[i].ID == p.String() {
			entry = &plugins[i]
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("plugin %q not found in marketplace %q", p.Name, p.Marketplace)
	}
	reg, err := claude.LoadRegistry(a.ToolDir)
	if err != nil {
		return err
	}

	fmt.Fprintf(out, "name:        %s\n", entry.Name)
	fmt.Fprintf(out, "id:          %s\n", entry.ID)
	fmt.Fprintf(out, "description: %s\n", entry.Description)
	fmt.Fprintf(out, "author:      %s\n", entry.Author)
	fmt.Fprintf(out, "marketplace: %s  (github.com/%s)\n", p.Marketplace, repo)
	fmt.Fprintf(out, "version:     %s\n", entry.Version)
	if locked := a.Lock.Plugins.Get(p.String()); locked != nil {
		fmt.Fprintf(out, "locked:      %s  (%s)\n", locked.Version, version.ShortSHA(locked.CommitSHA))
	}
	if entries := reg.Get(p.String()); len(entries) > 0 {
		fmt.Fprintf(out, "installed:   %s\n", entries[0].Version)
		fmt.Fprintf(out, "path:        %s\n", entries[0].InstallPath)
	}
	return nil
}

func skillInfo(out io.Writer, a *app.App, s ref.Skill) error {
	fmt.Fprintf(out, "name:        %s\n", s.Name)
	fmt.Fprintf(out, "id:          %s\n", s)
	fmt.Fprintf(out, "source:      github.com/%s\n", s.Repo)
	if s.Subpath != "" {
		fmt.Fprintf(out, "subpath:     %s\n", s.Subpath)
	}
	if constraint, ok := a.Manifest.Skills[s.String()]; ok {
		fmt.Fprintf(out, "constraint:  %s\n", constraint)
	}
	if locked := a.Lock.Skills.Get(s.String()); locked != nil {
		fmt.Fprintf(out, "locked:      %s  (%s)\n", locked.Version, version.ShortSHA(locked.CommitSHA))
	}
	if dir := a.Installer().SkillPath(s); exists(filepath.Join(dir, "SKILL.md")) {
		fmt.Fprintf(out, "installed:   yes\npath:        %s\n", dir)
	} else {
		fmt.Fprintln(out, "installed:   no")
	}
	return nil
}
