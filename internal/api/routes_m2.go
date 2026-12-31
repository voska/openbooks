package api

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/adapters"
	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/ledger"
)

func (s *Server) registerMilestone2Routes() {
	s.registerAttachmentRoutes()
	s.registerSourceAndQueueRoutes()
	s.registerReconciliationRoutes()
	s.registerExpenseClaimRoutes()
}

func decodeUTF8Header(raw string) string {
	const prefix = "UTF-8''"
	if !strings.HasPrefix(raw, prefix) {
		return raw
	}
	decoded, err := url.PathUnescape(strings.TrimPrefix(raw, prefix))
	if err != nil {
		return raw
	}
	return decoded
}

func (s *Server) registerAttachmentRoutes() {
	type uploadAttReq struct {
		Entity        string `path:"entity"`
		Filename      string `header:"X-Filename" doc:"Original filename (e.g., receipt.pdf; supports UTF-8'' percent-encoding)"`
		ContentType   string `header:"Content-Type" doc:"MIME type of uploaded bytes"`
		ExtractedText string `header:"X-Extracted-Text" doc:"Optional pre-extracted OCR text (supports UTF-8'' percent-encoding)"`
		RawBody       []byte
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "upload-attachment",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/attachments",
		DefaultStatus: http.StatusCreated,
		Summary:       "Upload a content-addressed receipt, invoice, or statement blob",
		Tags:          []string{"Attachments"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *uploadAttReq) (*struct{ Body ledger.Attachment }, error) {
		name := decodeUTF8Header(in.Filename)
		if name == "" {
			name = "attachment.bin"
		}
		extracted := decodeUTF8Header(in.ExtractedText)
		att, err := s.svc.UploadAttachment(ctx, actorFromCtx(ctx), in.Entity, name, in.ContentType, extracted, bytes.NewReader(in.RawBody))
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Attachment }{Body: att}, nil
	})

	type listAttReq struct {
		Entity   string `path:"entity"`
		Unlinked bool   `query:"unlinked" doc:"Return only unlinked receipt inbox items"`
	}
	type listAttResp struct {
		Body struct {
			Attachments []ledger.Attachment `json:"attachments"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-attachments",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/attachments",
		Summary:     "List attachments (use ?unlinked=true for receipt inbox)",
		Tags:        []string{"Attachments"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listAttReq) (*listAttResp, error) {
		list, err := s.svc.ListAttachments(ctx, actorFromCtx(ctx), in.Entity, in.Unlinked)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listAttResp{}
		resp.Body.Attachments = list
		return resp, nil
	})

	type getAttReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-attachment",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/attachments/{id}",
		Summary:     "Fetch attachment metadata and resource links",
		Tags:        []string{"Attachments"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getAttReq) (*struct{ Body ledger.Attachment }, error) {
		att, err := s.svc.GetAttachment(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Attachment }{Body: att}, nil
	})

	// Raw streaming content download route with Bearer auth, ETag, and safe Content-Disposition.
	s.mux.HandleFunc("GET /v1/entities/{entity}/attachments/{id}/content", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.authenticateHTTPRequest(r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		att, rc, err := s.svc.OpenAttachment(r.Context(), actor, r.PathValue("entity"), r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		defer func() { _ = rc.Close() }()
		w.Header().Set("Content-Type", att.MIMEType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("ETag", fmt.Sprintf("%q", att.SHA256))
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", att.OriginalFilename))
		_, _ = io.Copy(w, rc)
	})

	type linkAttReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			TargetType string `json:"target_type"`
			TargetID   string `json:"target_id"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "link-attachment",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/attachments/{id}/links",
		DefaultStatus: http.StatusCreated,
		Summary:       "Link an attachment to a journal entry, claim line, reconciliation, or document",
		Tags:          []string{"Attachments"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *linkAttReq) (*struct{ Body ledger.AttachmentLink }, error) {
		link, err := s.svc.LinkAttachment(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.TargetType, in.Body.TargetID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.AttachmentLink }{Body: link}, nil
	})

	type unlinkAttReq struct {
		Entity     string `path:"entity"`
		ID         string `path:"id"`
		TargetType string `query:"target_type" required:"true"`
		TargetID   string `query:"target_id" required:"true"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "unlink-attachment",
		Method:      http.MethodDelete,
		Path:        "/v1/entities/{entity}/attachments/{id}/links",
		Summary:     "Unlink an attachment from a ledger resource",
		Tags:        []string{"Attachments"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *unlinkAttReq) (*struct{ Body map[string]any }, error) {
		if err := s.svc.UnlinkAttachment(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.TargetType, in.TargetID); err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body map[string]any }{Body: map[string]any{
			"unlinked":      true,
			"attachment_id": in.ID,
			"target_type":   in.TargetType,
			"target_id":     in.TargetID,
		}}, nil
	})
}

func (s *Server) authenticateHTTPRequest(r *http.Request) (auth.Actor, bool) {
	rawAuth := strings.TrimSpace(r.Header.Get("Authorization"))
	if rawAuth == "" {
		if s.opts.AllowLocalOwner {
			return auth.LocalOwnerActor("local-http"), true
		}
		return auth.Actor{}, false
	}
	scheme, token, ok := strings.Cut(rawAuth, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(token) == "" {
		return auth.Actor{}, false
	}
	actor, err := s.svc.Tokens().Resolve(r.Context(), token)
	if err != nil {
		return auth.Actor{}, false
	}
	return actor, true
}

func (s *Server) registerSourceAndQueueRoutes() {
	type createSourceReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateSourceInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-source",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/sources",
		DefaultStatus: http.StatusCreated,
		Summary:       "Register a bank, card, processor, or payroll source (credentials encrypted via AES-256-GCM)",
		Tags:          []string{"Ingestion"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createSourceReq) (*struct{ Body ledger.Source }, error) {
		src, err := s.svc.CreateSource(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Source }{Body: src}, nil
	})

	type listSourcesReq struct {
		Entity string `path:"entity"`
	}
	type listSourcesResp struct {
		Body struct {
			Sources []ledger.Source `json:"sources"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-sources",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/sources",
		Summary:     "List configured sources for an entity",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listSourcesReq) (*listSourcesResp, error) {
		list, err := s.svc.ListSources(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listSourcesResp{}
		resp.Body.Sources = list
		return resp, nil
	})

	type ingestBatchReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			Records    []ledger.IngestRecord `json:"records"`
			NextCursor string                `json:"next_cursor,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "ingest-source-batch",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/sources/{id}/ingest",
		Summary:     "Ingest normalized provider records through Layer-1 raw_events into Layer-2 staged_transactions",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *ingestBatchReq) (*struct{ Body ledger.SyncSummary }, error) {
		sum, err := s.svc.IngestBatch(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Records, in.Body.NextCursor)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.SyncSummary }{Body: sum}, nil
	})

	type parseStatementReq struct {
		Entity string `path:"entity"`
		Body   struct {
			Filename string          `json:"filename"`
			Content  string          `json:"content"`
			Currency domain.Currency `json:"currency,omitempty"`
		}
	}
	type parseStatementResp struct {
		Body struct {
			Records []ledger.IngestRecord `json:"records"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "parse-statement",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/statements/parse",
		Summary:     "Parse a CSV, OFX, QFX, or QBO bank statement into normalized ingest records for preview before import",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *parseStatementReq) (*parseStatementResp, error) {
		actor := actorFromCtx(ctx)
		if err := actor.Authorize(auth.PermSourceSync, in.Entity); err != nil {
			return nil, mapError(err)
		}
		ent, err := s.svc.GetEntity(ctx, actor, in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		if len(in.Body.Content) > 10*1024*1024 {
			return nil, mapError(errfmt.New(errfmt.ExitUsage, "statement_too_large", "statement file exceeds 10 MiB limit", "", nil))
		}
		ccy := in.Body.Currency
		if ccy == "" {
			ccy = ent.FunctionalCurrency
		}
		recs, err := adapters.ParseStatement([]byte(in.Body.Content), in.Body.Filename, ccy)
		if err != nil {
			return nil, mapError(errfmt.New(errfmt.ExitUsage, "statement_parse_failed", err.Error(), "Upload a standard CSV, OFX, QFX, or QBO statement export.", err))
		}
		resp := &parseStatementResp{}
		resp.Body.Records = recs
		return resp, nil
	})

	type syncSourceReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			StartDate string `json:"start_date,omitempty"`
			EndDate   string `json:"end_date,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "sync-source",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/sources/{id}/sync",
		Summary:     "Trigger a live sync pull from the connected bank, card, processor, or payroll adapter",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *syncSourceReq) (*struct{ Body ledger.SyncSummary }, error) {
		sum, err := adapters.SyncSourceLive(ctx, s.svc, actorFromCtx(ctx), in.Entity, in.ID, adapters.SyncOptions{
			StartDate: in.Body.StartDate,
			EndDate:   in.Body.EndDate,
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.SyncSummary }{Body: sum}, nil
	})

	type createRuleReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateRuleInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-rule",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/rules",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a deterministic categorization rule",
		Tags:          []string{"Ingestion"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createRuleReq) (*struct{ Body ledger.CategorizationRule }, error) {
		rule, err := s.svc.CreateRule(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.CategorizationRule }{Body: rule}, nil
	})

	type listRulesReq struct {
		Entity string `path:"entity"`
	}
	type listRulesResp struct {
		Body struct {
			Rules []ledger.CategorizationRule `json:"rules"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-rules",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/rules",
		Summary:     "List active deterministic categorization rules",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listRulesReq) (*listRulesResp, error) {
		list, err := s.svc.ListRules(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listRulesResp{}
		resp.Body.Rules = list
		return resp, nil
	})

	type listStagedReq struct {
		Entity       string `path:"entity"`
		Status       string `query:"status" doc:"Filter by pending, unmatched, matched, proposed, posted, or ignored"`
		SourceID     string `query:"source_id" doc:"Filter by source ULID"`
		Counterparty string `query:"counterparty" doc:"Filter by exact counterparty_name (use counterparty_filter=true for empty counterparty)"`
		FilterCP     bool   `query:"counterparty_filter" doc:"Set true when filtering for empty counterparty_name"`
		Q            string `query:"q" doc:"Case-insensitive search across counterparty_name, memo, and external_id"`
		Cursor       string `query:"cursor" doc:"Opaque pagination cursor from a previous response"`
		Limit        int    `query:"limit" default:"100" minimum:"1" maximum:"500"`
	}
	type listStagedResp struct {
		Body ledger.StagedListPage
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-staged-transactions",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/staged-transactions",
		Summary:     "List Layer-2 bank/card/processor review queue items with cursor pagination and total count",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listStagedReq) (*listStagedResp, error) {
		page, err := s.svc.ListStagedTransactionsPage(ctx, actorFromCtx(ctx), in.Entity, ledger.StagedListQuery{
			Status:          in.Status,
			SourceID:        in.SourceID,
			Counterparty:    in.Counterparty,
			HasCounterparty: in.FilterCP || in.Counterparty != "",
			Search:          in.Q,
			Cursor:          in.Cursor,
			Limit:           in.Limit,
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &listStagedResp{Body: page}, nil
	})

	type stagedSummaryReq struct {
		Entity string `path:"entity"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "staged-transactions-summary",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/staged-transactions/summary",
		Summary:     "Return status counts, unmatched counterparty groups, and cross-source card-payment pairs",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *stagedSummaryReq) (*struct{ Body ledger.StagedSummary }, error) {
		sum, err := s.svc.GetStagedSummary(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.StagedSummary }{Body: sum}, nil
	})

	type bulkPostStagedReq struct {
		Entity string `path:"entity"`
		Body   ledger.BulkPostStagedInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "bulk-post-staged-transactions",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/staged-transactions/bulk-post",
		Summary:     "Sequentially post a batch of settled staged transactions and return per-item results",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *bulkPostStagedReq) (*struct{ Body ledger.BulkPostStagedResult }, error) {
		res, err := s.svc.BulkPostStagedTransactions(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.BulkPostStagedResult }{Body: res}, nil
	})

	type postStagedReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			TargetAccountCode string `json:"target_account_code,omitempty"`
			FeeAccountCode    string `json:"fee_account_code,omitempty"`
			Memo              string `json:"memo,omitempty"`
			FXRate            string `json:"fx_rate,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "post-staged-transaction",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/staged-transactions/{id}/post",
		DefaultStatus: http.StatusCreated,
		Summary:       "Post a settled staged transaction to the immutable general ledger",
		Tags:          []string{"Ingestion"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *postStagedReq) (*struct{ Body ledger.JournalEntry }, error) {
		entry, err := s.svc.PostStagedTransaction(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.TargetAccountCode, in.Body.FeeAccountCode, in.Body.Memo, in.Body.FXRate)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.JournalEntry }{Body: entry}, nil
	})

	type matchStagedReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			EntryID string `json:"entry_id"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "match-staged-transaction",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/staged-transactions/{id}/match",
		Summary:     "Match a staged feed item to an existing posted journal entry",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *matchStagedReq) (*struct{ Body ledger.StagedTransaction }, error) {
		st, err := s.svc.MatchStagedTransaction(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.EntryID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.StagedTransaction }{Body: st}, nil
	})

	type ignoreStagedReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			Reason string `json:"reason,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "ignore-staged-transaction",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/staged-transactions/{id}/ignore",
		Summary:     "Ignore a duplicate or non-ledger staged transaction",
		Tags:        []string{"Ingestion"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *ignoreStagedReq) (*struct{ Body ledger.StagedTransaction }, error) {
		st, err := s.svc.IgnoreStagedTransaction(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Reason)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.StagedTransaction }{Body: st}, nil
	})
}

