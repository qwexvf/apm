// Package installer puts plugin and skill files on disk and takes them off
// again. It knows nothing about manifests, locks or Claude Code's state
// files; callers record what it did.
package installer

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/integrity"
	"github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/target"
	"github.com/qwexvf/apm/pkg/version"
)

// Downloader fetches and extracts a GitHub tarball.
type Downloader interface {
	DownloadTarball(ctx context.Context, owner, repo, ref, destDir string) error
}

// Installer installs into one tool folder.
type Installer struct {
	GH      Downloader
	ToolDir string
	Log     io.Writer // progress; nil discards it
	Warn    io.Writer // warnings; nil discards them
}

func (in *Installer) logf(format string, args ...any) {
	if in.Log != nil {
		fmt.Fprintf(in.Log, format, args...)
	}
}

func (in *Installer) warnf(format string, args ...any) {
	if in.Warn != nil {
		fmt.Fprintf(in.Warn, "warning: "+format, args...)
	}
}

// Result is returned after a successful install.
type Result struct {
	InstallPath string
	// Version is the folder name the plugin was installed under.
	Version string
	// Integrity is the tree hash of InstallPath, also when it was cached.
	Integrity string
	Cached    bool
}

// Source pins what to install. Downloads use CommitSHA, falling back to
// Version for lock entries that predate commit pinning. Integrity, when it
// is a tree hash, must match the installed files.
type Source struct {
	Repo      string // owner/repo
	Subdir    string // the plugin or skill folder in Repo, slash-separated; "" for the root
	Version   string
	CommitSHA string
	Integrity string
	// EntryVersion is the marketplace entry's version. With Version unset,
	// a plugin is named like Claude Code names it: plugin.json's version,
	// else EntryVersion, else the commit cut to 12 characters.
	EntryVersion string
}

func (s Source) ref() string {
	if s.CommitSHA != "" {
		return s.CommitSHA
	}
	return s.Version
}

// verify returns the tree hash of dir and fails when want is a tree hash
// that does not match. A legacy tarball hash cannot be checked against a
// directory and is accepted; the caller records the returned tree hash.
func verify(dir, want string) (string, error) {
	got, err := integrity.Tree(dir)
	if err != nil {
		return "", fmt.Errorf("hash %s: %w", dir, err)
	}
	if integrity.IsTree(want) && got != want {
		return got, fmt.Errorf("integrity mismatch: lock has %s, content is %s", want, got)
	}
	return got, nil
}

// PluginPath returns where a plugin version is installed.
func (in *Installer) PluginPath(p ref.Plugin, version string) (string, error) {
	return claude.PluginInstallPath(in.ToolDir, p, version)
}

// SkillPath returns where a skill is installed.
func (in *Installer) SkillPath(s ref.Skill) string {
	return filepath.Join(target.SkillsDir(in.ToolDir), s.Name)
}

// Plugin downloads a plugin's folder to the cache. With src.Version set
// (an install from the lock), an existing cache folder is reused when its
// content matches src.Integrity, or when the lock has no tree hash.
func (in *Installer) Plugin(ctx context.Context, p ref.Plugin, src Source) (*Result, error) {
	if src.Version != "" {
		installPath, err := in.PluginPath(p, src.Version)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(installPath); err == nil {
			sum, err := verify(installPath, src.Integrity)
			if err == nil {
				return &Result{InstallPath: installPath, Version: src.Version, Integrity: sum, Cached: true}, nil
			}
			in.warnf("cached %s@%s does not match the lock, reinstalling\n", p, src.Version)
		}
	}

	// Extract next to the cache, not inside it, so an interrupted run leaves
	// nothing that looks like an installed version.
	staging, cleanup, err := stagingDir(filepath.Join(in.ToolDir, "plugins", ".apm-staging"), p.Name)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	tree, err := in.download(ctx, src, staging)
	if err != nil {
		return nil, fmt.Errorf("install %s: %w", p, err)
	}
	dir, err := subdir(tree, src.Subdir)
	if err != nil {
		return nil, fmt.Errorf("install %s: %s@%s: %w", p, src.Repo, version.ShortSHA(src.ref()), err)
	}
	if err := in.confineLinks(p.String(), dir); err != nil {
		return nil, err
	}
	ver := src.Version
	if ver == "" {
		ver = marketplace.PluginVersion(dir, src.EntryVersion, version.ShortSHA(src.ref()))
		if ref.Segment("version", ver) != nil {
			in.warnf("%s declares version %q, which is not a folder name; using the commit\n", p, ver)
			ver = version.ShortSHA(src.ref())
		}
	}
	installPath, err := in.PluginPath(p, ver)
	if err != nil {
		return nil, err
	}
	sum, err := verify(dir, src.Integrity)
	if err != nil {
		return nil, fmt.Errorf("install %s@%s: %w", p, ver, err)
	}
	if err := os.MkdirAll(filepath.Dir(installPath), 0755); err != nil {
		return nil, err
	}
	if err := replaceDir(dir, installPath, filepath.Join(staging, "old")); err != nil {
		return nil, fmt.Errorf("install %s@%s: %w", p, ver, err)
	}
	return &Result{InstallPath: installPath, Version: ver, Integrity: sum}, nil
}

