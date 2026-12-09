package fetcher

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

type entry struct {
	name, link, body string
	typ              byte
}

func tarball(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		hdr := &tar.Header{Name: "owner-repo-sha/" + e.name, Typeflag: e.typ, Mode: 0644, Linkname: e.link}
		if e.typ == tar.TypeDir {
			hdr.Mode = 0755
		}
		if e.typ == tar.TypeReg {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if e.typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func dir(n string) entry         { return entry{name: n, typ: tar.TypeDir} }
func file(n, body string) entry  { return entry{name: n, body: body, typ: tar.TypeReg} }
func symlink(n, to string) entry { return entry{name: n, link: to, typ: tar.TypeSymlink} }
func exists(p string) bool       { _, err := os.Lstat(p); return err == nil }

func TestExtract_SymlinkChainCannotEscape(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "a", "b", "dest")
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	// Each link's text stays inside dest, but q resolves to dest/p, so r
	// lands at dest/p/r -> dest and s at dest/s -> parent of dest.
	chain := []entry{
		dir("p/"), dir("p/x/"),
		symlink("p/x/q", ".."),
		symlink("p/x/q/r", ".."),
		symlink("p/x/q/r/s", ".."),
	}

	_, err := extractTarGz(tarball(t, append(chain, file("p/x/q/r/s/PWN", "pwned"))...), dest)
	if exists(filepath.Join(root, "a", "b", "PWN")) {
		t.Fatal("file written outside dest")
	}
	if err == nil {
		t.Error("write through escaping link did not fail")
	}
	if exists(filepath.Join(dest, "s")) {
		t.Error("symlink resolving outside dest kept after failed extract")
	}

	if err := os.RemoveAll(dest); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	skipped, err := extractTarGz(tarball(t, chain...), dest)
	if err != nil {
		t.Fatalf("extract without write: %v", err)
	}
	if exists(filepath.Join(dest, "s")) || len(skipped) != 1 {
		t.Errorf("escaping link kept, skipped = %q", skipped)
	}
}

func TestExtract_RejectsAbsoluteAndDotDot(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	if err := os.MkdirAll(dest, 0755); err != nil {
		t.Fatal(err)
	}
	buf := tarball(t,
		file("../evil", "x"),
		symlink("abs", "/etc/passwd"),
		symlink("up", "../.."),
		file("ok.txt", "fine"),
	)
	skipped, err := extractTarGz(buf, dest)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if exists(filepath.Join(root, "evil")) {
		t.Error("../ entry written outside dest")
	}
	if exists(filepath.Join(dest, "abs")) || exists(filepath.Join(dest, "up")) {
		t.Error("escaping symlink kept")
	}
	if !exists(filepath.Join(dest, "ok.txt")) {
		t.Error("regular file missing")
	}
	if len(skipped) != 3 {
		t.Errorf("skipped = %q, want 3 entries", skipped)
	}
}

func TestExtract_KeepsInTreeSymlinks(t *testing.T) {
	dest := t.TempDir()
	// the node_modules/.bin layout that real plugins ship
	buf := tarball(t,
		file("node_modules/tool/cli.js", "#!/usr/bin/env node"),
		symlink("node_modules/.bin/tool", "../tool/cli.js"),
	)
	skipped, err := extractTarGz(buf, dest)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped = %q, want none", skipped)
	}
	got, err := os.ReadFile(filepath.Join(dest, "node_modules", ".bin", "tool"))
	if err != nil || string(got) != "#!/usr/bin/env node" {
		t.Errorf("in-tree symlink not usable: %q, %v", got, err)
	}
}

func TestExtract_RemovesDanglingSymlink(t *testing.T) {
	dest := t.TempDir()
	buf := tarball(t, symlink("gone", "nowhere"))
	skipped, err := extractTarGz(buf, dest)
	if err != nil {
		t.Fatalf("extract: %v", err)
	}
	if exists(filepath.Join(dest, "gone")) || len(skipped) != 1 {
		t.Errorf("dangling link kept, skipped = %q", skipped)
	}
}

func TestToken_EnvOrder(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no gh
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	if got := token(); got != "" {
		t.Errorf("no token anywhere: got %q", got)
	}
	t.Setenv("GH_TOKEN", "b")
	if got := token(); got != "b" {
		t.Errorf("GH_TOKEN: got %q", got)
	}
	t.Setenv("GITHUB_TOKEN", "a")
	if got := token(); got != "a" {
		t.Errorf("GITHUB_TOKEN first: got %q", got)
	}
}

func TestToken_FromGhCLI(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1 $2 $3 $4\" = \"auth token --hostname github.com\" ] && echo from-gh\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_TOKEN", "")
	if got := token(); got != "from-gh" {
		t.Errorf("got %q, want the gh CLI's token", got)
	}
}
