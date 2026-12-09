package fetcher

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/go-github/v67/github"
	"golang.org/x/oauth2"
)

// GitHub fetches plugin information and archives from GitHub.
type GitHub struct {
	client *github.Client
	warn   io.Writer
}

// NewGitHub creates a GitHub client, authenticated when a token is found
// (see token). Archive entries refused during extraction are reported to
// warn (nil discards).
func NewGitHub(warn io.Writer) *GitHub {
	if warn == nil {
		warn = io.Discard
	}
	token := token()
	var hc *http.Client
	if token != "" {
		ts := oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token})
		hc = oauth2.NewClient(context.Background(), ts)
	}
	return &GitHub{client: github.NewClient(hc), warn: warn}
}

// token returns GITHUB_TOKEN, else GH_TOKEN, else the gh CLI's login.
// Without a token GitHub allows 60 API requests an hour, which a handful of
// installs use up; most people with a GitHub account already have gh.
func token() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", "github.com").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ListTags returns all tag names for owner/repo.
func (g *GitHub) ListTags(ctx context.Context, owner, repo string) ([]string, error) {
	var tags []string
	opts := &github.ListOptions{PerPage: 100}
	for {
		ts, resp, err := g.client.Repositories.ListTags(ctx, owner, repo, opts)
		if err != nil {
			return nil, fmt.Errorf("list tags %s/%s: %w", owner, repo, err)
		}
		for _, t := range ts {
			tags = append(tags, t.GetName())
		}
		if resp.NextPage == 0 {
			break
		}
		opts.Page = resp.NextPage
	}
	return tags, nil
}

// ResolveRef returns the full commit SHA for a ref (tag, branch, or SHA).
func (g *GitHub) ResolveRef(ctx context.Context, owner, repo, ref string) (string, error) {
	commit, _, err := g.client.Repositories.GetCommit(ctx, owner, repo, ref, nil)
	if err != nil {
		return "", fmt.Errorf("resolve ref %q in %s/%s: %w", ref, owner, repo, err)
	}
	return commit.GetSHA(), nil
}

// LatestCommitSHA returns the HEAD commit SHA for the default branch.
func (g *GitHub) LatestCommitSHA(ctx context.Context, owner, repo string) (string, error) {
	r, _, err := g.client.Repositories.Get(ctx, owner, repo)
	if err != nil {
		return "", fmt.Errorf("get repo %s/%s: %w", owner, repo, err)
	}
	return g.ResolveRef(ctx, owner, repo, r.GetDefaultBranch())
}

// DownloadTarball downloads the tarball for owner/repo at ref and extracts it
// into destDir. Entries that would land outside destDir are skipped and
// reported to the warn writer.
func (g *GitHub) DownloadTarball(ctx context.Context, owner, repo, ref, destDir string) error {
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/tarball/%s", owner, repo, ref)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := g.client.Client().Do(req)
	if err != nil {
		return fmt.Errorf("download tarball: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download tarball: HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}

	skipped, err := extractTarGz(resp.Body, destDir)
	for _, s := range skipped {
		fmt.Fprintf(g.warn, "  warning: %s/%s: skipped %s\n", owner, repo, s)
	}
	if err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	return nil
}

// extractTarGz streams a .tar.gz from r into destDir, stripping the first
// path component. It returns a description of every entry it refused.
//
// All writes go through os.Root, so a path or a chain of in-archive symlinks
// cannot reach outside destDir while extracting. Checking each symlink's
// target as text is not enough: a link created through an earlier link
// resolves somewhere other than where its text says. Links are therefore
// checked again after extraction, by resolving them on disk.
func extractTarGz(r io.Reader, destDir string) ([]string, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	root, err := os.OpenRoot(destDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	// Sweep links even when extraction fails part way, so a caller that
	// keeps the directory never keeps an escaping link.
	skipped, err := extractEntries(tar.NewReader(gz), root)
	escaped, sweepErr := removeEscapingLinks(destDir)
	return append(skipped, escaped...), errors.Join(err, sweepErr)
}

func extractEntries(tr *tar.Reader, root *os.Root) (skipped []string, err error) {
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return skipped, err
		}

		// strip leading directory component (GitHub adds "owner-repo-sha/")
		_, rel, ok := strings.Cut(hdr.Name, "/")
		if !ok || rel == "" {
			continue
		}
		rel = path.Clean(rel)
		if !filepath.IsLocal(filepath.FromSlash(rel)) {
			skipped = append(skipped, fmt.Sprintf("%q (path outside archive root)", hdr.Name))
			continue
		}
		name := filepath.FromSlash(rel)

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0755); err != nil {
				return skipped, err
			}
		case tar.TypeReg:
			if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return skipped, err
			}
			f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, hdr.FileInfo().Mode().Perm()|0600)
			if err != nil {
				return skipped, err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return skipped, err
			}
			if err := f.Close(); err != nil {
				return skipped, err
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(hdr.Linkname) {
				skipped = append(skipped, fmt.Sprintf("symlink %q -> %q (absolute target)", rel, hdr.Linkname))
				continue
			}
			if err := root.MkdirAll(filepath.Dir(name), 0755); err != nil {
				return skipped, err
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return skipped, fmt.Errorf("remove existing %s: %w", rel, err)
			}
			if err := root.Symlink(hdr.Linkname, name); err != nil {
				return skipped, err
			}
		default:
			skipped = append(skipped, fmt.Sprintf("%q (unsupported entry type %q)", rel, hdr.Typeflag))
		}
	}
	return skipped, nil
}

// removeEscapingLinks deletes every symlink under dir that does not resolve
// to a path inside dir, including dangling ones, whose target could appear
// later.
func removeEscapingLinks(dir string) ([]string, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	var removed []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&fs.ModeSymlink == 0 {
			return nil
		}
		resolved, evalErr := filepath.EvalSymlinks(p)
		if evalErr == nil {
			if rel, err := filepath.Rel(base, resolved); err == nil && filepath.IsLocal(rel) {
				return nil
			}
		}
		rel, _ := filepath.Rel(dir, p)
		target, _ := os.Readlink(p)
		if err := os.Remove(p); err != nil {
			return err
		}
		why := "resolves outside archive root"
		if evalErr != nil {
			why = "dangling"
		}
		removed = append(removed, fmt.Sprintf("symlink %q -> %q (%s)", filepath.ToSlash(rel), target, why))
		return nil
	})
	return removed, err
}
