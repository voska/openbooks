package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

func (s *Server) registerLedgerRoutes() {
	s.registerEntityRoutes()
	s.registerAccountAndDimensionRoutes()
	s.registerEntryAndProposalRoutes()
	s.registerPeriodAndReportRoutes()
}

func (s *Server) registerEntityRoutes() {
	type createEntityReq struct {
		Body ledger.CreateEntityInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-entity",
		Method:        http.MethodPost,
		Path:          "/v1/entities",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a legal entity or ASC 810 consolidation elimination book",
		Tags:          []string{"Entities"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createEntityReq) (*struct{ Body ledger.Entity }, error) {
		ent, err := s.svc.CreateEntity(ctx, actorFromCtx(ctx), in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Entity }{Body: ent}, nil
	})

	type listEntitiesResp struct {
		Body struct {
			Entities []ledger.Entity `json:"entities"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-entities",
		Method:      http.MethodGet,
		Path:        "/v1/entities",
		Summary:     "List all entities accessible to the authenticated actor",
		Tags:        []string{"Entities"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, _ *struct{}) (*listEntitiesResp, error) {
		list, err := s.svc.ListEntities(ctx, actorFromCtx(ctx))
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listEntitiesResp{}
		resp.Body.Entities = list
		return resp, nil
	})

	type getEntityReq struct {
		Entity string `path:"entity" doc:"Entity slug (e.g., example-studio)"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-entity",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}",
		Summary:     "Retrieve one entity by slug",
		Tags:        []string{"Entities"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getEntityReq) (*struct{ Body ledger.Entity }, error) {
		ent, err := s.svc.GetEntity(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Entity }{Body: ent}, nil
	})
}

func (s *Server) registerAccountAndDimensionRoutes() {
	type createAccountReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateAccountInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-account",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/accounts",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a Chart of Accounts entry",
		Tags:          []string{"Accounts"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createAccountReq) (*struct{ Body ledger.Account }, error) {
		acct, err := s.svc.CreateAccount(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Account }{Body: acct}, nil
	})

	type listAccountsReq struct {
		Entity          string `path:"entity"`
		IncludeInactive bool   `query:"include_inactive" doc:"Include archived accounts"`
	}
	type listAccountsResp struct {
		Body struct {
			Accounts []ledger.Account `json:"accounts"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-accounts",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/accounts",
		Summary:     "List Chart of Accounts for an entity",
		Tags:        []string{"Accounts"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listAccountsReq) (*listAccountsResp, error) {
		list, err := s.svc.ListAccounts(ctx, actorFromCtx(ctx), in.Entity, in.IncludeInactive)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listAccountsResp{}
		resp.Body.Accounts = list
		return resp, nil
	})

	type taxMapReq struct {
		Entity string `path:"entity"`
		Code   string `path:"code"`
		Body   struct {
			TaxLineCode *string `json:"tax_line_code,omitempty" doc:"IRS/GAAP tax line code (null to clear)"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "update-account-tax-map",
		Method:      http.MethodPatch,
		Path:        "/v1/entities/{entity}/accounts/{code}/tax-map",
		Summary:     "Assign or clear an IRS/GAAP tax line mapping on an account",
		Tags:        []string{"Accounts"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *taxMapReq) (*struct{ Body ledger.Account }, error) {
		acct, err := s.svc.UpdateAccountTaxMap(ctx, actorFromCtx(ctx), in.Entity, in.Code, in.Body.TaxLineCode)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Account }{Body: acct}, nil
	})

	type archiveAccountReq struct {
		Entity string `path:"entity"`
		Code   string `path:"code"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "archive-account",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/accounts/{code}/archive",
		Summary:     "Archive a non-system account without deleting historical postings",
		Tags:        []string{"Accounts"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *archiveAccountReq) (*struct{ Body ledger.Account }, error) {
		acct, err := s.svc.ArchiveAccount(ctx, actorFromCtx(ctx), in.Entity, in.Code)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Account }{Body: acct}, nil
	})

	// Dimensions
	type createDimReq struct {
		Entity string `path:"entity"`
		Body   struct {
			Slug string `json:"slug"`
			Name string `json:"name"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-dimension",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/dimensions",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a reporting dimension axis (e.g., class, department, project)",
		Tags:          []string{"Dimensions"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createDimReq) (*struct{ Body ledger.Dimension }, error) {
		dim, err := s.svc.CreateDimension(ctx, actorFromCtx(ctx), in.Entity, in.Body.Slug, in.Body.Name)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Dimension }{Body: dim}, nil
	})

	type listDimsReq struct {
		Entity string `path:"entity"`
	}
	type listDimsResp struct {
		Body struct {
			Dimensions []ledger.Dimension `json:"dimensions"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-dimensions",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/dimensions",
		Summary:     "List reporting dimensions and their values",
		Tags:        []string{"Dimensions"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listDimsReq) (*listDimsResp, error) {
		dims, err := s.svc.ListDimensions(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listDimsResp{}
		resp.Body.Dimensions = dims
		return resp, nil
	})

	type createDimValReq struct {
		Entity string `path:"entity"`
		Slug   string `path:"slug"`
		Body   struct {
			Code string `json:"code"`
			Name string `json:"name,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-dimension-value",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/dimensions/{slug}/values",
		DefaultStatus: http.StatusCreated,
		Summary:       "Add a tag value to an existing dimension",
		Tags:          []string{"Dimensions"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createDimValReq) (*struct{ Body ledger.DimensionValue }, error) {
		val, err := s.svc.CreateDimensionValue(ctx, actorFromCtx(ctx), in.Entity, in.Slug, in.Body.Code, in.Body.Name)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.DimensionValue }{Body: val}, nil
	})
}

