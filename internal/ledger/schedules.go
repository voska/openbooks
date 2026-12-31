package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Schedule defines a prepaid amortization, deferred revenue recognition (rev-rec),
// straight-line fixed-asset depreciation, or recurring journal schedule.
type Schedule struct {
	ID                string               `json:"id"`
	EntityID          string               `json:"entity_id"`
	EntitySlug        string               `json:"entity_slug,omitempty"`
	Name              string               `json:"name"`
	ScheduleKind      string               `json:"schedule_kind"` // prepaid | rev_rec | depreciation | recurring
	DebitAccountCode  string               `json:"debit_account_code"`
	CreditAccountCode string               `json:"credit_account_code"`
	TotalAmount       domain.MoneyDisplay  `json:"total_amount"`
	TotalPeriods      int                  `json:"total_periods"`
	CompletedPeriods  int                  `json:"completed_periods"`
	DuePeriods        int                  `json:"due_periods"`
	NextPeriodAmount  *domain.MoneyDisplay `json:"next_period_amount,omitempty"`
	StartDate         string               `json:"start_date"`
	Status            string               `json:"status"`
	Memo              string               `json:"memo,omitempty"`
	CreatedBy         string               `json:"created_by"`
	CreatedAt         string               `json:"created_at"`
}

func schedulePeriodAmountMinor(sc Schedule, periodIdx int) int64 {
	if sc.ScheduleKind == "recurring" {
		return sc.TotalAmount.AmountMinor
	}
	base := sc.TotalAmount.AmountMinor / int64(sc.TotalPeriods)
	rem := sc.TotalAmount.AmountMinor % int64(sc.TotalPeriods)
	if periodIdx == sc.TotalPeriods {
		return base + rem
	}
	return base
}

func populateScheduleMetrics(sc *Schedule, today domain.Date) {
	remaining := sc.TotalPeriods - sc.CompletedPeriods
	if remaining < 0 {
		remaining = 0
	}
	if remaining > 0 {
		amtMinor := schedulePeriodAmountMinor(*sc, sc.CompletedPeriods+1)
		if disp, err := (domain.Money{AmountMinor: amtMinor, Currency: sc.TotalAmount.Currency}).Display(); err == nil {
			sc.NextPeriodAmount = &disp
		}
	}
	if remaining == 0 || sc.Status == "completed" {
		sc.DuePeriods = 0
		return
	}
	startTime, err := time.Parse("2006-01-02", sc.StartDate)
	if err != nil {
		return
	}
	todayTime, err := time.Parse("2006-01-02", today.String())
	if err != nil {
		return
	}
	elapsedMonths := (todayTime.Year()-startTime.Year())*12 + int(todayTime.Month()-startTime.Month()) + 1
	if elapsedMonths < 0 {
		elapsedMonths = 0
	}
	if elapsedMonths > sc.TotalPeriods {
		elapsedMonths = sc.TotalPeriods
	}
	due := elapsedMonths - sc.CompletedPeriods
	if due < 0 {
		due = 0
	}
	if due > remaining {
		due = remaining
	}
	sc.DuePeriods = due
}

// CreateScheduleInput configures a deterministic straight-line or recurring schedule.
type CreateScheduleInput struct {
	Name              string          `json:"name"`
	ScheduleKind      string          `json:"schedule_kind"` // prepaid | rev_rec | depreciation | recurring
	DebitAccountCode  string          `json:"debit_account_code"`
	CreditAccountCode string          `json:"credit_account_code"`
	Currency          domain.Currency `json:"currency,omitempty"`
	TotalAmount       string          `json:"total_amount"` // For recurring, amount per period; for amortizing, full total across all periods.
	TotalPeriods      int             `json:"total_periods"`
	StartDate         string          `json:"start_date"`
	Memo              string          `json:"memo,omitempty"`
}

