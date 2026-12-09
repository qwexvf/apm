package cmd

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/marketplace"
)

func (r *root) searchCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "search [query]",
		Short: "Search available plugins across marketplaces",
		RunE: func(cmd *cobra.Command, args []string) error {
			query := strings.Join(args, " ")

			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if err := a.RequireClaude("search"); err != nil {
				return err
			}
			m := a.Manifest
			claudeDir := a.ToolDir
			km, err := claude.LoadKnownMarketplaces(claudeDir)
			if err != nil {
				return err
			}

			// merge manifest marketplaces
			for id, ms := range m.Marketplaces {
				if _, exists := km[id]; !exists {
					km.Add(id, ms.Repo, "")
				}
			}

			out := cmd.OutOrStdout()
			if len(km) == 0 {
				fmt.Fprintln(out, "no marketplaces registered: run apm marketplace add")
				return nil
			}

			w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "PLUGIN ID\tDESCRIPTION\tAUTHOR")

			mktplaceDir := claude.MarketplaceCacheDir(claudeDir)
			for _, id := range slices.Sorted(maps.Keys(km)) {
				rec := km[id]
				localPath := rec.InstallLocation
				if localPath == "" {
					localPath = filepath.Join(mktplaceDir, id)
				}

				idx := marketplace.New(id, rec.Source.Repo, localPath)
				plugins, err := idx.ListPlugins()
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: could not read marketplace %q (try: apm marketplace update)\n", id)
					continue
				}

				for _, p := range plugins {
					if query != "" && !strings.Contains(strings.ToLower(p.Name+" "+p.Description), strings.ToLower(query)) {
						continue
					}
					desc := p.Description
					if runes := []rune(desc); len(runes) > 60 {
						desc = string(runes[:57]) + "..."
					}
					fmt.Fprintf(w, "%s\t%s\t%s\n", p.ID, desc, p.Author)
				}
			}

			return w.Flush()
		},
	}
}
