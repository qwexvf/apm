// Package integrity computes the content hash that apm.lock pins.
//
// The hash covers the extracted tree, not the downloaded tarball: GitHub
// regenerates tarballs on demand and does not promise identical bytes, so a
// tarball hash can change while the content does not.
package integrity

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Prefix marks a tree hash. Lock entries written before tree hashing carry
// "sha256:" (a tarball hash) and cannot be checked against a directory.
const Prefix = "tree-sha256:"

// IsTree reports whether s is a tree hash that Tree can verify.
func IsTree(s string) bool { return strings.HasPrefix(s, Prefix) }

// Tree hashes every regular file, directory and symlink under dir. Paths,
// the executable bit and symlink targets are part of the hash; timestamps
// and other mode bits are not, since extraction does not preserve them.
func Tree(dir string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "l %s\x00%s\x00", rel, target)
		case d.IsDir():
			fmt.Fprintf(h, "d %s\x00", rel)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			sum, err := fileSum(p)
			if err != nil {
				return err
			}
			kind := "f"
			if info.Mode().Perm()&0111 != 0 {
				kind = "x"
			}
			fmt.Fprintf(h, "%s %s\x00%s\x00", kind, rel, sum)
		default:
			return fmt.Errorf("%s: unsupported file type %s", rel, d.Type())
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return Prefix + hex.EncodeToString(h.Sum(nil)), nil
}

func fileSum(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