// ScheduleRun records one executed period posting for a schedule (idempotent on schedule_id + period_key).
type ScheduleRun struct {
	ID             string              `json:"id"`
	ScheduleID     string              `json:"schedule_id"`
	PeriodIndex    int                 `json:"period_index"`
	PeriodKey      string              `json:"period_key"`
	RunDate        string              `json:"run_date"`
	Amount         domain.MoneyDisplay `json:"amount"`
	JournalEntryID string              `json:"journal_entry_id"`
	CreatedAt      string              `json:"created_at"`
}

// FXRevaluationInput revalues a foreign-currency balance-sheet account at period-end spot rate
// and automatically posts an auto-reversing entry on the first day of the next period.
type FXRevaluationInput struct {
	AccountCode     string `json:"account_code"`
	AsOfDate        string `json:"as_of_date"`
	ClosingFXRate   string `json:"closing_fx_rate"`
	GainLossAccount string `json:"gain_loss_account,omitempty"` // default 7110 Unrealized FX Gain/Loss
	AutoReverse     *bool  `json:"auto_reverse,omitempty"`      // default true
}

// FXRevaluation records a period-end unrealized FX revaluation and its linked auto-reversal.
type FXRevaluation struct {
	ID                 string              `json:"id"`
	EntitySlug         string              `json:"entity_slug"`
	AccountCode        string              `json:"account_code"`
	Currency           domain.Currency     `json:"currency"`
	AsOfDate           string              `json:"as_of_date"`
	ReversalDate       string              `json:"reversal_date"`
	ClosingFXRate      string              `json:"closing_fx_rate"`
	NativeBalance      domain.MoneyDisplay `json:"native_balance"`
	CarryingFunctional domain.MoneyDisplay `json:"carrying_functional"`
	RevaluedFunctional domain.MoneyDisplay `json:"revalued_functional"`
	UnrealizedDelta    domain.MoneyDisplay `json:"unrealized_delta"`
	RevalEntryID       *string             `json:"reval_entry_id,omitempty"`
	ReversalEntryID    *string             `json:"reversal_entry_id,omitempty"`
	CreatedAt          string              `json:"created_at"`
}

// CreateSchedule creates a prepaid, rev-rec, depreciation, or recurring schedule.
func (s *Service) CreateSchedule(ctx context.Context, actor auth.Actor, entitySlug string, in CreateScheduleInput) (Schedule, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return Schedule{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Schedule{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(in.ScheduleKind))
	switch kind {
	case "prepaid", "rev_rec", "depreciation", "recurring":
	default:
		return Schedule{}, errfmt.New(errfmt.ExitUsage, "invalid_schedule_kind", fmt.Sprintf("invalid schedule_kind %q", kind), "", nil)
	}
	if strings.TrimSpace(in.Name) == "" || in.TotalPeriods < 1 {
		return Schedule{}, errfmt.New(errfmt.ExitUsage, "invalid_schedule", "name and total_periods >= 1 are required", "", nil)
	}
	if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.DebitAccountCode)); err != nil {
		return Schedule{}, err
	}
	if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.CreditAccountCode)); err != nil {
		return Schedule{}, err
	}
	startDate, err := domain.ParseDate(in.StartDate)
	if err != nil {
		return Schedule{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	ccy := in.Currency
	if ccy == "" {
		ccy = ent.FunctionalCurrency
	}
	ccy, err = domain.ParseCurrency(string(ccy))
	if err != nil {
		return Schedule{}, errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
	}
	totM, err := domain.ParseMoney(in.TotalAmount, ccy)
	if err != nil || totM.AmountMinor <= 0 {
		return Schedule{}, errfmt.New(errfmt.ExitUsage, "invalid_amount", "total_amount must be positive", "", err)
	}

	totDisp, _ := totM.Display()
	sched := Schedule{
		ID:                domain.NewID().String(),
		EntityID:          ent.ID,
		EntitySlug:        ent.Slug,
		Name:              strings.TrimSpace(in.Name),
		ScheduleKind:      kind,
		DebitAccountCode:  strings.TrimSpace(in.DebitAccountCode),
		CreditAccountCode: strings.TrimSpace(in.CreditAccountCode),
		TotalAmount:       totDisp,
		TotalPeriods:      in.TotalPeriods,
		StartDate:         startDate.String(),
		Status:            "active",
		Memo:              strings.TrimSpace(in.Memo),
		CreatedBy:         actor.ID,
		CreatedAt:         time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO schedules
			(id, entity_id, name, schedule_kind, debit_account_code, credit_account_code, currency, total_amount_minor, total_periods, start_date, status, memo, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			sched.ID, ent.ID, sched.Name, sched.ScheduleKind, sched.DebitAccountCode, sched.CreditAccountCode,
			string(ccy), totM.AmountMinor, sched.TotalPeriods, sched.StartDate, sched.Memo, sched.CreatedBy, sched.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert schedule: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "schedule.create", "schedule", sched.ID, nil, sched)
		return err
	})
	if err != nil {
		return Schedule{}, err
	}
	populateScheduleMetrics(&sched, domain.TodayUTC())
	return sched, nil
}

