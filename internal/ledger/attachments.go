package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/voska/openbooks/internal/auth"
	"github.com/voska/openbooks/internal/blobs"
	"github.com/voska/openbooks/internal/domain"
	"github.com/voska/openbooks/internal/errfmt"
)

// Attachment represents metadata for one content-addressed receipt, invoice, or statement blob.
type Attachment struct {
	ID               string           `json:"id"`
	EntityID         string           `json:"entity_id"`
	EntitySlug       string           `json:"entity_slug,omitempty"`
	SHA256           string           `json:"sha256"`
	MIMEType         string           `json:"mime_type"`
	ByteSize         int64            `json:"byte_size"`
	OriginalFilename string           `json:"original_filename"`
	StorageKey       string           `json:"storage_key"`
	ExtractedText    *string          `json:"extracted_text,omitempty"`
	UploadedBy       string           `json:"uploaded_by"`
	CreatedAt        string           `json:"created_at"`
	Links            []AttachmentLink `json:"links,omitempty"`
}

// AttachmentLink connects an immutable attachment to one accounting resource.
type AttachmentLink struct {
	AttachmentID string `json:"attachment_id"`
	TargetType   string `json:"target_type"`
	TargetID     string `json:"target_id"`
	CreatedBy    string `json:"created_by"`
	CreatedAt    string `json:"created_at"`
}

var validLinkTargets = []string{
	"journal_entry",
	"expense_claim",
	"expense_claim_line",
	"reconciliation",
	"document",
	"counterparty",
	"staged_transaction",
}

