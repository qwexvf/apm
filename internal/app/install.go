package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/qwexvf/apm/internal/claude"
	"github.com/qwexvf/apm/internal/config"
	"github.com/qwexvf/apm/internal/installer"
	"github.com/qwexvf/apm/internal/marketplace"
	"github.com/qwexvf/apm/internal/ref"
	"github.com/qwexvf/apm/internal/resolver"
	"github.com/qwexvf/apm/pkg/version"
)

// installPlugin puts the plugin pinned by pin on disk and returns its lock
// entry. pin.Version is empty for a fresh resolve; the installer then names
// the folder (entryVersion is the marketplace entry's version for that).
// prev is the plugin's current lock entry, if any: its version and
// integrity are reused when it pins the same files, and its extracted
// files may be overwritten. For Claude Code the plugin is recorded in cs.
func (a *App) installPlugin(ctx context.Context, cs *claudeState, p ref.Plugin, pin config.Locked, entryVersion string, prev *config.Locked) (config.Locked, *installer.Result, error) {
	entry := pin
	entry.ID = p.String()
	var owned []string
	if prev != nil {
		owned = prev.Extracted
		same := prev.CommitSHA == entry.CommitSHA && prev.Repo() == entry.Repo() && prev.Subdir == entry.Subdir
		if same && entry.Version == "" {
			entry.Version = prev.Version
		}
		if same && entry.Integrity == "" {
			entry.Integrity = prev.Integrity
		}
	}
	res, err := a.inst.Plugin(ctx, p, installer.Source{
		Repo: entry.Repo(), Subdir: entry.Subdir, Version: entry.Version,
		CommitSHA: entry.CommitSHA, Integrity: entry.Integrity, EntryVersion: entryVersion,
	})
	if err != nil {
		return entry, nil, err
	}
	entry.Version, entry.Integrity = res.Version, res.Integrity

	if !a.IsClaude() {
		skills := marketplace.SkillDirs(res.InstallPath, entry.SkillDirs)
		if entry.Extracted, err = a.inst.ExtractComponents(res.InstallPath, skills, owned); err != nil {
			return entry, nil, fmt.Errorf("extract components: %w", err)
		}
		for _, rel := range entry.Extracted {
			a.logf("  extracted %s\n", rel)
		}
	}
	if cs != nil {
		cs.reg.Upsert(entry.ID, claude.InstallEntry{
			Scope:        string(a.Scope),
			InstallPath:  res.InstallPath,
			Version:      entry.Version,
			GitCommitSHA: entry.CommitSHA,
			InstalledAt:  time.Now().UTC(),
		})
		cs.settings.EnablePlugin(entry.ID, true)
	}
	return entry, res, nil
}

func (a *App) installSkill(ctx context.Context, s ref.Skill, pin, prev *config.Locked) (config.Locked, *installer.Result, error) {
	entry := config.Locked{
		ID:          s.String(),
		Version:     pin.Version,
		CommitSHA:   pin.CommitSHA,
		ResolvedURL: "https://github.com/" + s.Repo,
		Integrity:   pin.Integrity,
	}
	if prev != nil && prev.CommitSHA == pin.CommitSHA && entry.Integrity == "" {
		entry.Integrity = prev.Integrity
	}
	res, err := a.inst.Skill(ctx, s, installer.Source{
		Repo: s.Repo, Version: entry.Version, CommitSHA: entry.CommitSHA, Integrity: entry.Integrity,
	})
	if err != nil {
		return entry, nil, err
	}
	entry.Integrity = res.Integrity
	return entry, res, nil
}

// Add resolves, installs and records a plugin (name@marketplace) or a skill
// (name@owner/repo[:subpath]), with an optional @constraint.
func (a *App) Add(ctx context.Context, arg string) error {
	if ref.IsSkill(arg) {
		s, constraint, err := ref.ParseSkillArg(arg)
		if err != nil {
			return err
		}
		return a.AddSkill(ctx, s, constraint)
	}
	p, constraint, err := ref.ParsePluginArg(arg)
	if err != nil {
		return err
	}
	return a.AddPlugin(ctx, p, constraint)
}