func (s *Server) registerReconciliationRoutes() {
	type startReconReq struct {
		Entity string `path:"entity"`
		Body   ledger.StartReconciliationInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "start-reconciliation",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/reconciliations",
		DefaultStatus: http.StatusCreated,
		Summary:       "Start a draft statement reconciliation for a bank or credit card account",
		Tags:          []string{"Reconciliations"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *startReconReq) (*struct{ Body ledger.Reconciliation }, error) {
		rec, err := s.svc.StartReconciliation(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Reconciliation }{Body: rec}, nil
	})

	type listReconReq struct {
		Entity      string `path:"entity"`
		AccountCode string `query:"account_code"`
	}
	type listReconResp struct {
		Body struct {
			Reconciliations []ledger.Reconciliation `json:"reconciliations"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-reconciliations",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reconciliations",
		Summary:     "List bank/card statement reconciliations",
		Tags:        []string{"Reconciliations"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listReconReq) (*listReconResp, error) {
		list, err := s.svc.ListReconciliations(ctx, actorFromCtx(ctx), in.Entity, in.AccountCode)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listReconResp{}
		resp.Body.Reconciliations = list
		return resp, nil
	})

	type finalizeReconReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			LineIDs []string `json:"line_ids"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "finalize-reconciliation",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/reconciliations/{id}/finalize",
		Summary:     "Clear lines and finalize a reconciliation (strictly requires $0.00 variance)",
		Tags:        []string{"Reconciliations"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *finalizeReconReq) (*struct{ Body ledger.Reconciliation }, error) {
		rec, err := s.svc.FinalizeReconciliation(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.LineIDs)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Reconciliation }{Body: rec}, nil
	})

	type coverageReq struct {
		Entity      string `path:"entity"`
		AccountCode string `query:"account_code" required:"true"`
		From        string `query:"from" required:"true"`
		To          string `query:"to" required:"true"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "account-coverage",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/coverage",
		Summary:     "Check 365-day statement reconciliation continuity and uncleared lines",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *coverageReq) (*struct{ Body ledger.CoverageReport }, error) {
		rep, err := s.svc.AccountCoverage(ctx, actorFromCtx(ctx), in.Entity, in.AccountCode, in.From, in.To)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.CoverageReport }{Body: rep}, nil
	})
}

func (s *Server) registerExpenseClaimRoutes() {
	type createClaimReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateClaimInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-expense-claim",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/expense-claims",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a draft reimbursement voucher",
		Tags:          []string{"Expense Claims"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createClaimReq) (*struct{ Body ledger.ExpenseClaim }, error) {
		c, err := s.svc.CreateExpenseClaim(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ExpenseClaim }{Body: c}, nil
	})

	type listClaimsReq struct {
		Entity string `path:"entity"`
		Status string `query:"status"`
	}
	type listClaimsResp struct {
		Body struct {
			Claims []ledger.ExpenseClaim `json:"claims"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-expense-claims",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/expense-claims",
		Summary:     "List expense claims for an entity",
		Tags:        []string{"Expense Claims"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listClaimsReq) (*listClaimsResp, error) {
		list, err := s.svc.ListExpenseClaims(ctx, actorFromCtx(ctx), in.Entity, in.Status)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listClaimsResp{}
		resp.Body.Claims = list
		return resp, nil
	})

	type getClaimReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-expense-claim",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/expense-claims/{id}",
		Summary:     "Retrieve one expense claim with all substantiated receipt lines",
		Tags:        []string{"Expense Claims"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getClaimReq) (*struct{ Body ledger.ExpenseClaim }, error) {
		c, err := s.svc.GetExpenseClaim(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ExpenseClaim }{Body: c}, nil
	})

	type addClaimLineReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   ledger.AddClaimLineInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "add-expense-claim-line",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/expense-claims/{id}/lines",
		DefaultStatus: http.StatusCreated,
		Summary:       "Add a substantiated personal-card/foreign-FX receipt line (flags >=$2,500 de minimis hardware)",
		Tags:          []string{"Expense Claims"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *addClaimLineReq) (*struct{ Body ledger.ExpenseClaimLine }, error) {
		ln, err := s.svc.AddExpenseClaimLine(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ExpenseClaimLine }{Body: ln}, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "submit-expense-claim",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/expense-claims/{id}/submit",
		Summary:     "Submit a draft expense claim for approval",
		Tags:        []string{"Expense Claims"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getClaimReq) (*struct{ Body ledger.ExpenseClaim }, error) {
		c, err := s.svc.SubmitExpenseClaim(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ExpenseClaim }{Body: c}, nil
	})

	type approveClaimReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			PayableAccountCode string `json:"payable_account_code,omitempty"`
		}
	}
	type claimEntryResp struct {
		Body struct {
			Claim ledger.ExpenseClaim `json:"claim"`
			Entry ledger.JournalEntry `json:"entry"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "approve-expense-claim",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/expense-claims/{id}/approve",
		Summary:     "Approve an expense claim and post its balanced accrual entry (DR Expenses / CR Reimbursements Payable)",
		Tags:        []string{"Expense Claims"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *approveClaimReq) (*claimEntryResp, error) {
		c, e, err := s.svc.ApproveExpenseClaim(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.PayableAccountCode)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &claimEntryResp{}
		resp.Body.Claim = c
		resp.Body.Entry = e
		return resp, nil
	})

	type settleClaimReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			BankAccountCode    string `json:"bank_account_code,omitempty"`
			PayableAccountCode string `json:"payable_account_code,omitempty"`
			SettleDate         string `json:"settle_date,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "settle-expense-claim",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/expense-claims/{id}/settle",
		Summary:     "Settle an approved expense claim from a bank account, clearing Reimbursements Payable to $0.00",
		Tags:        []string{"Expense Claims"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *settleClaimReq) (*claimEntryResp, error) {
		c, e, err := s.svc.SettleExpenseClaim(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.BankAccountCode, in.Body.PayableAccountCode, in.Body.SettleDate)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &claimEntryResp{}
		resp.Body.Claim = c
		resp.Body.Entry = e
		return resp, nil
	})
}