// ListSchedules returns all schedules for an entity along with completed period counts.
func (s *Service) ListSchedules(ctx context.Context, actor auth.Actor, entitySlug string) ([]Schedule, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	q := s.db.Rebind(`SELECT s.id, s.entity_id, s.name, s.schedule_kind, s.debit_account_code, s.credit_account_code,
		s.currency, s.total_amount_minor, s.total_periods,
		(SELECT COUNT(*) FROM schedule_runs sr WHERE sr.schedule_id = s.id) AS done_cnt,
		s.start_date, s.status, s.memo, s.created_by, s.created_at
		FROM schedules s WHERE s.entity_id = ? ORDER BY s.created_at DESC`)
	rows, err := s.db.SQL.QueryContext(ctx, q, ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list schedules: %w", err)
	}
	defer func() { _ = rows.Close() }()

	today := domain.TodayUTC()
	out := make([]Schedule, 0)
	for rows.Next() {
		sc, err := scanSchedule(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		populateScheduleMetrics(&sc, today)
		out = append(out, sc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedules: %w", err)
	}
	return out, nil
}

// RunSchedulePeriod posts one deterministic period entry for scheduleID (idempotent on periodKey).
// For amortizing schedules (prepaid, rev_rec, depreciation), integer division allocates the exact
// penny remainder to the final period so SUM(all runs) == total_amount_minor with zero rounding drift!
func (s *Service) RunSchedulePeriod(ctx context.Context, actor auth.Actor, entitySlug, scheduleID, periodKey, runDate string) (ScheduleRun, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return ScheduleRun{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return ScheduleRun{}, err
	}
	sc, err := s.getScheduleByID(ctx, ent, scheduleID)
	if err != nil {
		return ScheduleRun{}, err
	}
	if strings.TrimSpace(periodKey) == "" {
		return ScheduleRun{}, errfmt.New(errfmt.ExitUsage, "invalid_period_key", "period_key is required (e.g. 2026-01)", "", nil)
	}
	if _, err := domain.ParseDate(runDate); err != nil {
		return ScheduleRun{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}

	// Idempotent replay check: if (schedule_id, period_key) already ran, return existing run!
	var existing ScheduleRun
	var exAmt int64
	exQ := s.db.Rebind(`SELECT id, schedule_id, period_index, period_key, run_date, amount_minor, journal_entry_id, created_at
		FROM schedule_runs WHERE schedule_id = ? AND period_key = ?`)
	if err := s.db.SQL.QueryRowContext(ctx, exQ, sc.ID, periodKey).Scan(
		&existing.ID, &existing.ScheduleID, &existing.PeriodIndex, &existing.PeriodKey, &existing.RunDate, &exAmt, &existing.JournalEntryID, &existing.CreatedAt,
	); err == nil {
		existing.Amount, _ = domain.Money{AmountMinor: exAmt, Currency: sc.TotalAmount.Currency}.Display()
		return existing, nil
	}

	if sc.CompletedPeriods >= sc.TotalPeriods {
		return ScheduleRun{}, errfmt.New(errfmt.ExitInvariantViolation, "schedule_completed", fmt.Sprintf("schedule %q has already completed all %d periods", sc.Name, sc.TotalPeriods), "", nil)
	}

	periodIdx := sc.CompletedPeriods + 1
	amtMinor := schedulePeriodAmountMinor(sc, periodIdx)

	jeKind := domain.EntryKindStandard
	switch sc.ScheduleKind {
	case "rev_rec":
		jeKind = domain.EntryKindRevRec
	case "depreciation":
		jeKind = domain.EntryKindDepreciation
	}

	postIn := PostEntryInput{
		EntryDate:      runDate,
		EntryKind:      jeKind,
		Description:    fmt.Sprintf("%s — period %d/%d (%s)", sc.Name, periodIdx, sc.TotalPeriods, periodKey),
		Reference:      fmt.Sprintf("SCHED-%s-%s", sc.ID[:8], periodKey),
		Memo:           sc.Memo,
		IdempotencyKey: fmt.Sprintf("schedule:%s:%s", sc.ID, periodKey),
		Lines: []JournalLineInput{
			{AccountCode: sc.DebitAccountCode, Direction: domain.DirectionDebit, Currency: sc.TotalAmount.Currency, AmountMinor: &amtMinor},
			{AccountCode: sc.CreditAccountCode, Direction: domain.DirectionCredit, Currency: sc.TotalAmount.Currency, AmountMinor: &amtMinor},
		},
	}

	var run ScheduleRun
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		je, postErr := s.postEntryTx(ctx, tx, actor, ent, postIn, hashJSON(postIn), nil)
		if postErr != nil {
			return postErr
		}
		now := time.Now().UTC().Format(time.RFC3339)
		amtDisp, _ := domain.Money{AmountMinor: amtMinor, Currency: sc.TotalAmount.Currency}.Display()
		run = ScheduleRun{
			ID:             domain.NewID().String(),
			ScheduleID:     sc.ID,
			PeriodIndex:    periodIdx,
			PeriodKey:      periodKey,
			RunDate:        runDate,
			Amount:         amtDisp,
			JournalEntryID: je.ID,
			CreatedAt:      now,
		}
		ins := s.db.Rebind(`INSERT INTO schedule_runs (id, entity_id, schedule_id, period_index, period_key, run_date, amount_minor, journal_entry_id, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, ins, run.ID, ent.ID, sc.ID, periodIdx, periodKey, runDate, amtMinor, je.ID, now); err != nil {
			return mapDBErr(fmt.Errorf("insert schedule run: %w", err))
		}
		if periodIdx == sc.TotalPeriods {
			if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE schedules SET status = 'completed' WHERE id = ?`), sc.ID); err != nil {
				return fmt.Errorf("mark schedule completed: %w", err)
			}
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "schedule.run", "schedule", sc.ID, nil, run)
		return err
	})
	if err != nil {
		return ScheduleRun{}, err
	}
	return run, nil
}

