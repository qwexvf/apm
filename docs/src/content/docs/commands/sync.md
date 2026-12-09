---
title: apm sync
description: Repair Claude Code state from apm.lock without re-downloading.
sidebar:
  label: sync
  order: 90
---

Write plugin entries into Claude Code's `installed_plugins.json` and `settings.json` based on `apm.lock`, without downloading anything.

## Usage

```sh
apm sync
```

## When to use

- Claude Code lost track of installed plugins (registry got corrupted or reset)
- You copied plugin files manually and need Claude Code to recognize them
- After a Claude Code update that reset `settings.json`

## What it does

For each entry in `apm.lock`:
1. Checks that the plugin's cache folder (`plugins/cache/<marketplace>/<name>/<version>`) exists on disk
2. Writes the entry to `installed_plugins.json`
3. Sets `enabledPlugins[id] = true` in `settings.json`

If a plugin is not on disk, it prints a warning and skips it; run `apm install` to download it. Locked skills are checked the same way.

> [!TIP]
> `apm sync` is a repair tool, not a substitute for `apm install`. Use `install` when you need the files; use `sync` when the files exist but Claude Code doesn't know about them.