// UploadAttachment streams and deduplicates a file into the configured BlobStore
// and records its metadata row in SQL.
func (s *Service) UploadAttachment(ctx context.Context, actor auth.Actor, entitySlug, filename, mimeType, extractedText string, r io.Reader) (Attachment, error) {
	if err := actor.Authorize(auth.PermAttachmentWrite, entitySlug); err != nil {
		return Attachment{}, err
	}
	if s.blobs == nil {
		return Attachment{}, errfmt.New(errfmt.ExitConfig, "blob_store_unconfigured", "blob storage is not configured", "Configure --blobs ./blobs or S3/RustFS credentials.", nil)
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Attachment{}, err
	}

	safeName := blobs.SanitizeFilename(filename)
	putRes, err := s.blobs.Put(ctx, r, safeName, mimeType)
	if err != nil {
		if errors.Is(err, blobs.ErrTooLarge) || errors.Is(err, blobs.ErrUnsupportedMIME) {
			return Attachment{}, errfmt.New(errfmt.ExitUsage, "invalid_attachment", err.Error(), "", err)
		}
		return Attachment{}, fmt.Errorf("store blob: %w", err)
	}

	// Deduplicate by (entity_id, sha256): if already uploaded for this entity, return existing record.
	var existingID string
	checkQ := s.db.Rebind(`SELECT id FROM attachments WHERE entity_id = ? AND sha256 = ?`)
	if err := s.db.SQL.QueryRowContext(ctx, checkQ, ent.ID, putRes.SHA256).Scan(&existingID); err == nil {
		return s.getAttachmentByID(ctx, ent, existingID)
	}

	var extPtr *string
	if t := strings.TrimSpace(extractedText); t != "" {
		extPtr = &t
	}

	att := Attachment{
		ID:               domain.NewID().String(),
		EntityID:         ent.ID,
		EntitySlug:       ent.Slug,
		SHA256:           putRes.SHA256,
		MIMEType:         putRes.MIMEType,
		ByteSize:         putRes.ByteSize,
		OriginalFilename: safeName,
		StorageKey:       putRes.StorageKey,
		ExtractedText:    extPtr,
		UploadedBy:       actor.ID,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO attachments
			(id, entity_id, sha256, mime_type, byte_size, original_filename, storage_key, extracted_text, uploaded_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q,
			att.ID, att.EntityID, att.SHA256, att.MIMEType, att.ByteSize,
			att.OriginalFilename, att.StorageKey, att.ExtractedText, att.UploadedBy, att.CreatedAt,
		); err != nil {
			return mapDBErr(fmt.Errorf("insert attachment: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "attachment.upload", "attachment", att.ID, nil, att)
		return err
	})
	if err != nil {
		return Attachment{}, err
	}
	return att, nil
}

// GetAttachment fetches attachment metadata and its links.
func (s *Service) GetAttachment(ctx context.Context, actor auth.Actor, entitySlug, id string) (Attachment, error) {
	if err := actor.Authorize(auth.PermAttachmentRead, entitySlug); err != nil {
		return Attachment{}, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return Attachment{}, err
	}
	return s.getAttachmentByID(ctx, ent, id)
}

// OpenAttachment authorizes access and opens the raw blob content stream.
func (s *Service) OpenAttachment(ctx context.Context, actor auth.Actor, entitySlug, id string) (Attachment, io.ReadCloser, error) {
	if s.blobs == nil {
		return Attachment{}, nil, errfmt.New(errfmt.ExitConfig, "blob_store_unconfigured", "blob storage is not configured", "", nil)
	}
	att, err := s.GetAttachment(ctx, actor, entitySlug, id)
	if err != nil {
		return Attachment{}, nil, err
	}
	rc, err := s.blobs.Get(ctx, att.StorageKey)
	if err != nil {
		if errors.Is(err, blobs.ErrNotFound) {
			return Attachment{}, nil, errfmt.New(errfmt.ExitNotFound, "blob_missing", err.Error(), "", err)
		}
		return Attachment{}, nil, fmt.Errorf("open blob %s: %w", att.StorageKey, err)
	}
	return att, rc, nil
}

// ListAttachments lists attachments for an entity, optionally filtering to unlinked receipt inbox items.
func (s *Service) ListAttachments(ctx context.Context, actor auth.Actor, entitySlug string, unlinkedOnly bool) ([]Attachment, error) {
	if err := actor.Authorize(auth.PermAttachmentRead, entitySlug); err != nil {
		return nil, err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return nil, err
	}
	query := `SELECT a.id, a.entity_id, a.sha256, a.mime_type, a.byte_size, a.original_filename, a.storage_key, a.extracted_text, a.uploaded_by, a.created_at
		FROM attachments a WHERE a.entity_id = ?`
	if unlinkedOnly {
		query += ` AND NOT EXISTS (SELECT 1 FROM attachment_links l WHERE l.attachment_id = a.id)`
	}
	query += ` ORDER BY a.created_at DESC`

	rows, err := s.db.SQL.QueryContext(ctx, s.db.Rebind(query), ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Attachment, 0)
	for rows.Next() {
		att, err := scanAttachment(rows, ent.Slug)
		if err != nil {
			return nil, err
		}
		out = append(out, att)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attachments: %w", err)
	}
	if len(out) == 0 || unlinkedOnly {
		return out, nil
	}

	// Populate links for all returned attachments in a single query.
	linkQ := s.db.Rebind(`SELECT attachment_id, target_type, target_id, created_by, created_at
		FROM attachment_links WHERE entity_id = ? ORDER BY created_at ASC`)
	lRows, err := s.db.SQL.QueryContext(ctx, linkQ, ent.ID)
	if err != nil {
		return nil, fmt.Errorf("list attachment links: %w", err)
	}
	defer func() { _ = lRows.Close() }()

	linksByAtt := make(map[string][]AttachmentLink)
	for lRows.Next() {
		var lk AttachmentLink
		if err := lRows.Scan(&lk.AttachmentID, &lk.TargetType, &lk.TargetID, &lk.CreatedBy, &lk.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan attachment link: %w", err)
		}
		linksByAtt[lk.AttachmentID] = append(linksByAtt[lk.AttachmentID], lk)
	}
	if err := lRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attachment links: %w", err)
	}
	for i := range out {
		if links := linksByAtt[out[i].ID]; len(links) > 0 {
			out[i].Links = links
		}
	}
	return out, nil
}

// LinkAttachment associates an attachment with a journal entry, claim line, reconciliation, etc.
func (s *Service) LinkAttachment(ctx context.Context, actor auth.Actor, entitySlug, attachmentID, targetType, targetID string) (AttachmentLink, error) {
	if err := actor.Authorize(auth.PermAttachmentWrite, entitySlug); err != nil {
		return AttachmentLink{}, err
	}
	if !slices.Contains(validLinkTargets, targetType) {
		return AttachmentLink{}, errfmt.New(errfmt.ExitUsage, "invalid_target_type", fmt.Sprintf("unsupported attachment link target_type %q", targetType), "", nil)
	}
	if strings.TrimSpace(targetID) == "" {
		return AttachmentLink{}, errfmt.New(errfmt.ExitUsage, "invalid_target_id", "target_id is required", "", nil)
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return AttachmentLink{}, err
	}
	if _, err := s.getAttachmentByID(ctx, ent, attachmentID); err != nil {
		return AttachmentLink{}, err
	}

	link := AttachmentLink{
		AttachmentID: attachmentID,
		TargetType:   targetType,
		TargetID:     strings.TrimSpace(targetID),
		CreatedBy:    actor.ID,
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
	}

	err = s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`INSERT INTO attachment_links (attachment_id, entity_id, target_type, target_id, created_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?)`)
		if _, err := tx.ExecContext(ctx, q, link.AttachmentID, ent.ID, link.TargetType, link.TargetID, link.CreatedBy, link.CreatedAt); err != nil {
			return mapDBErr(fmt.Errorf("link attachment: %w", err))
		}
		_, err := s.appendAuditTx(ctx, tx, actor, &ent.ID, "attachment.link", "attachment", attachmentID, nil, link)
		return err
	})
	if err != nil {
		return AttachmentLink{}, err
	}
	return link, nil
}

