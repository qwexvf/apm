package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/resolver"
	"github.com/qwexvf/apm/pkg/version"
)

// syncMarketplace clones a marketplace repo into dir, or pulls it.
func syncMarketplace(ctx context.Context, repo, dir string) error {
	_, err := marketplace.New("", repo, dir).EnsureCloned(ctx)
	return err
}

// marketplaceIndex returns the local copy of a marketplace, cloning it
// when it is missing. With refresh it is pulled first, once per run. Only
// a git clone of a GitHub repo is touched: Claude Code also keeps
// marketplaces that are plain folders of the user's, and those are read
// as they are.
func (a *App) marketplaceIndex(ctx context.Context, id string, refresh bool) (*marketplace.Index, error) {
	repo, err := a.MarketplaceRepo(id)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(claude.MarketplaceCacheDir(a.ToolDir), id)
	fromGitHub := true
	if a.IsClaude() {
		km, err := claude.LoadKnownMarketplaces(a.ToolDir)
		if err != nil {
			return nil, err
		}
		if rec, ok := km[id]; ok {
			if rec.InstallLocation != "" {
				dir = rec.InstallLocation
			}
			fromGitHub = rec.Source.Source == "" || rec.Source.Source == "github"
		}
	}

	_, missing := os.Stat(dir)
	_, notGit := os.Stat(filepath.Join(dir, ".git"))
	switch {
	case missing != nil && !fromGitHub:
		return nil, fmt.Errorf("marketplace %q is not on disk at %s", id, dir)
	case missing != nil:
		a.logf("cloning marketplace %s from github.com/%s...\n", id, repo)
		if err := a.syncMkt(ctx, repo, dir); err != nil {
			return nil, err
		}
	case refresh && fromGitHub && notGit == nil && !a.refreshed[id]:
		if err := a.syncMkt(ctx, repo, dir); err != nil {
			a.warnf("could not update marketplace %s, using the copy on disk: %v\n", id, err)
		}
	}
	a.refreshed[id] = true
	return marketplace.New(id, repo, dir), nil
}

// pluginPlan is what to install for a plugin: its marketplace entry and
// the commit of the repo that holds its files.
type pluginPlan struct {
	entry *marketplace.Entry
	repo  string // owner/repo of the files
	res   resolver.Result
}

// locked is the lock entry for the plan, before install fills in the
// version and integrity.
func (pl *pluginPlan) locked(id string) config.Locked {
	return config.Locked{
		ID:          id,
		CommitSHA:   pl.res.CommitSHA,
		ResolvedURL: "https://github.com/" + pl.repo,
		Source:      pl.entry.Source.String(),
		Subdir:      pl.entry.Source.Path,
		SkillDirs:   pl.entry.Skills,
	}
}

// sameFiles reports whether a lock entry already pins what the plan would
// install.
func (pl *pluginPlan) sameFiles(l *config.Locked) bool {
	return l != nil && l.Source != "" && l.CommitSHA == pl.res.CommitSHA &&
		l.Repo() == pl.repo && l.Subdir == pl.entry.Source.Path
}

// planPlugin reads the plugin's marketplace entry and resolves which commit
// to install. A commit pinned by the marketplace wins, as it does in Claude
// Code; a constraint other than * is then refused rather than ignored.
// Otherwise the constraint is resolved against the tags of the repo that
// holds the files, or the entry's ref when the constraint is *.
func (a *App) planPlugin(ctx context.Context, p ref.Plugin, constraint string, refresh bool) (*pluginPlan, error) {
	mktRepo, err := a.MarketplaceRepo(p.Marketplace)
	if err != nil {
		return nil, err
	}
	idx, err := a.marketplaceIndex(ctx, p.Marketplace, refresh)
	if err != nil {
		return nil, err
	}
	e, err := idx.Entry(p.Name)
	if err != nil {
		return nil, err
	}
	repo, err := sourceRepo(e.Source, mktRepo)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	pl := &pluginPlan{entry: e, repo: repo}

	if constraint == "" {
		constraint = "*"
	}
	if sha := e.Source.SHA; sha != "" {
		if constraint != "*" {
			return nil, fmt.Errorf("%s is pinned by its marketplace to %s; use the constraint * (got %s)", p, version.ShortSHA(sha), constraint)
		}
		pl.res = resolver.Result{Version: version.ShortSHA(sha), CommitSHA: sha}
		return pl, nil
	}
	if e.Source.Ref != "" && constraint == "*" {
		constraint = e.Source.Ref
	}
	res, err := resolver.Resolve(ctx, a.gh, repo, constraint)
	if err != nil {
		return nil, err
	}
	pl.res = *res
	return pl, nil
}

// sourceRepo returns the GitHub repo that holds a plugin's files.
func sourceRepo(s marketplace.Source, mktRepo string) (string, error) {
	var repo string
	switch s.Kind {
	case marketplace.KindPath:
		return mktRepo, nil
	case marketplace.KindGitHub:
		repo = s.Repo
	case marketplace.KindURL, marketplace.KindGitSubdir:
		r, ok := githubRepo(s.URL)
		if !ok {
			return "", fmt.Errorf("source %q is not on github.com; apm installs from GitHub only", s.URL)
		}
		repo = r
		if s.Kind == marketplace.KindGitSubdir && s.Path == "" {
			return "", fmt.Errorf("git-subdir source %q has no path", s.URL)
		}
	default:
		if strings.HasPrefix(s.Kind, "invalid: ") {
			return "", fmt.Errorf("%s", strings.TrimPrefix(s.Kind, "invalid: "))
		}
		return "", fmt.Errorf("source type %q is not supported by apm yet", s.Kind)
	}
	if err := ref.Repo(repo); err != nil {
		return "", err
	}
	return repo, nil
}

// githubRepo turns a github.com git URL, or owner/repo shorthand, into
// owner/repo.
func githubRepo(u string) (string, bool) {
	rest, ok := "", false
	for _, prefix := range []string{"https://github.com/", "http://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if r, found := strings.CutPrefix(u, prefix); found {
			rest, ok = r, true
			break
		}
	}
	if !ok {
		if strings.Contains(u, ":") || strings.Count(u, "/") != 1 {
			return "", false
		}
		rest = u
	}
	rest = strings.TrimSuffix(strings.TrimSuffix(rest, "/"), ".git")
	if strings.Count(rest, "/") != 1 || ref.Repo(rest) != nil {
		return "", false
	}
	return rest, true
}
