---
title: Creating a marketplace
description: How to publish plugins as a apm-compatible marketplace.
sidebar:
  label: Creating a marketplace
  order: 40
---

A marketplace is a public GitHub repo with a `.claude-plugin/marketplace.json` listing its plugins, the same file Claude Code reads. Once registered, users can install your plugins with `apm add <plugin>@<your-marketplace>`.

## Directory structure

```
my-marketplace/
├── .claude-plugin/
│   └── marketplace.json     # the list of plugins
└── plugins/                 # one directory per plugin kept in this repo
    └── my-first-plugin/
        ├── .claude-plugin/
        │   └── plugin.json  # plugin metadata
        ├── skills/
        │   └── my-skill/
        │       └── SKILL.md
        └── README.md
```

## `marketplace.json`

```json
{
  "name": "my-marketplace",
  "owner": { "name": "yourname" },
  "plugins": [
    { "name": "my-first-plugin", "source": "./plugins/my-first-plugin" },
    { "name": "other-repo-plugin", "source": { "source": "url", "url": "https://github.com/you/other.git" } }
  ]
}
```

Sources apm can install:

| `source` | Files come from |
|----------|-----------------|
| `"./path"` | a folder of the marketplace repo (`"./"` is the repo itself) |
| `{"source": "github", "repo": "owner/repo"}` | another GitHub repo |
| `{"source": "url", "url": "https://github.com/owner/repo.git"}` | another GitHub repo |
| `{"source": "git-subdir", "url": "...", "path": "plugins/x"}` | a folder of another GitHub repo |

`ref` (branch or tag) and `sha` (full commit) work on the git sources; a `sha` pins the plugin to that commit. A `skills` list on the entry limits the plugin to those skill folders.

## Plugin `plugin.json`

```json
{
  "name": "my-first-plugin",
  "description": "What this plugin does",
  "author": { "name": "yourname" },
  "version": "1.0.0"
}
```

## Plugin types

Plugins can include any combination of:

| Directory | Purpose |
|-----------|---------|
| `skills/` | Markdown skill files loaded by Claude Code |
| `agents/` | Agent definition files |
| `hooks/` | Node.js hook scripts |
| `mcp-servers/` | MCP server implementations |

## Registering with users

Users register your marketplace:

```sh
apm marketplace add my-marketplace github:yourname/my-marketplace
```

Then install plugins:

```sh
apm add my-first-plugin@my-marketplace
```

## Versioning

For plugins in the marketplace repo, apm resolves the user's constraint against the marketplace repo's tags:

```sh
git tag v1.2.0
git push origin v1.2.0
```

Users with constraint `^1.0.0` get that commit on the next `apm update`. Without tags, `*` installs the default branch.

The installed folder is named by `version` in `plugin.json` (else the entry's `version`, else the commit), as Claude Code does, so bump it on each release.