// AddPlugin resolves and installs a plugin and records it in apm.toml,
// apm.lock and, for Claude Code, its state files.
func (a *App) AddPlugin(ctx context.Context, p ref.Plugin, constraint string) error {
	a.logf("resolving %s...\n", p)
	plan, err := a.planPlugin(ctx, p, constraint, false)
	if err != nil {
		return err
	}
	a.logf("resolved: %s @ %s (%s, from %s)\n", p, plan.res.Version, version.ShortSHA(plan.res.CommitSHA), plan.entry.Source)

	cs, err := a.loadClaude()
	if err != nil {
		return err
	}
	entry, _, err := a.installPlugin(ctx, cs, p, plan.locked(p.String()), plan.entry.Version, a.Lock.Plugins.Get(p.String()))
	if err != nil {
		return err
	}

	// manifest and lock first: Claude Code's state can be rebuilt with apm sync
	a.Manifest.AddPlugin(p.String(), constraint)
	if err := a.SaveManifest(); err != nil {
		return err
	}
	a.Lock.Plugins.Upsert(entry)
	if err := a.Lock.Save(a.ManifestDir); err != nil {
		return err
	}
	if err := cs.save(a.ToolDir); err != nil {
		return err
	}
	a.logf("✓ installed %s @ %s\n", p, entry.Version)
	return nil
}

// AddSkill resolves and installs a skill and records it in apm.toml and
// apm.lock.
func (a *App) AddSkill(ctx context.Context, s ref.Skill, constraint string) error {
	a.logf("resolving %s...\n", s)
	res, err := resolver.Resolve(ctx, a.gh, s.Repo, constraint)
	if err != nil {
		return err
	}
	a.logf("resolved: %s @ %s (%s)\n", s, res.Version, version.ShortSHA(res.CommitSHA))

	entry, _, err := a.installSkill(ctx, s, &config.Locked{Version: res.Version, CommitSHA: res.CommitSHA}, a.Lock.Skills.Get(s.String()))
	if err != nil {
		return err
	}
	a.Manifest.AddSkill(s.String(), constraint)
	if err := a.SaveManifest(); err != nil {
		return err
	}
	a.Lock.Skills.Upsert(entry)
	if err := a.Lock.Save(a.ManifestDir); err != nil {
		return err
	}
	a.logf("✓ installed skill %s @ %s\n", s, entry.Version)
	return nil
}

// Install puts every locked plugin and skill on disk at its locked commit.
// It keeps going past failures and returns them together at the end.
func (a *App) Install(ctx context.Context) error {
	if !a.HasManifest {
		return errors.New("no manifest found: run apm init")
	}
	if len(a.Lock.Plugins) == 0 && len(a.Lock.Skills) == 0 {
		a.logf("lockfile is empty: run apm add <plugin>\n")
		return nil
	}
	cs, err := a.loadClaude()
	if err != nil {
		return err
	}

	var failed []error
	lockChanged := false
	for i, locked := range a.Lock.Plugins {
		entry, err := a.installLockedPlugin(ctx, cs, locked)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", locked.ID, err))
			continue
		}
		if !reflect.DeepEqual(entry, locked) {
			a.Lock.Plugins[i], lockChanged = entry, true
		}
	}
	for i, locked := range a.Lock.Skills {
		s, err := ref.ParseSkillID(locked.ID)
		if err != nil {
			failed = append(failed, err)
			continue
		}
		entry, _, err := a.installSkill(ctx, s, &locked, nil)
		if err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", locked.ID, err))
			continue
		}
		if entry.Integrity != locked.Integrity {
			a.Lock.Skills[i].Integrity, lockChanged = entry.Integrity, true
		}
		a.logf("✓ skill %s @ %s\n", locked.ID, locked.Version)
	}

	if lockChanged {
		if err := a.Lock.Save(a.ManifestDir); err != nil {
			return err
		}
	}
	if err := cs.save(a.ToolDir); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d item(s) failed to install:\n%w", len(failed), errors.Join(failed...))
	}
	a.logf("\n%d item(s) installed\n", len(a.Lock.Plugins)+len(a.Lock.Skills))
	return nil
}

