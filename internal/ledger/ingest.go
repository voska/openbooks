package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Source represents a bank, card, processor, payroll, or accounting data connection.
// Encrypted credentials are never exposed in API/CLI JSON responses.
type Source struct {
	ID                string  `json:"id"`
	EntityID          string  `json:"entity_id"`
	EntitySlug        string  `json:"entity_slug,omitempty"`
	Name              string  `json:"name"`
	Adapter           string  `json:"adapter"`
	LedgerAccountID   *string `json:"ledger_account_id,omitempty"`
	LedgerAccountCode *string `json:"ledger_account_code,omitempty"`
	ExternalAccountID *string `json:"external_account_id,omitempty"`
	InstitutionName   *string `json:"institution_name,omitempty"`
	AccountMask       *string `json:"account_mask,omitempty"`
	ConfigJSON        string  `json:"config_json"`
	SyncCursor        *string `json:"sync_cursor,omitempty"`
	Status            string  `json:"status"`
	LastSyncedAt      *string `json:"last_synced_at,omitempty"`
	CreatedAt         string  `json:"created_at"`
}

// CreateSourceInput configures a new bank/fintech/payroll source connection.
type CreateSourceInput struct {
	Name              string `json:"name"`
	Adapter           string `json:"adapter"` // mercury, stripe, plaid, simplefin, ofxcsv, rippling, gusto, qbo, brex, airwallex, manual
	LedgerAccountCode string `json:"ledger_account_code,omitempty"`
	ExternalAccountID string `json:"external_account_id,omitempty"`
	InstitutionName   string `json:"institution_name,omitempty"`
	AccountMask       string `json:"account_mask,omitempty"`
	CredentialsJSON   string `json:"credentials_json,omitempty"` // Encrypted via AES-256-GCM at rest; never logged or returned.
	ConfigJSON        string `json:"config_json,omitempty"`
}

// IngestRecord is the adapter-agnostic normalized transaction pushed into Layer 1 (raw_events)
// and Layer 2 (staged_transactions).
type IngestRecord struct {
	ExternalID        string          `json:"external_id"`
	PendingExternalID string          `json:"pending_external_id,omitempty"`
	EventType         string          `json:"event_type,omitempty"`
	IsPending         bool            `json:"is_pending,omitempty"`
	TransactionDate   string          `json:"transaction_date"`
	AuthorizedDate    string          `json:"authorized_date,omitempty"`
	AmountMinor       int64           `json:"amount_minor"` // Signed: >0 inflow/debit to ledger account, <0 outflow/credit
	Currency          domain.Currency `json:"currency"`
	FeeMinor          int64           `json:"fee_minor,omitempty"` // Positive processor fee (e.g., Stripe fee)
	CounterpartyName  string          `json:"counterparty_name"`
	Memo              string          `json:"memo"`
	RawPayloadJSON    string          `json:"raw_payload_json"`
}

// SyncSummary summarizes the result of ingesting a batch of raw provider events.
type SyncSummary struct {
	SourceID        string `json:"source_id"`
	RawEventsStored int    `json:"raw_events_stored"`
	StagedNew       int    `json:"staged_new"`
	PendingSettled  int    `json:"pending_settled"`
	DuplicatesSkip  int    `json:"duplicates_skipped"`
	FuzzyDuplicates int    `json:"fuzzy_duplicates_flagged"`
	RulesMatched    int    `json:"rules_matched"`
	NextCursor      string `json:"next_cursor,omitempty"`
}

// StagedTransaction represents one Layer-2 review queue item awaiting categorization, matching, or settlement.
type StagedTransaction struct {
	ID                   string              `json:"id"`
	EntityID             string              `json:"entity_id"`
	EntitySlug           string              `json:"entity_slug,omitempty"`
	SourceID             string              `json:"source_id"`
	RawEventID           string              `json:"raw_event_id"`
	ExternalID           string              `json:"external_id"`
	PendingExternalID    *string             `json:"pending_external_id,omitempty"`
	Status               string              `json:"status"`
	TransactionDate      string              `json:"transaction_date"`
	AuthorizedDate       *string             `json:"authorized_date,omitempty"`
	Amount               domain.MoneyDisplay `json:"amount"`
	FeeMinor             int64               `json:"fee_minor,omitempty"`
	CounterpartyName     string              `json:"counterparty_name"`
	Memo                 string              `json:"memo"`
	SuggestedAccountCode *string             `json:"suggested_account_code,omitempty"`
	SuggestedRuleID      *string             `json:"suggested_rule_id,omitempty"`
	MatchedEntryID       *string             `json:"matched_entry_id,omitempty"`
	ProposalID           *string             `json:"proposal_id,omitempty"`
	FuzzyDuplicateOf     *string             `json:"fuzzy_duplicate_of,omitempty"`
	CreatedAt            string              `json:"created_at"`
	UpdatedAt            string              `json:"updated_at"`
}

