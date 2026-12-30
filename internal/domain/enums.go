package domain

import (
	"errors"
	"fmt"
)

// ErrInvalidEnum indicates an unknown canonical domain enum value.
var ErrInvalidEnum = errors.New("invalid enum value")

// EntityKind distinguishes real legal operating entities from consolidation elimination books.
type EntityKind string

const (
	EntityKindOperating   EntityKind = "operating"
	EntityKindElimination EntityKind = "elimination"
)

// Valid reports whether k is a valid EntityKind.
func (k EntityKind) Valid() bool {
	return k == EntityKindOperating || k == EntityKindElimination
}

// EntityType classifies the legal/tax structure of an operating entity.
type EntityType string

const (
	EntityTypeSMLLC       EntityType = "smllc"
	EntityTypePartnership EntityType = "partnership"
	EntityTypeSCorp       EntityType = "scorp"
	EntityTypeCCorp       EntityType = "ccorp"
	EntityTypeNonprofit   EntityType = "nonprofit"
	EntityTypeIndividual  EntityType = "individual"
)

// Valid reports whether t is a valid EntityType.
func (t EntityType) Valid() bool {
	switch t {
	case EntityTypeSMLLC, EntityTypePartnership, EntityTypeSCorp, EntityTypeCCorp, EntityTypeNonprofit, EntityTypeIndividual:
		return true
	default:
		return false
	}
}

// TaxForm identifies the primary US federal return schedule for tax-line mapping.
type TaxForm string

const (
	TaxFormScheduleC      TaxForm = "schedule_c"
	TaxForm1065           TaxForm = "1065"
	TaxForm1120S          TaxForm = "1120s"
	TaxForm1120           TaxForm = "1120"
	TaxFormDisregardedSub TaxForm = "disregarded_sub"
	TaxFormNone           TaxForm = "none"
)

// Valid reports whether f is a valid TaxForm.
func (f TaxForm) Valid() bool {
	switch f {
	case TaxFormScheduleC, TaxForm1065, TaxForm1120S, TaxForm1120, TaxFormDisregardedSub, TaxFormNone:
		return true
	default:
		return false
	}
}

// ConsolidationMethod defines ASC 810 parent-subsidiary rollup rules.
type ConsolidationMethod string

const (
	ConsolidationFull   ConsolidationMethod = "full"
	ConsolidationEquity ConsolidationMethod = "equity"
	ConsolidationNone   ConsolidationMethod = "none"
)

// Valid reports whether m is a valid ConsolidationMethod.
func (m ConsolidationMethod) Valid() bool {
	return m == ConsolidationFull || m == ConsolidationEquity || m == ConsolidationNone
}

// AccountingBasis selects Cash vs. Accrual reporting basis.
type AccountingBasis string

const (
	BasisCash    AccountingBasis = "cash"
	BasisAccrual AccountingBasis = "accrual"
)

// Valid reports whether b is a valid AccountingBasis.
func (b AccountingBasis) Valid() bool {
	return b == BasisCash || b == BasisAccrual
}

// AccountType is one of the 5 fundamental double-entry account classes.
type AccountType string

const (
	AccountAsset     AccountType = "asset"
	AccountLiability AccountType = "liability"
	AccountEquity    AccountType = "equity"
	AccountRevenue   AccountType = "revenue"
	AccountExpense   AccountType = "expense"
)

// Valid reports whether t is a valid AccountType.
func (t AccountType) Valid() bool {
	switch t {
	case AccountAsset, AccountLiability, AccountEquity, AccountRevenue, AccountExpense:
		return true
	default:
		return false
	}
}

// NormalBalance returns whether increases to this account type are debits or credits.
func (t AccountType) NormalBalance() Direction {
	switch t {
	case AccountAsset, AccountExpense:
		return DirectionDebit
	default:
		return DirectionCredit
	}
}

// Direction is debit or credit on a journal line.
type Direction string

const (
	DirectionDebit  Direction = "debit"
	DirectionCredit Direction = "credit"
)

// Valid reports whether d is debit or credit.
func (d Direction) Valid() bool {
	return d == DirectionDebit || d == DirectionCredit
}

// EntryStatus tracks the lifecycle of a journal entry. Once Posted, financial fields are immutable.
type EntryStatus string

const (
	EntryStatusDraft    EntryStatus = "draft"
	EntryStatusProposed EntryStatus = "proposed"
	EntryStatusPosted   EntryStatus = "posted"
)

// Valid reports whether s is a valid EntryStatus.
func (s EntryStatus) Valid() bool {
	return s == EntryStatusDraft || s == EntryStatusProposed || s == EntryStatusPosted
}

// EntryKind classifies the accounting origin of a journal entry.
type EntryKind string

const (
	EntryKindStandard      EntryKind = "standard"
	EntryKindInvoice       EntryKind = "invoice"
	EntryKindBill          EntryKind = "bill"
	EntryKindPayment       EntryKind = "payment"
	EntryKindCreditNote    EntryKind = "credit_note"
	EntryKindReimbursement EntryKind = "reimbursement"
	EntryKindPayroll       EntryKind = "payroll"
	EntryKindFXRevaluation EntryKind = "fx_revaluation"
	EntryKindDepreciation  EntryKind = "depreciation"
	EntryKindRevRec        EntryKind = "rev_rec"
	EntryKindClosing       EntryKind = "closing"
	EntryKindAdjusting     EntryKind = "adjusting"
	EntryKindReversal      EntryKind = "reversal"
	EntryKindElimination   EntryKind = "elimination"
)

// PeriodLockMode controls whether CPA adjusting entries may enter a closed period.
type PeriodLockMode string

const (
	PeriodLockSoftClose PeriodLockMode = "soft_close"
	PeriodLockHardClose PeriodLockMode = "hard_close"
)

// Valid reports whether m is a valid PeriodLockMode.
func (m PeriodLockMode) Valid() bool {
	return m == PeriodLockSoftClose || m == PeriodLockHardClose
}

// Role defines RBAC authority across CLI, REST, and MCP.
type Role string

const (
	RoleOwner         Role = "owner"
	RoleAccountant    Role = "accountant"
	RoleBookkeeper    Role = "bookkeeper"
	RoleAgentProposer Role = "agent_proposer"
	RoleReadOnly      Role = "read_only"
)

// Valid reports whether r is a recognized Role.
func (r Role) Valid() bool {
	switch r {
	case RoleOwner, RoleAccountant, RoleBookkeeper, RoleAgentProposer, RoleReadOnly:
		return true
	default:
		return false
	}
}

// ParseAccountType validates an AccountType string.
func ParseAccountType(raw string) (AccountType, error) {
	t := AccountType(raw)
	if !t.Valid() {
		return "", fmt.Errorf("%w: account_type %q", ErrInvalidEnum, raw)
	}
	return t, nil
}