func (a *App) installLockedPlugin(ctx context.Context, cs *claudeState, locked config.Locked) (config.Locked, error) {
	p, err := ref.ParsePluginID(locked.ID)
	if err != nil {
		return locked, err
	}
	if locked.Source == "" {
		return a.repairLegacyPlugin(ctx, cs, p, locked)
	}
	if cs != nil {
		for _, e := range cs.reg.Get(locked.ID) {
			if e.Scope == string(a.Scope) && e.Version != locked.Version {
				a.logf("  note: %s is installed at %s outside apm; switching to locked %s\n", locked.ID, e.Version, locked.Version)
			}
		}
	}
	entry, res, err := a.installPlugin(ctx, cs, p, locked, "", &locked)
	if err != nil {
		return locked, err
	}
	if res.Cached {
		a.logf("✓ %s @ %s  (cached)\n", locked.ID, entry.Version)
	} else {
		a.logf("✓ %s @ %s\n", locked.ID, entry.Version)
	}
	return entry, nil
}

// repairLegacyPlugin handles a lock entry from apm 0.3, which installed
// every plugin from the root of its marketplace repo. When the marketplace
// entry agrees (the plugin is the repo root) only the lock is completed;
// otherwise the plugin is resolved again and installed from its real
// source, and the old cache folder is left for apm prune.
func (a *App) repairLegacyPlugin(ctx context.Context, cs *claudeState, p ref.Plugin, locked config.Locked) (config.Locked, error) {
	constraint := a.Manifest.Plugins[locked.ID]
	plan, err := a.planPlugin(ctx, p, constraint, false)
	if err != nil {
		return locked, fmt.Errorf("locked by apm 0.3 and its source cannot be checked: %w", err)
	}
	pin := locked
	pin.ResolvedURL = "https://github.com/" + locked.Repo()
	pin.Source, pin.Subdir, pin.SkillDirs = plan.entry.Source.String(), plan.entry.Source.Path, plan.entry.Skills
	if plan.repo != locked.Repo() || plan.entry.Source.Path != "" {
		a.warnf("%s was installed from the whole %s repo by an older apm; reinstalling from %s\n", locked.ID, locked.Repo(), plan.entry.Source)
		pin = plan.locked(locked.ID)
	}
	// apm 0.3 named the folder after the git tag (v5.1.0) where Claude Code
	// uses plugin.json's version (5.1.0); its updater then saw a different
	// version and replaced the plugin. Clearing the version makes the
	// installer derive Claude Code's name; integrity still checks the files.
	pin.Version = ""
	prev := locked
	prev.Version = ""
	entry, _, err := a.installPlugin(ctx, cs, p, pin, plan.entry.Version, &prev)
	if err != nil {
		return locked, err
	}
	if entry.Version != locked.Version {
		a.logf("  %s: folder %s renamed to %s, as Claude Code names it\n", locked.ID, locked.Version, entry.Version)
	}
	a.logf("✓ %s @ %s\n", locked.ID, entry.Version)
	return entry, nil
}

// Update is one available update found by PlanUpdates.
type Update struct {
	ID         string
	Skill      bool
	Constraint string
	Repo       string
	From       string // locked version, "" when not installed
	To         resolver.Result
	plan       *pluginPlan
}

