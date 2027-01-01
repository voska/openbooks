---
title: Access and keys
description: Control access with five built-in RBAC roles, six scoped API capability packs, entity allowlists, and field-level AES-256-GCM encryption for bank tokens and vendor TINs.
---

Every token carries three independent restrictions checked on every CLI, REST, and MCP request: a **role**, an optional **API pack** (`--pack`), and an optional **entity allowlist** (`--entities`). Effective permissions are the intersection of the role and the pack.

## Issue, inspect and revoke tokens

```bash Issue scoped tokens for a CPA, an AI agent, and a read-only dashboard
books token create --label cpa-2026 --role accountant --pack tax-preparation --entities northwind
books token create --label agent --role agent_proposer --pack bank-sync --entities northwind
books token create --label bi-dashboard --role read_only --pack reporting-only

books token list
books token revoke 01J...
```

:::note Token management requires an unscoped owner
Tokens restricted with `--entities` cannot issue or revoke ledger-wide tokens or rotate keys, even when their role is `owner`. Use an unscoped owner credential for token and key administration.
:::

<!-- @ref:access -->

## Encryption key lifecycle

OpenBooks uses field-level AES-256-GCM encryption (`CGO_ENABLED=0`, no SQLCipher dependency) to protect two classes of secrets at rest:

- Bank, card, processor, and payroll credentials (`sources.credentials_enc`)
- Counterparty tax IDs (`counterparties.encrypted_tin_blob`)

Your journal entries, reports, and chart of accounts are **never** locked by this key. On local machines, `books setup` and `books init` automatically generate a 32-byte key in your OS keychain (or encrypted file keyring when `BOOKS_KEYRING_BACKEND=file`).

```bash Back up, restore on a new machine, or rotate the key
books auth backup-key
books auth restore-key "OBK1-..."
books auth rotate-key
```

`books auth rotate-key` generates a fresh key and atomically re-encrypts every stored bank credential and vendor TIN inside one database transaction.

## Remote sign-in

Authenticate your local CLI against a hosted OpenBooks server without storing bearer tokens in `config.toml` (tokens live in OS Keychain / encrypted keyring):

```bash Sign in via browser approval or an explicit bearer token
books login https://books.example.com
books login https://books.example.com --bearer-token obk_live_... --profile-name prod --default-entity northwind
books logout prod
```

## Verify active credentials and key fingerprint

:::proof Inspect active actor, role, and encryption key
books auth status
---output---
FIELD           VALUE
mode            local
db              ./northwind/books.db
entity          northwind
actor_id        local:owner
+ role            owner
encryption_key  obk_fp_65759f238ae5
s3_configured   false
:::
