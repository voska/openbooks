package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

// CreateEntity calls POST /v1/entities.
func (c *Client) CreateEntity(ctx context.Context, in ledger.CreateEntityInput) (ledger.Entity, error) {
	var out ledger.Entity
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities", nil, in, &out)
	return out, err
}

// ListEntities calls GET /v1/entities.
func (c *Client) ListEntities(ctx context.Context) ([]ledger.Entity, error) {
	var resp struct {
		Entities []ledger.Entity `json:"entities"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities", nil, nil, &resp)
	return resp.Entities, err
}

// GetEntity calls GET /v1/entities/{entity}.
func (c *Client) GetEntity(ctx context.Context, slug string) (ledger.Entity, error) {
	var out ledger.Entity
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(slug), nil, nil, &out)
	return out, err
}

// CreateAccount calls POST /v1/entities/{entity}/accounts.
func (c *Client) CreateAccount(ctx context.Context, entitySlug string, in ledger.CreateAccountInput) (ledger.Account, error) {
	var out ledger.Account
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/accounts", nil, in, &out)
	return out, err
}

// ListAccounts calls GET /v1/entities/{entity}/accounts.
func (c *Client) ListAccounts(ctx context.Context, entitySlug string, includeInactive bool) ([]ledger.Account, error) {
	var resp struct {
		Accounts []ledger.Account `json:"accounts"`
	}
	q := ""
	if includeInactive {
		q = "?include_inactive=true"
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/accounts"+q, nil, nil, &resp)
	return resp.Accounts, err
}

// UpdateAccountTaxMap calls PATCH /v1/entities/{entity}/accounts/{code}/tax-map.
func (c *Client) UpdateAccountTaxMap(ctx context.Context, entitySlug, code string, taxLine *string) (ledger.Account, error) {
	var out ledger.Account
	body := map[string]any{"tax_line_code": taxLine}
	err := c.DoJSON(ctx, http.MethodPatch, "/v1/entities/"+url.PathEscape(entitySlug)+"/accounts/"+url.PathEscape(code)+"/tax-map", nil, body, &out)
	return out, err
}

// ArchiveAccount calls POST /v1/entities/{entity}/accounts/{code}/archive.
func (c *Client) ArchiveAccount(ctx context.Context, entitySlug, code string) (ledger.Account, error) {
	var out ledger.Account
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/accounts/"+url.PathEscape(code)+"/archive", nil, nil, &out)
	return out, err
}

// CreateDimension calls POST /v1/entities/{entity}/dimensions.
func (c *Client) CreateDimension(ctx context.Context, entitySlug, slug, name string) (ledger.Dimension, error) {
	var out ledger.Dimension
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/dimensions", nil, map[string]string{"slug": slug, "name": name}, &out)
	return out, err
}

// CreateDimensionValue calls POST /v1/entities/{entity}/dimensions/{slug}/values.
func (c *Client) CreateDimensionValue(ctx context.Context, entitySlug, dimSlug, code, name string) (ledger.DimensionValue, error) {
	var out ledger.DimensionValue
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/dimensions/"+url.PathEscape(dimSlug)+"/values", nil, map[string]string{"code": code, "name": name}, &out)
	return out, err
}

// ListDimensions calls GET /v1/entities/{entity}/dimensions.
func (c *Client) ListDimensions(ctx context.Context, entitySlug string) ([]ledger.Dimension, error) {
	var resp struct {
		Dimensions []ledger.Dimension `json:"dimensions"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/dimensions", nil, nil, &resp)
	return resp.Dimensions, err
}

// PreviewEntry calls POST /v1/entities/{entity}/entries/preview.
func (c *Client) PreviewEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.EntryPreview, error) {
	var out ledger.EntryPreview
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/entries/preview", nil, in, &out)
	return out, err
}