// PlanUpdates resolves the manifest constraints of the given plugins and
// skills (all of them when args is empty) and returns the ones whose
// commit or source differs from the lock. Items that could not be checked
// are returned in failed; err is for bad arguments.
func (a *App) PlanUpdates(ctx context.Context, args []string) (updates []Update, failed []error, err error) {
	plugins, skills := a.Manifest.Plugins, a.Manifest.Skills
	if len(args) > 0 {
		plugins, skills = map[string]string{}, map[string]string{}
		for _, arg := range args {
			id, constraint, isSkill, err := a.manifestEntry(arg)
			if err != nil {
				return nil, nil, err
			}
			if isSkill {
				skills[id] = constraint
			} else {
				plugins[id] = constraint
			}
		}
	}
	fail := func(id string, err error) {
		a.logf("  ✗ %s: %v\n", id, err)
		failed = append(failed, fmt.Errorf("%s: %w", id, err))
	}

	for _, id := range slices.Sorted(maps.Keys(plugins)) {
		p, err := ref.ParsePluginID(id)
		if err != nil {
			return nil, nil, err
		}
		plan, err := a.planPlugin(ctx, p, plugins[id], true)
		if err != nil {
			fail(id, err)
			continue
		}
		locked := a.Lock.Plugins.Get(id)
		if plan.sameFiles(locked) {
			a.logf("  %s: already at %s\n", id, locked.Version)
			continue
		}
		u := Update{ID: id, Constraint: plugins[id], Repo: plan.repo, To: plan.res, plan: plan}
		if locked != nil {
			u.From = locked.Version
		}
		updates = append(updates, u)
	}
	for _, id := range slices.Sorted(maps.Keys(skills)) {
		s, err := ref.ParseSkillID(id)
		if err != nil {
			return nil, nil, err
		}
		res, err := resolver.Resolve(ctx, a.gh, s.Repo, skills[id])
		if err != nil {
			fail(id, err)
			continue
		}
		locked := a.Lock.Skills.Get(id)
		if locked != nil && locked.CommitSHA == res.CommitSHA {
			a.logf("  %s: already at %s\n", id, res.Version)
			continue
		}
		u := Update{ID: id, Skill: true, Constraint: skills[id], Repo: s.Repo, To: *res}
		if locked != nil {
			u.From = locked.Version
		}
		updates = append(updates, u)
	}
	return updates, failed, nil
}

// manifestEntry finds the manifest entry an update argument names.
func (a *App) manifestEntry(arg string) (id, constraint string, isSkill bool, err error) {
	if ref.IsSkill(arg) {
		s, _, err := ref.ParseSkillArg(arg)
		if err != nil {
			return "", "", false, err
		}
		id, isSkill = s.String(), true
		constraint, ok := a.Manifest.Skills[id]
		if !ok {
			return "", "", false, fmt.Errorf("%s not in manifest", id)
		}
		return id, constraint, true, nil
	}
	p, _, err := ref.ParsePluginArg(arg)
	if err != nil {
		return "", "", false, err
	}
	id = p.String()
	constraint, ok := a.Manifest.Plugins[id]
	if !ok {
		return "", "", false, fmt.Errorf("%s not in manifest", id)
	}
	return id, constraint, false, nil
}

// ApplyUpdates installs the planned updates and records them.
func (a *App) ApplyUpdates(ctx context.Context, updates []Update) error {
	cs, err := a.loadClaude()
	if err != nil {
		return err
	}
	var failed []error
	for _, u := range updates {
		pin := &config.Locked{Version: u.To.Version, CommitSHA: u.To.CommitSHA}
		var entry config.Locked
		if u.Skill {
			s, perr := ref.ParseSkillID(u.ID)
			if perr != nil {
				return perr
			}
			entry, _, err = a.installSkill(ctx, s, pin, a.Lock.Skills.Get(u.ID))
		} else {
			p, perr := ref.ParsePluginID(u.ID)
			if perr != nil {
				return perr
			}
			entry, _, err = a.installPlugin(ctx, cs, p, u.plan.locked(u.ID), u.plan.entry.Version, a.Lock.Plugins.Get(u.ID))
		}
		if err != nil {
			a.logf("  ✗ %s: %v\n", u.ID, err)
			failed = append(failed, fmt.Errorf("%s: %w", u.ID, err))
			continue
		}
		if u.Skill {
			a.Lock.Skills.Upsert(entry)
		} else {
			a.Lock.Plugins.Upsert(entry)
		}
		a.logf("  ✓ %s @ %s\n", u.ID, entry.Version)
	}

	// lock first: Claude Code's state can be rebuilt with apm sync
	if err := a.Lock.Save(a.ManifestDir); err != nil {
		return err
	}
	if err := cs.save(a.ToolDir); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d item(s) failed to update:\n%w", len(failed), errors.Join(failed...))
	}
	return nil
}

