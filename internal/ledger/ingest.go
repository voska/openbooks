package ledger

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
	"github.com/voska/openbooks/internal/store"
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
	MatchedEntryNumber   *int64              `json:"matched_entry_number,omitempty"`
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
	src, cipherStr, err := s.getSourceWithCipher(ctx, s.db.SQL, ent, sourceID)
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
	src, _, err := s.getSourceWithCipher(ctx, s.db.SQL, ent, sourceID)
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

// StagedListQuery configures filtering and keyset pagination for staged transactions.
type StagedListQuery struct {
	Status          string
	SourceID        string
	Counterparty    string
	HasCounterparty bool
	Search          string
	Cursor          string
	Limit           int
}

// StagedListPage returns a paginated slice of staged transactions plus total matching count.
type StagedListPage struct {
	StagedTransactions []StagedTransaction `json:"staged_transactions"`
	Total              int                 `json:"total"`
	NextCursor         string              `json:"next_cursor,omitempty"`
}

// StagedStatusCounts holds per-status staged review queue counts.
type StagedStatusCounts struct {
	Pending   int `json:"pending"`
	Unmatched int `json:"unmatched"`
	Matched   int `json:"matched"`
	Proposed  int `json:"proposed"`
	Posted    int `json:"posted"`
	Ignored   int `json:"ignored"`
	Total     int `json:"total"`
}

// StagedCounterpartyGroup summarizes unmatched staged items grouped by counterparty name.
type StagedCounterpartyGroup struct {
	CounterpartyName     string              `json:"counterparty_name"`
	Count                int                 `json:"count"`
	OutflowTotal         domain.MoneyDisplay `json:"outflow_total"`
	InflowTotal          domain.MoneyDisplay `json:"inflow_total"`
	SuggestedAccountCode *string             `json:"suggested_account_code,omitempty"`
	FuzzyDuplicateCount  int                 `json:"fuzzy_duplicate_count"`
	ForeignCurrencyCount int                 `json:"foreign_currency_count"`
	FeeCount             int                 `json:"fee_count"`
	LockedCount          int                 `json:"locked_count"`
	TransferPairCount    int                 `json:"transfer_pair_count"`
	PostableCount        int                 `json:"postable_count"`
	PostableTotal        domain.MoneyDisplay `json:"postable_total"`
	Currency             domain.Currency     `json:"currency"`
}

// StagedTransferPair identifies a likely cross-source card payment or bank transfer
// (opposite amounts across different sources within five days).
type StagedTransferPair struct {
	OutflowStagedID string              `json:"outflow_staged_id"`
	InflowStagedID  string              `json:"inflow_staged_id"`
	OutflowSourceID string              `json:"outflow_source_id"`
	InflowSourceID  string              `json:"inflow_source_id"`
	OutflowDate     string              `json:"outflow_date"`
	InflowDate      string              `json:"inflow_date"`
	Amount          domain.MoneyDisplay `json:"amount"`
}

// StagedSummary provides full queue counts, counterparty groups, and transfer-pair hints
// so large queues (1,000+ rows) render accurately without loading every row upfront.
type StagedSummary struct {
	EntitySlug    string                    `json:"entity_slug"`
	Currency      domain.Currency           `json:"currency"`
	Counts        StagedStatusCounts        `json:"counts"`
	Groups        []StagedCounterpartyGroup `json:"groups"`
	TransferPairs []StagedTransferPair      `json:"transfer_pairs"`
	LastSyncedAt  *string                   `json:"last_synced_at,omitempty"`
}

// BulkPostStagedItem specifies one staged transaction to post in a sequential bulk batch.
type BulkPostStagedItem struct {
	StagedID          string `json:"staged_id"`
	TargetAccountCode string `json:"target_account_code,omitempty"`
	FeeAccountCode    string `json:"fee_account_code,omitempty"`
	Memo              string `json:"memo,omitempty"`
	FXRate            string `json:"fx_rate,omitempty"`
}

// BulkPostStagedInput is the request payload for sequential bulk posting of staged items.
type BulkPostStagedInput struct {
	Items []BulkPostStagedItem `json:"items"`
}

// BulkPostStagedResultItem captures the outcome of posting one staged item.
type BulkPostStagedResultItem struct {
	StagedID string        `json:"staged_id"`
	Posted   bool          `json:"posted"`
	Entry    *JournalEntry `json:"entry,omitempty"`
	Error    string        `json:"error,omitempty"`
	Code     string        `json:"code,omitempty"`
	Hint     string        `json:"hint,omitempty"`
}