// CategorizationRule defines a deterministic priority-ordered matching rule.
type CategorizationRule struct {
	ID                string            `json:"id"`
	EntityID          string            `json:"entity_id"`
	Name              string            `json:"name"`
	Priority          int               `json:"priority"`
	MatchCounterparty string            `json:"match_counterparty,omitempty"`
	MatchMemo         string            `json:"match_memo,omitempty"`
	Direction         string            `json:"direction"` // any | inflow | outflow
	MinAmountMinor    *int64            `json:"min_amount_minor,omitempty"`
	MaxAmountMinor    *int64            `json:"max_amount_minor,omitempty"`
	TargetAccountCode string            `json:"target_account_code"`
	FeeAccountCode    *string           `json:"fee_account_code,omitempty"`
	Dimensions        map[string]string `json:"dimensions,omitempty"`
	AutoPost          bool              `json:"auto_post"`
	IsActive          bool              `json:"is_active"`
	CreatedAt         string            `json:"created_at"`
}

// CreateRuleInput configures a new deterministic categorization rule.
type CreateRuleInput struct {
	Name              string            `json:"name"`
	Priority          int               `json:"priority,omitempty"`
	MatchCounterparty string            `json:"match_counterparty,omitempty"`
	MatchMemo         string            `json:"match_memo,omitempty"`
	Direction         string            `json:"direction,omitempty"`
	MinAmountMinor    *int64            `json:"min_amount_minor,omitempty"`
	MaxAmountMinor    *int64            `json:"max_amount_minor,omitempty"`
	TargetAccountCode string            `json:"target_account_code"`
	FeeAccountCode    *string           `json:"fee_account_code,omitempty"`
	Dimensions        map[string]string `json:"dimensions,omitempty"`
	AutoPost          bool              `json:"auto_post,omitempty"`
}