// Relock resolves every manifest constraint again and rewrites apm.lock
// from scratch, without installing anything.
func (a *App) Relock(ctx context.Context) error {
	if !a.HasManifest {
		return errors.New("no manifest found: run apm init")
	}
	lock := config.NewLock()
	for _, id := range slices.Sorted(maps.Keys(a.Manifest.Plugins)) {
		p, err := ref.ParsePluginID(id)
		if err != nil {
			return err
		}
		a.logf("resolving %s @ %s...\n", id, a.Manifest.Plugins[id])
		plan, err := a.planPlugin(ctx, p, a.Manifest.Plugins[id], true)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		e := plan.locked(id)
		// the folder name is only known after download: keep it for an
		// unchanged pin, else apm install fills it in
		if prev := a.Lock.Plugins.Get(id); plan.sameFiles(prev) {
			e.Version, e.Integrity, e.Extracted = prev.Version, prev.Integrity, prev.Extracted
		}
		a.logf("  locked %s @ %s\n", id, version.ShortSHA(plan.res.CommitSHA))
		lock.Plugins.Upsert(e)
	}
	for _, id := range slices.Sorted(maps.Keys(a.Manifest.Skills)) {
		s, err := ref.ParseSkillID(id)
		if err != nil {
			return err
		}
		e, err := a.lockOne(ctx, id, a.Manifest.Skills[id], s.Repo)
		if err != nil {
			return err
		}
		lock.Skills.Upsert(e)
	}
	if err := lock.Save(a.ManifestDir); err != nil {
		return err
	}
	a.Lock = lock
	a.logf("\n%s updated (%d plugins, %d skills)\n", config.LockFile, len(lock.Plugins), len(lock.Skills))
	return nil
}

func (a *App) lockOne(ctx context.Context, id, constraint, repo string) (config.Locked, error) {
	a.logf("resolving %s @ %s...\n", id, constraint)
	res, err := resolver.Resolve(ctx, a.gh, repo, constraint)
	if err != nil {
		return config.Locked{}, err
	}
	a.logf("  locked %s @ %s\n", id, res.Version)
	e := config.Locked{ID: id, Version: res.Version, CommitSHA: res.CommitSHA, ResolvedURL: "https://github.com/" + repo}
	// keep the integrity of an unchanged pin, so install can still verify it
	if prev := a.Lock.Skills.Get(id); prev != nil && prev.CommitSHA == res.CommitSHA {
		e.Integrity = prev.Integrity
	}
	return e, nil
}

// Sync rebuilds Claude Code's registry and settings from apm.lock for
// plugins already on disk, and reports skills that are missing. It
// downloads nothing.
func (a *App) Sync() error {
	if !a.HasManifest {
		return errors.New("no manifest found: run apm init")
	}
	cs, err := a.loadClaude()
	if err != nil {
		return err
	}
	if cs == nil && len(a.Lock.Plugins) > 0 {
		a.logf("  note: skipping plugins, not supported for target %s\n", a.Tool)
	}
	if cs != nil {
		for _, locked := range a.Lock.Plugins {
			p, err := ref.ParsePluginID(locked.ID)
			if err != nil {
				return err
			}
			path, err := a.inst.PluginPath(p, locked.Version)
			if err != nil || !exists(path) {
				a.warnf("%s is not on disk: run apm install\n", locked.ID)
				continue
			}
			cs.reg.Upsert(locked.ID, claude.InstallEntry{
				Scope: string(a.Scope), InstallPath: path, Version: locked.Version,
				GitCommitSHA: locked.CommitSHA, InstalledAt: time.Now().UTC(),
			})
			cs.settings.EnablePlugin(locked.ID, true)
			a.logf("  ✓ synced %s @ %s\n", locked.ID, locked.Version)
		}
		if err := cs.save(a.ToolDir); err != nil {
			return err
		}
	}
	for _, locked := range a.Lock.Skills {
		s, err := ref.ParseSkillID(locked.ID)
		if err != nil {
			return err
		}
		if !exists(filepath.Join(a.inst.SkillPath(s), "SKILL.md")) {
			a.warnf("skill %s is not on disk: run apm install\n", locked.ID)
			continue
		}
		a.logf("  ✓ skill %s @ %s\n", locked.ID, locked.Version)
	}
	a.logf("\nstate synced from lockfile\n")
	return nil
}
