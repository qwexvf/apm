// Package cmd is apm's command line. Each command parses its arguments,
// calls one app method and prints the outcome; the work is in internal/app.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/app"
	"github.com/qwexvf/apm/internal/fetcher"
	"github.com/qwexvf/apm/internal/target"
)

// networkTimeout bounds one command's GitHub traffic: resolving tags,
// downloading tarballs and cloning marketplaces.
const networkTimeout = 10 * time.Minute

// Deps is what the commands take from outside the process; tests pass fakes.
type Deps struct {
	NewGitHub func(warn io.Writer) app.GitHub
	Env       func() (target.Env, error)
	// SyncMarketplace clones or pulls a marketplace; nil uses git.
	SyncMarketplace func(ctx context.Context, repo, dir string) error
}

// DefaultDeps talks to GitHub and reads the real environment.
func DefaultDeps() Deps {
	return Deps{
		NewGitHub: func(warn io.Writer) app.GitHub { return fetcher.NewGitHub(warn) },
		Env:       target.LoadEnv,
	}
}

// Execute runs apm and returns the process exit code.
func Execute(version, commit, date string) int {
	root := NewRootCmd(DefaultDeps())
	root.Version = fmt.Sprintf("%s (%s, %s)", version, commit, date)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// root holds the global flags and builds an app.App from them.
type root struct {
	deps   Deps
	global bool
	local  bool
	tool   string
}

// NewRootCmd builds the full command tree. Each call returns fresh flag
// state, so tests can run commands one after another.
func NewRootCmd(deps Deps) *cobra.Command {
	r := &root{deps: deps}
	c := &cobra.Command{
		Use:           "apm",
		Short:         "Claude Code Plugin Manager",
		Long:          "apm manages Claude Code plugins and skills with lockfile-based reproducible installs.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	f := c.PersistentFlags()
	f.BoolVar(&r.global, "global", false, "operate on user-scope (~/.claude/ or ~/.config/opencode/)")
	f.BoolVar(&r.local, "local", false, "operate on project-scope (.claude/ or .opencode/)")
	f.StringVar(&r.tool, "target", "", "target tool: claude (default) or opencode")
	c.MarkFlagsMutuallyExclusive("global", "local")

	c.AddCommand(
		r.initCmd(),
		r.addCmd(),
		r.removeCmd(),
		r.installCmd(),
		r.updateCmd(),
		r.listCmd(),
		r.skillsCmd(),
		r.searchCmd(),
		r.infoCmd(),
		r.lockCmd(),
		r.syncCmd(),
		r.pruneCmd(),
		r.marketplaceCmd(),
		scaffoldCmd(),
	)
	return c
}

func (r *root) scope() target.Scope {
	if r.local {
		return target.Local
	}
	return target.User
}

func (r *root) open(cmd *cobra.Command) (*app.App, error) {
	if r.deps.Env == nil || r.deps.NewGitHub == nil {
		return nil, errors.New("internal: command dependencies not set")
	}
	env, err := r.deps.Env()
	if err != nil {
		return nil, err
	}
	var tool target.Tool
	if r.tool != "" {
		if tool, err = target.ParseTool(r.tool); err != nil {
			return nil, err
		}
	}
	return app.Open(app.Options{
		Env:   env,
		Scope: r.scope(),
		Tool:  tool,
		GH:    r.deps.NewGitHub(cmd.ErrOrStderr()),
		Out:   cmd.OutOrStdout(),
		Warn:  cmd.ErrOrStderr(),

		SyncMarketplace: r.deps.SyncMarketplace,
	})
}

// requireManifest fails commands that only read when there is no apm.toml.
func requireManifest(a *app.App) error {
	if !a.HasManifest {
		return errors.New("no manifest found: run apm init")
	}
	return nil
}

func networkContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	return context.WithTimeout(cmd.Context(), networkTimeout)
}
