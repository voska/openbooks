package cli

import (
	"context"
	"fmt"
	"strconv"

	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/ledger"
)

// ScheduleCmd manages prepaid, rev-rec, depreciation, and recurring schedules.
type ScheduleCmd struct {
	Create ScheduleCreateCmd `cmd:"" help:"Create a deterministic amortization, rev-rec, depreciation, or recurring schedule."`
	List   ScheduleListCmd   `cmd:"" help:"List schedules."`
	Run    ScheduleRunCmd    `cmd:"" help:"Run one idempotent period posting for a schedule."`
}

// ScheduleCreateCmd creates a schedule.
type ScheduleCreateCmd struct {
	Name          string `required:"" help:"Schedule display name."`
	Kind          string `required:"" enum:"prepaid,rev_rec,depreciation,recurring" help:"Schedule kind."`
	DebitAccount  string `name:"debit-account" required:"" help:"Account code to debit each period."`
	CreditAccount string `name:"credit-account" required:"" help:"Account code to credit each period."`
	Currency      string `help:"ISO-4217 currency."`
	Total         string `required:"" help:"Total amount across all periods (or per-period amount for recurring)."`
	Periods       int    `required:"" help:"Total number of periods."`
	StartDate     string `name:"start-date" required:"" help:"Schedule start date YYYY-MM-DD."`
	Memo          string `help:"Optional memo."`
}

// Run executes `books schedule create`.
func (c *ScheduleCreateCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	sc, err := b.CreateSchedule(ctx, entitySlug, ledger.CreateScheduleInput{
		Name:              c.Name,
		ScheduleKind:      c.Kind,
		DebitAccountCode:  c.DebitAccount,
		CreditAccountCode: c.CreditAccount,
		Currency:          domain.Currency(c.Currency),
		TotalAmount:       c.Total,
		TotalPeriods:      c.Periods,
		StartDate:         c.StartDate,
		Memo:              c.Memo,
	})
	if err != nil {
		return err
	}
	rows := [][]string{{sc.ID, sc.ScheduleKind, sc.Name, sc.DebitAccountCode, sc.CreditAccountCode, fmtMoney(sc.TotalAmount), strconv.Itoa(sc.TotalPeriods)}}
	return emitResult(g, "schedule create", entitySlug, sc, []string{"ID", "KIND", "NAME", "DR", "CR", "TOTAL", "PERIODS"}, rows)
}

// ScheduleListCmd lists schedules.
type ScheduleListCmd struct{}

// Run executes `books schedule list`.
func (c *ScheduleListCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	list, err := b.ListSchedules(ctx, entitySlug)
	if err != nil {
		return err
	}
	rows := make([][]string, 0, len(list))
	for _, sc := range list {
		rows = append(rows, []string{sc.ID, sc.ScheduleKind, sc.Name, fmtMoney(sc.TotalAmount), fmt.Sprintf("%d/%d", sc.CompletedPeriods, sc.TotalPeriods), sc.Status})
	}
	return emitResult(g, "schedule list", entitySlug, list, []string{"ID", "KIND", "NAME", "TOTAL", "PROGRESS", "STATUS"}, rows)
}

// ScheduleRunCmd runs one period for a schedule.
type ScheduleRunCmd struct {
	ID        string `arg:"" help:"Schedule ULID."`
	PeriodKey string `name:"period" required:"" help:"Idempotent period key (e.g., 2026-01)."`
	Date      string `required:"" help:"Journal entry posting date YYYY-MM-DD."`
}

// Run executes `books schedule run`.
func (c *ScheduleRunCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	run, err := b.RunSchedulePeriod(ctx, entitySlug, c.ID, c.PeriodKey, c.Date)
	if err != nil {
		return err
	}
	rows := [][]string{{run.ID, run.PeriodKey, strconv.Itoa(run.PeriodIndex), run.RunDate, fmtMoney(run.Amount), run.JournalEntryID}}
	return emitResult(g, "schedule run", entitySlug, run, []string{"RUN ID", "PERIOD", "INDEX", "DATE", "AMOUNT", "ENTRY"}, rows)
}

// FXCmd manages period-end foreign currency revaluations.
type FXCmd struct {
	Revalue FXRevalueCmd `cmd:"" help:"Revalue a foreign-currency account at period-end spot rate with auto-reversal."`
}

// FXRevalueCmd runs an unrealized FX revaluation.
type FXRevalueCmd struct {
	Account         string `required:"" help:"Foreign-currency account code."`
	AsOf            string `name:"as-of" required:"" help:"Period-end date YYYY-MM-DD."`
	Rate            string `required:"" help:"Closing spot FX rate (account currency -> functional currency)."`
	GainLossAccount string `name:"gain-loss-account" default:"7110" help:"Unrealized FX Gain/Loss account code."`
	AutoReverse     bool   `name:"auto-reverse" default:"true" negatable:"" help:"Automatically reverse on the next day."`
}

// Run executes `books fx revalue`.
func (c *FXRevalueCmd) Run(g *Globals) error {
	ctx := context.Background()
	b, target, cleanup, err := g.openBackend(ctx)
	if err != nil {
		return err
	}
	defer cleanup()
	entitySlug, err := g.requireEntity(target, "")
	if err != nil {
		return err
	}
	ar := c.AutoReverse
	res, err := b.RunFXRevaluation(ctx, entitySlug, ledger.FXRevaluationInput{
		AccountCode:     c.Account,
		AsOfDate:        c.AsOf,
		ClosingFXRate:   c.Rate,
		GainLossAccount: c.GainLossAccount,
		AutoReverse:     &ar,
	})
	if err != nil {
		return err
	}
	rows := [][]string{
		{"account", res.AccountCode + " (" + string(res.Currency) + ")"},
		{"native_balance", fmtMoney(res.NativeBalance)},
		{"carrying_functional", fmtMoney(res.CarryingFunctional)},
		{"revalued_functional", fmtMoney(res.RevaluedFunctional)},
		{"unrealized_delta", fmtMoney(res.UnrealizedDelta)},
		{"reval_entry", derefStr(res.RevalEntryID)},
		{"auto_reversal_entry", derefStr(res.ReversalEntryID)},
	}
	return emitResult(g, "fx revalue", entitySlug, res, []string{"FIELD", "VALUE"}, rows)
}