// subdir returns the real path of rel inside tree. A symlinked folder is
// followed so the move takes its files, not the link, and must stay in tree.
func subdir(tree, rel string) (string, error) {
	dir, err := filepath.EvalSymlinks(filepath.Join(tree, filepath.FromSlash(rel)))
	if err != nil {
		return "", fmt.Errorf("folder %q not found", rel)
	}
	realTree, err := filepath.EvalSymlinks(tree)
	if err != nil {
		return "", err
	}
	if r, err := filepath.Rel(realTree, dir); err != nil || (r != "." && !filepath.IsLocal(r)) {
		return "", fmt.Errorf("folder %q leaves the repository", rel)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("%q is not a folder", rel)
	}
	return dir, nil
}

// confineLinks removes symlinks under dir that do not resolve inside it.
// Extraction already dropped links leaving the repository, but a link may
// stay in the repository and leave the folder taken from it: once the
// folder is moved to ~/.claude/skills/x, a link to ../../../.ssh/id_ed25519
// would point at the user's key.
func (in *Installer) confineLinks(what, dir string) error {
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Type()&fs.ModeSymlink == 0 {
			return err
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if r, err := filepath.Rel(dir, real); err == nil && filepath.IsLocal(r) {
				return nil
			}
		}
		target, _ := os.Readlink(p)
		rel, _ := filepath.Rel(dir, p)
		in.warnf("%s: removed symlink %s -> %s, which leaves the folder\n", what, filepath.ToSlash(rel), target)
		return os.Remove(p)
	})
	if err != nil {
		return fmt.Errorf("%s: check symlinks: %w", what, err)
	}
	return nil
}

// Skill downloads a skill repo, takes s.Subpath (or the root) and places it
// at <tool>/skills/<name>. Integrity covers the skill folder, not the repo.
func (in *Installer) Skill(ctx context.Context, s ref.Skill, src Source) (*Result, error) {
	staging, cleanup, err := stagingDir(filepath.Join(target.SkillsDir(in.ToolDir), ".staging"), s.Name)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	tree, err := in.download(ctx, src, staging)
	if err != nil {
		return nil, fmt.Errorf("install skill %s@%s: %w", s.Name, src.Version, err)
	}
	dir, err := subdir(tree, s.Subpath)
	if err != nil {
		return nil, fmt.Errorf("subpath of %s@%s: %w", s.Repo, src.Version, err)
	}
	if err := in.confineLinks("skill "+s.Name, dir); err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		return nil, fmt.Errorf("no SKILL.md at %q in %s@%s (set the subpath to the skill's folder)", s.Subpath, s.Repo, src.Version)
	}
	sum, err := verify(dir, src.Integrity)
	if err != nil {
		return nil, fmt.Errorf("install skill %s@%s: %w", s.Name, src.Version, err)
	}
	finalPath := in.SkillPath(s)
	if err := replaceDir(dir, finalPath, filepath.Join(staging, "old")); err != nil {
		return nil, fmt.Errorf("install skill %s: %w", s.Name, err)
	}
	return &Result{InstallPath: finalPath, Integrity: sum}, nil
}

