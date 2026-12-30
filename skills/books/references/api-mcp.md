# OpenAPI 3.1 REST & Streamable HTTP MCP Reference

## Running the Unified Server

```bash
# Serves REST (/v1/*), OpenAPI (/v1/openapi.json), Scalar UI (/v1/docs), AND Streamable HTTP MCP (/mcp)
books serve --bind 127.0.0.1:8080
```
For local zero-daemon desktop MCP clients (e.g., Claude Desktop):
```bash
books mcp serve --stdio
```

## Authentication, RBAC Roles & Scoped API Packs

Every protected `/v1/*` and `/mcp` call requires `Authorization: Bearer obk_live_...` (minted via `books token create` or `POST /v1/tokens`).

| Role | Intended User | Authority |
|---|---|---|
| `owner` | Company owner | Full control incl. entities, tokens, period reopen, TIN reveal |
| `accountant` | External CPA | Full read + post `is_adjusting=true` AJEs + CPA export + TIN reveal |
| `bookkeeper` | Ops / bookkeeper | Post standard entries, feeds, reconciliations, AR/AP (no reopen/TIN) |
| `agent_proposer` | Autonomous AI (default) | Read books, sync feeds, submit proposals & expense claims (cannot self-approve!) |
| `read_only` | Dashboards / auditors | Read reports, GL, attachments, and `verify` only |

**Scoped API Packs** (`GET /v1/packs`): `all`, `tax-preparation`, `bank-sync`, `ar-automation`, `reporting-only`, `receipt-intake`. Combine with `--entities example-studio` to restrict a token to specific entities.

## MCP (`2026-07-28`) Tools & Binary PDF Resources

- **Semantic tools:** `list_entities`, `list_accounts`, `query_reports`, `list_staged_transactions`, `preview_journal_entry`, `propose_journal_entry`, `list_proposals`, `create_expense_claim`, `add_expense_claim_line`, `list_attachments`, `verify_ledger`, `get_procedure`.
- **Hybrid PDF handling:** `list_attachments` returns lightweight metadata + `resource_uri` (`books://entities/{entity}/attachments/{id}`) + untrusted-framed OCR text. Multimodal MCP clients fetch raw binary PDFs/images **on demand** via MCP `resources/read` (`BlobResourceContents`, capped at 10 MiB); larger files stream via `GET /v1/entities/{entity}/attachments/{id}/content`.
- **Embedded procedures resource:** `books://procedures/{hard-rules|reconcile|close}`.

## HTTP Status → Semantic Exit Code Mapping

| HTTP Status | RFC 9457 / Code | CLI Exit Code |
|---|---|---|
| `400` | `invalid_*` | `2` (`usage`) |
| `401` | `missing_token`, `invalid_token`, `token_revoked` | `4` (`auth_required`) |
| `403` | `forbidden_*`, `self_approval_forbidden` | `6` (`forbidden`) |
| `404` | `*_not_found` | `5` (`not_found`) |
| `409` | `idempotency_conflict`, `already_exists`, `already_reversed` | `9` (`invariant_violation`) |
| `422` | `unbalanced_entry`, `missing_fx_rate`, `invariant_violation` | `9` (`invariant_violation`) |
| `429` | rate limit | `7` (`rate_limited`) |
| `503` | transient / retryable | `8` (`retryable`) |