// PostEntry calls POST /v1/entities/{entity}/entries.
func (c *Client) PostEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.JournalEntry, error) {
	var out ledger.JournalEntry
	hdrs := map[string]string{}
	if in.IdempotencyKey != "" {
		hdrs["Idempotency-Key"] = in.IdempotencyKey
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/entries", hdrs, in, &out)
	return out, err
}

// ListEntries calls GET /v1/entities/{entity}/entries.
func (c *Client) ListEntries(ctx context.Context, entitySlug, from, to string, limit int) ([]ledger.JournalEntry, error) {
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var resp struct {
		Entries []ledger.JournalEntry `json:"entries"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/entries?"+q.Encode(), nil, nil, &resp)
	return resp.Entries, err
}

// GetEntry calls GET /v1/entities/{entity}/entries/{id}.
func (c *Client) GetEntry(ctx context.Context, entitySlug, id string) (ledger.JournalEntry, error) {
	var out ledger.JournalEntry
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/entries/"+url.PathEscape(id), nil, nil, &out)
	return out, err
}

// ReverseEntry calls POST /v1/entities/{entity}/entries/{id}/reverse.
func (c *Client) ReverseEntry(ctx context.Context, entitySlug, id, reverseDate, reason string) (ledger.JournalEntry, error) {
	var out ledger.JournalEntry
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/entries/"+url.PathEscape(id)+"/reverse", nil, map[string]string{"reverse_date": reverseDate, "reason": reason}, &out)
	return out, err
}

// PostIntercompany calls POST /v1/intercompany/entries.
func (c *Client) PostIntercompany(ctx context.Context, in ledger.IntercompanyInput) (ledger.IntercompanyResult, error) {
	var out ledger.IntercompanyResult
	err := c.DoJSON(ctx, http.MethodPost, "/v1/intercompany/entries", nil, in, &out)
	return out, err
}

// ProposeEntry calls POST /v1/entities/{entity}/proposals.
func (c *Client) ProposeEntry(ctx context.Context, entitySlug string, in ledger.PostEntryInput) (ledger.Proposal, error) {
	var out ledger.Proposal
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/proposals", nil, in, &out)
	return out, err
}

// ListProposals calls GET /v1/entities/{entity}/proposals.
func (c *Client) ListProposals(ctx context.Context, entitySlug, status string) ([]ledger.Proposal, error) {
	q := ""
	if status != "" {
		q = "?status=" + url.QueryEscape(status)
	}
	var resp struct {
		Proposals []ledger.Proposal `json:"proposals"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/proposals"+q, nil, nil, &resp)
	return resp.Proposals, err
}

// ApproveProposal calls POST /v1/entities/{entity}/proposals/{id}/approve.
func (c *Client) ApproveProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, ledger.JournalEntry, error) {
	var resp struct {
		Proposal ledger.Proposal     `json:"proposal"`
		Entry    ledger.JournalEntry `json:"entry"`
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/proposals/"+url.PathEscape(id)+"/approve", nil, map[string]string{"note": note}, &resp)
	return resp.Proposal, resp.Entry, err
}

// RejectProposal calls POST /v1/entities/{entity}/proposals/{id}/reject.
func (c *Client) RejectProposal(ctx context.Context, entitySlug, id, note string) (ledger.Proposal, error) {
	var out ledger.Proposal
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/proposals/"+url.PathEscape(id)+"/reject", nil, map[string]string{"note": note}, &out)
	return out, err
}

// LockPeriod calls POST /v1/entities/{entity}/period-locks.
func (c *Client) LockPeriod(ctx context.Context, entitySlug, through string, mode domain.PeriodLockMode, reason string) (ledger.PeriodLock, error) {
	var out ledger.PeriodLock
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/period-locks", nil, map[string]any{"through_date": through, "mode": mode, "reason": reason}, &out)
	return out, err
}

// ReopenPeriod calls POST /v1/entities/{entity}/period-locks/{id}/reopen.
func (c *Client) ReopenPeriod(ctx context.Context, entitySlug, id, reason string) (ledger.PeriodLock, error) {
	var out ledger.PeriodLock
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/period-locks/"+url.PathEscape(id)+"/reopen", nil, map[string]string{"reason": reason}, &out)
	return out, err
}

// ListPeriodLocks calls GET /v1/entities/{entity}/period-locks.
func (c *Client) ListPeriodLocks(ctx context.Context, entitySlug string, activeOnly bool) ([]ledger.PeriodLock, error) {
	q := ""
	if activeOnly {
		q = "?active_only=true"
	}
	var resp struct {
		PeriodLocks []ledger.PeriodLock `json:"period_locks"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/period-locks"+q, nil, nil, &resp)
	return resp.PeriodLocks, err
}

// TrialBalance calls GET /v1/entities/{entity}/reports/trial-balance.
func (c *Client) TrialBalance(ctx context.Context, entitySlug, asOf string, excludeAdjusting bool) (ledger.TrialBalanceReport, error) {
	q := url.Values{}
	if asOf != "" {
		q.Set("as_of", asOf)
	}
	if excludeAdjusting {
		q.Set("exclude_adjusting", "true")
	}
	var out ledger.TrialBalanceReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/trial-balance?"+q.Encode(), nil, nil, &out)
	return out, err
}

// ConsolidatedTrialBalance calls GET /v1/group/reports/trial-balance.
func (c *Client) ConsolidatedTrialBalance(ctx context.Context, parentSlug, asOf string, eliminate bool) (ledger.ConsolidatedTrialBalanceReport, error) {
	q := url.Values{"parent": {parentSlug}, "eliminate": {strconv.FormatBool(eliminate)}}
	if asOf != "" {
		q.Set("as_of", asOf)
	}
	var out ledger.ConsolidatedTrialBalanceReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/group/reports/trial-balance?"+q.Encode(), nil, nil, &out)
	return out, err
}

// ProfitAndLoss calls GET /v1/entities/{entity}/reports/pnl.
func (c *Client) ProfitAndLoss(ctx context.Context, entitySlug, from, to string, basis domain.AccountingBasis, excludeAdjusting bool) (ledger.ProfitAndLossReport, error) {
	q := url.Values{"from": {from}, "to": {to}}
	if basis != "" {
		q.Set("basis", string(basis))
	}
	if excludeAdjusting {
		q.Set("exclude_adjusting", "true")
	}
	var out ledger.ProfitAndLossReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/pnl?"+q.Encode(), nil, nil, &out)
	return out, err
}

// BalanceSheet calls GET /v1/entities/{entity}/reports/balance-sheet.
func (c *Client) BalanceSheet(ctx context.Context, entitySlug, asOf string) (ledger.BalanceSheetReport, error) {
	q := url.Values{}
	if asOf != "" {
		q.Set("as_of", asOf)
	}
	var out ledger.BalanceSheetReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/balance-sheet?"+q.Encode(), nil, nil, &out)
	return out, err
}

// CashFlowStatement calls GET /v1/entities/{entity}/reports/cash-flow.
func (c *Client) CashFlowStatement(ctx context.Context, entitySlug, from, to string) (ledger.CashFlowReport, error) {
	q := url.Values{"from": {from}, "to": {to}}
	var out ledger.CashFlowReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/cash-flow?"+q.Encode(), nil, nil, &out)
	return out, err
}

// GeneralLedger calls GET /v1/entities/{entity}/reports/general-ledger.
func (c *Client) GeneralLedger(ctx context.Context, entitySlug, from, to, account string) ([]ledger.GeneralLedgerRow, error) {
	q := url.Values{}
	if from != "" {
		q.Set("from", from)
	}
	if to != "" {
		q.Set("to", to)
	}
	if account != "" {
		q.Set("account", account)
	}
	var resp struct {
		Rows []ledger.GeneralLedgerRow `json:"rows"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/general-ledger?"+q.Encode(), nil, nil, &resp)
	return resp.Rows, err
}

// Aging calls GET /v1/entities/{entity}/reports/aging.
func (c *Client) Aging(ctx context.Context, entitySlug, side, asOf string) (ledger.AgingReport, error) {
	q := url.Values{"side": {side}}
	if asOf != "" {
		q.Set("as_of", asOf)
	}
	var out ledger.AgingReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/aging?"+q.Encode(), nil, nil, &out)
	return out, err
}

// Report1099 calls GET /v1/entities/{entity}/reports/1099.
func (c *Client) Report1099(ctx context.Context, entitySlug string, year int) (ledger.Report1099, error) {
	var out ledger.Report1099
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/1099?year="+strconv.Itoa(year), nil, nil, &out)
	return out, err
}

// SanityCheck calls GET /v1/entities/{entity}/reports/sanity-check.
func (c *Client) SanityCheck(ctx context.Context, entitySlug string, year int) (ledger.SanityCheckReport, error) {
	var out ledger.SanityCheckReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/sanity-check?year="+strconv.Itoa(year), nil, nil, &out)
	return out, err
}

// Verify calls GET /v1/verify.
func (c *Client) Verify(ctx context.Context) (ledger.VerifyReport, error) {
	var out ledger.VerifyReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/verify", nil, nil, &out)
	if err == nil && !out.Healthy {
		return out, errfmt.New(errfmt.ExitInvariantViolation, "verify_failed", "ledger integrity check failed", "Inspect verify checks for failing invariant.", nil)
	}
	return out, err
}

// ListAuditLog calls GET /v1/audit-log.
func (c *Client) ListAuditLog(ctx context.Context, entitySlug string, limit int) ([]ledger.AuditEvent, error) {
	q := url.Values{}
	if entitySlug != "" {
		q.Set("entity", entitySlug)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var resp struct {
		Events []ledger.AuditEvent `json:"events"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/audit-log?"+q.Encode(), nil, nil, &resp)
	return resp.Events, err
}

// IssueToken calls POST /v1/tokens.
func (c *Client) IssueToken(ctx context.Context, in auth.IssueTokenInput) (auth.IssuedToken, error) {
	var out auth.IssuedToken
	err := c.DoJSON(ctx, http.MethodPost, "/v1/tokens", nil, in, &out)
	return out, err
}

// ListTokens calls GET /v1/tokens.
func (c *Client) ListTokens(ctx context.Context) ([]auth.TokenRecord, error) {
	var resp struct {
		Tokens []auth.TokenRecord `json:"tokens"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/tokens", nil, nil, &resp)
	return resp.Tokens, err
}

// RevokeToken calls POST /v1/tokens/{id}/revoke.
func (c *Client) RevokeToken(ctx context.Context, id string) error {
	return c.DoJSON(ctx, http.MethodPost, "/v1/tokens/"+url.PathEscape(id)+"/revoke", nil, nil, nil)
}

// IssuedInviteResult wraps an issued user invite with its server-computed URL.
type IssuedInviteResult struct {
	auth.IssuedInvite
	InviteURL string `json:"invite_url"`
}

// ListUsers calls GET /v1/users.
func (c *Client) ListUsers(ctx context.Context) ([]auth.User, error) {
	var resp struct {
		Users []auth.User `json:"users"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/users", nil, nil, &resp)
	return resp.Users, err
}

// CreateUser calls POST /v1/users.
func (c *Client) CreateUser(ctx context.Context, in auth.CreateUserInput) (auth.User, error) {
	var out auth.User
	err := c.DoJSON(ctx, http.MethodPost, "/v1/users", nil, in, &out)
	return out, err
}

// InviteUser calls POST /v1/users/invite.
func (c *Client) InviteUser(ctx context.Context, in auth.InviteUserInput) (IssuedInviteResult, error) {
	var out IssuedInviteResult
	err := c.DoJSON(ctx, http.MethodPost, "/v1/users/invite", nil, in, &out)
	return out, err
}

// ReinviteUser calls POST /v1/users/{id}/reinvite.
func (c *Client) ReinviteUser(ctx context.Context, id string) (IssuedInviteResult, error) {
	var out IssuedInviteResult
	err := c.DoJSON(ctx, http.MethodPost, "/v1/users/"+url.PathEscape(id)+"/reinvite", nil, nil, &out)
	return out, err
}

// UpdateUser calls PATCH /v1/users/{id}.
func (c *Client) UpdateUser(ctx context.Context, id string, in auth.UpdateUserInput) (auth.User, error) {
	var out auth.User
	err := c.DoJSON(ctx, http.MethodPatch, "/v1/users/"+url.PathEscape(id), nil, in, &out)
	return out, err
}

// RevokeUserSessions calls POST /v1/users/{id}/revoke-sessions.
func (c *Client) RevokeUserSessions(ctx context.Context, id string) error {
	return c.DoJSON(ctx, http.MethodPost, "/v1/users/"+url.PathEscape(id)+"/revoke-sessions", nil, nil, nil)
}

// SyncSource calls POST /v1/entities/{entity}/sources/{id}/sync.
func (c *Client) SyncSource(ctx context.Context, entitySlug, sourceID, startDate, endDate string) (ledger.SyncSummary, error) {
	var out ledger.SyncSummary
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/sources/"+url.PathEscape(sourceID)+"/sync", nil, map[string]string{"start_date": startDate, "end_date": endDate}, &out)
	return out, err
}

// DownloadCPAPacket streams GET /v1/entities/{entity}/exports/cpa-packet directly into w.
func (c *Client) DownloadCPAPacket(ctx context.Context, entitySlug string, year int, basis domain.AccountingBasis, override bool, w io.Writer) error {
	q := url.Values{"year": {strconv.Itoa(year)}}
	if basis != "" {
		q.Set("basis", string(basis))
	}
	if override {
		q.Set("override", "true")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/entities/"+url.PathEscape(entitySlug)+"/exports/cpa-packet?"+q.Encode(), nil)
	if err != nil {
		return fmt.Errorf("build cpa packet request: %w", err)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errfmt.New(errfmt.ExitRetryable, "network_error", err.Error(), "", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		return decodeProblemError(resp.StatusCode, raw)
	}
	if _, err := io.Copy(w, resp.Body); err != nil {
		return fmt.Errorf("write cpa packet: %w", err)
	}
	return nil
}

// UploadAttachment streams raw file bytes to POST /v1/entities/{entity}/attachments.
func (c *Client) UploadAttachment(ctx context.Context, entitySlug, filename, mimeType, extractedText string, r io.Reader) (ledger.Attachment, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return ledger.Attachment{}, fmt.Errorf("read file: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/v1/entities/"+url.PathEscape(entitySlug)+"/attachments", bytes.NewReader(data))
	if err != nil {
		return ledger.Attachment{}, fmt.Errorf("build upload request: %w", err)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	req.Header.Set("Content-Type", mimeType)
	req.Header.Set("X-Filename", filename)
	if extractedText != "" {
		req.Header.Set("X-Extracted-Text", extractedText)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ledger.Attachment{}, errfmt.New(errfmt.ExitRetryable, "network_error", err.Error(), "", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return ledger.Attachment{}, decodeProblemError(resp.StatusCode, raw)
	}
	var att ledger.Attachment
	if err := json.Unmarshal(raw, &att); err != nil {
		return ledger.Attachment{}, fmt.Errorf("decode attachment: %w", err)
	}
	return att, nil
}

// ListAttachments calls GET /v1/entities/{entity}/attachments.
func (c *Client) ListAttachments(ctx context.Context, entitySlug string, unlinkedOnly bool) ([]ledger.Attachment, error) {
	q := ""
	if unlinkedOnly {
		q = "?unlinked=true"
	}
	var resp struct {
		Attachments []ledger.Attachment `json:"attachments"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/attachments"+q, nil, nil, &resp)
	return resp.Attachments, err
}

// GetAttachment calls GET /v1/entities/{entity}/attachments/{id}.
func (c *Client) GetAttachment(ctx context.Context, entitySlug, id string) (ledger.Attachment, error) {
	var out ledger.Attachment
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/attachments/"+url.PathEscape(id), nil, nil, &out)
	return out, err
}

// DownloadAttachment fetches attachment metadata and streams its raw blob content into w.
func (c *Client) DownloadAttachment(ctx context.Context, entitySlug, id string, w io.Writer) (ledger.Attachment, int64, error) {
	att, err := c.GetAttachment(ctx, entitySlug, id)
	if err != nil {
		return ledger.Attachment{}, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/v1/entities/"+url.PathEscape(entitySlug)+"/attachments/"+url.PathEscape(id)+"/content", nil)
	if err != nil {
		return ledger.Attachment{}, 0, fmt.Errorf("build download request: %w", err)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return ledger.Attachment{}, 0, errfmt.New(errfmt.ExitRetryable, "network_error", err.Error(), "", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(resp.Body)
		return ledger.Attachment{}, 0, decodeProblemError(resp.StatusCode, raw)
	}
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return ledger.Attachment{}, 0, fmt.Errorf("write attachment: %w", err)
	}
	return att, n, nil
}

// LinkAttachment calls POST /v1/entities/{entity}/attachments/{id}/links.
func (c *Client) LinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) (ledger.AttachmentLink, error) {
	var out ledger.AttachmentLink
	body := map[string]string{"target_type": targetType, "target_id": targetID}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/attachments/"+url.PathEscape(id)+"/links", nil, body, &out)
	return out, err
}

// UnlinkAttachment calls DELETE /v1/entities/{entity}/attachments/{id}/links.
func (c *Client) UnlinkAttachment(ctx context.Context, entitySlug, id, targetType, targetID string) error {
	q := url.Values{"target_type": {targetType}, "target_id": {targetID}}
	return c.DoJSON(ctx, http.MethodDelete, "/v1/entities/"+url.PathEscape(entitySlug)+"/attachments/"+url.PathEscape(id)+"/links?"+q.Encode(), nil, nil, nil)
}

// CreateSource calls POST /v1/entities/{entity}/sources.
func (c *Client) CreateSource(ctx context.Context, entitySlug string, in ledger.CreateSourceInput) (ledger.Source, error) {
	var out ledger.Source
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/sources", nil, in, &out)
	return out, err
}

// ListSources calls GET /v1/entities/{entity}/sources.
func (c *Client) ListSources(ctx context.Context, entitySlug string) ([]ledger.Source, error) {
	var resp struct {
		Sources []ledger.Source `json:"sources"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/sources", nil, nil, &resp)
	return resp.Sources, err
}

// IngestBatch calls POST /v1/entities/{entity}/sources/{id}/ingest.
func (c *Client) IngestBatch(ctx context.Context, entitySlug, sourceID string, records []ledger.IngestRecord, nextCursor string) (ledger.SyncSummary, error) {
	var out ledger.SyncSummary
	body := map[string]any{"records": records, "next_cursor": nextCursor}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/sources/"+url.PathEscape(sourceID)+"/ingest", nil, body, &out)
	return out, err
}

// CreateRule calls POST /v1/entities/{entity}/rules.
func (c *Client) CreateRule(ctx context.Context, entitySlug string, in ledger.CreateRuleInput) (ledger.CategorizationRule, error) {
	var out ledger.CategorizationRule
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/rules", nil, in, &out)
	return out, err
}

// ListRules calls GET /v1/entities/{entity}/rules.
func (c *Client) ListRules(ctx context.Context, entitySlug string) ([]ledger.CategorizationRule, error) {
	var resp struct {
		Rules []ledger.CategorizationRule `json:"rules"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/rules", nil, nil, &resp)
	return resp.Rules, err
}

// ListStagedTransactions calls GET /v1/entities/{entity}/staged-transactions.
func (c *Client) ListStagedTransactions(ctx context.Context, entitySlug, status string, limit int) ([]ledger.StagedTransaction, error) {
	q := url.Values{}
	if status != "" {
		q.Set("status", status)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var resp struct {
		StagedTransactions []ledger.StagedTransaction `json:"staged_transactions"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/staged-transactions?"+q.Encode(), nil, nil, &resp)
	return resp.StagedTransactions, err
}

// PostStagedTransaction calls POST /v1/entities/{entity}/staged-transactions/{id}/post.
func (c *Client) PostStagedTransaction(ctx context.Context, entitySlug, id, targetAccount, feeAccount, memo, fxRate string) (ledger.JournalEntry, error) {
	var out ledger.JournalEntry
	body := map[string]string{
		"target_account_code": targetAccount,
		"fee_account_code":    feeAccount,
		"memo":                memo,
		"fx_rate":             fxRate,
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/staged-transactions/"+url.PathEscape(id)+"/post", nil, body, &out)
	return out, err
}

// MatchStagedTransaction calls POST /v1/entities/{entity}/staged-transactions/{id}/match.
func (c *Client) MatchStagedTransaction(ctx context.Context, entitySlug, id, entryID string) (ledger.StagedTransaction, error) {
	var out ledger.StagedTransaction
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/staged-transactions/"+url.PathEscape(id)+"/match", nil, map[string]string{"entry_id": entryID}, &out)
	return out, err
}

// IgnoreStagedTransaction calls POST /v1/entities/{entity}/staged-transactions/{id}/ignore.
func (c *Client) IgnoreStagedTransaction(ctx context.Context, entitySlug, id, reason string) (ledger.StagedTransaction, error) {
	var out ledger.StagedTransaction
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/staged-transactions/"+url.PathEscape(id)+"/ignore", nil, map[string]string{"reason": reason}, &out)
	return out, err
}

// StartReconciliation calls POST /v1/entities/{entity}/reconciliations.
func (c *Client) StartReconciliation(ctx context.Context, entitySlug string, in ledger.StartReconciliationInput) (ledger.Reconciliation, error) {
	var out ledger.Reconciliation
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/reconciliations", nil, in, &out)
	return out, err
}

// FinalizeReconciliation calls POST /v1/entities/{entity}/reconciliations/{id}/finalize.
func (c *Client) FinalizeReconciliation(ctx context.Context, entitySlug, id string, lineIDs []string) (ledger.Reconciliation, error) {
	var out ledger.Reconciliation
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/reconciliations/"+url.PathEscape(id)+"/finalize", nil, map[string]any{"line_ids": lineIDs}, &out)
	return out, err
}

// ListReconciliations calls GET /v1/entities/{entity}/reconciliations.
func (c *Client) ListReconciliations(ctx context.Context, entitySlug, accountCode string) ([]ledger.Reconciliation, error) {
	q := ""
	if accountCode != "" {
		q = "?account_code=" + url.QueryEscape(accountCode)
	}
	var resp struct {
		Reconciliations []ledger.Reconciliation `json:"reconciliations"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reconciliations"+q, nil, nil, &resp)
	return resp.Reconciliations, err
}

// AccountCoverage calls GET /v1/entities/{entity}/reports/coverage.
func (c *Client) AccountCoverage(ctx context.Context, entitySlug, accountCode, from, to string) (ledger.CoverageReport, error) {
	q := url.Values{"account_code": {accountCode}, "from": {from}, "to": {to}}
	var out ledger.CoverageReport
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/reports/coverage?"+q.Encode(), nil, nil, &out)
	return out, err
}

// CreateExpenseClaim calls POST /v1/entities/{entity}/expense-claims.
func (c *Client) CreateExpenseClaim(ctx context.Context, entitySlug string, in ledger.CreateClaimInput) (ledger.ExpenseClaim, error) {
	var out ledger.ExpenseClaim
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims", nil, in, &out)
	return out, err
}

// AddExpenseClaimLine calls POST /v1/entities/{entity}/expense-claims/{id}/lines.
func (c *Client) AddExpenseClaimLine(ctx context.Context, entitySlug, claimID string, in ledger.AddClaimLineInput) (ledger.ExpenseClaimLine, error) {
	var out ledger.ExpenseClaimLine
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims/"+url.PathEscape(claimID)+"/lines", nil, in, &out)
	return out, err
}

// SubmitExpenseClaim calls POST /v1/entities/{entity}/expense-claims/{id}/submit.
func (c *Client) SubmitExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	var out ledger.ExpenseClaim
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims/"+url.PathEscape(claimID)+"/submit", nil, nil, &out)
	return out, err
}

// ApproveExpenseClaim calls POST /v1/entities/{entity}/expense-claims/{id}/approve.
func (c *Client) ApproveExpenseClaim(ctx context.Context, entitySlug, claimID, payableAccount string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	var resp struct {
		Claim ledger.ExpenseClaim `json:"claim"`
		Entry ledger.JournalEntry `json:"entry"`
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims/"+url.PathEscape(claimID)+"/approve", nil, map[string]string{"payable_account_code": payableAccount}, &resp)
	return resp.Claim, resp.Entry, err
}

// SettleExpenseClaim calls POST /v1/entities/{entity}/expense-claims/{id}/settle.
func (c *Client) SettleExpenseClaim(ctx context.Context, entitySlug, claimID, bankAccount, payableAccount, settleDate string) (ledger.ExpenseClaim, ledger.JournalEntry, error) {
	var resp struct {
		Claim ledger.ExpenseClaim `json:"claim"`
		Entry ledger.JournalEntry `json:"entry"`
	}
	body := map[string]string{
		"bank_account_code":    bankAccount,
		"payable_account_code": payableAccount,
		"settle_date":          settleDate,
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims/"+url.PathEscape(claimID)+"/settle", nil, body, &resp)
	return resp.Claim, resp.Entry, err
}

// GetExpenseClaim calls GET /v1/entities/{entity}/expense-claims/{id}.
func (c *Client) GetExpenseClaim(ctx context.Context, entitySlug, claimID string) (ledger.ExpenseClaim, error) {
	var out ledger.ExpenseClaim
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims/"+url.PathEscape(claimID), nil, nil, &out)
	return out, err
}

// ListExpenseClaims calls GET /v1/entities/{entity}/expense-claims.
func (c *Client) ListExpenseClaims(ctx context.Context, entitySlug, status string) ([]ledger.ExpenseClaim, error) {
	q := ""
	if status != "" {
		q = "?status=" + url.QueryEscape(status)
	}
	var resp struct {
		Claims []ledger.ExpenseClaim `json:"claims"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/expense-claims"+q, nil, nil, &resp)
	return resp.Claims, err
}

// CreateCounterparty calls POST /v1/entities/{entity}/counterparties.
func (c *Client) CreateCounterparty(ctx context.Context, entitySlug string, in ledger.CreateCounterpartyInput) (ledger.Counterparty, error) {
	var out ledger.Counterparty
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/counterparties", nil, in, &out)
	return out, err
}

// ListCounterparties calls GET /v1/entities/{entity}/counterparties.
func (c *Client) ListCounterparties(ctx context.Context, entitySlug string) ([]ledger.Counterparty, error) {
	var resp struct {
		Counterparties []ledger.Counterparty `json:"counterparties"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/counterparties", nil, nil, &resp)
	return resp.Counterparties, err
}

// RevealCounterpartyTIN calls POST /v1/entities/{entity}/counterparties/{code}/reveal-tin.
func (c *Client) RevealCounterpartyTIN(ctx context.Context, entitySlug, code string) (string, error) {
	var resp struct {
		Code string `json:"code"`
		TIN  string `json:"tin"`
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/counterparties/"+url.PathEscape(code)+"/reveal-tin", nil, nil, &resp)
	return resp.TIN, err
}

// CreateDocument calls POST /v1/entities/{entity}/documents.
func (c *Client) CreateDocument(ctx context.Context, entitySlug string, in ledger.CreateDocumentInput) (ledger.Document, error) {
	var out ledger.Document
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/documents", nil, in, &out)
	return out, err
}

// IssueDocument calls POST /v1/entities/{entity}/documents/{id}/issue.
func (c *Client) IssueDocument(ctx context.Context, entitySlug, id string) (ledger.Document, *ledger.JournalEntry, error) {
	var resp struct {
		Document ledger.Document      `json:"document"`
		Entry    *ledger.JournalEntry `json:"entry,omitempty"`
	}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/documents/"+url.PathEscape(id)+"/issue", nil, nil, &resp)
	return resp.Document, resp.Entry, err
}

// VoidDocument calls POST /v1/entities/{entity}/documents/{id}/void.
func (c *Client) VoidDocument(ctx context.Context, entitySlug, id, reason string) (ledger.Document, error) {
	var out ledger.Document
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/documents/"+url.PathEscape(id)+"/void", nil, map[string]string{"reason": reason}, &out)
	return out, err
}

// ListDocuments calls GET /v1/entities/{entity}/documents.
func (c *Client) ListDocuments(ctx context.Context, entitySlug, docType, status string) ([]ledger.Document, error) {
	q := url.Values{}
	if docType != "" {
		q.Set("doc_type", docType)
	}
	if status != "" {
		q.Set("status", status)
	}
	var resp struct {
		Documents []ledger.Document `json:"documents"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/documents?"+q.Encode(), nil, nil, &resp)
	return resp.Documents, err
}

// RecordPayment calls POST /v1/entities/{entity}/payments.
func (c *Client) RecordPayment(ctx context.Context, entitySlug string, in ledger.RecordPaymentInput) (ledger.Payment, error) {
	var out ledger.Payment
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/payments", nil, in, &out)
	return out, err
}

// CreateSchedule calls POST /v1/entities/{entity}/schedules.
func (c *Client) CreateSchedule(ctx context.Context, entitySlug string, in ledger.CreateScheduleInput) (ledger.Schedule, error) {
	var out ledger.Schedule
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/schedules", nil, in, &out)
	return out, err
}

// ListSchedules calls GET /v1/entities/{entity}/schedules.
func (c *Client) ListSchedules(ctx context.Context, entitySlug string) ([]ledger.Schedule, error) {
	var resp struct {
		Schedules []ledger.Schedule `json:"schedules"`
	}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/entities/"+url.PathEscape(entitySlug)+"/schedules", nil, nil, &resp)
	return resp.Schedules, err
}

// RunSchedulePeriod calls POST /v1/entities/{entity}/schedules/{id}/run.
func (c *Client) RunSchedulePeriod(ctx context.Context, entitySlug, id, periodKey, runDate string) (ledger.ScheduleRun, error) {
	var out ledger.ScheduleRun
	body := map[string]string{"period_key": periodKey, "run_date": runDate}
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/schedules/"+url.PathEscape(id)+"/run", nil, body, &out)
	return out, err
}

// RunFXRevaluation calls POST /v1/entities/{entity}/fx-revaluations.
func (c *Client) RunFXRevaluation(ctx context.Context, entitySlug string, in ledger.FXRevaluationInput) (ledger.FXRevaluation, error) {
	var out ledger.FXRevaluation
	err := c.DoJSON(ctx, http.MethodPost, "/v1/entities/"+url.PathEscape(entitySlug)+"/fx-revaluations", nil, in, &out)
	return out, err
}

// LoginSession represents a newly created server-side CLI browser login session.
type LoginSession struct {
	SessionID  string `json:"session_id"`
	UserCode   string `json:"user_code"`
	PollSecret string `json:"poll_secret"`
	VerifyPath string `json:"verify_path"`
	ExpiresAt  string `json:"expires_at"`
}

// LoginSessionPoll is the poll response for a pending CLI login session.
type LoginSessionPoll struct {
	Status string `json:"status"`
	Token  string `json:"token,omitempty"`
}

// CreateLoginSession calls POST /v1/auth/login-sessions.
func (c *Client) CreateLoginSession(ctx context.Context, label string) (LoginSession, error) {
	var out LoginSession
	err := c.DoJSON(ctx, http.MethodPost, "/v1/auth/login-sessions", nil, map[string]string{"label": label}, &out)
	return out, err
}

// PollLoginSession calls GET /v1/auth/login-sessions/{id}?poll_secret=...
func (c *Client) PollLoginSession(ctx context.Context, sessionID, pollSecret string) (LoginSessionPoll, error) {
	var out LoginSessionPoll
	q := url.Values{"poll_secret": {pollSecret}}
	err := c.DoJSON(ctx, http.MethodGet, "/v1/auth/login-sessions/"+url.PathEscape(sessionID)+"?"+q.Encode(), nil, nil, &out)
	return out, err
}

// ApproveLoginSession calls POST /v1/auth/login-sessions/{id}/approve (requires owner/token:manage bearer auth).
func (c *Client) ApproveLoginSession(ctx context.Context, idOrCode string, role domain.Role, pack auth.PackName, scope []string) error {
	body := map[string]any{
		"role":         role,
		"pack":         pack,
		"entity_scope": scope,
	}
	return c.DoJSON(ctx, http.MethodPost, "/v1/auth/login-sessions/"+url.PathEscape(idOrCode)+"/approve", nil, body, nil)
}