// RunFXRevaluation revalues a foreign-currency balance-sheet account at period-end closing spot rate,
// posting unrealized FX gain/loss to 7110 and automatically posting an auto-reversing entry on asOfDate + 1 day.
func (s *Service) RunFXRevaluation(ctx context.Context, actor auth.Actor, entitySlug string, in FXRevaluationInput) (FXRevaluation, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return FXRevaluation{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return FXRevaluation{}, err
	}
	acct, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.AccountCode))
	if err != nil {
		return FXRevaluation{}, err
	}
	if acct.Currency == ent.FunctionalCurrency {
		return FXRevaluation{}, errfmt.New(errfmt.ExitUsage, "same_currency", fmt.Sprintf("account %s is already in entity functional currency %s", acct.Code, ent.FunctionalCurrency), "", nil)
	}
	asOf, err := domain.ParseDate(in.AsOfDate)
	if err != nil {
		return FXRevaluation{}, errfmt.New(errfmt.ExitUsage, "invalid_date", err.Error(), "", err)
	}
	closingFX, err := domain.ParseFXRate(acct.Currency, ent.FunctionalCurrency, in.ClosingFXRate, asOf, "period_close")
	if err != nil {
		return FXRevaluation{}, errfmt.New(errfmt.ExitUsage, "invalid_fx_rate", err.Error(), "", err)
	}
	glAcct := strings.TrimSpace(in.GainLossAccount)
	if glAcct == "" {
		glAcct = "7110"
	}
	autoRev := true
	if in.AutoReverse != nil {
		autoRev = *in.AutoReverse
	}

	// Compute native & carrying functional balance in the account's normal direction through asOfDate.
	q := s.db.Rebind(`SELECT
		COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.amount_minor ELSE -jl.amount_minor END), 0),
		COALESCE(SUM(CASE WHEN jl.direction = 'debit' THEN jl.functional_amount_minor ELSE -jl.functional_amount_minor END), 0)
		FROM journal_lines jl
		JOIN journal_entries je ON je.id = jl.journal_entry_id
		WHERE jl.entity_id = ? AND jl.account_id = ? AND je.status = 'posted' AND je.entry_date <= ? AND jl.currency = ?`)
	var drMinusCrNat, drMinusCrFunc int64
	if err := s.db.SQL.QueryRowContext(ctx, q, ent.ID, acct.ID, asOf.String(), string(acct.Currency)).Scan(&drMinusCrNat, &drMinusCrFunc); err != nil {
		return FXRevaluation{}, fmt.Errorf("compute fx carrying balance: %w", err)
	}

	// Convert native balance at closing FX rate.
	absNat := drMinusCrNat
	if absNat < 0 {
		absNat = -absNat
	}
	revalAbs, err := closingFX.Convert(domain.Money{AmountMinor: absNat, Currency: acct.Currency})
	if err != nil {
		return FXRevaluation{}, errfmt.New(errfmt.ExitInvariantViolation, "fx_convert_failed", err.Error(), "", err)
	}
	revalDrMinusCr := revalAbs.AmountMinor
	if drMinusCrNat < 0 {
		revalDrMinusCr = -revalDrMinusCr
	}

	// Positive delta means account's debit carrying value increased (DR Account / CR 7110 Unrealized FX Gain).
	delta := revalDrMinusCr - drMinusCrFunc
	revDate := asOf.AddDays(1)
	now := time.Now().UTC().Format(time.RFC3339)

	natDisp, _ := domain.Money{AmountMinor: drMinusCrNat, Currency: acct.Currency}.Display()
	carDisp, _ := domain.Money{AmountMinor: drMinusCrFunc, Currency: ent.FunctionalCurrency}.Display()
	revDisp, _ := domain.Money{AmountMinor: revalDrMinusCr, Currency: ent.FunctionalCurrency}.Display()
	delDisp, _ := domain.Money{AmountMinor: delta, Currency: ent.FunctionalCurrency}.Display()

	res := FXRevaluation{
		ID:                 domain.NewID().String(),
		EntitySlug:         ent.Slug,
		AccountCode:        acct.Code,
		Currency:           acct.Currency,
		AsOfDate:           asOf.String(),
		ReversalDate:       revDate.String(),
		ClosingFXRate:      closingFX.FormatDecimal(),
		NativeBalance:      natDisp,
		CarryingFunctional: carDisp,
		RevaluedFunctional: revDisp,
		UnrealizedDelta:    delDisp,
		CreatedAt:          now,
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if delta != 0 {
			absDelta := delta
			acctDir := domain.DirectionDebit
			glDir := domain.DirectionCredit
			if delta < 0 {
				absDelta = -delta
				acctDir = domain.DirectionCredit
				glDir = domain.DirectionDebit
			}
			revalIn := PostEntryInput{
				EntryDate:      asOf.String(),
				EntryKind:      domain.EntryKindFXRevaluation,
				Description:    fmt.Sprintf("Unrealized FX Revaluation %s (%s @ %s)", acct.Code, acct.Currency, closingFX.FormatDecimal()),
				IdempotencyKey: fmt.Sprintf("fx-reval:%s:%s", acct.Code, asOf),
				Lines: []JournalLineInput{
					{AccountCode: acct.Code, Direction: acctDir, Currency: ent.FunctionalCurrency, AmountMinor: &absDelta},
					{AccountCode: glAcct, Direction: glDir, Currency: ent.FunctionalCurrency, AmountMinor: &absDelta},
				},
			}
			revalJE, pErr := s.postEntryTx(ctx, tx, actor, ent, revalIn, hashJSON(revalIn), nil)
			if pErr != nil {
				return pErr
			}
			res.RevalEntryID = &revalJE.ID

			if autoRev {
				revRef := revalJE.ID
				revIn := PostEntryInput{
					EntryDate:       revDate.String(),
					EntryKind:       domain.EntryKindReversal,
					Description:     fmt.Sprintf("Auto-Reversal of Unrealized FX Revaluation %s (%s)", acct.Code, asOf),
					ReversesEntryID: &revRef,
					IdempotencyKey:  fmt.Sprintf("fx-reval-rev:%s:%s", acct.Code, revDate),
					Lines: []JournalLineInput{
						{AccountCode: acct.Code, Direction: glDir, Currency: ent.FunctionalCurrency, AmountMinor: &absDelta},
						{AccountCode: glAcct, Direction: acctDir, Currency: ent.FunctionalCurrency, AmountMinor: &absDelta},
					},
				}
				revJE, rErr := s.postEntryTx(ctx, tx, actor, ent, revIn, hashJSON(revIn), nil)
				if rErr != nil {
					return rErr
				}
				res.ReversalEntryID = &revJE.ID
			}
		}

		ins := s.db.Rebind(`INSERT INTO fx_revaluations
			(id, entity_id, account_code, currency, as_of_date, reversal_date, closing_fx_rate_nanos, native_balance_minor, carrying_functional_minor, revalued_functional_minor, unrealized_delta_minor, reval_entry_id, reversal_entry_id, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, ins,
			res.ID, ent.ID, acct.Code, string(acct.Currency), asOf.String(), revDate.String(),
			closingFX.RateNanos, drMinusCrNat, drMinusCrFunc, revalDrMinusCr, delta,
			res.RevalEntryID, res.ReversalEntryID, actor.ID, now,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert fx revaluation: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "fx.revalue", "fx_revaluation", res.ID, nil, res)
		return err
	})
	if err != nil {
		return FXRevaluation{}, err
	}
	return res, nil
}

func (s *Service) getScheduleByID(ctx context.Context, ent Entity, id string) (Schedule, error) {
	q := s.db.Rebind(`SELECT s.id, s.entity_id, s.name, s.schedule_kind, s.debit_account_code, s.credit_account_code,
		s.currency, s.total_amount_minor, s.total_periods,
		(SELECT COUNT(*) FROM schedule_runs sr WHERE sr.schedule_id = s.id) AS done_cnt,
		s.start_date, s.status, s.memo, s.created_by, s.created_at
		FROM schedules s WHERE s.entity_id = ? AND s.id = ?`)
	sc, err := scanSchedule(s.db.SQL.QueryRowContext(ctx, q, ent.ID, id), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, errfmt.New(errfmt.ExitNotFound, "schedule_not_found", fmt.Sprintf("schedule %q not found", id), "", err)
	}
	if err != nil {
		return Schedule{}, fmt.Errorf("lookup schedule: %w", err)
	}
	return sc, nil
}

func scanSchedule(sc scanner, entitySlug string) (Schedule, error) {
	var (
		s      Schedule
		ccyStr string
		totAmt int64
	)
	if err := sc.Scan(
		&s.ID, &s.EntityID, &s.Name, &s.ScheduleKind, &s.DebitAccountCode, &s.CreditAccountCode,
		&ccyStr, &totAmt, &s.TotalPeriods, &s.CompletedPeriods, &s.StartDate, &s.Status, &s.Memo, &s.CreatedBy, &s.CreatedAt,
	); err != nil {
		return Schedule{}, err
	}
	s.EntitySlug = entitySlug
	s.TotalAmount, _ = domain.Money{AmountMinor: totAmt, Currency: domain.Currency(ccyStr)}.Display()
	return s, nil
}
