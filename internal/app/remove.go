package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/installer"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/target"
)

// Remove uninstalls a plugin or skill and drops it from apm.toml, apm.lock
// and Claude Code's state. Files are deleted first, so a failure leaves
// the records pointing at what is still there.
func (a *App) Remove(arg string) error {
	if !a.HasManifest {
		return errors.New("no manifest found: run apm init")
	}
	if ref.IsSkill(arg) {
		s, _, err := ref.ParseSkillArg(arg)
		if err != nil {
			return err
		}
		return a.removeSkill(s)
	}
	p, _, err := ref.ParsePluginArg(arg)
	if err != nil {
		return err
	}
	return a.removePlugin(p)
}

func (a *App) removePlugin(p ref.Plugin) error {
	id := p.String()
	if _, inManifest := a.Manifest.Plugins[id]; !inManifest && a.Lock.Plugins.Get(id) == nil {
		return fmt.Errorf("%s is not managed by apm", id)
	}
	if locked := a.Lock.Plugins.Get(id); locked == nil {
		a.warnf("%s not in lockfile, no files removed\n", id)
	} else {
		for _, rel := range locked.Extracted {
			if err := installer.RemoveWithin(a.ToolDir, a.extractedPath(rel)); err != nil {
				return fmt.Errorf("uninstall %s: %w", rel, err)
			}
		}
		path, err := a.inst.PluginPath(p, locked.Version)
		if err != nil {
			return err
		}
		if err := installer.RemoveWithin(claude.CacheDir(a.ToolDir), path); err != nil {
			return fmt.Errorf("uninstall: %w", err)
		}
	}

	if _, ok := a.Manifest.Plugins[id]; !ok {
		a.warnf("%s not in manifest\n", id)
	}
	delete(a.Manifest.Plugins, id)
	if err := a.SaveManifest(); err != nil {
		return err
	}
	a.Lock.Plugins.Remove(id)
	if err := a.Lock.Save(a.ManifestDir); err != nil {
		return err
	}
	cs, err := a.loadClaude()
	if err != nil {
		return err
	}
	if cs != nil {
		cs.reg.Remove(id, string(a.Scope))
		cs.settings.DisablePlugin(id)
		if err := cs.save(a.ToolDir); err != nil {
			return err
		}
	}
	a.logf("✓ removed %s\n", id)
	return nil
}

func (a *App) removeSkill(s ref.Skill) error {
	id := s.String()
	if _, inManifest := a.Manifest.Skills[id]; !inManifest && a.Lock.Skills.Get(id) == nil {
		return fmt.Errorf("%s is not managed by apm", id)
	}
	if a.Lock.Skills.Get(id) == nil {
		a.warnf("%s not in lockfile, no files removed\n", id)
	} else if err := installer.RemoveWithin(target.SkillsDir(a.ToolDir), a.inst.SkillPath(s)); err != nil {
		return fmt.Errorf("uninstall: %w", err)
	}
	if _, ok := a.Manifest.Skills[id]; !ok {
		a.warnf("%s not in manifest\n", id)
	}
	delete(a.Manifest.Skills, id)
	if err := a.SaveManifest(); err != nil {
		return err
	}
	a.Lock.Skills.Remove(id)
	if err := a.Lock.Save(a.ManifestDir); err != nil {
		return err
	}
	a.logf("✓ removed skill %s\n", id)
	return nil
}

// extractedPath turns a lock's extracted entry into a path. Locks written
// by apm 0.3 hold absolute paths; RemoveWithin still refuses those unless
// they are inside the tool folder.
func (a *App) extractedPath(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(a.ToolDir, filepath.FromSlash(p))
}

// Orphans lists cached versions of apm-managed plugins that neither
// apm.lock nor Claude Code's registry points at, plus apm's staging
// folders. The cache and the skills folder are shared with Claude Code and
// with skills the user wrote, so nothing apm did not install is listed.
// Removed skills are deleted by apm remove, not here.
func (a *App) Orphans() ([]string, error) {
	referenced := map[string]bool{}
	var managed []ref.Plugin
	for _, locked := range a.Lock.Plugins {
		p, err := ref.ParsePluginID(locked.ID)
		if err != nil {
			return nil, err
		}
		managed = append(managed, p)
		if path, err := a.inst.PluginPath(p, locked.Version); err == nil {
			referenced[path] = true
		}
	}
	if a.IsClaude() {
		reg, err := claude.LoadRegistry(a.ToolDir)
		if err != nil {
			return nil, err
		}
		for _, entries := range reg.Plugins {
			for _, e := range entries {
				referenced[filepath.Clean(e.InstallPath)] = true
			}
		}
	}

	var orphans []string
	for _, p := range managed {
		dir := filepath.Join(claude.CacheDir(a.ToolDir), p.Marketplace, p.Name)
		versions, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, v := range versions {
			path := filepath.Join(dir, v.Name())
			if v.IsDir() && !referenced[path] {
				orphans = append(orphans, path)
			}
		}
	}
	for _, staging := range a.stagingDirs() {
		// the folder itself stays between installs; only leftovers count
		if entries, err := os.ReadDir(staging); err == nil && len(entries) > 0 {
			orphans = append(orphans, staging)
		}
	}
	slices.Sort(orphans)
	return slices.Compact(orphans), nil
}

func (a *App) stagingDirs() []string {
	return []string{
		filepath.Join(target.SkillsDir(a.ToolDir), ".staging"),
		filepath.Join(a.ToolDir, "plugins", ".apm-staging"),
	}
}

// RemoveOrphans deletes paths returned by Orphans. Anything else is refused.
func (a *App) RemoveOrphans(paths []string) error {
	allowed := map[string]bool{}
	orphans, err := a.Orphans()
	if err != nil {
		return err
	}
	for _, p := range orphans {
		allowed[p] = true
	}
	var failed []error
	for _, p := range paths {
		if !allowed[p] {
			failed = append(failed, fmt.Errorf("%s is not an orphan", p))
			continue
		}
		if err := installer.RemoveWithin(a.ToolDir, p); err != nil {
			failed = append(failed, err)
			continue
		}
		a.logf("  removed %s\n", p)
	}
	return errors.Join(failed...)
}
