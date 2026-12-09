// Package app is what the apm commands do, without the command line: it
// ties the manifest, the lock, the installer and Claude Code's state files
// together. Commands parse flags, call one method and print the result.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/installer"
	"github.com/qwexvf/apm/internal/resolver"
	"github.com/qwexvf/apm/internal/target"
)

// GitHub is what apm needs from GitHub: tag and ref resolution, tarballs.
type GitHub interface {
	resolver.TagResolver
	installer.Downloader
}

// Options selects where apm works. Scope and Tool come from flags; an empty
// Tool means the manifest's target, or Claude Code.
type Options struct {
	Env   target.Env
	Scope target.Scope
	Tool  target.Tool
	GH    GitHub
	Out   io.Writer // progress; nil discards it
	Warn  io.Writer // warnings; nil discards them
	// SyncMarketplace clones or pulls a marketplace repo into dir; nil
	// uses git.
	SyncMarketplace func(ctx context.Context, repo, dir string) error
}

// App is one apm manifest and lock and the tool folder they apply to.
type App struct {
	Env         target.Env
	Scope       target.Scope
	Tool        target.Tool
	ManifestDir string
	ToolDir     string
	Manifest    *config.Manifest
	HasManifest bool
	Lock        *config.Lock

	gh        GitHub
	out       io.Writer
	warn      io.Writer
	inst      *installer.Installer
	syncMkt   func(ctx context.Context, repo, dir string) error
	refreshed map[string]bool // marketplaces pulled in this run
}

// Open finds and loads the manifest and lock for the given options. A
// missing manifest is not an error: commands that need one check
// HasManifest, and the ones that write create it.
func Open(o Options) (*App, error) {
	if o.Scope == "" {
		o.Scope = target.User
	}
	out, warn := orDiscard(o.Out), orDiscard(o.Warn)
	a := &App{Env: o.Env, Scope: o.Scope, gh: o.GH, out: out, warn: warn, syncMkt: o.SyncMarketplace, refreshed: map[string]bool{}}
	if a.syncMkt == nil {
		a.syncMkt = syncMarketplace
	}

	a.ManifestDir = manifestDir(o.Env, o.Scope, o.Tool)
	m, err := config.LoadManifest(a.ManifestDir)
	switch {
	case err == nil:
		a.Manifest, a.HasManifest = m, true
	case errors.Is(err, os.ErrNotExist):
		a.Manifest = config.NewManifest()
		a.Manifest.PluginManager.Scope = string(o.Scope)
		if o.Tool != "" && o.Tool != target.Claude {
			a.Manifest.PluginManager.Target = string(o.Tool)
		}
	default:
		return nil, err
	}

	if a.HasManifest {
		if a.Scope, err = target.ParseScope(a.Manifest.PluginManager.Scope); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(a.ManifestDir, config.ManifestFile), err)
		}
	}
	a.Tool = o.Tool
	if a.Tool == "" {
		a.Tool = target.Claude
		if t := a.Manifest.PluginManager.Target; t != "" {
			if a.Tool, err = target.ParseTool(t); err != nil {
				return nil, fmt.Errorf("%s: %w", filepath.Join(a.ManifestDir, config.ManifestFile), err)
			}
		}
	}
	a.ToolDir = o.Env.Dir(a.Tool, a.Scope)

	if a.Lock, err = config.LoadLock(a.ManifestDir); err != nil {
		return nil, err
	}
	a.inst = &installer.Installer{GH: o.GH, ToolDir: a.ToolDir, Log: out, Warn: warn}
	return a, nil
}

// manifestDir is the project folder for local scope. For user scope each
// tool keeps its own manifest; without a --target flag, an existing
// OpenCode manifest is used when there is no Claude Code one.
func manifestDir(env target.Env, scope target.Scope, tool target.Tool) string {
	if scope == target.Local {
		return env.Cwd
	}
	if tool == "" {
		tool = target.Claude
		if !exists(filepath.Join(env.Dir(target.Claude, scope), config.ManifestFile)) &&
			exists(filepath.Join(env.Dir(target.OpenCode, scope), config.ManifestFile)) {
			tool = target.OpenCode
		}
	}
	return env.Dir(tool, scope)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func orDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}

func (a *App) logf(format string, args ...any) { fmt.Fprintf(a.out, format, args...) }

func (a *App) warnf(format string, args ...any) {
	fmt.Fprintf(a.warn, "warning: "+format, args...)
}

// IsClaude reports whether the target is Claude Code.
func (a *App) IsClaude() bool { return a.Tool == target.Claude }

// RequireClaude fails for features that only Claude Code has.
func (a *App) RequireClaude(feature string) error {
	if !a.IsClaude() {
		return fmt.Errorf("%s: not supported for target %q (claude-only); skills work with any target", feature, a.Tool)
	}
	return nil
}

// Installer returns the installer for the tool folder, for path lookups.
func (a *App) Installer() *installer.Installer { return a.inst }

// SaveManifest writes apm.toml, creating its folder for a first add.
func (a *App) SaveManifest() error {
	if err := os.MkdirAll(a.ManifestDir, 0755); err != nil {
		return err
	}
	if err := a.Manifest.Save(a.ManifestDir); err != nil {
		return err
	}
	a.HasManifest = true
	return nil
}

// MarketplaceRepo returns the GitHub repo of a marketplace: Claude Code's
// known_marketplaces.json first, then apm.toml.
func (a *App) MarketplaceRepo(id string) (string, error) {
	if a.IsClaude() {
		km, err := claude.LoadKnownMarketplaces(a.ToolDir)
		if err != nil {
			return "", err
		}
		if repo := km.Repo(id); repo != "" {
			return repo, nil
		}
	}
	if ms, ok := a.Manifest.Marketplaces[id]; ok && ms.Repo != "" {
		return ms.Repo, nil
	}
	return "", fmt.Errorf("unknown marketplace %q: register it with: apm marketplace add %s github:org/repo", id, id)
}

// claudeState is Claude Code's record of installed and enabled plugins.
// It is nil for other targets, and its methods do nothing then.
type claudeState struct {
	reg      *claude.Registry
	settings *claude.Settings
}

func (a *App) loadClaude() (*claudeState, error) {
	if !a.IsClaude() {
		return nil, nil
	}
	reg, err := claude.LoadRegistry(a.ToolDir)
	if err != nil {
		return nil, err
	}
	settings, err := claude.LoadSettings(a.ToolDir)
	if err != nil {
		return nil, err
	}
	return &claudeState{reg: reg, settings: settings}, nil
}

func (c *claudeState) save(dir string) error {
	if c == nil {
		return nil
	}
	if err := c.reg.Save(dir); err != nil {
		return err
	}
	return c.settings.Save(dir)
}
