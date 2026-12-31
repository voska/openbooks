import { useCallback, useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import { CopyButton } from '../components/CopyButton';
import { Drawer } from '../components/Drawer';
import {
  IconContacts,
  IconDocuments,
  IconDownload,
  IconJournal,
  IconLink,
  IconReceipt,
  IconReimbursements,
  IconUpload,
  IconX,
} from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact } from '../lib/dates';
import { formatCount } from '../lib/money';
import type { Attachment, Counterparty, Document, ExpenseClaim, JournalEntry } from '../lib/types';

type VaultScope = 'all' | 'unlinked';

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

function shortMime(mime: string): string {
  if (mime === 'application/pdf') return 'PDF';
  if (mime.startsWith('image/')) return mime.slice(6).toUpperCase();
  if (mime === 'text/csv') return 'CSV';
  if (mime === 'text/plain') return 'TXT';
  if (mime.includes('spreadsheet')) return 'XLSX';
  return mime.split('/')[1]?.toUpperCase() ?? mime;
}

function targetTypeLabel(t: string): string {
  const map: Record<string, string> = {
    journal_entry: 'Journal entry',
    document: 'Invoice / Bill',
    expense_claim: 'Reimbursement',
    expense_claim_line: 'Reimbursement line',
    counterparty: 'Contact',
    reconciliation: 'Reconciliation',
    staged_transaction: 'Bank transaction',
  };
  return map[t] ?? t;
}

function TargetIcon({ type }: { type: string }) {
  if (type === 'journal_entry') return <IconJournal size={14} className="muted" />;
  if (type === 'document') return <IconDocuments size={14} className="muted" />;
  if (type === 'expense_claim' || type === 'expense_claim_line') {
    return <IconReimbursements size={14} className="muted" />;
  }
  if (type === 'counterparty') return <IconContacts size={14} className="muted" />;
  return <IconLink size={14} className="muted" />;
}

