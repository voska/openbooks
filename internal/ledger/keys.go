package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/errfmt"
)

const metaKeyEncryptionFingerprint = "encryption_key_fingerprint"

// KeyCompatibility summarizes whether the active encryption key matches the database's
// recorded key fingerprint for encrypted bank tokens and vendor TINs.
type KeyCompatibility struct {
	DatabaseFingerprint string `json:"database_fingerprint,omitempty"`
	ActiveFingerprint   string `json:"active_fingerprint,omitempty"`
	EncryptedSources    int    `json:"encrypted_sources"`
	EncryptedTINs       int    `json:"encrypted_tins"`
	Compatible          bool   `json:"compatible"`
}

// RotateKeyResult summarizes an atomic encryption key rotation across all encrypted fields.
type RotateKeyResult struct {
	PreviousFingerprint string `json:"previous_fingerprint,omitempty"`
	NewFingerprint      string `json:"new_fingerprint"`
	SourcesReencrypted  int    `json:"sources_reencrypted"`
	TINsReencrypted     int    `json:"tins_reencrypted"`
}

// GetDBMetadata returns a non-secret metadata value from db_metadata (or "" if unset).
func (s *Service) GetDBMetadata(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.SQL.QueryRowContext(ctx, s.db.Rebind(`SELECT value FROM db_metadata WHERE key = ?`), key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read db_metadata %q: %w", key, err)
	}
	return val, nil
}

// SetDBMetadata upserts a non-secret metadata value into db_metadata.
func (s *Service) SetDBMetadata(ctx context.Context, key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.SQL.ExecContext(ctx, s.db.Rebind(`
		INSERT INTO db_metadata (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`),
		key, value, now,
	)
	if err != nil {
		return fmt.Errorf("write db_metadata %q: %w", key, err)
	}
	return nil
}

// RecordKeyFingerprintIfUnset stores the non-secret encryption key fingerprint in db_metadata
// if none is recorded yet.
func (s *Service) RecordKeyFingerprintIfUnset(ctx context.Context, fp string) error {
	if fp == "" {
		return nil
	}
	cur, err := s.GetDBMetadata(ctx, metaKeyEncryptionFingerprint)
	if err != nil {
		return err
	}
	if cur != "" {
		return nil
	}
	return s.SetDBMetadata(ctx, metaKeyEncryptionFingerprint, fp)
}