// BulkPostStagedResult summarizes a sequential bulk posting batch.
type BulkPostStagedResult struct {
	PostedCount int                        `json:"posted_count"`
	FailedCount int                        `json:"failed_count"`
	Results     []BulkPostStagedResultItem `json:"results"`
}

// ListStagedTransactions lists Layer-2 bank/card/processor review queue items.
func (s *Service) ListStagedTransactions(ctx context.Context, actor auth.Actor, entitySlug, statusFilter string, limit int) ([]StagedTransaction, error) {
	page, err := s.ListStagedTransactionsPage(ctx, actor, entitySlug, StagedListQuery{
		Status: statusFilter,
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	return page.StagedTransactions, nil
}

// ListStagedTransactionsPage lists staged transactions with filtering, keyset cursor pagination, and total count.
func (s *Service) ListStagedTransactionsPage(ctx context.Context, actor auth.Actor, entitySlug string, q StagedListQuery) (StagedListPage, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return StagedListPage{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return StagedListPage{}, err
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	where := `WHERE st.entity_id = ?`
	args := []any{ent.ID}
	if strings.TrimSpace(q.Status) != "" {
		where += ` AND st.status = ?`
		args = append(args, strings.TrimSpace(q.Status))
	}
	if strings.TrimSpace(q.SourceID) != "" {
		where += ` AND st.source_id = ?`
		args = append(args, strings.TrimSpace(q.SourceID))
	}
	if q.HasCounterparty {
		where += ` AND st.counterparty_name = ?`
		args = append(args, q.Counterparty)
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		like := "%" + strings.ToLower(search) + "%"
		where += ` AND (LOWER(st.counterparty_name) LIKE ? OR LOWER(st.memo) LIKE ? OR LOWER(st.external_id) LIKE ?)`
		args = append(args, like, like, like)
	}

	var total int
	if err := s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT COUNT(*) FROM staged_transactions st `+where), args...).Scan(&total); err != nil {
		return StagedListPage{}, fmt.Errorf("count staged transactions: %w", err)
	}

	pageWhere := where
	pageArgs := append([]any(nil), args...)
	if cur := strings.TrimSpace(q.Cursor); cur != "" {
		cDate, cCreated, cID, err := decodeStagedCursor(cur)
		if err != nil {
			return StagedListPage{}, errfmt.New(errfmt.ExitUsage, "invalid_cursor", err.Error(), "", err)
		}
		pageWhere += ` AND (st.transaction_date < ? OR (st.transaction_date = ? AND st.created_at < ?) OR (st.transaction_date = ? AND st.created_at = ? AND st.id < ?))`
		pageArgs = append(pageArgs, cDate, cDate, cCreated, cDate, cCreated, cID)
	}

	sqlStr := `SELECT st.id, st.entity_id, st.source_id, st.raw_event_id, st.external_id, st.pending_external_id, st.status, st.transaction_date,
		st.authorized_date, st.amount_minor, st.currency, st.fee_minor, st.counterparty_name, st.memo, st.suggested_account_code,
		st.suggested_rule_id, st.matched_entry_id, je.entry_number, st.proposal_id, st.fuzzy_duplicate_of, st.created_at, st.updated_at
		FROM staged_transactions st
		LEFT JOIN journal_entries je ON je.id = st.matched_entry_id ` + pageWhere + ` ORDER BY st.transaction_date DESC, st.created_at DESC, st.id DESC LIMIT ?`
	pageArgs = append(pageArgs, limit+1)

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(sqlStr), pageArgs...)
	if err != nil {
		return StagedListPage{}, fmt.Errorf("list staged transactions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]StagedTransaction, 0)
	for rows.Next() {
		st, err := scanStagedTxn(rows, ent.Slug)
		if err != nil {
			return StagedListPage{}, err
		}
		out = append(out, st)
	}
	if err := rows.Err(); err != nil {
		return StagedListPage{}, fmt.Errorf("iterate staged transactions: %w", err)
	}

	var nextCursor string
	if len(out) > limit {
		out = out[:limit]
		last := out[len(out)-1]
		nextCursor = encodeStagedCursor(last.TransactionDate, last.CreatedAt, last.ID)
	}
	return StagedListPage{
		StagedTransactions: out,
		Total:              total,
		NextCursor:         nextCursor,
	}, nil
}

// GetStagedSummary computes status counts, unmatched counterparty groups (sorted largest first),
// and cross-source card-payment / transfer pair hints for an entity's review queue.
func (s *Service) GetStagedSummary(ctx context.Context, actor auth.Actor, entitySlug string) (StagedSummary, error) {
	if err := actor.Authorize(auth.PermEntryRead, entitySlug); err != nil {
		return StagedSummary{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return StagedSummary{}, err
	}

	summary := StagedSummary{
		EntitySlug:    ent.Slug,
		Currency:      ent.FunctionalCurrency,
		Groups:        make([]StagedCounterpartyGroup, 0),
		TransferPairs: make([]StagedTransferPair, 0),
	}

	// 1. Counts grouped by status.
	countQ := s.db.Rebind(`SELECT status, COUNT(*) FROM staged_transactions WHERE entity_id = ? GROUP BY status`)
	cRows, err := s.db.SQL.QueryContext(ctx, countQ, ent.ID)
	if err != nil {
		return StagedSummary{}, fmt.Errorf("count staged by status: %w", err)
	}
	for cRows.Next() {
		var status string
		var cnt int
		if err := cRows.Scan(&status, &cnt); err != nil {
			_ = cRows.Close()
			return StagedSummary{}, fmt.Errorf("scan staged count: %w", err)
		}
		switch status {
		case "pending":
			summary.Counts.Pending = cnt
		case "unmatched":
			summary.Counts.Unmatched = cnt
		case "matched":
			summary.Counts.Matched = cnt
		case "proposed":
			summary.Counts.Proposed = cnt
		case "posted":
			summary.Counts.Posted = cnt
		case "ignored":
			summary.Counts.Ignored = cnt
		}
		summary.Counts.Total += cnt
	}
	if err := cRows.Err(); err != nil {
		_ = cRows.Close()
		return StagedSummary{}, fmt.Errorf("iterate staged counts: %w", err)
	}
	_ = cRows.Close()

	// 2. Most recent source sync timestamp.
	var lastSynced sql.NullString
	_ = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT MAX(last_synced_at) FROM sources WHERE entity_id = ?`), ent.ID).Scan(&lastSynced)
	summary.LastSyncedAt = nullStrPtr(lastSynced)

	// 3. Active lock cutoff date for regular entries (any active lock blocks regular staged posts).
	var maxLockDate sql.NullString
	_ = s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT MAX(lock_through_date) FROM period_locks WHERE entity_id = ? AND reopened_at IS NULL`), ent.ID).Scan(&maxLockDate)
	lockThrough := maxLockDate.String

	// 4. Scan unmatched staged rows to compute counterparty groups and cross-source transfer pairs.
	uQ := s.db.Rebind(`SELECT id, source_id, transaction_date, amount_minor, currency, fee_minor, counterparty_name, suggested_account_code, fuzzy_duplicate_of
		FROM staged_transactions
		WHERE entity_id = ? AND status = 'unmatched'
		ORDER BY transaction_date DESC, id DESC`)
	uRows, err := s.db.SQL.QueryContext(ctx, uQ, ent.ID)
	if err != nil {
		return StagedSummary{}, fmt.Errorf("query unmatched staged summary: %w", err)
	}
	defer func() { _ = uRows.Close() }()

	type groupAcc struct {
		name           string
		count          int
		outflowMinor   int64
		inflowMinor    int64
		suggestedAcct  map[string]int
		fuzzyCount     int
		foreignCount   int
		feeCount       int
		lockedCount    int
		transferCount  int
		postableCount  int
		postableMinor  int64
		singleCurrency domain.Currency
		mixedCurrency  bool
	}
	type unmatchedRow struct {
		id       string
		sourceID string
		date     domain.Date
		hasDate  bool
		dateStr  string
		amtMinor int64
		feeMinor int64
		ccy      domain.Currency
		cpName   string
		suggAcct string
		isFuzzy  bool
	}

	var allUnmatched []unmatchedRow

	for uRows.Next() {
		var (
			id, srcID, txDate, ccyStr, cpName string
			amtMinor, feeMinor                int64
			suggAcct, fuzzyDup                sql.NullString
		)
		if err := uRows.Scan(&id, &srcID, &txDate, &amtMinor, &ccyStr, &feeMinor, &cpName, &suggAcct, &fuzzyDup); err != nil {
			return StagedSummary{}, fmt.Errorf("scan unmatched staged row: %w", err)
		}
		parsedD, pErr := domain.ParseDate(txDate)
		allUnmatched = append(allUnmatched, unmatchedRow{
			id:       id,
			sourceID: srcID,
			date:     parsedD,
			hasDate:  pErr == nil,
			dateStr:  txDate,
			amtMinor: amtMinor,
			feeMinor: feeMinor,
			ccy:      domain.Currency(ccyStr),
			cpName:   cpName,
			suggAcct: suggAcct.String,
			isFuzzy:  fuzzyDup.Valid && fuzzyDup.String != "",
		})
	}
	if err := uRows.Err(); err != nil {
		return StagedSummary{}, fmt.Errorf("iterate unmatched staged summary: %w", err)
	}

	// 5. Pair opposite amounts across distinct sources within 5 calendar days (card payments / internal transfers)
	// BEFORE computing group postable counts so transfer pairs are excluded from bulk group posting!
	type amtKey struct {
		absMinor int64
		ccy      domain.Currency
	}
	outflowsByAmt := map[amtKey][]unmatchedRow{}
	inflowsByAmt := map[amtKey][]unmatchedRow{}
	for _, u := range allUnmatched {
		if !u.hasDate {
			continue
		}
		if u.amtMinor < 0 {
			k := amtKey{absMinor: -u.amtMinor, ccy: u.ccy}
			outflowsByAmt[k] = append(outflowsByAmt[k], u)
		} else if u.amtMinor > 0 {
			k := amtKey{absMinor: u.amtMinor, ccy: u.ccy}
			inflowsByAmt[k] = append(inflowsByAmt[k], u)
		}
	}
	usedInflow := map[string]bool{}
	transferIDs := map[string]bool{}
	for k, outs := range outflowsByAmt {
		ins := inflowsByAmt[k]
		if len(ins) == 0 {
			continue
		}
		for _, out := range outs {
			bestIdx := -1
			bestDiff := 6
			for idx, in := range ins {
				if usedInflow[in.id] || in.sourceID == out.sourceID {
					continue
				}
				diff := daysBetween(out.date, in.date)
				if diff <= 5 && diff < bestDiff {
					bestDiff = diff
					bestIdx = idx
				}
			}
			if bestIdx >= 0 {
				in := ins[bestIdx]
				usedInflow[in.id] = true
				transferIDs[out.id] = true
				transferIDs[in.id] = true
				amtDisp, _ := domain.Money{AmountMinor: k.absMinor, Currency: k.ccy}.Display()
				summary.TransferPairs = append(summary.TransferPairs, StagedTransferPair{
					OutflowStagedID: out.id,
					InflowStagedID:  in.id,
					OutflowSourceID: out.sourceID,
					InflowSourceID:  in.sourceID,
					OutflowDate:     out.dateStr,
					InflowDate:      in.dateStr,
					Amount:          amtDisp,
				})
			}
		}
	}

	// 6. Aggregate unmatched rows into counterparty groups, excluding transfer pairs from postable_count.
	byCP := map[string]*groupAcc{}
	for _, u := range allUnmatched {
		g, ok := byCP[u.cpName]
		if !ok {
			g = &groupAcc{
				name:           u.cpName,
				suggestedAcct:  map[string]int{},
				singleCurrency: u.ccy,
			}
			byCP[u.cpName] = g
		}
		g.count++
		if g.singleCurrency != u.ccy {
			g.mixedCurrency = true
		}
		absAmt := u.amtMinor
		if u.amtMinor < 0 {
			absAmt = -u.amtMinor
			g.outflowMinor += absAmt
		} else {
			g.inflowMinor += u.amtMinor
		}
		if u.suggAcct != "" {
			g.suggestedAcct[u.suggAcct]++
		}
		isForeign := u.ccy != ent.FunctionalCurrency
		hasFee := u.feeMinor > 0
		isLocked := lockThrough != "" && u.dateStr <= lockThrough
		isTransfer := transferIDs[u.id]
		if u.isFuzzy {
			g.fuzzyCount++
		}
		if isForeign {
			g.foreignCount++
		}
		if hasFee {
			g.feeCount++
		}
		if isLocked {
			g.lockedCount++
		}
		if isTransfer {
			g.transferCount++
		}
		if !u.isFuzzy && !isForeign && !hasFee && !isLocked && !isTransfer {
			g.postableCount++
			g.postableMinor += absAmt
		}
	}

	groups := make([]StagedCounterpartyGroup, 0, len(byCP))
	for _, g := range byCP {
		ccy := ent.FunctionalCurrency
		if !g.mixedCurrency && g.singleCurrency != "" {
			ccy = g.singleCurrency
		}
		outDisp, _ := domain.Money{AmountMinor: g.outflowMinor, Currency: ccy}.Display()
		inDisp, _ := domain.Money{AmountMinor: g.inflowMinor, Currency: ccy}.Display()
		postDisp, _ := domain.Money{AmountMinor: g.postableMinor, Currency: ent.FunctionalCurrency}.Display()

		var topSugg *string
		topCnt := 0
		for acctCode, cnt := range g.suggestedAcct {
			if cnt > topCnt || (cnt == topCnt && topSugg != nil && acctCode < *topSugg) {
				code := acctCode
				topSugg = &code
				topCnt = cnt
			}
		}

		groups = append(groups, StagedCounterpartyGroup{
			CounterpartyName:     g.name,
			Count:                g.count,
			OutflowTotal:         outDisp,
			InflowTotal:          inDisp,
			SuggestedAccountCode: topSugg,
			FuzzyDuplicateCount:  g.fuzzyCount,
			ForeignCurrencyCount: g.foreignCount,
			FeeCount:             g.feeCount,
			LockedCount:          g.lockedCount,
			TransferPairCount:    g.transferCount,
			PostableCount:        g.postableCount,
			PostableTotal:        postDisp,
			Currency:             ccy,
		})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		totI := groups[i].OutflowTotal.AmountMinor + groups[i].InflowTotal.AmountMinor
		totJ := groups[j].OutflowTotal.AmountMinor + groups[j].InflowTotal.AmountMinor
		if totI != totJ {
			return totI > totJ
		}
		return groups[i].CounterpartyName < groups[j].CounterpartyName
	})
	summary.Groups = groups

	return summary, nil
}

// BulkPostStagedTransactions posts staged items sequentially so entry numbers never collide,
// returning per-item outcomes without aborting the entire batch on a single failure.
func (s *Service) BulkPostStagedTransactions(ctx context.Context, actor auth.Actor, entitySlug string, in BulkPostStagedInput) (BulkPostStagedResult, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return BulkPostStagedResult{}, err
	}
	if len(in.Items) == 0 {
		return BulkPostStagedResult{}, errfmt.New(errfmt.ExitUsage, "empty_batch", "items must contain at least one staged transaction", "", nil)
	}
	if len(in.Items) > 250 {
		return BulkPostStagedResult{}, errfmt.New(errfmt.ExitUsage, "batch_too_large", "bulk-post supports at most 250 items per request", "Split larger batches into chunks of 250.", nil)
	}

	res := BulkPostStagedResult{
		Results: make([]BulkPostStagedResultItem, 0, len(in.Items)),
	}
	for _, item := range in.Items {
		entry, err := s.PostStagedTransaction(ctx, actor, entitySlug, item.StagedID, item.TargetAccountCode, item.FeeAccountCode, item.Memo, item.FXRate)
		if err != nil {
			res.FailedCount++
			rItem := BulkPostStagedResultItem{
				StagedID: item.StagedID,
				Posted:   false,
				Error:    err.Error(),
			}
			var coded *errfmt.CodedError
			if errors.As(err, &coded) {
				rItem.Code = coded.Code
				rItem.Error = coded.Detail
				rItem.Hint = coded.Hint
			}
			res.Results = append(res.Results, rItem)
			continue
		}
		res.PostedCount++
		eCopy := entry
		res.Results = append(res.Results, BulkPostStagedResultItem{
			StagedID: item.StagedID,
			Posted:   true,
			Entry:    &eCopy,
		})
	}
	return res, nil
}

func encodeStagedCursor(txDate, createdAt, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(txDate + "|" + createdAt + "|" + id))
}

func decodeStagedCursor(cursor string) (string, string, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", "", "", fmt.Errorf("malformed cursor")
	}
	parts := strings.SplitN(string(raw), "|", 3)
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return "", "", "", fmt.Errorf("malformed cursor")
	}
	return parts[0], parts[1], parts[2], nil
}

func daysBetween(a, b domain.Date) int {
	ta, errA := time.Parse("2006-01-02", a.String())
	tb, errB := time.Parse("2006-01-02", b.String())
	if errA != nil || errB != nil {
		return 9999
	}
	diff := int(ta.Sub(tb).Hours() / 24)
	if diff < 0 {
		diff = -diff
	}
	return diff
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
	observed, err := s.getStagedByID(ctx, s.db.SQL, ent, stagedID)
	if err != nil {
		return JournalEntry{}, err
	}

	var entry JournalEntry
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		// Write first so SQLite never has to upgrade a read snapshot to a writer.
		claim := s.db.Rebind(`UPDATE staged_transactions SET status = 'posted'
			WHERE entity_id = ? AND id = ? AND status = ? AND status NOT IN ('pending', 'posted', 'matched')`)
		res, err := tx.ExecContext(ctx, claim, ent.ID, stagedID, observed.Status)
		if err != nil {
			return fmt.Errorf("claim staged transaction: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("count claimed staged transactions: %w", err)
		}
		st, err := s.getStagedByID(ctx, tx, ent, stagedID)
		if err != nil {
			return err
		}
		if n != 1 {
			switch st.Status {
			case "pending":
				return errfmt.New(errfmt.ExitInvariantViolation, "pending_transaction", "cannot post a pending transaction before bank settlement", "Wait for the feed to settle this hold before posting.", nil)
			case "posted", "matched":
				return errfmt.New(errfmt.ExitInvariantViolation, "already_posted", fmt.Sprintf("staged transaction %s is already %s", st.ID, st.Status), "", nil)
			default:
				return errfmt.New(errfmt.ExitInvariantViolation, "invalid_staged_status", fmt.Sprintf("staged transaction %s changed status before posting", st.ID), "", nil)
			}
		}

		in, err := s.stagedPostInput(ctx, tx, ent, st, targetAccountCode, feeAccountCode, memo, fxRate)
		if err != nil {
			return err
		}
		entry, err = s.postEntryTx(ctx, tx, actor, ent, in, hashJSON(in), nil)
		if err != nil {
			return err
		}
		link := s.db.Rebind(`UPDATE staged_transactions SET matched_entry_id = ?, updated_at = ? WHERE entity_id = ? AND id = ?`)
		if _, err := tx.ExecContext(ctx, link, entry.ID, time.Now().UTC().Format(time.RFC3339), ent.ID, st.ID); err != nil {
			return fmt.Errorf("link staged transaction: %w", err)
		}
		return nil
	})
	if err != nil {
		return JournalEntry{}, err
	}
	return entry, nil
}

func (s *Service) stagedPostInput(ctx context.Context, tx *sql.Tx, ent Entity, st StagedTransaction, targetAccountCode, feeAccountCode, memo, fxRate string) (PostEntryInput, error) {
	src, _, err := s.getSourceWithCipher(ctx, tx, ent, st.SourceID)
	if err != nil {
		return PostEntryInput{}, err
	}
	if src.LedgerAccountCode == nil || *src.LedgerAccountCode == "" {
		return PostEntryInput{}, errfmt.New(errfmt.ExitConfig, "source_missing_account", fmt.Sprintf("source %q is not mapped to a ledger account", src.Name), "", nil)
	}
	bankCode := *src.LedgerAccountCode

	targetCode := strings.TrimSpace(targetAccountCode)
	if targetCode == "" && st.SuggestedAccountCode != nil {
		targetCode = *st.SuggestedAccountCode
	}
	if targetCode == "" {
		return PostEntryInput{}, errfmt.New(errfmt.ExitUsage, "account_required", "target_account_code is required (no rule suggestion found)", "", nil)
	}

	lines := buildStagedJournalLines(bankCode, targetCode, feeAccountCode, st, fxRate)
	desc := strings.TrimSpace(memo)
	if desc == "" {
		desc = strings.TrimSpace(st.CounterpartyName + " " + st.Memo)
	}
	if desc == "" {
		desc = fmt.Sprintf("Bank feed %s", st.ExternalID)
	}

	// Mint a fresh idempotency key if a prior post of this staged row was reversed and reopened.
	idemKey := "staged:" + st.ID
	var priorIdemCount int
	countIdemQ := s.db.Rebind(`SELECT COUNT(*) FROM idempotency_keys WHERE entity_id = ? AND (idem_key = ? OR idem_key LIKE ?)`)
	if err := tx.QueryRowContext(ctx, countIdemQ, ent.ID, idemKey, idemKey+":r%").Scan(&priorIdemCount); err != nil {
		return PostEntryInput{}, fmt.Errorf("count staged posting keys: %w", err)
	}
	if priorIdemCount > 0 {
		idemKey = fmt.Sprintf("%s:r%d", idemKey, priorIdemCount+1)
	}

	return PostEntryInput{
		EntryDate:      st.TransactionDate,
		EntryKind:      domain.EntryKindStandard,
		Description:    desc,
		Reference:      st.ExternalID,
		IdempotencyKey: idemKey,
		Lines:          lines,
	}, nil
}

// MatchStagedTransaction links an unmatched staged bank item to an existing posted JournalEntry
// after verifying status, posted state, source ledger account, and exact amount/direction match.
func (s *Service) MatchStagedTransaction(ctx context.Context, actor auth.Actor, entitySlug, stagedID, entryID string) (StagedTransaction, error) {
	if err := actor.Authorize(auth.PermEntryPost, entitySlug); err != nil {
		return StagedTransaction{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return StagedTransaction{}, err
	}
	st, err := s.getStagedByID(ctx, s.db.SQL, ent, stagedID)
	if err != nil {
		return StagedTransaction{}, err
	}
	switch st.Status {
	case "pending":
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "pending_transaction", "cannot match a pending transaction before bank settlement", "", nil)
	case "posted", "matched":
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "already_posted", fmt.Sprintf("staged transaction %s is already %s", st.ID, st.Status), "", nil)
	case "unmatched":
		// OK
	default:
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "invalid_staged_status", fmt.Sprintf("only unmatched staged transactions can be matched (status=%s)", st.Status), "", nil)
	}

	entry, err := s.getEntryByID(ctx, s.db.SQL, ent, entryID)
	if err != nil {
		return StagedTransaction{}, err
	}
	if entry.Status != domain.EntryStatusPosted {
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "entry_not_posted", fmt.Sprintf("journal entry %s is not posted (status=%s)", entry.ID, entry.Status), "", nil)
	}

	src, _, err := s.getSourceWithCipher(ctx, s.db.SQL, ent, st.SourceID)
	if err != nil {
		return StagedTransaction{}, err
	}

	absAmt := st.Amount.AmountMinor
	expectedDir := domain.DirectionDebit
	if absAmt < 0 {
		absAmt = -absAmt
		expectedDir = domain.DirectionCredit
	}
	hasAccount := src.LedgerAccountCode != nil && *src.LedgerAccountCode != ""
	matchedLine := false
	for _, ln := range entry.Lines {
		if hasAccount {
			if ln.AccountCode != *src.LedgerAccountCode || ln.Direction != expectedDir {
				continue
			}
		}
		if ln.Native.Currency == st.Amount.Currency && ln.Native.AmountMinor == absAmt {
			matchedLine = true
			break
		}
	}
	if !matchedLine {
		amtDisp, _ := domain.Money{AmountMinor: absAmt, Currency: st.Amount.Currency}.FormatDecimal()
		if hasAccount {
			return StagedTransaction{}, errfmt.New(
				errfmt.ExitInvariantViolation,
				"match_mismatch",
				fmt.Sprintf("journal entry #%d has no matching %s leg of %s %s on account %s", entry.EntryNumber, expectedDir, amtDisp, st.Amount.Currency, *src.LedgerAccountCode),
				"Pick a posted entry touching the source's ledger account with the same direction and exact amount.",
				nil,
			)
		}
		return StagedTransaction{}, errfmt.New(
			errfmt.ExitInvariantViolation,
			"match_mismatch",
			fmt.Sprintf("journal entry #%d has no line matching %s %s", entry.EntryNumber, amtDisp, st.Amount.Currency),
			"Pick a posted entry with the exact transaction amount and currency.",
			nil,
		)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		// Claim the SQLite writer first. Defer the link so concurrent PostgreSQL
		// matches don't both take a foreign-key lock and then try to upgrade it.
		upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'matched'
			WHERE entity_id = ? AND id = ? AND status = ?`)
		res, err := tx.ExecContext(ctx, upd, ent.ID, st.ID, st.Status)
		if err != nil {
			return fmt.Errorf("mark staged matched: %w", err)
		}
		if err := s.checkStagedUpdate(ctx, tx, ent, st.ID, res); err != nil {
			return err
		}
		if s.db.Dialect == store.DialectPostgres {
			// Serialize with other matches and the reversal's foreign-key check.
			lock := s.db.Rebind(`SELECT id FROM journal_entries WHERE entity_id = ? AND id = ? FOR UPDATE`)
			if _, err := tx.ExecContext(ctx, lock, ent.ID, entryID); err != nil {
				return fmt.Errorf("lock journal entry: %w", err)
			}
		}
		check := s.db.Rebind(`SELECT
			EXISTS (SELECT 1 FROM journal_entries WHERE entity_id = ? AND reverses_entry_id = ?),
			EXISTS (SELECT 1 FROM staged_transactions WHERE entity_id = ? AND source_id = ? AND matched_entry_id = ?)`)
		var reversed, matched bool
		if err := tx.QueryRowContext(ctx, check, ent.ID, entryID, ent.ID, st.SourceID, entryID).Scan(&reversed, &matched); err != nil {
			return fmt.Errorf("check staged match: %w", err)
		}
		if reversed {
			return errfmt.New(errfmt.ExitInvariantViolation, "already_reversed", fmt.Sprintf("entry %s has already been reversed", entryID), "", nil)
		}
		if matched {
			return errfmt.New(errfmt.ExitInvariantViolation, "entry_already_matched", fmt.Sprintf("journal entry #%d is already matched to another item from this source", entry.EntryNumber), "", nil)
		}
		link := s.db.Rebind(`UPDATE staged_transactions SET matched_entry_id = ?, updated_at = ? WHERE entity_id = ? AND id = ?`)
		if _, err := tx.ExecContext(ctx, link, entryID, now, ent.ID, st.ID); err != nil {
			return fmt.Errorf("link staged transaction: %w", err)
		}
		_, err = s.appendAuditTx(ctx, tx, actor, &ent.ID, "staged.match", "staged_transaction", st.ID, st, map[string]string{"matched_entry_id": entryID})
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
	st, err := s.getStagedByID(ctx, s.db.SQL, ent, stagedID)
	if err != nil {
		return StagedTransaction{}, err
	}
	if st.Status == "posted" || st.Status == "matched" {
		return StagedTransaction{}, errfmt.New(errfmt.ExitInvariantViolation, "already_posted", fmt.Sprintf("%s staged transaction cannot be ignored; reverse its journal entry instead", st.Status), "", nil)
	}

	now := time.Now().UTC().Format(time.RFC3339)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		upd := s.db.Rebind(`UPDATE staged_transactions SET status = 'ignored', updated_at = ?
			WHERE entity_id = ? AND id = ? AND status = ?`)
		res, err := tx.ExecContext(ctx, upd, now, ent.ID, st.ID, st.Status)
		if err != nil {
			return fmt.Errorf("mark staged ignored: %w", err)
		}
		if err := s.checkStagedUpdate(ctx, tx, ent, st.ID, res); err != nil {
			return err
		}
		_, err = s.appendAuditTx(ctx, tx, actor, &ent.ID, "staged.ignore", "staged_transaction", st.ID, st, map[string]string{"reason": reason})
		return err
	})
	if err != nil {
		return StagedTransaction{}, err
	}
	st.Status = "ignored"
	st.UpdatedAt = now
	return st, nil
}

