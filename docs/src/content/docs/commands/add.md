---
title: apm add
description: Add a plugin or skill to the manifest and install it.
sidebar:
  label: add
  order: 10
---

Add a plugin or skill to `apm.toml`, resolve its version, download it, and update `apm.lock`.

`apm add` handles two kinds of dependency and picks the right one automatically:

- **Plugins** come from a registered marketplace: `name@marketplace`.
- **Skills** come from any GitHub repo: `name@owner/repo[:subpath]`.

The second `@`-segment disambiguates: if it contains a `/` it's a repo (skill), otherwise it's a marketplace ID (plugin).

## Usage

```sh
apm add <name@marketplace[@constraint]>              # plugin
apm add <name@owner/repo[:subpath][@constraint]>     # skill
```

## Arguments

| Argument | Description |
|----------|-------------|
| `name@marketplace` | Plugin identity. `name` is the plugin name, `marketplace` is a registered marketplace ID (no `/`). |
| `name@owner/repo` | Skill identity. `owner/repo` is a GitHub repo. |
| `:subpath` | Optional. Directory inside the repo that holds `SKILL.md`, when the skill isn't at the repo root. |
| `@constraint` | Optional version constraint. Defaults to `*` (latest). Applies to both kinds. |

## Examples

### Plugins

```sh
# latest version
apm add caveman@caveman

# semver range
apm add figma@claude-plugins-official@^2.1.0

# exact version
apm add gopls-lsp@claude-plugins-official@1.0.0

# pin to a commit SHA
apm add caveman@caveman@ef6050c5e184

# pin to a branch (resolved to SHA in lockfile)
apm add myplugin@mymarketplace@main
```

### Skills

```sh
# skill in a subdirectory of a repo
apm add frontend-design@vercel-labs/skills:skills/frontend-design

# a repo whose SKILL.md sits under skills/<name>/
apm add hallmark@Nutlope/hallmark:skills/hallmark

# skill at the repo root (no subpath)
apm add my-skill@me/my-skill-repo

# pin a skill to a branch
apm add graphify@qwexvf/dotfiles:.claude/skills/graphify@main
```

## What it does

**For plugins:**

1. Parses `name@marketplace[@constraint]`
2. Reads the plugin's entry in the marketplace's `.claude-plugin/marketplace.json` (cloning the marketplace first if it is not on disk)
3. Finds the files from the entry's `source`: a folder of the marketplace repo (`"./plugins/x"`), or another GitHub repo (`github`, `url`, `git-subdir`)
4. Picks the commit: a `sha` pinned by the marketplace, else the constraint resolved against that repo's tags (or the entry's `ref` when the constraint is `*`)
5. Downloads that commit and keeps only the plugin's folder, at `~/.claude/plugins/cache/<marketplace>/<name>/<version>/`, where `<version>` is named as Claude Code names it (see [lockfile](../../guides/lockfile/))
6. Updates `installed_plugins.json` and `settings.json` in Claude Code's config dir
7. Appends to the `[plugins]` table in `apm.toml`
8. Writes a pinned entry to `apm.lock`

A plugin whose marketplace pins a commit (`sha` in its source) only accepts the constraint `*`; another constraint is an error rather than silently ignored. Sources on hosts other than github.com, and the `npm`, `archive` and `command` source types, are not supported yet and fail with an error.

**For skills:**

1. Parses `name@owner/repo[:subpath][@constraint]`
2. Resolves the constraint against the repo's tags (or a branch/commit SHA)
3. Downloads the repo tarball at the resolved commit, verifies `SKILL.md` exists at `:subpath` (or root)
4. Moves the skill directory into `<claudeDir>/skills/<name>/`
5. Appends to the `[skills]` table in `apm.toml`
6. Writes a pinned entry (with integrity hash) to `apm.lock`

Repos without tags resolve to a commit SHA — that becomes the pinned version.

## Flags

| Flag | Description |
|------|-------------|
| `--global` | Install to user scope (`~/.claude/`) |
| `--local` | Install to project scope (`./.claude/`) |

## Notes

> [!NOTE]
> If no manifest exists yet, `apm add` creates one automatically before proceeding.

> [!TIP]
> apm needs a GitHub token to avoid rate limiting: `GITHUB_TOKEN`, `GH_TOKEN`, or a `gh auth login`. See [GitHub token](../../reference/github-token/).

> [!TIP]
> When a skill's `SKILL.md` isn't at the repo root, point `:subpath` at the directory that contains it. `apm` errors out with `no SKILL.md at <subpath>` if it can't find one.

See the [Skills guide](/guides/skills/) for the full workflow.
