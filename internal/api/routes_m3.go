package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/export"
	"github.com/voska/openbooks/internal/ledger"
)

func (s *Server) registerMilestone3Routes() {
	s.registerSubledgerRoutes()
	s.registerFinancialReportRoutes()
}

func (s *Server) registerSubledgerRoutes() {
	type createCPReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateCounterpartyInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-counterparty",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/counterparties",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a unified Customer, Vendor, Owner, or Employee (TIN encrypted via AES-256-GCM)",
		Tags:          []string{"Subledger"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createCPReq) (*struct{ Body ledger.Counterparty }, error) {
		cp, err := s.svc.CreateCounterparty(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Counterparty }{Body: cp}, nil
	})

	type listCPReq struct {
		Entity string `path:"entity"`
	}
	type listCPResp struct {
		Body struct {
			Counterparties []ledger.Counterparty `json:"counterparties"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-counterparties",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/counterparties",
		Summary:     "List counterparties (never exposes encrypted TIN values)",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listCPReq) (*listCPResp, error) {
		list, err := s.svc.ListCounterparties(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listCPResp{}
		resp.Body.Counterparties = list
		return resp, nil
	})

	type revealTINReq struct {
		Entity string `path:"entity"`
		Code   string `path:"code"`
	}
	type revealTINResp struct {
		Body struct {
			Code string `json:"code"`
			TIN  string `json:"tin"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "reveal-counterparty-tin",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/counterparties/{code}/reveal-tin",
		Summary:     "Decrypt a vendor TIN (requires export:tin permission; owner/accountant only, audit-logged)",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *revealTINReq) (*revealTINResp, error) {
		tin, err := s.svc.RevealCounterpartyTIN(ctx, actorFromCtx(ctx), in.Entity, in.Code)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &revealTINResp{}
		resp.Body.Code = in.Code
		resp.Body.TIN = tin
		return resp, nil
	})

	type createDocReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateDocumentInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-document",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/documents",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a draft Estimate, Invoice, Credit Note, Bill, or Vendor Credit",
		Tags:          []string{"Subledger"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createDocReq) (*struct{ Body ledger.Document }, error) {
		doc, err := s.svc.CreateDocument(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Document }{Body: doc}, nil
	})

	type listDocsReq struct {
		Entity  string `path:"entity"`
		DocType string `query:"doc_type"`
		Status  string `query:"status"`
	}
	type listDocsResp struct {
		Body struct {
			Documents []ledger.Document `json:"documents"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-documents",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/documents",
		Summary:     "List commercial AR/AP documents",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listDocsReq) (*listDocsResp, error) {
		list, err := s.svc.ListDocuments(ctx, actorFromCtx(ctx), in.Entity, in.DocType, in.Status)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listDocsResp{}
		resp.Body.Documents = list
		return resp, nil
	})

	type getDocReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "get-document",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/documents/{id}",
		Summary:     "Get a commercial AR/AP document including its line items",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *getDocReq) (*struct{ Body ledger.Document }, error) {
		doc, err := s.svc.GetDocument(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Document }{Body: doc}, nil
	})

	type docActionReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
	}
	type issueDocResp struct {
		Body struct {
			Document ledger.Document      `json:"document"`
			Entry    *ledger.JournalEntry `json:"entry,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "issue-document",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/documents/{id}/issue",
		Summary:     "Issue a draft document and post its double-entry GL entry",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *docActionReq) (*issueDocResp, error) {
		doc, je, err := s.svc.IssueDocument(ctx, actorFromCtx(ctx), in.Entity, in.ID)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &issueDocResp{}
		resp.Body.Document = doc
		resp.Body.Entry = je
		return resp, nil
	})

	type voidDocReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			Reason string `json:"reason,omitempty"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "void-document",
		Method:      http.MethodPost,
		Path:        "/v1/entities/{entity}/documents/{id}/void",
		Summary:     "Void an issued document by appending an immutable reversing entry",
		Tags:        []string{"Subledger"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *voidDocReq) (*struct{ Body ledger.Document }, error) {
		doc, err := s.svc.VoidDocument(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.Reason)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Document }{Body: doc}, nil
	})

	type recordPaymentReq struct {
		Entity string `path:"entity"`
		Body   ledger.RecordPaymentInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "record-payment",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/payments",
		DefaultStatus: http.StatusCreated,
		Summary:       "Record a customer receipt or vendor disbursement with AR/AP allocations and realized FX gain/loss",
		Tags:          []string{"Subledger"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *recordPaymentReq) (*struct{ Body ledger.Payment }, error) {
		pay, err := s.svc.RecordPayment(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Payment }{Body: pay}, nil
	})
}

func (s *Server) registerFinancialReportRoutes() {
	type pnlReq struct {
		Entity           string                 `path:"entity"`
		From             string                 `query:"from" required:"true"`
		To               string                 `query:"to" required:"true"`
		Basis            domain.AccountingBasis `query:"basis" doc:"accrual or cash (defaults to entity default_basis)"`
		ExcludeAdjusting bool                   `query:"exclude_adjusting"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "profit-and-loss",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/pnl",
		Summary:     "Compute deterministic Accrual or Cash Basis Profit & Loss statement",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *pnlReq) (*struct{ Body ledger.ProfitAndLossReport }, error) {
		rep, err := s.svc.ProfitAndLoss(ctx, actorFromCtx(ctx), in.Entity, in.From, in.To, in.Basis, in.ExcludeAdjusting)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ProfitAndLossReport }{Body: rep}, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "profit-and-loss-monthly",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/pnl/monthly",
		Summary:     "Compute monthly Accrual or Cash Basis Revenue, Expenses, and Net Income with period-close indicators",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *pnlReq) (*struct{ Body ledger.MonthlyProfitReport }, error) {
		rep, err := s.svc.MonthlyProfitAndLoss(ctx, actorFromCtx(ctx), in.Entity, in.From, in.To, in.Basis, in.ExcludeAdjusting)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.MonthlyProfitReport }{Body: rep}, nil
	})

	type bsReq struct {
		Entity string `path:"entity"`
		AsOf   string `query:"as_of"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "balance-sheet",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/balance-sheet",
		Summary:     "Compute point-in-time Balance Sheet (Assets == Liabilities + Equity)",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *bsReq) (*struct{ Body ledger.BalanceSheetReport }, error) {
		rep, err := s.svc.BalanceSheet(ctx, actorFromCtx(ctx), in.Entity, in.AsOf)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.BalanceSheetReport }{Body: rep}, nil
	})

	type cfReq struct {
		Entity string `path:"entity"`
		From   string `query:"from" required:"true"`
		To     string `query:"to" required:"true"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "cash-flow",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/cash-flow",
		Summary:     "Compute indirect-method Statement of Cash Flows",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *cfReq) (*struct{ Body ledger.CashFlowReport }, error) {
		rep, err := s.svc.CashFlowStatement(ctx, actorFromCtx(ctx), in.Entity, in.From, in.To)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.CashFlowReport }{Body: rep}, nil
	})

	type glReq struct {
		Entity  string `path:"entity"`
		From    string `query:"from"`
		To      string `query:"to"`
		Account string `query:"account"`
	}
	type glResp struct {
		Body struct {
			Rows []ledger.GeneralLedgerRow `json:"rows"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "general-ledger",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/general-ledger",
		Summary:     "Retrieve General Ledger detail with running account balances",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *glReq) (*glResp, error) {
		rows, err := s.svc.GeneralLedger(ctx, actorFromCtx(ctx), in.Entity, in.From, in.To, in.Account)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &glResp{}
		resp.Body.Rows = rows
		return resp, nil
	})

	type agingReq struct {
		Entity string `path:"entity"`
		Side   string `query:"side" default:"ar" enum:"ar,ap"`
		AsOf   string `query:"as_of"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "aging-report",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/aging",
		Summary:     "Compute point-in-time AR or AP Aging buckets",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *agingReq) (*struct{ Body ledger.AgingReport }, error) {
		rep, err := s.svc.Aging(ctx, actorFromCtx(ctx), in.Entity, in.Side, in.AsOf)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.AgingReport }{Body: rep}, nil
	})

	type r1099Req struct {
		Entity string `path:"entity"`
		Year   int    `query:"year" required:"true"`
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "report-1099",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/1099",
		Summary:     "Compute tax-year-versioned 1099-NEC/MISC summary (2025 $600 / 2026 $2,000 + IRC §6050W card exclusion)",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *r1099Req) (*struct{ Body ledger.Report1099 }, error) {
		rep, err := s.svc.Report1099(ctx, actorFromCtx(ctx), in.Entity, in.Year)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Report1099 }{Body: rep}, nil
	})

	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "sanity-check",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/reports/sanity-check",
		Summary:     "Run pre-export CPA readiness tie-out checks",
		Tags:        []string{"Reports"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *r1099Req) (*struct{ Body ledger.SanityCheckReport }, error) {
		rep, err := s.svc.SanityCheck(ctx, actorFromCtx(ctx), in.Entity, in.Year)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.SanityCheckReport }{Body: rep}, nil
	})

	// Binary ZIP download endpoint for CPA Tax-Preparer Packet.
	s.mux.HandleFunc("GET /v1/entities/{entity}/exports/cpa-packet", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.authenticateHTTPRequest(r)
		if !ok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		year, err := strconv.Atoi(r.URL.Query().Get("year"))
		if err != nil || year < 2000 {
			http.Error(w, "query param 'year' is required", http.StatusBadRequest)
			return
		}
		override := r.URL.Query().Get("override") == "true"
		basis := domain.AccountingBasis(r.URL.Query().Get("basis"))

		var buf bytes.Buffer
		entitySlug := r.PathValue("entity")
		if _, err := export.BuildCPAPacket(r.Context(), s.svc, actor, entitySlug, export.CPAPacketOptions{
			TaxYear:  year,
			Basis:    basis,
			Override: override,
		}, &buf); err != nil {
			http.Error(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%d-cpa-packet.zip\"", entitySlug, year))
		_, _ = w.Write(buf.Bytes())
	})
}
