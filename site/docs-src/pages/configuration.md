---
title: Configuration
seoTitle: Configuration, Profiles & Env Vars — OpenBooks Docs
description: Configure local SQLite and remote server profiles in config.toml, inspect flag and profile precedence, and browse every BOOKS_* environment variable.
card: Profiles, flags, and every BOOKS_* variable.
---

OpenBooks resolves its target database or remote server using predictable precedence so you can switch between local folders and hosted servers without repeating `--db` or `--server` on every call.

## Resolution precedence

Highest priority to lowest:

1. **CLI flags** (`--profile`, `--db`, `--server`, `--token`, `--entity`, `--master-key`)
2. **Environment variables** (`BOOKS_PROFILE`, `BOOKS_DB`, `BOOKS_SERVER`, `BOOKS_TOKEN`, `BOOKS_ENTITY`, `BOOKS_MASTER_KEY`)
3. **Active profile** in `~/.config/books/config.toml` (override path with `--config` or `BOOKS_CONFIG`)
4. **Local folder fallback** — `./books.db` in the current working directory if neither a database nor server is configured

Passing `--server` (or setting `BOOKS_SERVER`) overrides and clears any local `db` inherited from an active local profile; passing `--db` (or `BOOKS_DB`) similarly clears an inherited remote `server`.

:::note Local books.toml files
`books init` writes a metadata file (`books.toml`) inside the initialized directory for human reference, while the CLI automatically falls back to `./books.db` in the current working directory when no profile, `--db`, or `--server` is set.
:::

## Named profiles

Manage multiple local folders and hosted servers cleanly with `books profile`:

```bash Add local and remote profiles and switch between them
books profile add northwind-local \
  --target-db ~/Books/northwind/books.db \
  --default-entity northwind \
  --use

books profile add prod \
  --target-server https://books.example.com \
  --default-entity northwind

books profile list
books profile use prod
```

Bearer tokens for remote profiles are stored in your OS keychain (or encrypted file keyring when `BOOKS_KEYRING_BACKEND=file`), never in plaintext inside `config.toml`.

```toml Example ~/.config/books/config.toml
active_profile = "northwind-local"

[profiles.northwind-local]
db = "/Users/alex/Books/northwind/books.db"
entity = "northwind"

[profiles.prod]
server = "https://books.example.com"
entity = "northwind"
```

## Environment variables

All `BOOKS_*` environment variables — including database, blob storage, OIDC SSO (`BOOKS_OIDC_*`), SCIM 2.0 (`BOOKS_SCIM_TOKEN`), trusted reverse-proxy headers (`BOOKS_TRUSTED_PROXY_*`), and server setup (`BOOKS_PUBLIC_URL`, `BOOKS_BOOTSTRAP_CODE`) — are extracted directly from the CLI flag definitions:

<!-- @ref:env -->

## Verify resolved configuration

Run `books auth status` before scripting writes to confirm which database or remote server is active:

:::proof Confirm active target and profile resolution
books auth status
---output---
FIELD           VALUE
+ mode            local
db              ./northwind/books.db
entity          northwind
actor_id        local:owner
role            owner
encryption_key  obk_fp_65759f238ae5
s3_configured   false
:::
