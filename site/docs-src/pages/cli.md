---
title: CLI
seoTitle: books CLI Reference & Flags — OpenBooks Docs
description: Complete reference for every books CLI command, flag, JSON/TSV output mode, and --dry-run check generated directly from the OpenBooks binary.
card: Every command, flag, and output format.
---

Parseable output goes to `stdout`; hints and errors go to `stderr`. Run `books schema [command] --json` to inspect the live schema from your installed binary.

## Output modes and scripting

| Flag | Output | Use for |
|---|---|---|
| *(default on TTY)* | Aligned human table | Interactive terminal inspection |
| `--json` (`-j`) | JSON envelope (`{"ok":true,"meta":{...},"data":...}`) | Scripts, `jq`, and AI agents |
| `--json --results-only` | Unwrapped `data` value only | Direct piping to `jq` |
| `--select a,b` | Dot-path field projection | Compact scriptable output |
| `--plain` (`-p`) | Tab-separated values, no color | `awk`, `cut`, and Unix pipelines |
| `--quiet` (`-q`) | Suppresses non-error stdout | Shell checks relying on exit codes |

## Dry-run preview

Commands marked with `--dry-run` below accept `-n` / `--dry-run` to compute and display the exact result without writing to the database. Passing `--dry-run` to a mutating command that does not support dry runs exits with code `2` (`dry_run_unsupported`) and writes nothing.

## Verify live CLI introspection

:::proof Inspect schema directly from the binary
books schema entry post --json --results-only | jq '{name, dry_run, flag_count: (.flags | length)}'
---output---
{
  "name": "post",
+ "dry_run": true,
  "flag_count": 9
}
:::

<!-- @ref:cli -->