func (in *Installer) download(ctx context.Context, src Source, staging string) (string, error) {
	owner, repo, ok := strings.Cut(src.Repo, "/")
	if !ok {
		return "", fmt.Errorf("invalid repo %q", src.Repo)
	}
	in.logf("  downloading %s @ %s...\n", src.Repo, src.ref())
	tree := filepath.Join(staging, "tree")
	return tree, in.GH.DownloadTarball(ctx, owner, repo, src.ref(), tree)
}

func stagingDir(root, name string) (string, func(), error) {
	if err := os.MkdirAll(root, 0755); err != nil {
		return "", nil, fmt.Errorf("mkdir staging: %w", err)
	}
	dir, err := os.MkdirTemp(root, name+"-")
	if err != nil {
		return "", nil, fmt.Errorf("create staging dir: %w", err)
	}
	return dir, func() { os.RemoveAll(dir) }, nil
}

// replaceDir moves src to dst. An existing dst is moved to backup first and
// put back if the move fails, so dst is never left missing.
func replaceDir(src, dst, backup string) error {
	hadOld := false
	if _, err := os.Lstat(dst); err == nil {
		if err := os.Rename(dst, backup); err != nil {
			return fmt.Errorf("move old %s aside: %w", dst, err)
		}
		hadOld = true
	}
	if err := os.Rename(src, dst); err != nil {
		if hadOld {
			if rerr := os.Rename(backup, dst); rerr != nil {
				return fmt.Errorf("move into place: %w (restoring old copy also failed: %v; it is at %s)", err, rerr, backup)
			}
		}
		return fmt.Errorf("move into place: %w", err)
	}
	return nil
}

// ExtractComponents copies a plugin's skills (skillDirs, relative to the
// plugin folder; see marketplace.SkillDirs) and agents (agents/*.md) into
// the tool folder, for tools without plugin support. Paths returned and in
// owned are relative to the tool folder. owned lists what this plugin
// extracted before; any other existing destination belongs to the user or
// another plugin and is skipped with a warning.
func (in *Installer) ExtractComponents(cacheDir string, skillDirs, owned []string) ([]string, error) {
	var extracted []string
	place := func(rel string, copyFn func(dst string) error) error {
		dst := filepath.Join(in.ToolDir, filepath.FromSlash(rel))
		if _, err := os.Lstat(dst); err == nil && !slices.Contains(owned, rel) {
			in.warnf("%s exists and was not installed by this plugin, skipping\n", dst)
			return nil
		}
		if err := os.RemoveAll(dst); err != nil {
			return err
		}
		if err := copyFn(dst); err != nil {
			return err
		}
		extracted = append(extracted, rel)
		return nil
	}

	for _, rel := range skillDirs {
		name := path.Base(rel)
		if ref.Segment("skill", name) != nil {
			continue
		}
		src := filepath.Join(cacheDir, filepath.FromSlash(rel))
		if err := place("skills/"+name, func(dst string) error { return copyDir(src, dst) }); err != nil {
			return extracted, err
		}
	}

	if entries, err := os.ReadDir(filepath.Join(cacheDir, "agents")); err == nil {
		if err := os.MkdirAll(filepath.Join(in.ToolDir, "agent"), 0755); err != nil {
			return extracted, err
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".md" || ref.Segment("agent", e.Name()) != nil {
				continue
			}
			src := filepath.Join(cacheDir, "agents", e.Name())
			if err := place("agent/"+e.Name(), func(dst string) error { return copyFile(src, dst) }); err != nil {
				return extracted, err
			}
		}
	}
	return extracted, nil
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		sp := filepath.Join(src, e.Name())
		dp := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDir(sp, dp); err != nil {
				return err
			}
		} else if err := copyFile(sp, dp); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0644)
}

// RemoveWithin deletes p, which must lie strictly inside base. Install
// paths come from names in the manifest and lock, which may come from a
// cloned repo, so a path outside apm's own folders is refused, not deleted.
func RemoveWithin(base, p string) error {
	rel, err := filepath.Rel(base, p)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return fmt.Errorf("refusing to remove %s: not inside %s", p, base)
	}
	return os.RemoveAll(p)
}
