package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/target"
)

var pruneForce bool

var pruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Remove unused cached versions of apm-managed plugins",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir := manifestDir()
		m, err := config.LoadManifest(dir)
		if err != nil {
			return fmt.Errorf("no manifest — run: apm init")
		}

		lock, err := config.LoadLock(dir)
		if err != nil {
			return err
		}

		toolDir := targetDir(m)
		var reg *claude.Registry
		if resolveTarget(m) == "claude" {
			if reg, err = claude.LoadRegistry(toolDir); err != nil {
				return err
			}
		}
		orphans, err := findOrphans(lock, toolDir, reg)
		if err != nil {
			return err
		}

		if len(orphans) == 0 {
			fmt.Println("nothing to prune")
			return nil
		}

		fmt.Printf("%d orphaned dir(s):\n", len(orphans))
		var totalSize int64
		for _, p := range orphans {
			size := dirSize(p)
			totalSize += size
			fmt.Printf("  %s  (%s)\n", p, formatBytes(size))
		}
		fmt.Printf("total: %s\n", formatBytes(totalSize))

		if !pruneForce {
			fmt.Print("\nremove? [y/N]: ")
			var yn string
			fmt.Scanln(&yn)
			if yn != "y" && yn != "Y" {
				fmt.Println("aborted")
				return nil
			}
		}

		for _, p := range orphans {
			if err := os.RemoveAll(p); err != nil {
				fmt.Fprintf(os.Stderr, "  warning: could not remove %s: %v\n", p, err)
			} else {
				fmt.Printf("  removed %s\n", p)
			}
		}
		return nil
	},
}

// findOrphans lists cached versions of apm-managed plugins that nothing
// points at, plus apm's staging dirs. The cache and the skills dir are
// shared with Claude Code and with skills the user wrote, so anything apm
// did not install is out of scope, and so is every path Claude Code's
// registry still uses. Skills are removed by apm remove, not here.
func findOrphans(lock *config.Lock, toolDir string, reg *claude.Registry) ([]string, error) {
	referenced := map[string]bool{}
	managed := map[string]bool{}
	for _, p := range lock.Plugins {
		if p.InstallPath != "" {
			referenced[filepath.Clean(p.InstallPath)] = true
		}
		if name, mkt, err := config.SplitID(p.ID); err == nil {
			managed[filepath.Join(mkt, name)] = true
		}
	}
	if reg != nil {
		for _, entries := range reg.Plugins {
			for _, e := range entries {
				referenced[filepath.Clean(e.InstallPath)] = true
			}
		}
	}

	var orphans []string
	cacheDir := claude.CacheDir(toolDir)
	for key := range managed {
		pluginDir := filepath.Join(cacheDir, key)
		versions, err := os.ReadDir(pluginDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, v := range versions {
			vPath := filepath.Clean(filepath.Join(pluginDir, v.Name()))
			if v.IsDir() && !referenced[vPath] {
				orphans = append(orphans, vPath)
			}
		}
	}

	for _, staging := range []string{
		filepath.Join(target.SkillsDir(toolDir), ".staging"),
		filepath.Join(toolDir, "plugins", ".apm-staging"),
	} {
		if info, err := os.Lstat(staging); err == nil && info.IsDir() {
			orphans = append(orphans, staging)
		}
	}
	slices.Sort(orphans)
	return orphans, nil
}

func dirSize(path string) int64 {
	var size int64
	filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(b)/float64(div), "KMGTPE"[exp])
}

func init() {
	pruneCmd.Flags().BoolVarP(&pruneForce, "force", "f", false, "remove without confirmation")
}