// UnlinkAttachment removes an attachment link without deleting the underlying immutable blob.
func (s *Service) UnlinkAttachment(ctx context.Context, actor auth.Actor, entitySlug, attachmentID, targetType, targetID string) error {
	if err := actor.Authorize(auth.PermAttachmentWrite, entitySlug); err != nil {
		return err
	}
	ent, err := s.getEntityBySlug(ctx, s.db.SQL, entitySlug)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		q := s.db.Rebind(`DELETE FROM attachment_links WHERE entity_id = ? AND attachment_id = ? AND target_type = ? AND target_id = ?`)
		res, err := tx.ExecContext(ctx, q, ent.ID, attachmentID, targetType, targetID)
		if err != nil {
			return fmt.Errorf("unlink attachment: %w", err)
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return errfmt.New(errfmt.ExitNotFound, "link_not_found", "attachment link not found", "", nil)
		}
		_, err = s.appendAuditTx(ctx, tx, actor, &ent.ID, "attachment.unlink", "attachment", attachmentID, map[string]string{"target_type": targetType, "target_id": targetID}, nil)
		return err
	})
}

func (s *Service) getAttachmentByID(ctx context.Context, ent Entity, id string) (Attachment, error) {
	q := s.db.Rebind(`SELECT id, entity_id, sha256, mime_type, byte_size, original_filename, storage_key, extracted_text, uploaded_by, created_at
		FROM attachments WHERE entity_id = ? AND id = ?`)
	att, err := scanAttachment(s.db.SQL.QueryRowContext(ctx, q, ent.ID, id), ent.Slug)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, errfmt.New(errfmt.ExitNotFound, "attachment_not_found", fmt.Sprintf("attachment %q not found", id), "", err)
	}
	if err != nil {
		return Attachment{}, fmt.Errorf("lookup attachment: %w", err)
	}

	lq := s.db.Rebind(`SELECT attachment_id, target_type, target_id, created_by, created_at FROM attachment_links WHERE entity_id = ? AND attachment_id = ? ORDER BY created_at`)
	rows, err := s.db.SQL.QueryContext(ctx, lq, ent.ID, att.ID)
	if err != nil {
		return Attachment{}, fmt.Errorf("query attachment links: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var l AttachmentLink
		if err := rows.Scan(&l.AttachmentID, &l.TargetType, &l.TargetID, &l.CreatedBy, &l.CreatedAt); err != nil {
			return Attachment{}, fmt.Errorf("scan attachment link: %w", err)
		}
		att.Links = append(att.Links, l)
	}
	if err := rows.Err(); err != nil {
		return Attachment{}, fmt.Errorf("iterate attachment links: %w", err)
	}
	return att, nil
}

func scanAttachment(sc scanner, entitySlug string) (Attachment, error) {
	var (
		a   Attachment
		ext sql.NullString
	)
	if err := sc.Scan(&a.ID, &a.EntityID, &a.SHA256, &a.MIMEType, &a.ByteSize, &a.OriginalFilename, &a.StorageKey, &ext, &a.UploadedBy, &a.CreatedAt); err != nil {
		return Attachment{}, err
	}
	a.EntitySlug = entitySlug
	a.ExtractedText = nullStrPtr(ext)
	return a, nil
}
