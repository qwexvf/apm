---
title: apm install
description: Install all plugins from apm.lock deterministically.
sidebar:
  label: install
  order: 20
---

Install every plugin listed in `apm.lock` at the exact pinned version. Equivalent to `npm ci` — no resolution, no surprises.

## Usage

```sh
apm install
```

## What it does

1. Reads `apm.lock`
2. For each plugin, reuses the cached install path if its files match the locked `integrity`
3. Downloads missing or changed plugins and skills at the locked `commit_sha`, and fails if their files do not match `integrity`
4. Updates `installed_plugins.json` and `settings.json` in Claude Code, keeping fields apm does not manage

A plugin that Claude Code updated on its own is switched back to the locked version; `apm list` shows such plugins as `drift`.

## When to use

- After cloning a repo that has `apm.toml` + `apm.lock`
- On a new machine to reproduce the exact plugin state your team uses
- In CI to verify plugins install cleanly

## Exit codes

| Code | Meaning |
|------|---------|
| `0` | All plugins installed successfully |
| `1` | One or more plugins failed — details printed to stderr |

## Flags

| Flag | Description |
|------|-------------|
| `--global` | Read from `~/.claude/apm.lock` |
| `--local` | Read from `./.claude/apm.lock` |

> [!NOTE]
> `apm install` never changes versions in `apm.toml` or `apm.lock`; use `apm add` or `apm update` for that. It does write `install_path` and upgrade legacy `sha256:` integrity values in `apm.lock`.