func (s *Service) checkStagedUpdate(ctx context.Context, tx *sql.Tx, ent Entity, id string, res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("count updated staged transactions: %w", err)
	}
	if n == 1 {
		return nil
	}
	st, err := s.getStagedByID(ctx, tx, ent, id)
	if err != nil {
		return err
	}
	if st.Status == "posted" || st.Status == "matched" {
		return errfmt.New(errfmt.ExitInvariantViolation, "already_posted", fmt.Sprintf("staged transaction %s is already %s", st.ID, st.Status), "", nil)
	}
	return errfmt.New(errfmt.ExitInvariantViolation, "invalid_staged_status", fmt.Sprintf("staged transaction %s changed status during review", st.ID), "", nil)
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

func (s *Service) getSourceWithCipher(ctx context.Context, db queryRower, ent Entity, sourceID string) (Source, string, error) {
	q := s.db.Rebind(`SELECT s.id, s.entity_id, s.name, s.adapter, s.ledger_account_id, a.code, s.external_account_id,
		s.institution_name, s.account_mask, s.config_json, s.sync_cursor, s.status, s.last_synced_at, s.created_at, s.credentials_ciphertext
		FROM sources s
		LEFT JOIN accounts a ON a.id = s.ledger_account_id
		WHERE s.entity_id = ? AND (s.id = ? OR s.name = ?)`)
	var (
		src                                                                 Source
		acctID, acctCode, extID, inst, mask, cursor, lastSynced, cipherText sql.NullString
	)
	err := db.QueryRowContext(ctx, q, ent.ID, sourceID, sourceID).Scan(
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

func (s *Service) getStagedByID(ctx context.Context, db queryRower, ent Entity, stagedID string) (StagedTransaction, error) {
	q := s.db.Rebind(`SELECT st.id, st.entity_id, st.source_id, st.raw_event_id, st.external_id, st.pending_external_id, st.status, st.transaction_date,
		st.authorized_date, st.amount_minor, st.currency, st.fee_minor, st.counterparty_name, st.memo, st.suggested_account_code,
		st.suggested_rule_id, st.matched_entry_id, je.entry_number, st.proposal_id, st.fuzzy_duplicate_of, st.created_at, st.updated_at
		FROM staged_transactions st
		LEFT JOIN journal_entries je ON je.id = st.matched_entry_id
		WHERE st.entity_id = ? AND st.id = ?`)
	st, err := scanStagedTxn(db.QueryRowContext(ctx, q, ent.ID, stagedID), ent.Slug)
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
		matchNum                                                           sql.NullInt64
		amtMinor                                                           int64
		ccyStr                                                             string
	)
	if err := sc.Scan(
		&st.ID, &st.EntityID, &st.SourceID, &st.RawEventID, &st.ExternalID, &pendID, &st.Status, &st.TransactionDate,
		&authDate, &amtMinor, &ccyStr, &st.FeeMinor, &st.CounterpartyName, &st.Memo, &suggAcct,
		&suggRule, &matchEntry, &matchNum, &propID, &fuzzyDup, &st.CreatedAt, &st.UpdatedAt,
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
	if matchNum.Valid {
		v := matchNum.Int64
		st.MatchedEntryNumber = &v
	}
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