// CheckKeyCompatibility checks whether the active FieldCipher matches the DB's recorded
// fingerprint and counts how many encrypted bank credentials and vendor TINs exist.
func (s *Service) CheckKeyCompatibility(ctx context.Context) (KeyCompatibility, error) {
	dbFP, err := s.GetDBMetadata(ctx, metaKeyEncryptionFingerprint)
	if err != nil {
		return KeyCompatibility{}, err
	}
	var srcCount, tinCount int
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM sources WHERE credentials_ciphertext IS NOT NULL AND credentials_ciphertext != ''`).Scan(&srcCount)
	_ = s.db.SQL.QueryRowContext(ctx, `SELECT COUNT(*) FROM counterparties WHERE encrypted_tin_blob IS NOT NULL AND encrypted_tin_blob != ''`).Scan(&tinCount)

	activeFP := s.cipher.Fingerprint()
	compatible := (dbFP == "" || activeFP == "" || dbFP == activeFP) && ((srcCount == 0 && tinCount == 0) || activeFP != "")
	return KeyCompatibility{
		DatabaseFingerprint: dbFP,
		ActiveFingerprint:   activeFP,
		EncryptedSources:    srcCount,
		EncryptedTINs:       tinCount,
		Compatible:          compatible,
	}, nil
}

// DecryptHint returns a clear, reassuring recovery hint when decryption fails or key is missing.
func (s *Service) DecryptHint(ctx context.Context) string {
	compat, err := s.CheckKeyCompatibility(ctx)
	if err == nil && compat.DatabaseFingerprint != "" {
		if compat.ActiveFingerprint == "" {
			return fmt.Sprintf("Your ledger and reports are intact, but saved bank tokens/TINs require recovery key %s. Restore it with `books auth restore-key <OBK1-...>` or re-connect bank sources.", compat.DatabaseFingerprint)
		}
		if compat.ActiveFingerprint != compat.DatabaseFingerprint {
			return fmt.Sprintf("Your ledger and reports are intact, but this database's bank tokens/TINs were encrypted with key %s (active key is %s). Run `books auth restore-key <OBK1-...>` or re-connect bank sources.", compat.DatabaseFingerprint, compat.ActiveFingerprint)
		}
	}
	return "Your ledger and reports are intact. Run `books init` or `books auth restore-key <OBK1-...>` to configure encryption for bank tokens and vendor TINs."
}

// RotateMasterKey atomically decrypts every encrypted bank credential and vendor TIN with the
// current FieldCipher, re-encrypts them with newCipher, updates db_metadata, and logs an audit event.
func (s *Service) RotateMasterKey(ctx context.Context, actor auth.Actor, newCipher *auth.FieldCipher) (RotateKeyResult, error) {
	if err := actor.Authorize(auth.PermTokenManage, ""); err != nil {
		return RotateKeyResult{}, err
	}
	if newCipher == nil {
		return RotateKeyResult{}, errfmt.New(errfmt.ExitUsage, "invalid_master_key", "new encryption key is required", "", nil)
	}

	compat, err := s.CheckKeyCompatibility(ctx)
	if err != nil {
		return RotateKeyResult{}, err
	}
	if (compat.EncryptedSources > 0 || compat.EncryptedTINs > 0) && s.cipher == nil {
		return RotateKeyResult{}, errfmt.New(errfmt.ExitConfig, "master_key_required", "cannot rotate key because the current encryption key is missing", s.DecryptHint(ctx), nil)
	}

	res := RotateKeyResult{
		PreviousFingerprint: compat.DatabaseFingerprint,
		NewFingerprint:      newCipher.Fingerprint(),
	}
	if res.PreviousFingerprint == "" && s.cipher != nil {
		res.PreviousFingerprint = s.cipher.Fingerprint()
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		type encRow struct {
			id, entityID, ct string
		}

		// 1. Re-encrypt sources.credentials_ciphertext
		var srcRows []encRow
		rows, err := tx.QueryContext(ctx, `SELECT id, entity_id, credentials_ciphertext FROM sources WHERE credentials_ciphertext IS NOT NULL AND credentials_ciphertext != ''`)
		if err != nil {
			return fmt.Errorf("select encrypted sources: %w", err)
		}
		for rows.Next() {
			var r encRow
			if err := rows.Scan(&r.id, &r.entityID, &r.ct); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan encrypted source: %w", err)
			}
			srcRows = append(srcRows, r)
		}
		_ = rows.Close()

		for _, r := range srcRows {
			aad := "source:" + r.entityID + ":" + r.id
			plain, err := s.cipher.Decrypt(r.ct, aad)
			if err != nil {
				return errfmt.New(errfmt.ExitConfig, "decrypt_failed", fmt.Sprintf("failed to decrypt source %s with current key", r.id), s.DecryptHint(ctx), err)
			}
			newCT, err := newCipher.Encrypt(plain, aad)
			if err != nil {
				return fmt.Errorf("re-encrypt source %s: %w", r.id, err)
			}
			if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE sources SET credentials_ciphertext = ? WHERE id = ?`), newCT, r.id); err != nil {
				return fmt.Errorf("update source %s ciphertext: %w", r.id, err)
			}
			res.SourcesReencrypted++
		}

		// 2. Re-encrypt counterparties.encrypted_tin_blob
		var tinRows []encRow
		trows, err := tx.QueryContext(ctx, `SELECT id, entity_id, encrypted_tin_blob FROM counterparties WHERE encrypted_tin_blob IS NOT NULL AND encrypted_tin_blob != ''`)
		if err != nil {
			return fmt.Errorf("select encrypted tins: %w", err)
		}
		for trows.Next() {
			var r encRow
			if err := trows.Scan(&r.id, &r.entityID, &r.ct); err != nil {
				_ = trows.Close()
				return fmt.Errorf("scan encrypted tin: %w", err)
			}
			tinRows = append(tinRows, r)
		}
		_ = trows.Close()

		for _, r := range tinRows {
			aad := "tin:" + r.entityID + ":" + r.id
			plain, err := s.cipher.Decrypt(r.ct, aad)
			if err != nil {
				return errfmt.New(errfmt.ExitConfig, "decrypt_failed", fmt.Sprintf("failed to decrypt counterparty %s TIN with current key", r.id), s.DecryptHint(ctx), err)
			}
			newCT, err := newCipher.Encrypt(plain, aad)
			if err != nil {
				return fmt.Errorf("re-encrypt counterparty %s tin: %w", r.id, err)
			}
			if _, err := tx.ExecContext(ctx, s.db.Rebind(`UPDATE counterparties SET encrypted_tin_blob = ? WHERE id = ?`), newCT, r.id); err != nil {
				return fmt.Errorf("update counterparty %s ciphertext: %w", r.id, err)
			}
			res.TINsReencrypted++
		}

		// 3. Record new non-secret fingerprint in db_metadata
		now := time.Now().UTC().Format(time.RFC3339Nano)
		if _, err := tx.ExecContext(ctx, s.db.Rebind(`
			INSERT INTO db_metadata (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`),
			metaKeyEncryptionFingerprint, newCipher.Fingerprint(), now,
		); err != nil {
			return fmt.Errorf("update encryption fingerprint: %w", err)
		}

		// 4. Append immutable audit event (never records secret material)
		_, err = s.appendAuditTx(ctx, tx, actor, nil, "encryption_key.rotate", "db_metadata", metaKeyEncryptionFingerprint,
			map[string]any{"fingerprint": res.PreviousFingerprint},
			res,
		)
		return err
	})
	if err != nil {
		return RotateKeyResult{}, err
	}
	s.cipher = newCipher
	return res, nil
}
