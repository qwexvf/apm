package installer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/integrity"
	"github.com/qwexvf/apm/internal/target"
)

// Downloader fetches and extracts plugin archives.
type Downloader interface {
	DownloadTarball(ctx context.Context, owner, repo, ref, destDir string) error
}

// Result is returned after a successful install.
type Result struct {
	InstallPath string
	// Integrity is the tree hash of InstallPath, also when it was cached.
	Integrity string
	Cached    bool
}

// Source pins what to install. Ref falls back to Version when CommitSHA is
// empty (lock entries written before commits were used for downloads).
// Integrity, when it is a tree hash, must match the installed tree.
type Source struct {
	Repo      string // owner/repo
	Version   string
	CommitSHA string
	Integrity string
}

func (s Source) ref() string {
	if s.CommitSHA != "" {
		return s.CommitSHA
	}
	return s.Version
}

func (s Source) split() (owner, repo string, err error) {
	owner, repo, ok := strings.Cut(s.Repo, "/")
	if !ok || owner == "" || repo == "" {
		return "", "", fmt.Errorf("invalid repo: %q", s.Repo)
	}
	return owner, repo, nil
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

// Install downloads and extracts a plugin to the cache directory. An existing
// cache directory is reused when its content matches src.Integrity, or when
// the lock has no tree hash to compare with.
func Install(ctx context.Context, gh Downloader, claudeDir, marketplaceID, pluginName string, src Source) (*Result, error) {
	owner, repoName, err := src.split()
	if err != nil {
		return nil, err
	}

	installPath := claude.PluginInstallPath(claudeDir, marketplaceID, pluginName, src.Version)

	if _, err := os.Stat(installPath); err == nil {
		sum, err := verify(installPath, src.Integrity)
		if err == nil {
			return &Result{InstallPath: installPath, Integrity: sum, Cached: true}, nil
		}
		fmt.Fprintf(os.Stderr, "  warning: cached %s@%s does not match the lock, reinstalling\n", pluginName, src.Version)
	}

	// Extract next to the cache, not inside it, so an interrupted run leaves
	// nothing that looks like an installed version.
	stagingRoot := filepath.Join(claudeDir, "plugins", ".apm-staging")
	if err := os.MkdirAll(stagingRoot, 0755); err != nil {
		return nil, fmt.Errorf("mkdir staging: %w", err)
	}
	staging, err := os.MkdirTemp(stagingRoot, pluginName+"-")
	if err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	defer os.RemoveAll(staging)

	fmt.Printf("  downloading %s/%s @ %s...\n", owner, repoName, src.ref())
	tree := filepath.Join(staging, "tree")
	if err := gh.DownloadTarball(ctx, owner, repoName, src.ref(), tree); err != nil {
		return nil, fmt.Errorf("install %s@%s: %w", pluginName, src.Version, err)
	}
	sum, err := verify(tree, src.Integrity)
	if err != nil {
		return nil, fmt.Errorf("install %s@%s: %w", pluginName, src.Version, err)
	}

	if err := os.MkdirAll(filepath.Dir(installPath), 0755); err != nil {
		return nil, err
	}
	if err := replaceDir(tree, installPath, filepath.Join(staging, "old")); err != nil {
		return nil, fmt.Errorf("install %s@%s: %w", pluginName, src.Version, err)
	}
	return &Result{InstallPath: installPath, Integrity: sum}, nil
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

// ExtractComponents scans a plugin cache directory for skills (skills/*/SKILL.md)
// and agents (agents/*.md) and copies them into the target tool's config layout.
// owned lists the paths this plugin extracted before; any other existing
// destination belongs to the user or another plugin and is left alone with
// a warning. Returns the list of destination paths that were created.
func ExtractComponents(cacheDir, targetDir string, owned []string) ([]string, error) {
	var extracted []string
	taken := func(dst string) bool {
		if _, err := os.Lstat(dst); err != nil || slices.Contains(owned, dst) {
			return false
		}
		fmt.Fprintf(os.Stderr, "  warning: %s exists and was not installed by this plugin, skipping\n", dst)
		return true
	}

	skillsSrc := filepath.Join(cacheDir, "skills")
	if entries, err := os.ReadDir(skillsSrc); err == nil {
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			src := filepath.Join(skillsSrc, e.Name())
			if _, err := os.Stat(filepath.Join(src, "SKILL.md")); err != nil {
				continue
			}
			dst := target.SkillInstallPath(targetDir, e.Name())
			if taken(dst) {
				continue
			}
			if err := os.RemoveAll(dst); err != nil {
				return extracted, err
			}
			if err := copyDir(src, dst); err != nil {
				return extracted, err
			}
			extracted = append(extracted, dst)
		}
	}

	agentsSrc := filepath.Join(cacheDir, "agents")
	if entries, err := os.ReadDir(agentsSrc); err == nil {
		agentsDst := filepath.Join(targetDir, "agent")
		if err := os.MkdirAll(agentsDst, 0755); err != nil {
			return extracted, err
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".md" {
				continue
			}
			src := filepath.Join(agentsSrc, e.Name())
			dst := filepath.Join(agentsDst, e.Name())
			if taken(dst) {
				continue
			}
			if err := copyFile(src, dst); err != nil {
				return extracted, err
			}
			extracted = append(extracted, dst)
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
		} else {
			if err := copyFile(sp, dp); err != nil {
				return err
			}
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

// Uninstall removes a directory tree (plugin cache dir or extracted component).
func Uninstall(installPath string) error {
	if installPath == "" {
		return nil
	}
	if _, err := os.Stat(installPath); os.IsNotExist(err) {
		return nil
	}
	return os.RemoveAll(installPath)
}

// InstallSkill downloads a skill from src.Repo, optionally selects a subpath
// within the extracted tree, and places it at <toolDir>/skills/<name>.
// toolDir is the target tool's config root (e.g. ~/.claude, ~/.config/opencode).
// subpath is a forward-slash relative path inside the repo (e.g. "skills/foo").
// The destination dir must contain a SKILL.md after extraction. Integrity is
// the tree hash of the skill directory, not of the whole repo.
func InstallSkill(ctx context.Context, gh Downloader, toolDir, skillName, subpath string, src Source) (*Result, error) {
	owner, repoName, err := src.split()
	if err != nil {
		return nil, err
	}

	if subpath != "" {
		clean := filepath.ToSlash(filepath.Clean(subpath))
		if strings.HasPrefix(clean, "..") || strings.Contains(clean, "/../") || filepath.IsAbs(clean) {
			return nil, fmt.Errorf("invalid subpath %q: must be a relative path without ..", subpath)
		}
		subpath = clean
	}

	finalPath := target.SkillInstallPath(toolDir, skillName)

	skillsRoot := target.SkillsDir(toolDir)
	if err := os.MkdirAll(skillsRoot, 0755); err != nil {
		return nil, fmt.Errorf("mkdir skills root: %w", err)
	}
	stagingRoot := filepath.Join(skillsRoot, ".staging")
	if err := os.MkdirAll(stagingRoot, 0755); err != nil {
		return nil, fmt.Errorf("mkdir staging: %w", err)
	}

	staging, err := os.MkdirTemp(stagingRoot, skillName+"-")
	if err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	defer os.RemoveAll(staging)

	fmt.Printf("  downloading %s/%s @ %s...\n", owner, repoName, src.ref())
	tree := filepath.Join(staging, "tree")
	if err := gh.DownloadTarball(ctx, owner, repoName, src.ref(), tree); err != nil {
		return nil, fmt.Errorf("install skill %s@%s: %w", skillName, src.Version, err)
	}

	dir := tree
	if subpath != "" {
		dir = filepath.Join(tree, filepath.FromSlash(subpath))
		info, err := os.Stat(dir)
		if err != nil {
			return nil, fmt.Errorf("subpath %q not found in %s/%s@%s", subpath, owner, repoName, src.Version)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("subpath %q is not a directory", subpath)
		}
	}

	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		return nil, fmt.Errorf("no SKILL.md at %s (set subpath to the skill's directory)", subpath)
	}

	sum, err := verify(dir, src.Integrity)
	if err != nil {
		return nil, fmt.Errorf("install skill %s@%s: %w", skillName, src.Version, err)
	}

	if err := replaceDir(dir, finalPath, filepath.Join(staging, "old")); err != nil {
		return nil, fmt.Errorf("install skill %s: %w", skillName, err)
	}

	return &Result{InstallPath: finalPath, Integrity: sum}, nil
}
