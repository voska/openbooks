---
title: Agents and MCP
seoTitle: AI Agents & MCP 2026-07-28 Server — OpenBooks Docs
description: Connect Claude or any MCP client with a scoped agent_proposer token. Agents inspect reports and draft proposals; approval requires a separate identity.
card: Agents draft entries. Someone else approves.
---

OpenBooks implements Model Context Protocol `2026-07-28` over stateless Streamable HTTP at `/mcp` (plus an optional `--stdio` mode for local desktop clients). Every MCP call runs through the same RBAC, API pack, entity scope, and database triggers as the CLI and REST API.

## Issue a scoped agent token

Never hand an AI agent an `owner` token or raw shell access when you want separation of duties. Issue an `agent_proposer` token restricted to the entities and capability pack it needs:

```bash Mint an entity-scoped agent token
books token create \
  --label bookkeeper-agent \
  --role agent_proposer \
  --pack bank-sync \
  --entities northwind
```

:::warning Keep owner and agent identities separate
`--allow-local-owner` on `books serve` and `books mcp serve --stdio` both execute as the local `owner` actor. Use Streamable HTTP (`/mcp`) with an `agent_proposer` Bearer token whenever you want strict proposal-only guardrails and no-self-approval enforcement.
:::

## Connect an MCP client

:::tabs surface
@tab Claude Code (HTTP)
Start the OpenBooks server, then register the Streamable HTTP endpoint with your scoped Bearer token:
```bash Connect Claude Code over Streamable HTTP
books serve --bind 127.0.0.1:8080
claude mcp add --transport http openbooks http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer obk_live_..."
```
@tab JSON config (HTTP)
For MCP clients that configure remote servers in JSON:
```json mcpServers.json
{
  "mcpServers": {
    "openbooks": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {
        "Authorization": "Bearer obk_live_..."
      }
    }
  }
}
```
@tab Local stdio
For zero-daemon local desktop clients where you intentionally grant local-owner access to a SQLite folder:
```bash Local stdio MCP
books --db ./northwind/books.db --entity northwind mcp serve --stdio
```
:::

## Approval workflow and prompt-injection safety

1. **No direct posting over MCP:** None of the 12 MCP tools posts directly to `journal_entries`. An agent calls `preview_journal_entry` to check balance, FX, and period locks, then calls `propose_journal_entry` to stage a pending proposal.
2. **No self-approval:** Even if a token has review permissions, the service refuses approval whenever `approver_id == proposer_id`. Review and approve proposals in the web UI (**Inbox -> Agent proposals**) or via `books proposal approve <id>` as a separate identity.
3. **Untrusted-data framing:** External bank memos, payee names, and extracted receipt text returned by `list_staged_transactions` and `list_attachments` are wrapped in `<untrusted_data>...</untrusted_data>` tags (with closing-tag neutralization) so agents treat merchant text strictly as data.
4. **Hybrid PDF reads:** `list_attachments` returns lightweight metadata, `resource_uri`, and extracted text instead of dumping multi-megabyte PDFs into context. Multimodal clients fetch raw binary PDFs or images on demand via MCP `resources/read` (capped at 10 MiB; larger files stream over REST).

## Canonical agent skill

The repository includes an agent skill at `skills/books/SKILL.md` with progressive-disclosure references for close workflows, bank reconciliation, QBO migration, CPA handoff, and API/MCP usage. Agents can also load embedded guardrails straight from the binary via `get_procedure` (`hard-rules`, `reconcile`, `close`) or `books procedures show hard-rules`.

<!-- @ref:mcp -->

## Verify agent token scope

Check that your agent token carries `agent_proposer` and the expected entity scope before connecting a client:

:::proof Mint and confirm scoped agent credentials
books token create --label bookkeeper-agent --role agent_proposer --pack bank-sync --entities northwind
---output---
FIELD     VALUE
id        01MB760S5ZAM85QNKM7FMH66PR
label     bookkeeper-agent
+ role      agent_proposer
pack      bank-sync
entities  northwind
token     obk_live_...
:::
