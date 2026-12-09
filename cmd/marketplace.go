package cmd

import (
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	mktpkg "github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
)

func (r *root) marketplaceCmd() *cobra.Command {
	c := &cobra.Command{Use: "marketplace", Short: "Manage plugin marketplaces"}
	c.AddCommand(r.marketplaceAddCmd(), r.marketplaceListCmd(), r.marketplaceUpdateCmd())
	return c
}

func (r *root) marketplaceAddCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "add <id> <github:owner/repo>",
		Short: "Register a new marketplace",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, repo := args[0], strings.TrimPrefix(args[1], "github:")
			if err := ref.Segment("marketplace", id); err != nil {
				return err
			}
			if err := ref.Repo(repo); err != nil {
				return err
			}
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if a.IsClaude() {
				km, err := claude.LoadKnownMarketplaces(a.ToolDir)
				if err != nil {
					return err
				}
				location := filepath.Join(claude.MarketplaceCacheDir(a.ToolDir), id)
				km.Add(id, repo, location)
				if err := km.Save(a.ToolDir); err != nil {
					return err
				}
				ctx, cancel := networkContext(cmd)
				defer cancel()
				fmt.Fprintf(out, "cloning %s from github.com/%s...\n", id, repo)
				if _, err := mktpkg.New(id, repo, location).EnsureCloned(ctx); err != nil {
					return err
				}
			}
			a.Manifest.Marketplaces[id] = config.MarketplaceSource{Source: "github", Repo: repo}
			if err := a.SaveManifest(); err != nil {
				return err
			}
			fmt.Fprintf(out, "✓ marketplace %q registered\n", id)
			return nil
		},
	}
}

func (r *root) marketplaceListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List registered marketplaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			listed := false
			if a.IsClaude() {
				km, err := claude.LoadKnownMarketplaces(a.ToolDir)
				if err != nil {
					return err
				}
				if len(km) > 0 {
					w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
					fmt.Fprintln(w, "ID\tREPO\tLOCATION")
					for _, id := range slices.Sorted(maps.Keys(km)) {
						fmt.Fprintf(w, "%s\tgithub.com/%s\t%s\n", id, km[id].Source.Repo, km[id].InstallLocation)
					}
					w.Flush()
					listed = true
				}
			}
			if ms := a.Manifest.Marketplaces; len(ms) > 0 {
				if listed {
					fmt.Fprintln(out)
				}
				w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
				fmt.Fprintln(w, "MANIFEST MARKETPLACES")
				for _, id := range slices.Sorted(maps.Keys(ms)) {
					fmt.Fprintf(w, "%s\tgithub.com/%s\n", id, ms[id].Repo)
				}
				w.Flush()
				listed = true
			}
			if !listed {
				fmt.Fprintln(out, "no marketplaces registered")
			}
			return nil
		},
	}
}

func (r *root) marketplaceUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "update [id]",
		Short: "Pull latest marketplace indexes",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := r.open(cmd)
			if err != nil {
				return err
			}
			if err := a.RequireClaude("marketplaces"); err != nil {
				return err
			}
			km, err := claude.LoadKnownMarketplaces(a.ToolDir)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			type result struct {
				id  string
				res *mktpkg.UpdateResult
				err error
			}
			var ids []string
			for _, id := range slices.Sorted(maps.Keys(km)) {
				if len(args) == 0 || args[0] == id {
					ids = append(ids, id)
				}
			}
			if len(ids) == 0 {
				fmt.Fprintln(out, "no marketplaces to update")
				return nil
			}

			ctx, cancel := networkContext(cmd)
			defer cancel()
			results := make([]result, len(ids))
			var wg sync.WaitGroup
			for i, id := range ids {
				location := km[id].InstallLocation
				if location == "" {
					location = filepath.Join(claude.MarketplaceCacheDir(a.ToolDir), id)
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					res, err := mktpkg.New(id, km[id].Source.Repo, location).EnsureCloned(ctx)
					results[i] = result{id: id, res: res, err: err}
				}()
			}
			stop := spinner(out, "updating marketplaces...")
			wg.Wait()
			stop()

			for _, r := range results {
				switch {
				case r.err != nil:
					fmt.Fprintf(out, "  ✗ %s: %v\n", r.id, r.err)
				case r.res.Cloned:
					fmt.Fprintf(out, "  ✓ %s  cloned %s  %s\n", r.id, r.res.NewSHA, r.res.LocalPath)
				case r.res.OldSHA != "" && r.res.OldSHA != r.res.NewSHA:
					fmt.Fprintf(out, "  ✓ %s  %s → %s  %s\n", r.id, r.res.OldSHA, r.res.NewSHA, r.res.LocalPath)
				default:
					fmt.Fprintf(out, "  ✓ %s  up to date (%s)  %s\n", r.id, r.res.NewSHA, r.res.LocalPath)
				}
			}
			return km.Save(a.ToolDir)
		},
	}
}

// spinner animates msg until the returned stop is called; stop clears the
// line before returning.
func spinner(out io.Writer, msg string) (stop func()) {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	done, cleared := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(cleared)
		t := time.NewTicker(80 * time.Millisecond)
		defer t.Stop()
		for i := 0; ; i++ {
			select {
			case <-done:
				fmt.Fprint(out, "\r\033[K")
				return
			case <-t.C:
				fmt.Fprintf(out, "\r%s %s", frames[i%len(frames)], msg)
			}
		}
	}()
	return func() { close(done); <-cleared }
}