func (s *Server) registerEntryAndProposalRoutes() {
	type previewEntryReq struct {
		Entity string `path:"entity"`
		Body   ledger.PostEntryInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "preview-entry",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/entries/preview",
		Summary:     "Validate a double-entry journal entry and preview FX conversions without writing",
		Tags:        []string{"Journal Entries"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *previewEntryReq) (*struct{ Body ledger.EntryPreview }, error) {
		prev, err := s.svc.PreviewEntry(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.EntryPreview }{Body: prev}, nil
	})

	type postEntryReq struct {
		Entity         string `path:"entity"`
		IdempotencyKey string `header:"Idempotency-Key" doc:"Optional idempotency key for safe retries"`
		Body           ledger.PostEntryInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "post-entry",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/entries",
		DefaultStatus: http.StatusCreated,
		Summary:       "Post an immutable, balanced double-entry journal entry",
		Tags:          []string{"Journal Entries"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *postEntryReq) (*struct{ Body ledger.JournalEntry }, error) {
		payload := in.Body
		if payload.IdempotencyKey == "" && in.IdempotencyKey != "" {
			payload.IdempotencyKey = in.IdempotencyKey
		}
		entry, err := s.svc.PostEntry(ctx, actorFromCtx(ctx), in.Entity, payload)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.JournalEntry }{Body: entry}, nil
	})

	type listEntriesReq struct {
		Entity string `path:"entity"`
		From   string `query:"from" doc:"Start date YYYY-MM-DD (inclusive)"`
		To     string `query:"to" doc:"End date YYYY-MM-DD (inclusive)"`
		Q      string `query:"q" doc:"Case-insensitive text search across description, reference, memo, account code/name, or entry number"`
		Cursor string `query:"cursor" doc:"Opaque pagination cursor from a previous response"`
		Limit  int    `query:"limit" default:"50" minimum:"1" maximum:"500"`
	}
	type listEntriesResp struct {
		Body ledger.EntryListPage
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-entries",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/entries",
		Summary:     "List journal entries for an entity with search and cursor pagination",
		Tags:        []string{"Journal Entries"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listEntriesReq) (*listEntriesResp, error) {
		page, err := s.svc.ListEntriesPage(ctx, actorFromCtx(ctx), in.Entity, ledger.EntryListQuery{
			FromDate: in.From,
			ToDate:   in.To,
			Search:   in.Q,
			Cursor:   in.Cursor,
			Limit:    in.Limit,
		})
		if err != nil {
			return nil, mapError(err)
		}
		return &listEntriesResp{Body: page}, nil
	})

	type getEntryReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-entry",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/entries/{id}",
		Summary:     "Retrieve one journal entry with all posting lines",
		Tags:        []string{"Journal Entries"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getEntryReq) (*struct{ Body ledger.JournalEntry }, error) {
		entry, err := s.svc.GetEntry(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.JournalEntry }{Body: entry}, nil
	})

	type reverseEntryReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			ReverseDate string `json:"reverse_date,omitempty" doc:"YYYY-MM-DD (defaults to original entry_date)"`
			Reason      string `json:"reason,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "reverse-entry",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/entries/{id}/reverse",
		DefaultStatus: http.StatusCreated,
		Summary:       "Append a reversing journal entry flipping debits and credits",
		Tags:          []string{"Journal Entries"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *reverseEntryReq) (*struct{ Body ledger.JournalEntry }, error) {
		entry, err := s.svc.ReverseEntry(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.ReverseDate, in.Body.Reason)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.JournalEntry }{Body: entry}, nil
	})

	type intercompanyReq struct {
		Body ledger.IntercompanyInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "post-intercompany",
		Method:        http.MethodPost,
		Path:          "/v1/intercompany/entries",
		DefaultStatus: http.StatusCreated,
		Summary:       "Atomically post paired balanced entries across two entities under one intercompany_pair_id",
		Tags:          []string{"Journal Entries"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *intercompanyReq) (*struct{ Body ledger.IntercompanyResult }, error) {
		res, err := s.svc.PostIntercompany(ctx, actorFromCtx(ctx), in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.IntercompanyResult }{Body: res}, nil
	})

	// Proposals (agent-safe review queue with strict no-self-approval)
	type createProposalReq struct {
		Entity string `path:"entity"`
		Body   ledger.PostEntryInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-proposal",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/proposals",
		DefaultStatus: http.StatusCreated,
		Summary:       "Submit a staged balanced journal entry proposal awaiting review",
		Tags:          []string{"Proposals"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createProposalReq) (*struct{ Body ledger.Proposal }, error) {
		prop, err := s.svc.ProposeEntry(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Proposal }{Body: prop}, nil
	})

	type listProposalsReq struct {
		Entity string `path:"entity"`
		Status string `query:"status" doc:"Filter by pending, approved, or rejected"`
	}
	type listProposalsResp struct {
		Body struct {
			Proposals []ledger.Proposal `json:"proposals"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-proposals",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/proposals",
		Summary:     "List proposals for an entity",
		Tags:        []string{"Proposals"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listProposalsReq) (*listProposalsResp, error) {
		list, err := s.svc.ListProposals(ctx, actorFromCtx(ctx), in.Entity, in.Status)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listProposalsResp{}
		resp.Body.Proposals = list
		return resp, nil
	})

	type reviewProposalReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			Note string `json:"note,omitempty"`
		}
	}
	type approveProposalResp struct {
		Body struct {
			Proposal ledger.Proposal     `json:"proposal"`
			Entry    ledger.JournalEntry `json:"entry"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "approve-proposal",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/proposals/{id}/approve",
		Summary:     "Approve a pending proposal and post its journal entry (enforces no-self-approval)",
		Tags:        []string{"Proposals"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *reviewProposalReq) (*approveProposalResp, error) {
		prop, entry, err := s.svc.ApproveProposal(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Note)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &approveProposalResp{}
		resp.Body.Proposal = prop
		resp.Body.Entry = entry
		return resp, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "reject-proposal",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/proposals/{id}/reject",
		Summary:     "Reject a pending proposal with an audit note",
		Tags:        []string{"Proposals"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *reviewProposalReq) (*struct{ Body ledger.Proposal }, error) {
		prop, err := s.svc.RejectProposal(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Note)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Proposal }{Body: prop}, nil
	})
}

func (s *Server) registerPeriodAndReportRoutes() {
	type lockPeriodReq struct {
		Entity string `path:"entity"`
		Body   struct {
			ThroughDate string                `json:"through_date" doc:"Lock cutoff date YYYY-MM-DD (inclusive)"`
			Mode        domain.PeriodLockMode `json:"mode,omitempty" doc:"soft_close (default) or hard_close"`
			Reason      string                `json:"reason,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "lock-period",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/period-locks",
		DefaultStatus: http.StatusCreated,
		Summary:       "Lock an accounting period (soft_close allows CPA AJEs; hard_close blocks all postings)",
		Tags:          []string{"Periods"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *lockPeriodReq) (*struct{ Body ledger.PeriodLock }, error) {
		lock, err := s.svc.LockPeriod(ctx, actorFromCtx(ctx), in.Entity, in.Body.ThroughDate, in.Body.Mode, in.Body.Reason)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.PeriodLock }{Body: lock}, nil
	})

	type listLocksReq struct {
		Entity     string `path:"entity"`
		ActiveOnly bool   `query:"active_only" doc:"Only return active (non-reopened) period locks"`
	}
	type listLocksResp struct {
		Body struct {
			PeriodLocks []ledger.PeriodLock `json:"period_locks"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-period-locks",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/period-locks",
		Summary:     "List period locks for an entity",
		Tags:        []string{"Periods"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listLocksReq) (*listLocksResp, error) {
		list, err := s.svc.ListPeriodLocks(ctx, actorFromCtx(ctx), in.Entity, in.ActiveOnly)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listLocksResp{}
		resp.Body.PeriodLocks = list
		return resp, nil
	})

	type reopenPeriodReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			Reason string `json:"reason" doc:"Mandatory audit reason for reopening the period"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "reopen-period",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/period-locks/{id}/reopen",
		Summary:     "Reopen a locked period (owner-only, audited)",
		Tags:        []string{"Periods"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *reopenPeriodReq) (*struct{ Body ledger.PeriodLock }, error) {
		lock, err := s.svc.ReopenPeriod(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Reason)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.PeriodLock }{Body: lock}, nil
	})

	// Reports
	type trialBalanceReq struct {
		Entity           string `path:"entity"`
		AsOf             string `query:"as_of" doc:"Cutoff date YYYY-MM-DD (defaults to today UTC)"`
		ExcludeAdjusting bool   `query:"exclude_adjusting" doc:"Exclude CPA adjusting journal entries (is_adjusting=true)"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "trial-balance",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/trial-balance",
		Summary:     "Compute deterministic point-in-time Trial Balance",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *trialBalanceReq) (*struct{ Body ledger.TrialBalanceReport }, error) {
		rep, err := s.svc.TrialBalance(ctx, actorFromCtx(ctx), in.Entity, in.AsOf, in.ExcludeAdjusting)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.TrialBalanceReport }{Body: rep}, nil
	})

	type consolidatedTBReq struct {
		Parent    string `query:"parent" required:"true" doc:"Parent entity slug (e.g., example-holdings)"`
		AsOf      string `query:"as_of" doc:"Cutoff date YYYY-MM-DD (defaults to today UTC)"`
		Eliminate bool   `query:"eliminate" default:"true" doc:"Apply ASC 810 intra-group intercompany and elimination book adjustments"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "consolidated-trial-balance",
		Method:      http.MethodGet,
		Path:        "/v1/group/reports/trial-balance",
		Summary:     "Compute 4-column ASC 810 consolidating Trial Balance (Parent | Subsidiaries | Eliminations | Consolidated)",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *consolidatedTBReq) (*struct {
		Body ledger.ConsolidatedTrialBalanceReport
	}, error,
	) {
		rep, err := s.svc.ConsolidatedTrialBalance(ctx, actorFromCtx(ctx), in.Parent, in.AsOf, in.Eliminate)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct {
			Body ledger.ConsolidatedTrialBalanceReport
		}{Body: rep}, nil
	})
}