export function ReceiptsPage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { can } = useApp();

  const canWrite = can('attachment:write');
  const scope: VaultScope = searchParams.get('scope') === 'unlinked' ? 'unlinked' : 'all';

  const setScope = (next: VaultScope) => {
    setSearchParams(
      (prev) => {
        const p = new URLSearchParams(prev);
        if (next === 'all') p.delete('scope');
        else p.set('scope', next);
        return p;
      },
      { replace: true },
    );
  };

  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [query, setQuery] = useState('');

  // Linkable target records (loaded lazily when opening a detail drawer)
  const [entries, setEntries] = useState<JournalEntry[]>([]);
  const [docs, setDocs] = useState<Document[]>([]);
  const [claims, setClaims] = useState<ExpenseClaim[]>([]);
  const [contacts, setContacts] = useState<Counterparty[]>([]);

  // Upload Drawer (480px)
  const [uploading, setUploading] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  const [pickedFile, setPickedFile] = useState<File | null>(null);
  const [extractedNote, setExtractedNote] = useState('');
  const [uploadBusy, setUploadBusy] = useState(false);
  const [uploadError, setUploadError] = useState<string | null>(null);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  // Detail & Preview Drawer (560px)
  const [selected, setSelected] = useState<Attachment | null>(null);
  const [previewUrl, setPreviewUrl] = useState<string | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [linkTargetType, setLinkTargetType] = useState('journal_entry');
  const [linkTargetId, setLinkTargetId] = useState('');
  const [linkBusy, setLinkBusy] = useState(false);

  const openUploadDrawer = useCallback(() => {
    setPickedFile(null);
    setExtractedNote('');
    setUploadError(null);
    setUploading(true);
  }, []);

  useEffect(() => {
    if (searchParams.get('upload') === '1' && canWrite) {
      openUploadDrawer();
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          p.delete('upload');
          return p;
        },
        { replace: true },
      );
    }
  }, [searchParams, canWrite, openUploadDrawer, setSearchParams]);

  const headerBtn = useMemo(() => {
    if (!canWrite) return null;
    return (
      <button type="button" className="btn btn-primary" onClick={openUploadDrawer}>
        <IconUpload size={15} />
        <span>Upload receipt</span>
      </button>
    );
  }, [canWrite, openUploadDrawer]);
  usePageHeader(headerBtn);

  const load = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const list = await api.listAttachments(entitySlug, scope === 'unlinked');
      setAttachments(list);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Failed to load receipts');
    } finally {
      setLoading(false);
    }
  }, [entitySlug, scope]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadLinkTargets = useCallback(async () => {
    if (!entitySlug) return;
    const [entPage, docList, claimList, cpList] = await Promise.all([
      api.listEntries(entitySlug, { limit: 40 }).catch(() => ({ entries: [], total: 0 })),
      api.listDocuments(entitySlug).catch(() => []),
      api.listExpenseClaims(entitySlug).catch(() => []),
      api.listCounterparties(entitySlug).catch(() => []),
    ]);
    setEntries(entPage.entries ?? []);
    setDocs(docList);
    setClaims(claimList);
    setContacts(cpList);
  }, [entitySlug]);

  // Authenticated Blob preview fetch & lifecycle cleanup
  useEffect(() => {
    let revokedUrl: string | null = null;
    let cancelled = false;

    if (!selected) {
      setPreviewUrl(null);
      setPreviewError(null);
      setPreviewLoading(false);
      return;
    }

    setPreviewLoading(true);
    setPreviewError(null);
    setPreviewUrl(null);

    const canPreview =
      selected.mime_type.startsWith('image/') ||
      selected.mime_type === 'application/pdf' ||
      selected.mime_type === 'text/plain' ||
      selected.mime_type === 'text/csv';

    if (canPreview) {
      api
        .fetchAttachmentBlob(entitySlug, selected.id)
        .then((blob) => {
          if (cancelled) return;
          const url = URL.createObjectURL(blob);
          revokedUrl = url;
          setPreviewUrl(url);
        })
        .catch((err) => {
          if (!cancelled) {
            setPreviewError(err instanceof ApiError ? err.detail : 'Preview unavailable');
          }
        })
        .finally(() => {
          if (!cancelled) setPreviewLoading(false);
        });
    } else {
      setPreviewLoading(false);
    }

    return () => {
      cancelled = true;
      if (revokedUrl) URL.revokeObjectURL(revokedUrl);
    };
  }, [entitySlug, selected?.id, selected?.mime_type]);

  const openDetail = async (att: Attachment) => {
    setSelected(att);
    setLinkTargetId('');
    void loadLinkTargets();
    try {
      const full = await api.getAttachment(entitySlug, att.id);
      setSelected(full);
    } catch {
      // keep list record
    }
  };

  const handleDownload = async (att: Attachment) => {
    try {
      const blob = await api.fetchAttachmentBlob(entitySlug, att.id);
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = att.original_filename;
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not download file');
    }
  };

  const handleUpload = async (e: FormEvent) => {
    e.preventDefault();
    if (!pickedFile) return;
    setUploadBusy(true);
    setUploadError(null);
    try {
      const created = await api.uploadAttachment(entitySlug, pickedFile, extractedNote);
      setUploading(false);
      await load();
      await openDetail(created);
    } catch (err) {
      setUploadError(err instanceof ApiError ? err.detail : 'Upload failed');
    } finally {
      setUploadBusy(false);
    }
  };

  const handleLink = async (e: FormEvent) => {
    e.preventDefault();
    if (!selected || !linkTargetId) return;
    setLinkBusy(true);
    setPreviewError(null);
    try {
      await api.linkAttachment(entitySlug, selected.id, linkTargetType, linkTargetId);
      setLinkTargetId('');
      const refreshed = await api.getAttachment(entitySlug, selected.id);
      setSelected(refreshed);
      await load();
    } catch (err) {
      setPreviewError(err instanceof ApiError ? err.detail : 'Could not link receipt');
    } finally {
      setLinkBusy(false);
    }
  };

  const handleUnlink = async (targetType: string, targetId: string) => {
    if (!selected) return;
    setLinkBusy(true);
    setPreviewError(null);
    try {
      await api.unlinkAttachment(entitySlug, selected.id, targetType, targetId);
      const refreshed = await api.getAttachment(entitySlug, selected.id);
      setSelected(refreshed);
      await load();
    } catch (err) {
      setPreviewError(err instanceof ApiError ? err.detail : 'Could not unlink receipt');
    } finally {
      setLinkBusy(false);
    }
  };

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return attachments;
    return attachments.filter(
      (a) =>
        a.original_filename.toLowerCase().includes(q) ||
        a.mime_type.toLowerCase().includes(q) ||
        (a.extracted_text ?? '').toLowerCase().includes(q),
    );
  }, [attachments, query]);

  const targetOptions = useMemo(() => {
    if (linkTargetType === 'journal_entry') {
      return entries.map((e) => ({
        id: e.id,
        label: `#${e.entry_number} · ${e.description} (${formatDateCompact(e.entry_date)})`,
      }));
    }
    if (linkTargetType === 'document') {
      return docs.map((d) => ({
        id: d.id,
        label: `${d.doc_number} · ${d.counterparty_name || d.doc_type}`,
      }));
    }
    if (linkTargetType === 'expense_claim') {
      return claims.map((c) => ({
        id: c.id,
        label: `Claim #${c.claim_number} · ${c.title} (${c.claimant})`,
      }));
    }
    if (linkTargetType === 'counterparty') {
      return contacts.map((c) => ({
        id: c.id,
        label: `${c.name} (${c.code})`,
      }));
    }
    return [];
  }, [linkTargetType, entries, docs, claims, contacts]);

  const resolveLinkLabel = (targetType: string, targetId: string): string => {
    if (targetType === 'journal_entry') {
      const e = entries.find((x) => x.id === targetId);
      if (e) return `#${e.entry_number} ${e.description}`;
    }
    if (targetType === 'document') {
      const d = docs.find((x) => x.id === targetId);
      if (d) return `${d.doc_number} · ${d.counterparty_name ?? ''}`;
    }
    if (targetType === 'expense_claim') {
      const c = claims.find((x) => x.id === targetId);
      if (c) return `Claim #${c.claim_number} · ${c.title}`;
    }
    if (targetType === 'counterparty') {
      const cp = contacts.find((x) => x.id === targetId);
      if (cp) return cp.name;
    }
    return targetId.slice(0, 12);
  };

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            { value: 'all', label: 'All files' },
            { value: 'unlinked', label: 'Unlinked' },
          ]}
          value={scope}
          onChange={setScope}
          variant="pill"
          ariaLabel="Filter receipts by link state"
        />
        <input
          type="search"
          className="input mobile-search-full"
          placeholder="Search filename or OCR text…"
          aria-label="Search receipts"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ width: '250px' }}
        />
        <div className="filter-bar-spacer hide-mobile" />
        {!loading && (
          <span className="t-meta muted">
            {formatCount(filtered.length)} {filtered.length === 1 ? 'file' : 'files'}
          </span>
        )}
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void load()}>
            Retry
          </button>
        </div>
      )}

      {/* Desktop Table inside Card */}
      <div className="card hide-mobile">
        <div className="table-scroll">
          <table className="lt">
            <thead>
              <tr>
                <th>Filename</th>
                <th style={{ width: '88px' }}>Type</th>
                <th style={{ width: '96px' }}>Size</th>
                <th className="col-date">Uploaded</th>
                <th style={{ width: '168px' }}>Linked to</th>
                <th style={{ width: '104px' }} />
              </tr>
            </thead>
            <tbody>
              {loading ? (
                Array.from({ length: 4 }).map((_, i) => (
                  <tr key={i}>
                    <td colSpan={6}><span className="skel" style={{ width: '100%' }} /></td>
                  </tr>
                ))
              ) : filtered.length === 0 ? (
                <tr>
                  <td colSpan={6} style={{ padding: '36px 16px' }}>
                    <div style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: '10px' }}>
                      <span className="muted">
                        {scope === 'unlinked'
                          ? 'Every uploaded receipt is linked to a record.'
                          : 'No receipts or supporting documents uploaded yet.'}
                      </span>
                      {canWrite && (
                        <button type="button" className="btn btn-sm" onClick={openUploadDrawer}>
                          <IconUpload size={14} />
                          <span>Upload receipt</span>
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              ) : (
                filtered.map((att) => {
                  const links = att.links ?? [];
                  const linkCount = links.length;
                  const linkSummary =
                    linkCount === 1
                      ? targetTypeLabel(links[0]!.target_type)
                      : linkCount > 1
                        ? `${formatCount(linkCount)} records`
                        : 'Unlinked';
                  return (
                    <tr
                      key={att.id}
                      aria-selected={selected?.id === att.id}
                      style={{ cursor: 'pointer' }}
                      onClick={() => void openDetail(att)}
                    >
                      <td>
                        <div className="truncate" style={{ fontWeight: 500 }}>{att.original_filename}</div>
                        {att.extracted_text && (
                          <div className="t-meta muted truncate">{att.extracted_text}</div>
                        )}
                      </td>
                      <td className="mono muted">{shortMime(att.mime_type)}</td>
                      <td className="t-meta muted num">{formatBytes(att.byte_size)}</td>
                      <td className="date muted">{formatDateCompact(att.created_at)}</td>
                      <td>
                        {linkCount > 0 ? (
                          <span className="tag tag-positive">{linkSummary}</span>
                        ) : (
                          <span className="tag tag-warning">Unlinked</span>
                        )}
                      </td>
                      <td style={{ textAlign: 'right' }} onClick={(e) => e.stopPropagation()}>
                        <button
                          type="button"
                          className="btn-link t-meta row-hover-action"
                          onClick={() => void handleDownload(att)}
                        >
                          Download
                        </button>
                      </td>
                    </tr>
                  );
                })
              )}
            </tbody>
          </table>
        </div>
      </div>

      {/* Mobile Cards */}
      <div className="card show-mobile">
        {loading ? (
          <div style={{ padding: '16px' }}>
            <span className="skel" style={{ width: '100%', height: '24px' }} />
          </div>
        ) : filtered.length === 0 ? (
          <div className="muted" style={{ padding: '24px 16px' }}>
            No receipts in this view.
          </div>
        ) : (
          filtered.map((att) => {
            const links = att.links ?? [];
            const linkCount = links.length;
            const linkSummary =
              linkCount === 1
                ? targetTypeLabel(links[0]!.target_type)
                : linkCount > 1
                  ? `${linkCount} records`
                  : 'Unlinked';
            return (
              <button
                key={att.id}
                type="button"
                className="mobile-row"
                onClick={() => void openDetail(att)}
              >
                <div className="mobile-row-left">
                  <span className="truncate" style={{ fontWeight: 500 }}>{att.original_filename}</span>
                  <span className="t-meta muted">
                    <span className="mono">{shortMime(att.mime_type)}</span> &middot; {formatBytes(att.byte_size)}
                  </span>
                </div>
                <div className="mobile-row-right">
                  <span className={`tag ${linkCount > 0 ? 'tag-positive' : 'tag-warning'}`}>
                    {linkSummary}
                  </span>
                  <span className="t-meta muted date">{formatDateCompact(att.created_at)}</span>
                </div>
              </button>
            );
          })
        )}
      </div>

      {/* 560px Receipt Preview & Links Drawer */}
      <Drawer
        open={Boolean(selected)}
        onClose={() => setSelected(null)}
        title={selected?.original_filename ?? ''}
        subtitle={
          selected
            ? `${shortMime(selected.mime_type)} · ${formatBytes(selected.byte_size)} · ${formatDateCompact(selected.created_at)}`
            : ''
        }
        icon={<IconReceipt size={18} />}
        size={560}
        autoFocusField={false}
        footer={
          selected ? (
            <>
              <button
                type="button"
                className="btn"
                onClick={() => void handleDownload(selected)}
              >
                <IconDownload size={15} />
                <span>Download</span>
              </button>
              <button type="button" className="btn" onClick={() => setSelected(null)}>
                Close
              </button>
            </>
          ) : undefined
        }
      >
        {selected && (
          <>
            {previewError && (
              <div className="notice notice-danger" role="alert">
                {previewError}
              </div>
            )}

            {/* Inline Preview Frame */}
            {previewLoading ? (
              <span className="skel" style={{ width: '100%', height: '220px', borderRadius: 'var(--r-control)' }} />
            ) : previewUrl && selected.mime_type.startsWith('image/') ? (
              <div className="receipt-preview-box">
                <img
                  src={previewUrl}
                  alt={selected.original_filename}
                  style={{ maxWidth: '100%', maxHeight: '320px', display: 'block', margin: '0 auto', borderRadius: '6px' }}
                />
              </div>
            ) : previewUrl && selected.mime_type === 'application/pdf' ? (
              <div className="receipt-preview-box" style={{ padding: 0, overflow: 'hidden' }}>
                <iframe
                  src={previewUrl}
                  title={selected.original_filename}
                  style={{ width: '100%', height: '320px', border: 0, display: 'block' }}
                />
              </div>
            ) : (
              <div className="drawer-section-box t-meta muted">
                Content-addressed file stored cleanly. Use Download below to inspect locally.
              </div>
            )}

            {/* SHA-256 & OCR metadata */}
            <div className="detail-kv-grid">
              <div>
                <div className="t-meta muted">SHA-256 digest</div>
                <div style={{ display: 'flex', alignItems: 'center', gap: '6px', marginTop: '2px' }}>
                  <code className="mono">{selected.sha256.slice(0, 16)}…</code>
                  <CopyButton value={selected.sha256} label="Copy" />
                </div>
              </div>
              <div>
                <div className="t-meta muted">Uploaded by</div>
                <div className="t-body" style={{ marginTop: '2px' }}>{selected.uploaded_by}</div>
              </div>
            </div>

            {selected.extracted_text && (
              <div className="drawer-section-box">
                <div className="t-meta muted" style={{ marginBottom: '4px' }}>Extracted notes / OCR</div>
                <div className="t-body" style={{ whiteSpace: 'pre-wrap' }}>{selected.extracted_text}</div>
              </div>
            )}

            {/* Links Section */}
            <div>
              <div className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)', marginBottom: '8px' }}>
                Linked records ({formatCount(selected.links?.length ?? 0)})
              </div>

              {selected.links && selected.links.length > 0 ? (
                <div className="card" style={{ marginBottom: '12px' }}>
                  <div className="home-list">
                    {selected.links.map((lk) => (
                      <div key={`${lk.target_type}:${lk.target_id}`} className="home-list-row" style={{ cursor: 'default' }}>
                        <span style={{ display: 'inline-flex', alignItems: 'center', gap: '8px', minWidth: 0 }}>
                          <TargetIcon type={lk.target_type} />
                          <span style={{ minWidth: 0 }}>
                            <span className="t-meta muted" style={{ marginRight: '6px' }}>
                              {targetTypeLabel(lk.target_type)}
                            </span>
                            <span className="truncate">{resolveLinkLabel(lk.target_type, lk.target_id)}</span>
                          </span>
                        </span>
                        {canWrite && (
                          <button
                            type="button"
                            className="icon-btn"
                            style={{ width: '28px', height: '28px' }}
                            title="Unlink"
                            aria-label={`Unlink ${targetTypeLabel(lk.target_type)}`}
                            disabled={linkBusy}
                            onClick={() => void handleUnlink(lk.target_type, lk.target_id)}
                          >
                            <IconX size={14} />
                          </button>
                        )}
                      </div>
                    ))}
                  </div>
                </div>
              ) : (
                <div className="t-meta muted" style={{ marginBottom: '12px' }}>
                  Not attached to any ledger record yet.
                </div>
              )}

              {canWrite && (
                <form onSubmit={handleLink} className="drawer-section-box" style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
                  <div className="t-meta" style={{ fontWeight: 600, color: 'var(--ink)' }}>
                    Link to record
                  </div>
                  <div className="drawer-form-grid-2">
                    <div className="field">
                      <label className="field-label">Record type</label>
                      <select
                        className="select"
                        value={linkTargetType}
                        onChange={(e) => {
                          setLinkTargetType(e.target.value);
                          setLinkTargetId('');
                        }}
                      >
                        <option value="journal_entry">Journal entry</option>
                        <option value="document">Invoice / Bill</option>
                        <option value="expense_claim">Reimbursement</option>
                        <option value="counterparty">Contact</option>
                      </select>
                    </div>
                    <div className="field">
                      <label className="field-label">Record</label>
                      <select
                        className="select"
                        required
                        value={linkTargetId}
                        onChange={(e) => setLinkTargetId(e.target.value)}
                      >
                        <option value="">Choose record…</option>
                        {targetOptions.map((o) => (
                          <option key={o.id} value={o.id}>
                            {o.label}
                          </option>
                        ))}
                      </select>
                    </div>
                  </div>
                  <div>
                    <button type="submit" className="btn btn-sm" disabled={linkBusy || !linkTargetId}>
                      <IconLink size={14} />
                      <span>{linkBusy ? 'Linking…' : 'Link receipt'}</span>
                    </button>
                  </div>
                </form>
              )}
            </div>
          </>
        )}
      </Drawer>

      {/* 480px Upload Receipt Drawer */}
      <Drawer
        open={uploading}
        onClose={() => setUploading(false)}
        title="Upload receipt"
        subtitle="PDF, image, or spreadsheet, up to 25 MB"
        icon={<IconReceipt size={18} />}
        size={480}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setUploading(false)}>
              Cancel
            </button>
            <button
              type="submit"
              form="obk-upload-receipt-form"
              className="btn btn-primary"
              disabled={!pickedFile || uploadBusy}
            >
              {uploadBusy ? 'Uploading…' : 'Upload file'}
            </button>
          </>
        }
      >
        <form id="obk-upload-receipt-form" onSubmit={handleUpload} style={{ display: 'flex', flexDirection: 'column', gap: '14px' }}>
          {uploadError && (
            <div className="notice notice-danger" role="alert">
              {uploadError}
            </div>
          )}

          <div
            className={`dropzone ${dragOver ? 'dropzone-over' : ''}`}
            role="button"
            tabIndex={0}
            onClick={() => fileInputRef.current?.click()}
            onKeyDown={(e) => {
              if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                fileInputRef.current?.click();
              }
            }}
            onDragOver={(e) => {
              e.preventDefault();
              setDragOver(true);
            }}
            onDragLeave={() => setDragOver(false)}
            onDrop={(e) => {
              e.preventDefault();
              setDragOver(false);
              const f = e.dataTransfer.files?.[0];
              if (f) setPickedFile(f);
            }}
          >
            <input
              ref={fileInputRef}
              type="file"
              accept=".pdf,.png,.jpg,.jpeg,.webp,.heic,.tif,.tiff,.csv,.txt,.json,.xml,.xlsx"
              style={{ display: 'none' }}
              onChange={(e) => {
                const f = e.target.files?.[0];
                if (f) setPickedFile(f);
              }}
            />
            <IconUpload size={22} className="muted" style={{ marginBottom: '8px' }} />
            <div style={{ fontWeight: 500 }}>
              {pickedFile ? pickedFile.name : 'Drop a receipt or click to browse'}
            </div>
            <div className="t-meta muted" style={{ marginTop: '4px' }}>
              {pickedFile
                ? `${shortMime(pickedFile.type || 'application/octet-stream')} · ${formatBytes(pickedFile.size)}`
                : 'PDF, PNG, JPEG, WebP, CSV, TXT, or XLSX'}
            </div>
          </div>

          <div className="field">
            <label className="field-label">Notes or extracted text (optional)</label>
            <textarea
              className="textarea"
              rows={3}
              placeholder="Vendor, invoice number, or search note…"
              value={extractedNote}
              onChange={(e) => setExtractedNote(e.target.value)}
            />
          </div>
        </form>
      </Drawer>
    </div>
  );
}