// CreateSource registers a bank/fintech/payroll source, encrypting any credentials with AES-256-GCM
// and guarding against duplicate institution+mask connections (protecting Plaid Trial 10-item slots).
func (s *Service) CreateSource(ctx context.Context, actor auth.Actor, entitySlug string, in CreateSourceInput) (Source, error) {
	if err := actor.Authorize(auth.PermSourceManage, entitySlug); err != nil {
		return Source{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Source{}, err
	}
	name := strings.TrimSpace(in.Name)
	adapter := strings.ToLower(strings.TrimSpace(in.Adapter))
	if name == "" || adapter == "" {
		return Source{}, errfmt.New(errfmt.ExitUsage, "invalid_source", "source name and adapter are required", "", nil)
	}

	var acctID, acctCode *string
	if strings.TrimSpace(in.LedgerAccountCode) != "" {
		acct, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.LedgerAccountCode))
		if err != nil {
			return Source{}, err
		}
		acctID = &acct.ID
		acctCode = &acct.Code
	}

	inst := strings.TrimSpace(in.InstitutionName)
	mask := strings.TrimSpace(in.AccountMask)
	if inst != "" && mask != "" {
		var dupCount int
		dq := s.db.Rebind(`SELECT COUNT(*) FROM sources WHERE entity_id = ? AND adapter = ? AND institution_name = ? AND account_mask = ?`)
		if err := s.db.SQL.QueryRowContext(ctx, dq, ent.ID, adapter, inst, mask).Scan(&dupCount); err == nil && dupCount > 0 {
			return Source{}, errfmt.New(
				errfmt.ExitInvariantViolation,
				"duplicate_source_account",
				fmt.Sprintf("source already connected for %s (mask %s) on adapter %s", inst, mask, adapter),
				"Reuse the existing source to avoid duplicate bank connections or burning Plaid slots.",
				nil,
			)
		}
	}

	srcID := domain.NewID().String()
	var credCipher *string
	if strings.TrimSpace(in.CredentialsJSON) != "" {
		if s.cipher == nil {
			return Source{}, errfmt.New(
				errfmt.ExitConfig,
				"missing_master_key",
				"encryption key is required to save bank/API credentials at rest",
				s.DecryptHint(ctx),
				nil,
			)
		}
		enc, err := s.cipher.Encrypt(in.CredentialsJSON, "source:"+ent.ID+":"+srcID)
		if err != nil {
			return Source{}, fmt.Errorf("encrypt source credentials: %w", err)
		}
		credCipher = &enc
		_ = s.RecordKeyFingerprintIfUnset(ctx, s.cipher.Fingerprint())
	}

	cfgJSON := strings.TrimSpace(in.ConfigJSON)
	if cfgJSON == "" {
		cfgJSON = "{}"
	}
	now := time.Now().UTC().Format(time.RFC3339)

	src := Source{
		ID:                srcID,
		EntityID:          ent.ID,
		EntitySlug:        ent.Slug,
		Name:              name,
		Adapter:           adapter,
		LedgerAccountID:   acctID,
		LedgerAccountCode: acctCode,
		ExternalAccountID: optStrPtr(in.ExternalAccountID),
		InstitutionName:   optStrPtr(inst),
		AccountMask:       optStrPtr(mask),
		ConfigJSON:        cfgJSON,
		Status:            "active",
		CreatedAt:         now,
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO sources
			(id, entity_id, name, adapter, ledger_account_id, external_account_id, institution_name, account_mask, credentials_ciphertext, config_json, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?)`)
		if _, err := tx.ExecContext(ctx, q,
			src.ID, ent.ID, src.Name, src.Adapter, src.LedgerAccountID, src.ExternalAccountID,
			src.InstitutionName, src.AccountMask, credCipher, src.ConfigJSON, src.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert source: %w", err))
		}
		// Audit event explicitly omits encrypted credentials.
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "source.create", "source", src.ID, nil, src)
		return err
	})
	if err != nil {
		return Source{}, err
	}
	return src, nil
}

// ListSources returns all configured sources for an entity (never exposing credentials).
func (s *Service) ListSources(ctx context.Context, actor auth.Actor, entitySlug string) ([]Source, error) {
	if err := actor.Authorize(auth.PermAccountRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	q := s.db.Rebind(`SELECT s.id, s.entity_id, s.name, s.adapter, s.ledger_account_id, a.code, s.external_account_id,
		s.institution_name, s.account_mask, s.config_json, s.sync_cursor, s.status, s.last_synced_at, s.created_at
		FROM sources s
		LEFT JOIN accounts a ON a.id = s.ledger_account_id
		WHERE s.entity_id = ?
		ORDER BY s.name`)
	rows, err := s.db.SQL.QueryContext(ctx, q, ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list sources: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Source, 0)
	for rows.Next() {
		src, err := scanSource(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sources: %w", err)
	}
	return out, nil
}

// LoadSourceCredentials decrypts credentials for an adapter runner (never exposed via REST/MCP).
func (s *Service) LoadSourceCredentials(ctx context.Context, actor auth.Actor, entitySlug, sourceID string) (Source, []byte, error) {
	if err := actor.Authorize(auth.PermSourceSync, entitySlug); err != nil {
		return Source{}, nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Source{}, nil, err
	}
	src, cipherStr, err := s.getSourceWithCipher(ctx, ent, sourceID)
	if err != nil {
		return Source{}, nil, err
	}
	if cipherStr == "" {
		return src, nil, nil
	}
	if s.cipher == nil {
		return Source{}, nil, errfmt.New(errfmt.ExitConfig, "missing_master_key", "encryption key is required to decrypt source credentials", s.DecryptHint(ctx), nil)
	}
	plain, err := s.cipher.Decrypt(cipherStr, "source:"+ent.ID+":"+src.ID)
	if err != nil {
		return Source{}, nil, errfmt.New(errfmt.ExitConfig, "decrypt_failed", "failed to decrypt source credentials", s.DecryptHint(ctx), err)
	}
	return src, []byte(plain), nil
}

// IngestBatch executes the 3-layer ingestion pipeline (Layer 1 raw_events -> Layer 2 staged_transactions)
// with exact dedupe, pending->posted settlement upgrade, fuzzy duplicate detection, and deterministic rule matching.
func (s *Service) IngestBatch(ctx context.Context, actor auth.Actor, entitySlug, sourceID string, records []IngestRecord, nextCursor string) (SyncSummary, error) {
	if err := actor.Authorize(auth.PermSourceSync, entitySlug); err != nil {
		return SyncSummary{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return SyncSummary{}, err
	}
	src, _, err := s.getSourceWithCipher(ctx, ent, sourceID)
	if err != nil {
		return SyncSummary{}, err
	}
	rules, err := s.listActiveRules(ctx, ent.ID)
	if err != nil {
		return SyncSummary{}, err
	}

	summary := SyncSummary{SourceID: src.ID, NextCursor: nextCursor}
	now := time.Now().UTC().Format(time.RFC3339)

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		for _, rec := range records {
			if strings.TrimSpace(rec.ExternalID) == "" {
				return errfmt.New(errfmt.ExitUsage, "missing_external_id", "ingest record missing external_id", "", nil)
			}
			if _, err := domain.ParseDate(rec.TransactionDate); err != nil {
				return errfmt.New(errfmt.ExitUsage, "invalid_date", fmt.Sprintf("record %s invalid date %q", rec.ExternalID, rec.TransactionDate), "", err)
			}
			ccy := rec.Currency
			if ccy == "" {
				ccy = ent.FunctionalCurrency
			}
			ccy, err := domain.ParseCurrency(string(ccy))
			if err != nil {
				return errfmt.New(errfmt.ExitUsage, "invalid_currency", err.Error(), "", err)
			}
			rawPayload := rec.RawPayloadJSON
			if rawPayload == "" {
				b, _ := json.Marshal(rec)
				rawPayload = string(b)
			}
			payloadSum := sha256.Sum256([]byte(rawPayload))
			payloadSHA := hex.EncodeToString(payloadSum[:])
			evType := rec.EventType
			if evType == "" {
				evType = "transaction"
			}

			// Layer 1: Append verbatim raw_event (idempotent on entity+source+external_id+sha256).
			var rawEventID string
			findRaw := s.db.Rebind(`SELECT id FROM raw_events WHERE entity_id = ? AND source_id = ? AND external_id = ? AND payload_sha256 = ?`)
			err = tx.QueryRowContext(ctx, findRaw, ent.ID, src.ID, rec.ExternalID, payloadSHA).Scan(&rawEventID)
			if errors.Is(err, sql.ErrNoRows) {
				rawEventID = domain.NewID().String()
				insRaw := s.db.Rebind(`INSERT INTO raw_events (id, entity_id, source_id, external_id, event_type, payload_sha256, payload_json, fetched_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
				if _, err := tx.ExecContext(ctx, insRaw, rawEventID, ent.ID, src.ID, rec.ExternalID, evType, payloadSHA, rawPayload, now); err != nil {
					return mapDBErr(fmt.Errorf("insert raw_event: %w", err))
				}
				summary.RawEventsStored++
			} else if err != nil {
				return fmt.Errorf("lookup raw_event: %w", err)
			}

			// Layer 2: Check exact duplicate on (entity_id, source_id, external_id).
			var existingStagedID, existingStatus string
			checkStaged := s.db.Rebind(`SELECT id, status FROM staged_transactions WHERE entity_id = ? AND source_id = ? AND external_id = ?`)
			err = tx.QueryRowContext(ctx, checkStaged, ent.ID, src.ID, rec.ExternalID).Scan(&existingStagedID, &existingStatus)
			if err == nil {
				// If previously pending and now settled under the SAME external_id (e.g. Mercury), upgrade in place!
				if existingStatus == "pending" && !rec.IsPending {
					suggAcct, suggRule := matchRule(rules, rec)
					if suggRule != nil {
						summary.RulesMatched++
					}
					upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'unmatched', transaction_date = ?, amount_minor = ?, fee_minor = ?, counterparty_name = ?, memo = ?, raw_event_id = ?, suggested_account_code = ?, suggested_rule_id = ?, updated_at = ? WHERE id = ?`)
					if _, err := tx.ExecContext(ctx, upd, rec.TransactionDate, rec.AmountMinor, rec.FeeMinor, rec.CounterpartyName, rec.Memo, rawEventID, suggAcct, suggRule, now, existingStagedID); err != nil {
						return fmt.Errorf("settle pending txn: %w", err)
					}
					summary.PendingSettled++
					continue
				}
				summary.DuplicatesSkip++
				continue
			} else if !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("lookup staged txn: %w", err)
			}

			// Pending -> Posted settlement upgrade when provider assigns a new external_id on settlement (e.g. Plaid pending_transaction_id).
			if !rec.IsPending && strings.TrimSpace(rec.PendingExternalID) != "" {
				var pendID string
				pq := s.db.Rebind(`SELECT id FROM staged_transactions WHERE entity_id = ? AND source_id = ? AND external_id = ? AND status = 'pending'`)
				if pErr := tx.QueryRowContext(ctx, pq, ent.ID, src.ID, strings.TrimSpace(rec.PendingExternalID)).Scan(&pendID); pErr == nil {
					suggAcct, suggRule := matchRule(rules, rec)
					if suggRule != nil {
						summary.RulesMatched++
					}
					upd := s.db.Rebind(`UPDATE staged_transactions SET external_id = ?, pending_external_id = ?, status = 'unmatched', transaction_date = ?, amount_minor = ?, fee_minor = ?, counterparty_name = ?, memo = ?, raw_event_id = ?, suggested_account_code = ?, suggested_rule_id = ?, updated_at = ? WHERE id = ?`)
					if _, err := tx.ExecContext(ctx, upd, rec.ExternalID, rec.PendingExternalID, rec.TransactionDate, rec.AmountMinor, rec.FeeMinor, rec.CounterpartyName, rec.Memo, rawEventID, suggAcct, suggRule, now, pendID); err != nil {
						return fmt.Errorf("upgrade pending txn %s: %w", pendID, err)
					}
					summary.PendingSettled++
					continue
				}
			}

			status := "unmatched"
			if rec.IsPending {
				status = "pending"
			}
			var suggAcct, suggRule *string
			if !rec.IsPending {
				suggAcct, suggRule = matchRule(rules, rec)
				if suggRule != nil {
					summary.RulesMatched++
				}
			}

			// Fuzzy duplicate detection: same source + same amount within +-3 days (e.g. CSV vs live feed overlap).
			fuzzyOf := findFuzzyDuplicateTx(ctx, tx, s.db.Rebind, ent.ID, src.ID, rec.TransactionDate, rec.AmountMinor)
			if fuzzyOf != nil {
				summary.FuzzyDuplicates++
			}

			stagedID := domain.NewID().String()
			insStaged := s.db.Rebind(`INSERT INTO staged_transactions
				(id, entity_id, source_id, raw_event_id, external_id, pending_external_id, status, transaction_date, authorized_date, amount_minor, currency, fee_minor, counterparty_name, memo, suggested_account_code, suggested_rule_id, fuzzy_duplicate_of, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
			if _, err := tx.ExecContext(ctx, insStaged,
				stagedID, ent.ID, src.ID, rawEventID, rec.ExternalID, optStrPtr(rec.PendingExternalID),
				status, rec.TransactionDate, optStrPtr(rec.AuthorizedDate), rec.AmountMinor, string(ccy),
				rec.FeeMinor, rec.CounterpartyName, rec.Memo, suggAcct, suggRule, fuzzyOf, now, now,
			); err != nil {
				return mapDBErr(fmt.Errorf("insert staged transaction: %w", err))
			}
			summary.StagedNew++
		}

		// Update source cursor and last_synced_at.
		updSrc := s.db.Rebind(`UPDATE sources SET sync_cursor = COALESCE(NULLIF(?, ''), sync_cursor), last_synced_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, updSrc, nextCursor, now, src.ID); err != nil {
			return fmt.Errorf("update source cursor: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "source.sync", "source", src.ID, nil, summary)
		return err
	})
	if err != nil {
		return SyncSummary{}, err
	}
	return summary, nil
}

// CreateRule saves a deterministic categorization rule for staged bank transactions.
func (s *Service) CreateRule(ctx context.Context, actor auth.Actor, entitySlug string, in CreateRuleInput) (CategorizationRule, error) {
	if err := actor.Authorize(auth.PermSourceManage, entitySlug); err != nil {
		return CategorizationRule{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return CategorizationRule{}, err
	}
	if strings.TrimSpace(in.Name) == "" {
		return CategorizationRule{}, errfmt.New(errfmt.ExitUsage, "invalid_rule", "rule name is required", "", nil)
	}
	if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(in.TargetAccountCode)); err != nil {
		return CategorizationRule{}, err
	}
	if in.FeeAccountCode != nil && strings.TrimSpace(*in.FeeAccountCode) != "" {
		if _, err := s.getAccountByCode(ctx, s.db.SQL, ent.ID, strings.TrimSpace(*in.FeeAccountCode)); err != nil {
			return CategorizationRule{}, err
		}
	}
	if in.MatchCounterparty != "" {
		if _, err := regexp.Compile("(?i)" + in.MatchCounterparty); err != nil {
			return CategorizationRule{}, errfmt.New(errfmt.ExitUsage, "invalid_regex", "invalid match_counterparty regex: "+err.Error(), "", err)
		}
	}
	if in.MatchMemo != "" {
		if _, err := regexp.Compile("(?i)" + in.MatchMemo); err != nil {
			return CategorizationRule{}, errfmt.New(errfmt.ExitUsage, "invalid_regex", "invalid match_memo regex: "+err.Error(), "", err)
		}
	}
	dir := in.Direction
	if dir == "" {
		dir = "any"
	}
	prio := in.Priority
	if prio == 0 {
		prio = 100
	}
	dims := in.Dimensions
	if dims == nil {
		dims = map[string]string{}
	}
	dimBytes, _ := json.Marshal(dims)

	rule := CategorizationRule{
		ID:                domain.NewID().String(),
		EntityID:          ent.ID,
		Name:              strings.TrimSpace(in.Name),
		Priority:          prio,
		MatchCounterparty: in.MatchCounterparty,
		MatchMemo:         in.MatchMemo,
		Direction:         dir,
		MinAmountMinor:    in.MinAmountMinor,
		MaxAmountMinor:    in.MaxAmountMinor,
		TargetAccountCode: strings.TrimSpace(in.TargetAccountCode),
		FeeAccountCode:    in.FeeAccountCode,
		Dimensions:        dims,
		AutoPost:          in.AutoPost,
		IsActive:          true,
		CreatedAt:         time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO categorization_rules
			(id, entity_id, name, priority, match_counterparty, match_memo, direction, min_amount_minor, max_amount_minor, target_account_code, fee_account_code, dimensions_json, auto_post, is_active, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			rule.ID, ent.ID, rule.Name, rule.Priority, rule.MatchCounterparty, rule.MatchMemo, rule.Direction,
			rule.MinAmountMinor, rule.MaxAmountMinor, rule.TargetAccountCode, rule.FeeAccountCode, string(dimBytes),
			boolInt(rule.AutoPost), rule.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert categorization rule: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "rule.create", "categorization_rule", rule.ID, nil, rule)
		return err
	})
	if err != nil {
		return CategorizationRule{}, err
	}
	return rule, nil
}

// ListRules lists active categorization rules ordered by priority.
func (s *Service) ListRules(ctx context.Context, actor auth.Actor, entitySlug string) ([]CategorizationRule, error) {
	if err := actor.Authorize(auth.PermAccountRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	return s.listActiveRules(ctx, ent.ID)
}

// ListStagedTransactions lists Layer-2 bank/card/processor review queue items.
func (s *Service) ListStagedTransactions(ctx context.Context, actor auth.Actor, entitySlug, statusFilter string, limit int) ([]StagedTransaction, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, entity_id, source_id, raw_event_id, external_id, pending_external_id, status, transaction_date,
		authorized_date, amount_minor, currency, fee_minor, counterparty_name, memo, suggested_account_code,
		suggested_rule_id, matched_entry_id, proposal_id, fuzzy_duplicate_of, created_at, updated_at
		FROM staged_transactions WHERE entity_id = ?`
	args := []any{ent.ID}
	if statusFilter != "" {
		q += ` AND status = ?`
		args = append(args, statusFilter)
	}
	q += ` ORDER BY transaction_date DESC, created_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(q), args...)
	if err != nil {
		return nil, fmt.Errorf("list staged transactions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]StagedTransaction, 0)
	for rows.Next() {
		st, err := scanStagedTxn(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate staged transactions: %w", err)
	}
	return out, nil
}

// PostStagedTransaction converts a settled staged bank/card/Stripe item into a posted double-entry JournalEntry,
// automatically splitting gross revenue and Stripe processing fees when fee_minor > 0.
func (s *Service) PostStagedTransaction(ctx context.Context, actor auth.Actor, entitySlug, stagedID, targetAccountCode, feeAccountCode, memo, fxRate string) (JournalEntry, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return JournalEntry{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return JournalEntry{}, err
	}
	st, err := s.getStagedByID(ctx, ent, stagedID)
	if err != nil {
		return JournalEntry{}, err
	}
	if st.Status == "pending" {
		return JournalEntry{}, errfmt.New(errfmt.ExitInvariantViolation, "pending_transaction", "cannot post a pending transaction before bank settlement", "Wait for the feed to settle this hold before posting.", nil)
	}
	if st.Status == "posted" || st.Status == "matched" {
		return JournalEntry{}, errfmt.New(errfmt.ExitInvariantViolation, "already_posted", fmt.Sprintf("staged transaction %s is already %s", st.ID, st.Status), "", nil)
	}

	src, _, err := s.getSourceWithCipher(ctx, ent, st.SourceID)
	if err != nil {
		return JournalEntry{}, err
	}
	if src.LedgerAccountCode == nil || *src.LedgerAccountCode == "" {
		return JournalEntry{}, errfmt.New(errfmt.ExitConfig, "source_missing_account", fmt.Sprintf("source %q is not mapped to a ledger account", src.Name), "", nil)
	}
	bankCode := *src.LedgerAccountCode

	targetCode := strings.TrimSpace(targetAccountCode)
	if targetCode == "" && st.SuggestedAccountCode != nil {
		targetCode = *st.SuggestedAccountCode
	}
	if targetCode == "" {
		return JournalEntry{}, errfmt.New(errfmt.ExitUsage, "account_required", "target_account_code is required (no rule suggestion found)", "", nil)
	}

	lines := buildStagedJournalLines(bankCode, targetCode, feeAccountCode, st, fxRate)
	desc := strings.TrimSpace(memo)
	if desc == "" {
		desc = strings.TrimSpace(st.CounterpartyName + " " + st.Memo)
	}
	if desc == "" {
		desc = fmt.Sprintf("Bank feed %s", st.ExternalID)
	}

	in := PostEntryInput{
		EntryDate:      st.TransactionDate,
		EntryKind:      domain.EntryKindStandard,
		Description:    desc,
		Reference:      st.ExternalID,
		IdempotencyKey: "staged:" + st.ID,
		Lines:          lines,
	}

	var entry JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var postErr error
		entry, postErr = s.postEntryTx(ctx, tx, actor, ent, in, hashJSON(in), nil)
		if postErr != nil {
			return postErr
		}
		now := time.Now().UTC().Format(time.RFC3339)
		upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'posted', matched_entry_id = ?, updated_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, entry.ID, now, st.ID); err != nil {
			return fmt.Errorf("mark staged posted: %w", err)
		}
		return nil
	})
	if err != nil {
		return JournalEntry{}, err
	}
	return entry, nil
}

// MatchStagedTransaction links a staged bank item to an existing posted JournalEntry (preventing double-posting).
func (s *Service) MatchStagedTransaction(ctx context.Context, actor auth.Actor, entitySlug, stagedID, entryID string) (StagedTransaction, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return StagedTransaction{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return StagedTransaction{}, err
	}
	st, err := s.getStagedByID(ctx, ent, stagedID)
	if err != nil {
		return StagedTransaction{}, err
	}
	if st.Status == "pending" {
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "pending_transaction", "cannot match a pending transaction", "", nil)
	}
	if _, err := s.getEntryByID(ctx, s.db.SQL, ent, entryID); err != nil {
		return StagedTransaction{}, err
	}

	now := time.Now().UTC().Format(time.RFC3339)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'matched', matched_entry_id = ?, updated_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, entryID, now, st.ID); err != nil {
			return fmt.Errorf("mark staged matched: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "staged.match", "staged_transaction", st.ID, st, map[string]string{"matched_entry_id": entryID})
		return err
	})
	if err != nil {
		return StagedTransaction{}, err
	}
	st.Status = "matched"
	st.MatchedEntryID = &entryID
	st.UpdatedAt = now
	return st, nil
}

// IgnoreStagedTransaction marks a duplicate or non-ledger staged item ignored with audit logging.
func (s *Service) IgnoreStagedTransaction(ctx context.Context, actor auth.Actor, entitySlug, stagedID, reason string) (StagedTransaction, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return StagedTransaction{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return StagedTransaction{}, err
	}
	st, err := s.getStagedByID(ctx, ent, stagedID)
	if err != nil {
		return StagedTransaction{}, err
	}
	if st.Status == "posted" {
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "already_posted", "posted staged transaction cannot be ignored; reverse its journal entry instead", "", nil)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'ignored', updated_at = ? WHERE id = ?`)
		if _, err := tx.ExecContext(ctx, upd, now, st.ID); err != nil {
			return fmt.Errorf("mark staged ignored: %w", err)
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "staged.ignore", "staged_transaction", st.ID, st, map[string]string{"reason": reason})
		return err
	})
	if err != nil {
		return StagedTransaction{}, err
	}
	st.Status = "ignored"
	st.UpdatedAt = now
	return st, nil
}

