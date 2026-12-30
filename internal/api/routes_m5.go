package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/voska/openbooks/internal/ledger"
)

func (s *Server) registerMilestone5Routes() {
	type createSchedReq struct {
		Entity string `path:"entity"`
		Body   ledger.CreateScheduleInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "create-schedule",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/schedules",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a prepaid amortization, deferred rev-rec, depreciation, or recurring schedule",
		Tags:          []string{"Schedules"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *createSchedReq) (*struct{ Body ledger.Schedule }, error) {
		sc, err := s.svc.CreateSchedule(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.Schedule }{Body: sc}, nil
	})

	type listSchedReq struct {
		Entity string `path:"entity"`
	}
	type listSchedResp struct {
		Body struct {
			Schedules []ledger.Schedule `json:"schedules"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID: "list-schedules",
		Method:      http.MethodGet,
		Path:        "/v1/entities/{entity}/schedules",
		Summary:     "List amortization, rev-rec, depreciation, and recurring schedules",
		Tags:        []string{"Schedules"},
		Security:    bearerSecurity,
	}, func(ctx context.Context, in *listSchedReq) (*listSchedResp, error) {
		list, err := s.svc.ListSchedules(ctx, actorFromCtx(ctx), in.Entity)
		if err != nil {
			return nil, mapError(err)
		}
		resp := &listSchedResp{}
		resp.Body.Schedules = list
		return resp, nil
	})

	type runSchedReq struct {
		Entity string `path:"entity"`
		ID     string `path:"id"`
		Body   struct {
			PeriodKey string `json:"period_key" doc:"Unique period key e.g. 2026-01 (idempotent)"`
			RunDate   string `json:"run_date" doc:"Posting date YYYY-MM-DD"`
		}
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "run-schedule-period",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/schedules/{id}/run",
		DefaultStatus: http.StatusCreated,
		Summary:       "Run one idempotent period posting for a schedule (penny-exact remainder on final period)",
		Tags:          []string{"Schedules"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *runSchedReq) (*struct{ Body ledger.ScheduleRun }, error) {
		run, err := s.svc.RunSchedulePeriod(ctx, actorFromCtx(ctx), in.Entity, in.ID, in.Body.PeriodKey, in.Body.RunDate)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.ScheduleRun }{Body: run}, nil
	})

	type revalReq struct {
		Entity string `path:"entity"`
		Body   ledger.FXRevaluationInput
	}
	huma.Register(s.humaAPI, huma.Operation{
		OperationID:   "run-fx-revaluation",
		Method:        http.MethodPost,
		Path:          "/v1/entities/{entity}/fx-revaluations",
		DefaultStatus: http.StatusCreated,
		Summary:       "Run period-end unrealized FX revaluation with automatic next-day reversal",
		Tags:          []string{"FX"},
		Security:      bearerSecurity,
	}, func(ctx context.Context, in *revalReq) (*struct{ Body ledger.FXRevaluation }, error) {
		res, err := s.svc.RunFXRevaluation(ctx, actorFromCtx(ctx), in.Entity, in.Body)
		if err != nil {
			return nil, mapError(err)
		}
		return &struct{ Body ledger.FXRevaluation }{Body: res}, nil
	})
}
