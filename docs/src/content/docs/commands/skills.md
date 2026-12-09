---
title: apm skills
description: Show every installed skill, including ones apm did not install.
sidebar:
  label: skills
  order: 55
---

Find skills wherever they are installed and show who looks after each one. Nothing is changed.

## Usage

```sh
apm skills            # one line per skill, one line per plugin
apm skills --expand   # also list each skill inside plugins
apm skills --json
```

## Where it looks

- `~/.claude/skills`, `~/.agents/skills` and `~/.config/opencode/skills`
- `skills/` inside every plugin in Claude Code's `installed_plugins.json`
- `.claude/skills` of the project you are in (the nearest one above the current folder, not counting the one in your home folder)
- the places listed under `[discover]` in any `apm.toml` that applies: the user one for each tool, and the one in the current folder

```toml
[discover]
  paths         = ["~/work/skills"]  # folders holding <name>/SKILL.md
  project_roots = ["~/projects"]     # searched up to 4 levels deep for <repo>/.claude/skills
```

`project_roots` skips `node_modules` and hidden folders other than `.claude`.

## Kinds

| Kind | Meaning |
|------|---------|
| `managed` | Installed by apm: in `apm.lock` |
| `symlink` | A link to a folder elsewhere, often a repo; the target is shown after `->` |
| `plugin` | Ships inside an installed plugin |
| `unmanaged` | A plain folder no tool tracks |
| `broken` | A link whose target no longer exists |

## Name collisions

A name marked `(!)` is used by skills with different files. The same skill copied into several folders is not marked. Skills in two different projects never load together, so a project skill is only compared with the shared folders. Plugin skills are not compared, because Claude Code prefixes them with the plugin name.