func buildStagedJournalLines(bankCode, targetCode, feeCode string, st StagedTransaction, fxRate string) []JournalLineInput {
	ccy := st.Amount.Currency
	amt := st.Amount.AmountMinor
	fee := st.FeeMinor

	if amt > 0 {
		// Inflow (e.g., bank deposit or Stripe net inflow):
		// DR Bank (net = amt), [DR Fee Account (fee)], CR Target Revenue/AR (gross = amt + fee).
		if fee > 0 {
			if strings.TrimSpace(feeCode) == "" {
				feeCode = "5100" // Default Payment Processing Fees
			}
			netAmt := amt
			grossAmt := amt + fee
			return []JournalLineInput{
				{AccountCode: bankCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &netAmt, FXRate: fxRate},
				{AccountCode: feeCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &fee, FXRate: fxRate, Memo: "Processor fee"},
				{AccountCode: targetCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &grossAmt, FXRate: fxRate},
			}
		}
		return []JournalLineInput{
			{AccountCode: bankCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &amt, FXRate: fxRate},
			{AccountCode: targetCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &amt, FXRate: fxRate},
		}
	}

	// Outflow (amt < 0): DR Expense/Target (abs), CR Bank/Card (abs).
	absAmt := -amt
	return []JournalLineInput{
		{AccountCode: targetCode, Direction: domain.DirectionDebit, Currency: ccy, AmountMinor: &absAmt, FXRate: fxRate},
		{AccountCode: bankCode, Direction: domain.DirectionCredit, Currency: ccy, AmountMinor: &absAmt, FXRate: fxRate},
	}
}

func matchRule(rules []CategorizationRule, rec IngestRecord) (*string, *string) {
	absAmt := rec.AmountMinor
	if absAmt < 0 {
		absAmt = -absAmt
	}
	for _, r := range rules {
		if r.Direction == "inflow" && rec.AmountMinor <= 0 {
			continue
		}
		if r.Direction == "outflow" && rec.AmountMinor >= 0 {
			continue
		}
		if r.MinAmountMinor != nil && absAmt < *r.MinAmountMinor {
			continue
		}
		if r.MaxAmountMinor != nil && absAmt > *r.MaxAmountMinor {
			continue
		}
		if r.MatchCounterparty != "" {
			re, err := regexp.Compile("(?i)" + r.MatchCounterparty)
			if err != nil || !re.MatchString(rec.CounterpartyName) {
				continue
			}
		}
		if r.MatchMemo != "" {
			re, err := regexp.Compile("(?i)" + r.MatchMemo)
			if err != nil || !re.MatchString(rec.Memo) {
				continue
			}
		}
		acct := r.TargetAccountCode
		ruleID := r.ID
		return &acct, &ruleID
	}
	return nil, nil
}

func findFuzzyDuplicateTx(ctx context.Context, tx *sql.Tx, rebind func(string) string, entityID, sourceID, txDate string, amountMinor int64) *string {
	d, err := domain.ParseDate(txDate)
	if err != nil {
		return nil
	}
	low := d.AddDays(-3).String()
	high := d.AddDays(3).String()
	q := rebind(`SELECT id FROM staged_transactions
		WHERE entity_id = ? AND source_id = ? AND amount_minor = ?
		  AND transaction_date >= ? AND transaction_date <= ?
		  AND status != 'ignored'
		LIMIT 1`)
	var dupID string
	if err := tx.QueryRowContext(ctx, q, entityID, sourceID, amountMinor, low, high).Scan(&dupID); err == nil {
		return &dupID
	}
	return nil
}

func (s *Service) listActiveRules(ctx context.Context, entityID string) ([]CategorizationRule, error) {
	q := s.db.Rebind(`SELECT id, entity_id, name, priority, match_counterparty, match_memo, direction, min_amount_minor, max_amount_minor, target_account_code, fee_account_code, dimensions_json, auto_post, is_active, created_at
		FROM categorization_rules WHERE entity_id = ? AND is_active = 1 ORDER BY priority ASC, created_at ASC`)
	rows, err := s.db.SQL.QueryContext(ctx, q, entityID)
	if err != nil {
		return nil, fmt.Errorf("list rules: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]CategorizationRule, 0)
	for rows.Next() {
		var (
			r                  CategorizationRule
			minA, maxA         sql.NullInt64
			feeCode            sql.NullString
			dimJSON            string
			autoPost, isActive int
		)
		if err := rows.Scan(&r.ID, &r.EntityID, &r.Name, &r.Priority, &r.MatchCounterparty, &r.MatchMemo, &r.Direction, &minA, &maxA, &r.TargetAccountCode, &feeCode, &dimJSON, &autoPost, &isActive, &r.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan rule: %w", err)
		}
		if minA.Valid {
			v := minA.Int64
			r.MinAmountMinor = &v
		}
		if maxA.Valid {
			v := maxA.Int64
			r.MaxAmountMinor = &v
		}
		r.FeeAccountCode = nullStrPtr(feeCode)
		_ = json.Unmarshal([]byte(dimJSON), &r.Dimensions)
		r.AutoPost = autoPost == 1
		r.IsActive = isActive == 1
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rules: %w", err)
	}
	return out, nil
}

func (s *Service) getSourceWithCipher(ctx context.Context, ent Entity, sourceID string) (Source, string, error) {
	q := s.db.Rebind(`SELECT s.id, s.entity_id, s.name, s.adapter, s.ledger_account_id, a.code, s.external_account_id,
		s.institution_name, s.account_mask, s.config_json, s.sync_cursor, s.status, s.last_synced_at, s.created_at, s.credentials_ciphertext
		FROM sources s
		LEFT JOIN accounts a ON a.id = s.ledger_account_id
		WHERE s.entity_id = ? AND (s.id = ? OR s.name = ?)`)
	var (
		src                                                                 Source
		acctID, acctCode, extID, inst, mask, cursor, lastSynced, cipherText sql.NullString
	)
	err := s.db.SQL.QueryRowContext(ctx, q, ent.ID, sourceID, sourceID).Scan(
		&src.ID, &src.EntityID, &src.Name, &src.Adapter, &acctID, &acctCode, &extID,
		&inst, &mask, &src.ConfigJSON, &cursor, &src.Status, &lastSynced, &src.CreatedAt, &cipherText,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, "", errfmt.New(errfmt.ExitNotFound, "source_not_found", fmt.Sprintf("source %q not found", sourceID), "", err)
	}
	if err != nil {
		return Source{}, "", fmt.Errorf("lookup source: %w", err)
	}
	src.EntitySlug = ent.Slug
	src.LedgerAccountID = nullStrPtr(acctID)
	src.LedgerAccountCode = nullStrPtr(acctCode)
	src.ExternalAccountID = nullStrPtr(extID)
	src.InstitutionName = nullStrPtr(inst)
	src.AccountMask = nullStrPtr(mask)
	src.SyncCursor = nullStrPtr(cursor)
	src.LastSyncedAt = nullStrPtr(lastSynced)
	return src, cipherText.String, nil
}

func scanSource(sc scanner, entitySlug string) (Source, error) {
	var (
		src                                                     Source
		acctID, acctCode, extID, inst, mask, cursor, lastSynced sql.NullString
	)
	if err := sc.Scan(
		&src.ID, &src.EntityID, &src.Name, &src.Adapter, &acctID, &acctCode, &extID,
		&inst, &mask, &src.ConfigJSON, &cursor, &src.Status, &lastSynced, &src.CreatedAt,
	); err != nil {
		return Source{}, err
	}
	src.EntitySlug = entitySlug
	src.LedgerAccountID = nullStrPtr(acctID)
	src.LedgerAccountCode = nullStrPtr(acctCode)
	src.ExternalAccountID = nullStrPtr(extID)
	src.InstitutionName = nullStrPtr(inst)
	src.AccountMask = nullStrPtr(mask)
	src.SyncCursor = nullStrPtr(cursor)
	src.LastSyncedAt = nullStrPtr(lastSynced)
	return src, nil
}

func (s *Service) getStagedByID(ctx context.Context, ent Entity, stagedID string) (StagedTransaction, error) {
	q := s.db.Rebind(`SELECT id, entity_id, source_id, raw_event_id, external_id, pending_external_id, status, transaction_date,
		authorized_date, amount_minor, currency, fee_minor, counterparty_name, memo, suggested_account_code,
		suggested_rule_id, matched_entry_id, proposal_id, fuzzy_duplicate_of, created_at, updated_at
		FROM staged_transactions WHERE entity_id = ? AND id = ?`)
	st, err := scanStagedTxn(s.db.SQL.QueryRowContext(ctx, q, ent.ID, stagedID), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return StagedTransaction{}, errfmt.New(errfmt.ExitNotFound, "staged_not_found", fmt.Sprintf("staged transaction %q not found", stagedID), "", err)
	}
	if err != nil {
		return StagedTransaction{}, fmt.Errorf("lookup staged txn: %w", err)
	}
	return st, nil
}

func scanStagedTxn(sc scanner, entitySlug string) (StagedTransaction, error) {
	var (
		st                                                                 StagedTransaction
		pendID, authDate, suggAcct, suggRule, matchEntry, propID, fuzzyDup sql.NullString
		amtMinor                                                           int64
		ccyStr                                                             string
	)
	if err := sc.Scan(
		&st.ID, &st.EntityID, &st.SourceID, &st.RawEventID, &st.ExternalID, &pendID, &st.Status, &st.TransactionDate,
		&authDate, &amtMinor, &ccyStr, &st.FeeMinor, &st.CounterpartyName, &st.Memo, &suggAcct,
		&suggRule, &matchEntry, &propID, &fuzzyDup, &st.CreatedAt, &st.UpdatedAt,
	); err != nil {
		return StagedTransaction{}, err
	}
	st.EntitySlug = entitySlug
	st.PendingExternalID = nullStrPtr(pendID)
	st.AuthorizedDate = nullStrPtr(authDate)
	st.Amount, _ = domain.Money{AmountMinor: amtMinor, Currency: domain.Currency(ccyStr)}.Display()
	st.SuggestedAccountCode = nullStrPtr(suggAcct)
	st.SuggestedRuleID = nullStrPtr(suggRule)
	st.MatchedEntryID = nullStrPtr(matchEntry)
	st.ProposalID = nullStrPtr(propID)
	st.FuzzyDuplicateOf = nullStrPtr(fuzzyDup)
	return st, nil
}

func optStrPtr(s string) *string {
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	return &t
}
