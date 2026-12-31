import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useParams, useSearchParams } from 'react-router-dom';
import { AccountPicker } from '../components/AccountPicker';
import { Drawer } from '../components/Drawer';
import { Figure } from '../components/Figure';
import {
  IconBankReview,
  IconChevron,
  IconSync,
  IconUndo,
  IconUpload,
} from '../components/Icons';
import { Segmented } from '../components/Segmented';
import { ApiError, api } from '../lib/api';
import { useApp, usePageHeader } from '../lib/appContext';
import { formatDateCompact } from '../lib/dates';
import { formatBulkPostFailure, formatCount, formatInlineMoney, moneyFromMinor } from '../lib/money';
import type {
  Account,
  IngestRecord,
  JournalEntry,
  PeriodLock,
  Source,
  StagedCounterpartyGroup,
  StagedSummary,
  StagedTransaction,
} from '../lib/types';

type QueueTab = 'unmatched' | 'pending' | 'posted' | 'matched' | 'ignored';

interface PendingAction {
  id: string;
  label: string;
  items: StagedTransaction[];
  targetAccount: string;
  kind: 'post' | 'ignore';
  timerId: number | null;
}

const UNDO_HOLD_MS = 6000;

export function QueuePage() {
  const { entity: entitySlug = '' } = useParams<{ entity: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const { entities, can, setEntityUnmatchedCount } = useApp();

  const currentEntity = useMemo(
    () => entities.find((e) => e.slug === entitySlug) ?? null,
    [entities, entitySlug],
  );
  const funcCurrency = currentEntity?.functional_currency ?? 'USD';
  const canPost = can('entry:post');
  const canSync = can('source:sync');
  const canManageRules = can('source:manage') || can('entry:post');

  const rawTab = searchParams.get('tab');
  const tab: QueueTab =
    rawTab === 'pending' || rawTab === 'posted' || rawTab === 'matched' || rawTab === 'ignored'
      ? rawTab
      : 'unmatched';

  const setTab = (next: QueueTab) => {
    setSearchParams(next === 'unmatched' ? {} : { tab: next }, { replace: true });
  };

  const [summary, setSummary] = useState<StagedSummary | null>(null);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [sources, setSources] = useState<Source[]>([]);
  const [locks, setLocks] = useState<PeriodLock[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [syncing, setSyncing] = useState(false);
  const [syncNote, setSyncNote] = useState<string | null>(null);

  const [expandedGroups, setExpandedGroups] = useState<Record<string, boolean>>({});
  const [groupRows, setGroupRows] = useState<Record<string, StagedTransaction[]>>({});
  const [groupAccountChoice, setGroupAccountChoice] = useState<Record<string, string>>({});
  const [rowAccountOverride, setRowAccountOverride] = useState<Record<string, string>>({});
  const [bulkAccountChoice, setBulkAccountChoice] = useState('');
  const [flatRows, setFlatRows] = useState<StagedTransaction[]>([]);
  const [selectedKey, setSelectedKey] = useState('');
  const [checkedIds, setCheckedIds] = useState<Record<string, boolean>>({});

  // Inspector submodes
  const [inspectorMode, setInspectorMode] = useState<'preview' | 'match' | 'rule'>('preview');
  const [matchQuery, setMatchQuery] = useState('');
  const [matchCandidates, setMatchCandidates] = useState<JournalEntry[]>([]);
  const [ruleName, setRuleName] = useState('');
  const [rulePattern, setRulePattern] = useState('');
  const [ruleAccount, setRuleAccount] = useState('');
  const [mobileInspectorOpen, setMobileInspectorOpen] = useState(false);

  // Import Statement 560px Drawer (§6)
  const [importOpen, setImportOpen] = useState(false);
  const [importSourceId, setImportSourceId] = useState('');
  const [importFilename, setImportFilename] = useState('');
  const [importRecords, setImportRecords] = useState<IngestRecord[]>([]);
  const [importParsing, setImportParsing] = useState(false);
  const [importBusy, setImportBusy] = useState(false);
  const [importError, setImportError] = useState<string | null>(null);
  const [importResult, setImportResult] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);

  // Undo hold queue — countdown uses a 6s CSS animation (zero per-frame React renders per §0)
  const [holdQueue, setHoldQueue] = useState<PendingAction[]>([]);
  const holdRef = useRef<PendingAction[]>([]);
  const mountedRef = useRef(true);
  const pickerRef = useRef<HTMLInputElement | null>(null);

  holdRef.current = holdQueue;
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const openImportDrawer = useCallback(() => {
    setImportOpen(true);
    setImportError(null);
    setImportResult(null);
    setImportRecords([]);
    setImportFilename('');
    setImportSourceId((prev) => prev || sources[0]?.id || '');
  }, [sources]);

  useEffect(() => {
    if (searchParams.get('import') === '1' && canSync) {
      openImportDrawer();
      setSearchParams(
        (prev) => {
          const p = new URLSearchParams(prev);
          p.delete('import');
          return p;
        },
        { replace: true },
      );
    }
  }, [searchParams, canSync, openImportDrawer, setSearchParams]);

  const headerBtn = useMemo(
    () =>
      canSync ? (
        <button type="button" className="btn btn-primary" onClick={openImportDrawer}>
          <IconUpload size={15} />
          <span>Import statement</span>
        </button>
      ) : null,
    [canSync, openImportDrawer],
  );
  usePageHeader(headerBtn);

  const loadGroupRows = useCallback(
    async (groupName: string) => {
      try {
        const page = await api.listStaged(entitySlug, {
          status: 'unmatched',
          counterparty: groupName,
          counterparty_filter: groupName === '',
          limit: 500,
        });
        if (!mountedRef.current) return;
        setGroupRows((prev) => ({ ...prev, [groupName]: page.staged_transactions }));
      } catch (err) {
        if (mountedRef.current) {
          setError(err instanceof ApiError ? err.detail : 'Failed to load counterparty items');
        }
      }
    },
    [entitySlug],
  );

  const loadBase = useCallback(async () => {
    if (!entitySlug) return;
    setLoading(true);
    setError(null);
    try {
      const [sumRes, acctRes, srcRes, lockRes] = await Promise.all([
        api.stagedSummary(entitySlug),
        api.listAccounts(entitySlug, false),
        api.listSources(entitySlug),
        api.listPeriodLocks(entitySlug, true),
      ]);
      if (!mountedRef.current) return;
      setSummary(sumRes);
      setAccounts(acctRes);
      setSources(srcRes);
      setLocks(lockRes);
      setEntityUnmatchedCount(entitySlug, sumRes.counts.unmatched);
      if (srcRes[0]) setImportSourceId((prev) => prev || srcRes[0]!.id);

      if (sumRes.groups.length > 0) {
        const reqGroup = new URLSearchParams(window.location.search).get('group');
        const target =
          (reqGroup !== null ? sumRes.groups.find((g) => g.counterparty_name === reqGroup) : undefined) ??
          sumRes.groups[0]!;
        setExpandedGroups({ [target.counterparty_name]: true });
        setSelectedKey(`group:${target.counterparty_name}`);
        await loadGroupRows(target.counterparty_name);
      } else {
        setExpandedGroups({});
        setSelectedKey('');
      }
    } catch (err) {
      if (mountedRef.current) {
        setError(err instanceof ApiError ? err.detail : 'Failed to load bank review');
      }
    } finally {
      if (mountedRef.current) setLoading(false);
    }
  }, [entitySlug, loadGroupRows, setEntityUnmatchedCount]);

  useEffect(() => {
    void loadBase();
  }, [loadBase]);

  useEffect(() => {
    if (tab === 'unmatched' || !entitySlug) return;
    setLoading(true);
    api
      .listStaged(entitySlug, { status: tab, limit: 200 })
      .then((page) => {
        if (!mountedRef.current) return;
        setFlatRows(page.staged_transactions);
        if (page.staged_transactions[0]) setSelectedKey(`row:${page.staged_transactions[0].id}`);
      })
      .catch((err) => {
        if (mountedRef.current) setError(err instanceof ApiError ? err.detail : 'Failed to load tab');
      })
      .finally(() => {
        if (mountedRef.current) setLoading(false);
      });
  }, [tab, entitySlug]);

  const hiddenIds = useMemo(() => {
    const s = new Set<string>();
    for (const act of holdQueue) {
      for (const it of act.items) s.add(it.id);
    }
    return s;
  }, [holdQueue]);

  const transferIdSet = useMemo(() => {
    const s = new Set<string>();
    for (const p of summary?.transfer_pairs ?? []) {
      s.add(p.outflow_staged_id);
      s.add(p.inflow_staged_id);
    }
    return s;
  }, [summary]);

  const maxLockDate = useMemo(() => {
    let max = '';
    for (const l of locks) {
      if (!l.reopened_at && l.lock_through_date > max) max = l.lock_through_date;
    }
    return max;
  }, [locks]);

  const isRowAutoPostable = useCallback(
    (r: StagedTransaction) => {
      if (hiddenIds.has(r.id)) return false;
      if (r.fuzzy_duplicate_of) return false;
      if (transferIdSet.has(r.id)) return false;
      if (r.amount.currency.toUpperCase() !== funcCurrency.toUpperCase()) return false;
      if ((r.fee_minor ?? 0) !== 0) return false;
      if (maxLockDate && r.transaction_date <= maxLockDate) return false;
      return true;
    },
    [hiddenIds, transferIdSet, funcCurrency, maxLockDate],
  );

  const flushAction = useCallback(
    async (act: PendingAction) => {
      setHoldQueue((prev) => prev.filter((x) => x.id !== act.id));
      let partialError: string | null = null;
      try {
        if (act.kind === 'post') {
          if (act.items.length === 1) {
            await api.postStaged(entitySlug, act.items[0]!.id, {
              target_account_code: act.targetAccount,
            });
          } else {
            const res = await api.bulkPostStaged(
              entitySlug,
              act.items.map((it) => ({
                staged_id: it.id,
                target_account_code: rowAccountOverride[it.id] || act.targetAccount,
              })),
            );
            partialError = formatBulkPostFailure(res);
          }
        } else {
          for (const it of act.items) {
            await api.ignoreStaged(entitySlug, it.id, 'Ignored in bank review');
          }
        }
        await loadBase();
        if (partialError && mountedRef.current) {
          setError(partialError);
        }
      } catch (err) {
        if (mountedRef.current) {
          setError(err instanceof ApiError ? err.detail : 'Action failed');
        }
      }
    },
    [entitySlug, rowAccountOverride, loadBase],
  );

  const enqueueHold = useCallback(
    (kind: 'post' | 'ignore', items: StagedTransaction[], targetAccount: string, label: string) => {
      if (items.length === 0) return;
      const act: PendingAction = {
        id: `${Date.now()}-${Math.random()}`,
        label,
        items,
        targetAccount,
        kind,
        timerId: null,
      };
      act.timerId = window.setTimeout(() => void flushAction(act), UNDO_HOLD_MS);
      setHoldQueue((prev) => [...prev, act]);
    },
    [flushAction],
  );

  const undoLatest = () => {
    const latest = holdRef.current[holdRef.current.length - 1];
    if (!latest) return;
    if (latest.timerId !== null) window.clearTimeout(latest.timerId);
    setHoldQueue((prev) => prev.slice(0, -1));
  };

  const accountMap = useMemo(() => {
    const m = new Map<string, Account>();
    for (const a of accounts) m.set(a.code, a);
    return m;
  }, [accounts]);

  const sourceMap = useMemo(() => {
    const m = new Map<string, Source>();
    for (const s of sources) m.set(s.id, s);
    return m;
  }, [sources]);

  const visibleGroups = useMemo<StagedCounterpartyGroup[]>(() => {
    if (!summary) return [];
    return summary.groups.filter((g) => {
      const rows = groupRows[g.counterparty_name];
      if (!rows) return true;
      return rows.some((r) => !hiddenIds.has(r.id));
    });
  }, [summary, groupRows, hiddenIds]);

  const checkedRows = useMemo(() => {
    const out: StagedTransaction[] = [];
    for (const list of Object.values(groupRows)) {
      for (const r of list) {
        if (checkedIds[r.id] && !hiddenIds.has(r.id)) out.push(r);
      }
    }
    return out;
  }, [groupRows, checkedIds, hiddenIds]);

  const checkedPostableRows = useMemo(
    () => checkedRows.filter(isRowAutoPostable),
    [checkedRows, isRowAutoPostable],
  );

  const navKeys = useMemo(() => {
    if (tab !== 'unmatched') {
      return flatRows.filter((r) => !hiddenIds.has(r.id)).map((r) => `row:${r.id}`);
    }
    const keys: string[] = [];
    for (const g of visibleGroups) {
      keys.push(`group:${g.counterparty_name}`);
      if (expandedGroups[g.counterparty_name]) {
        for (const r of (groupRows[g.counterparty_name] ?? []).filter((x) => !hiddenIds.has(x.id))) {
          keys.push(`row:${r.id}`);
        }
      }
    }
    return keys;
  }, [tab, flatRows, hiddenIds, visibleGroups, expandedGroups, groupRows]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const tag = (e.target as HTMLElement | null)?.tagName;
      if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || importOpen) return;
      const k = e.key.toLowerCase();
      if (k === 'j' || k === 'k') {
        e.preventDefault();
        const idx = navKeys.indexOf(selectedKey);
        const nextIdx = k === 'j' ? Math.min(navKeys.length - 1, idx + 1) : Math.max(0, idx - 1);
        if (navKeys[nextIdx]) setSelectedKey(navKeys[nextIdx]!);
      } else if (k === 'x' && selectedKey.startsWith('row:')) {
        e.preventDefault();
        const id = selectedKey.slice(4);
        setCheckedIds((prev) => ({ ...prev, [id]: !prev[id] }));
      } else if (k === 'r') {
        e.preventDefault();
        setInspectorMode('rule');
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [navKeys, selectedKey, importOpen]);

  const activeGroup = useMemo(() => {
    if (tab !== 'unmatched') return null;
    if (selectedKey.startsWith('group:')) {
      return visibleGroups.find((g) => g.counterparty_name === selectedKey.slice(6)) ?? null;
    }
    return null;
  }, [tab, selectedKey, visibleGroups]);

  const activeRow = useMemo(() => {
    if (selectedKey.startsWith('row:')) {
      const id = selectedKey.slice(4);
      if (tab !== 'unmatched') return flatRows.find((r) => r.id === id) ?? null;
      for (const list of Object.values(groupRows)) {
        const hit = list.find((r) => r.id === id);
        if (hit) return hit;
      }
    }
    if (activeGroup) {
      const list = (groupRows[activeGroup.counterparty_name] ?? []).filter((r) => !hiddenIds.has(r.id));
      return list.find(isRowAutoPostable) ?? list[0] ?? null;
    }
    return null;
  }, [selectedKey, tab, flatRows, groupRows, activeGroup, hiddenIds, isRowAutoPostable]);

  const activeTargetAccount = useMemo(() => {
    if (activeGroup) {
      return (
        groupAccountChoice[activeGroup.counterparty_name] ??
        activeGroup.suggested_account_code ??
        ''
      );
    }
    if (activeRow) {
      return (
        rowAccountOverride[activeRow.id] ??
        groupAccountChoice[activeRow.counterparty_name] ??
        activeRow.suggested_account_code ??
        ''
      );
    }
    return '';
  }, [activeGroup, activeRow, groupAccountChoice, rowAccountOverride]);

  const groupPostStats = useMemo(() => {
    if (!activeGroup) return null;
    const loaded = (groupRows[activeGroup.counterparty_name] ?? []).filter((r) => !hiddenIds.has(r.id));
    const postable = loaded.filter(isRowAutoPostable);
    const totalMinor = postable.reduce((s, r) => s + Math.abs(r.amount.amount_minor), 0);
    const skipParts: string[] = [];
    const dups = loaded.filter((r) => Boolean(r.fuzzy_duplicate_of)).length;
    const xfers = loaded.filter((r) => transferIdSet.has(r.id)).length;
    const fx = loaded.filter((r) => r.amount.currency.toUpperCase() !== funcCurrency.toUpperCase()).length;
    const fees = loaded.filter((r) => (r.fee_minor ?? 0) !== 0).length;
    const locked = maxLockDate ? loaded.filter((r) => r.transaction_date <= maxLockDate).length : 0;
    if (dups > 0) skipParts.push(`${dups} possible ${dups === 1 ? 'duplicate' : 'duplicates'}`);
    if (xfers > 0) skipParts.push(`${xfers} ${xfers === 1 ? 'transfer' : 'transfers'}`);
    if (fx > 0) skipParts.push(`${fx} foreign-currency`);
    if (fees > 0) skipParts.push(`${fees} with processor fee`);
    if (locked > 0) skipParts.push(`${locked} in locked period`);
    return {
      postable,
      totalMoney:
        loaded.length > 0
          ? moneyFromMinor(totalMinor, funcCurrency)
          : activeGroup.postable_total,
      skipText: skipParts.length > 0 ? `Skips ${skipParts.join(', ')}.` : null,
    };
  }, [activeGroup, groupRows, hiddenIds, isRowAutoPostable, transferIdSet, funcCurrency, maxLockDate]);

  const handleSyncAll = async () => {
    setSyncing(true);
    setSyncNote(null);
    setError(null);
    try {
      let added = 0;
      for (const s of sources) {
        if (s.adapter === 'ofxcsv') continue;
        const res = await api.syncSource(entitySlug, s.id);
        added += res.staged_new;
      }
      setSyncNote(`Sync complete: ${added} new transactions.`);
      await loadBase();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Sync failed');
    } finally {
      setSyncing(false);
    }
  };

  const handleStatementFile = async (file: File) => {
    setImportFilename(file.name);
    setImportError(null);
    setImportResult(null);
    setImportParsing(true);
    try {
      const text = await file.text();
      const recs = await api.parseStatement(entitySlug, {
        filename: file.name,
        content: text,
        currency: funcCurrency,
      });
      setImportRecords(recs);
    } catch (err) {
      setImportRecords([]);
      setImportError(err instanceof ApiError ? err.detail : 'Could not parse statement file');
    } finally {
      setImportParsing(false);
    }
  };

  const handleCommitImport = async () => {
    if (!importSourceId || importRecords.length === 0) return;
    setImportBusy(true);
    setImportError(null);
    try {
      const sum = await api.ingestSourceBatch(entitySlug, importSourceId, importRecords);
      setImportResult(
        `${formatCount(sum.staged_new)} new, ${formatCount(sum.duplicates_skipped)} duplicates skipped${
          sum.fuzzy_duplicates_flagged > 0
            ? `, ${formatCount(sum.fuzzy_duplicates_flagged)} possible duplicate`
            : ''
        }.`,
      );
      setImportRecords([]);
      await loadBase();
    } catch (err) {
      setImportError(err instanceof ApiError ? err.detail : 'Import failed');
    } finally {
      setImportBusy(false);
    }
  };

  const importSummary = useMemo(() => {
    let inflows = 0;
    let outflows = 0;
    for (const r of importRecords) {
      if (r.amount_minor >= 0) inflows += r.amount_minor;
      else outflows += Math.abs(r.amount_minor);
    }
    return {
      inflows: moneyFromMinor(inflows, funcCurrency),
      outflows: moneyFromMinor(outflows, funcCurrency),
    };
  }, [importRecords, funcCurrency]);

  const loadMatchCandidates = async (q: string) => {
    try {
      const page = await api.listEntries(entitySlug, { q: q.trim() || undefined, limit: 15 });
      setMatchCandidates(page.entries);
    } catch {
      setMatchCandidates([]);
    }
  };

  const handleMatchEntry = async (entryId: string) => {
    if (!activeRow) return;
    try {
      await api.matchStaged(entitySlug, activeRow.id, entryId);
      setInspectorMode('preview');
      await loadBase();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not match transaction');
    }
  };

  const handleCreateRule = async () => {
    if (!ruleName.trim() || !ruleAccount) return;
    try {
      await api.createRule(entitySlug, {
        name: ruleName.trim(),
        match_counterparty: rulePattern.trim() || undefined,
        target_account_code: ruleAccount,
      });
      setInspectorMode('preview');
      await loadBase();
    } catch (err) {
      setError(err instanceof ApiError ? err.detail : 'Could not create rule');
    }
  };

  const bulkTarget = bulkAccountChoice || activeTargetAccount;
  const bulkPostableMinor = useMemo(
    () => checkedPostableRows.reduce((s, r) => s + Math.abs(r.amount.amount_minor), 0),
    [checkedPostableRows],
  );

  const renderInspector = (inDrawer: boolean) => (
    <>
      {checkedRows.length > 0 && tab === 'unmatched' ? (
        <>
          <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }}>
            <div>
              {!inDrawer && <div className="t-card">{formatCount(checkedRows.length)} selected</div>}
              <div className="t-meta muted">
                {formatCount(checkedPostableRows.length)} eligible for bulk post
              </div>
            </div>
            <button type="button" className="btn-link t-meta" onClick={() => setCheckedIds({})}>
              Clear
            </button>
          </div>

          <div className="t-metric">
            <Figure
              money={moneyFromMinor(bulkPostableMinor, funcCurrency)}
              functionalCurrency={funcCurrency}
              showCurrency
              mode="unsigned"
            />
          </div>

          <div className="field">
            <label className="field-label">Category for selected</label>
            <AccountPicker
              accounts={accounts}
              value={bulkTarget}
              ariaLabel="Category for selected rows"
              onChange={setBulkAccountChoice}
            />
          </div>

          {canPost && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
              <button
                type="button"
                className="btn btn-primary btn-full"
                disabled={!bulkTarget || checkedPostableRows.length === 0}
                onClick={() => {
                  const totalStr = formatInlineMoney(moneyFromMinor(bulkPostableMinor, funcCurrency), funcCurrency);
                  enqueueHold(
                    'post',
                    checkedPostableRows,
                    bulkTarget,
                    `Posting ${checkedPostableRows.length} selected (${totalStr}) to ${bulkTarget}…`,
                  );
                  setCheckedIds({});
                  setMobileInspectorOpen(false);
                }}
              >
                Post {checkedPostableRows.length} to {bulkTarget || '…'},{' '}
                {formatInlineMoney(moneyFromMinor(bulkPostableMinor, funcCurrency), funcCurrency)}
              </button>
              <button
                type="button"
                className="btn btn-full"
                onClick={() => {
                  enqueueHold('ignore', checkedRows, '', `Ignoring ${checkedRows.length} selected…`);
                  setCheckedIds({});
                  setMobileInspectorOpen(false);
                }}
              >
                Ignore {checkedRows.length} selected
              </button>
            </div>
          )}
        </>
      ) : !activeGroup && !activeRow ? (
        <div className="t-meta muted">Select a counterparty or transaction to categorize and post.</div>
      ) : (
        <>
          <div>
            {!inDrawer && (
              <div className="t-card">
                {activeGroup
                  ? activeGroup.counterparty_name || '(No counterparty)'
                  : activeRow?.counterparty_name || activeRow?.memo || 'Transaction'}
              </div>
            )}
            <div className="t-meta muted">
              {activeGroup && groupPostStats
                ? `${formatCount(groupPostStats.postable.length)} ready to post`
                : activeRow
                  ? `${formatDateCompact(activeRow.transaction_date)} · ${sourceMap.get(activeRow.source_id)?.name ?? ''}`
                  : ''}
            </div>
          </div>

          {activeGroup && groupPostStats ? (
            <div className="t-metric">
              <Figure
                money={groupPostStats.totalMoney}
                functionalCurrency={funcCurrency}
                showCurrency
                mode="unsigned"
              />
            </div>
          ) : activeRow ? (
            <div className="t-metric">
              <Figure
                money={activeRow.amount}
                functionalCurrency={funcCurrency}
                showCurrency
                mode="signed"
                showPlus
              />
            </div>
          ) : null}

          {activeGroup && groupPostStats?.skipText && (
            <div className="notice notice-warning" style={{ padding: '10px 12px', fontSize: '12px' }}>
              {groupPostStats.skipText}
            </div>
          )}

          {inspectorMode === 'preview' && tab === 'unmatched' && (
            <>
              <div className="field">
                <label className="field-label">
                  {activeGroup ? 'Category for group' : 'Category'}
                </label>
                <AccountPicker
                  accounts={accounts}
                  value={activeTargetAccount}
                  inputRef={pickerRef}
                  ariaLabel="Category"
                  onChange={(code) => {
                    if (activeGroup) {
                      setGroupAccountChoice((p) => ({ ...p, [activeGroup.counterparty_name]: code }));
                    } else if (activeRow) {
                      setRowAccountOverride((p) => ({ ...p, [activeRow.id]: code }));
                    }
                  }}
                />
              </div>

              {activeRow && activeTargetAccount && (
                <div>
                  <div className="t-meta" style={{ marginBottom: '8px' }}>
                    {activeGroup
                      ? `Sample entry (${formatDateCompact(activeRow.transaction_date)})`
                      : 'Entry preview'}
                  </div>
                  <div className="inset" style={{ padding: 0, overflow: 'clip' }}>
                    <table className="lt dense" style={{ tableLayout: 'fixed', width: '100%' }}>
                      <thead>
                        <tr>
                          <th style={{ position: 'static' }}>Account</th>
                          <th className="money" style={{ position: 'static', width: '84px' }}>Dr</th>
                          <th className="money" style={{ position: 'static', width: '84px' }}>Cr</th>
                        </tr>
                      </thead>
                      <tbody>
                        {(() => {
                          const isOutflow = activeRow.amount.amount_minor < 0;
                          const absM = moneyFromMinor(Math.abs(activeRow.amount.amount_minor), activeRow.amount.currency);
                          const bankCode = sourceMap.get(activeRow.source_id)?.ledger_account_code ?? '1000';
                          const bankAcct = accountMap.get(bankCode);
                          const offAcct = accountMap.get(activeTargetAccount);
                          return (
                            <>
                              <tr>
                                <td className="t-meta truncate" style={{ color: 'var(--ink)' }}>
                                  <span className="mono muted">{isOutflow ? activeTargetAccount : bankCode}</span>{' '}
                                  {isOutflow ? offAcct?.name : bankAcct?.name}
                                </td>
                                <td className="money t-meta">
                                  <Figure money={absM} functionalCurrency={funcCurrency} showCurrency mode="unsigned" />
                                </td>
                                <td className="money" />
                              </tr>
                              <tr>
                                <td className="t-meta truncate" style={{ color: 'var(--ink)', paddingLeft: '24px' }}>
                                  <span className="mono muted">{isOutflow ? bankCode : activeTargetAccount}</span>{' '}
                                  {isOutflow ? bankAcct?.name : offAcct?.name}
                                </td>
                                <td className="money" />
                                <td className="money t-meta">
                                  <Figure money={absM} functionalCurrency={funcCurrency} showCurrency mode="unsigned" />
                                </td>
                              </tr>
                            </>
                          );
                        })()}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}

              <div style={{ display: 'flex', flexDirection: 'column', gap: '8px' }}>
                {canPost && activeGroup && groupPostStats ? (
                  <button
                    type="button"
                    className="btn btn-primary btn-full"
                    disabled={!activeTargetAccount || groupPostStats.postable.length === 0}
                    onClick={() => {
                      const amtLabel = formatInlineMoney(groupPostStats.totalMoney, funcCurrency);
                      const targetLabel = accountMap.get(activeTargetAccount)?.name || activeTargetAccount;
                      enqueueHold(
                        'post',
                        groupPostStats.postable,
                        activeTargetAccount,
                        `Posting ${groupPostStats.postable.length} to ${targetLabel} (${amtLabel})…`,
                      );
                      setMobileInspectorOpen(false);
                    }}
                  >
                    Post {groupPostStats.postable.length} to{' '}
                    {accountMap.get(activeTargetAccount)?.name || activeTargetAccount || '…'}
                  </button>
                ) : canPost && activeRow ? (
                  <button
                    type="button"
                    className="btn btn-primary btn-full"
                    disabled={!activeTargetAccount}
                    onClick={() => {
                      const targetLabel = accountMap.get(activeTargetAccount)?.name || activeTargetAccount;
                      enqueueHold(
                        'post',
                        [activeRow],
                        activeTargetAccount,
                        `Posting to ${targetLabel}…`,
                      );
                      setMobileInspectorOpen(false);
                    }}
                  >
                    Post to {accountMap.get(activeTargetAccount)?.name || activeTargetAccount || '…'}
                  </button>
                ) : null}

                {(canPost || canManageRules) && (
                  <div style={{ display: 'flex', gap: '8px' }}>
                    {!activeGroup && canPost && activeRow && (
                      <button
                        type="button"
                        className="btn"
                        style={{ flex: 1 }}
                        onClick={() => {
                          setInspectorMode('match');
                          setMatchQuery(activeRow.counterparty_name || '');
                          void loadMatchCandidates(activeRow.counterparty_name || '');
                        }}
                      >
                        Match
                      </button>
                    )}
                    {canManageRules && (
                      <button
                        type="button"
                        className="btn"
                        style={{ flex: 1 }}
                        onClick={() => {
                          setInspectorMode('rule');
                          const cp = activeGroup?.counterparty_name ?? activeRow?.counterparty_name ?? '';
                          setRuleName(cp ? `${cp} auto-rule` : 'Categorization rule');
                          setRulePattern(cp);
                          setRuleAccount(activeTargetAccount);
                        }}
                      >
                        Create rule
                      </button>
                    )}
                    {!activeGroup && canPost && activeRow && (
                      <button
                        type="button"
                        className="btn"
                        onClick={() => {
                          enqueueHold('ignore', [activeRow], '', 'Ignoring transaction…');
                          setMobileInspectorOpen(false);
                        }}
                      >
                        Ignore
                      </button>
                    )}
                  </div>
                )}
              </div>
            </>
          )}

          {inspectorMode === 'match' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span className="t-meta">Match existing journal entry</span>
                <button type="button" className="btn-link t-meta" onClick={() => setInspectorMode('preview')}>
                  Back
                </button>
              </div>
              <input
                type="search"
                className="input"
                placeholder="Search journal…"
                value={matchQuery}
                onChange={(e) => {
                  setMatchQuery(e.target.value);
                  void loadMatchCandidates(e.target.value);
                }}
              />
              <div style={{ display: 'flex', flexDirection: 'column', gap: '4px' }}>
                {matchCandidates.map((je) => (
                  <button
                    key={je.id}
                    type="button"
                    className="popover-item"
                    style={{ border: '1px solid var(--border)' }}
                    onClick={() => void handleMatchEntry(je.id)}
                  >
                    <span className="truncate">
                      <span className="mono muted">#{je.entry_number}</span> {je.description}
                    </span>
                    <span className="t-meta muted date">{formatDateCompact(je.entry_date)}</span>
                  </button>
                ))}
              </div>
            </div>
          )}

          {inspectorMode === 'rule' && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <span className="t-meta">Create categorization rule</span>
                <button type="button" className="btn-link t-meta" onClick={() => setInspectorMode('preview')}>
                  Back
                </button>
              </div>
              <div className="field">
                <label className="field-label">Rule name</label>
                <input className="input" value={ruleName} onChange={(e) => setRuleName(e.target.value)} />
              </div>
              <div className="field">
                <label className="field-label">Counterparty match</label>
                <input className="input" value={rulePattern} onChange={(e) => setRulePattern(e.target.value)} />
              </div>
              <div className="field">
                <label className="field-label">Category</label>
                <AccountPicker accounts={accounts} value={ruleAccount} onChange={setRuleAccount} />
              </div>
              <button type="button" className="btn btn-primary btn-full" onClick={() => void handleCreateRule()}>
                Save rule
              </button>
            </div>
          )}

          <div className="t-meta whisper hide-mobile" style={{ paddingTop: '8px' }}>
            <span className="mono">J / K</span> move &middot; <span className="mono">X</span> select &middot;{' '}
            <span className="mono">R</span> rule
          </div>
        </>
      )}
    </>
  );

  const latestHold = holdQueue.length > 0 ? holdQueue[holdQueue.length - 1]! : null;

  return (
    <div className="wrap-table">
      <div className="filter-bar">
        <Segmented
          options={[
            {
              value: 'unmatched',
              label: 'To review',
              count: summary ? Math.max(0, summary.counts.unmatched - hiddenIds.size) : undefined,
            },
            { value: 'pending', label: 'Pending', count: summary?.counts.pending },
            { value: 'posted', label: 'Posted' },
            { value: 'matched', label: 'Matched' },
            { value: 'ignored', label: 'Ignored' },
          ]}
          value={tab}
          onChange={setTab}
          variant="pill"
          ariaLabel="Bank review status"
        />
        <div className="filter-bar-spacer" />
        {checkedRows.length > 0 && tab === 'unmatched' && (
          <button
            type="button"
            className="btn btn-primary btn-sm"
            onClick={() => setMobileInspectorOpen(true)}
          >
            Review {formatCount(checkedRows.length)} selected
          </button>
        )}
        {syncNote && <span className="t-meta text-positive">{syncNote}</span>}
        {canSync && (
          <button type="button" className="btn btn-sm" disabled={syncing} onClick={() => void handleSyncAll()}>
            <IconSync size={14} />
            <span>{syncing ? 'Syncing…' : 'Sync feeds'}</span>
          </button>
        )}
      </div>

      {error && (
        <div className="notice notice-danger" style={{ marginBottom: '16px' }} role="alert">
          <span>{error}</span>
          <button type="button" className="btn btn-sm" onClick={() => void loadBase()}>
            Retry
          </button>
        </div>
      )}

      <div className="split-queue">
        {/* Desktop / Tablet Table Card (container query hides Category <= 719px so Description stays readable at 1200px) */}
        <div className="card hide-mobile">
          <div className="table-scroll queue-table">
            <table className="lt" style={{ tableLayout: 'fixed' }}>
              <thead>
                <tr>
                  <th style={{ width: '40px', padding: '0 8px' }} />
                  <th style={{ width: '84px', padding: '0 10px' }}>Date</th>
                  <th>Description</th>
                  <th className="money" style={{ width: '120px' }}>Amount</th>
                  <th className="col-category" style={{ width: '184px' }}>Category</th>
                </tr>
              </thead>
              <tbody>
                {loading ? (
                  Array.from({ length: 6 }).map((_, i) => (
                    <tr key={i}>
                      <td colSpan={5}><span className="skel" style={{ width: '100%' }} /></td>
                    </tr>
                  ))
                ) : tab === 'unmatched' ? (
                  visibleGroups.length === 0 ? (
                    <tr>
                      <td colSpan={5} className="muted" style={{ padding: '32px 16px' }}>
                        Bank review is clear.{' '}
                        {canSync && (
                          <button type="button" className="btn-link" onClick={openImportDrawer}>
                            Import a statement
                          </button>
                        )}
                      </td>
                    </tr>
                  ) : (
                    visibleGroups.map((g, gIdx) => {
                      const isOpen = Boolean(expandedGroups[g.counterparty_name]);
                      const gKey = `group:${g.counterparty_name}`;
                      const rows = (groupRows[g.counterparty_name] ?? []).filter((r) => !hiddenIds.has(r.id));
                      const gChoice = groupAccountChoice[g.counterparty_name] ?? g.suggested_account_code ?? '';
                      const gAcct = gChoice ? accountMap.get(gChoice) : null;
                      const netMinor = g.inflow_total.amount_minor - g.outflow_total.amount_minor;
                      const isInAndOut =
                        netMinor === 0 && g.inflow_total.amount_minor > 0 && g.outflow_total.amount_minor > 0;
                      return (
                        <Fragment key={gKey}>
                          <tr
                            aria-selected={selectedKey === gKey}
                            style={{ cursor: 'pointer' }}
                            onClick={() => {
                              setSelectedKey(gKey);
                              setInspectorMode('preview');
                              if (!expandedGroups[g.counterparty_name]) {
                                setExpandedGroups((p) => ({ ...p, [g.counterparty_name]: true }));
                                if (!groupRows[g.counterparty_name]) void loadGroupRows(g.counterparty_name);
                              }
                              if (window.innerWidth < 1200) setMobileInspectorOpen(true);
                            }}
                          >
                            <td
                              style={{ textAlign: 'center', padding: '7px 8px' }}
                              onClick={(e) => {
                                e.stopPropagation();
                                const next = !isOpen;
                                setExpandedGroups((p) => ({ ...p, [g.counterparty_name]: next }));
                                if (next && !groupRows[g.counterparty_name]) void loadGroupRows(g.counterparty_name);
                              }}
                            >
                              <IconChevron size={14} style={{ transform: isOpen ? 'rotate(0deg)' : 'rotate(-90deg)' }} />
                            </td>
                            <td style={{ padding: '7px 10px' }} />
                            <td style={{ fontWeight: 500 }}>
                              <div className="queue-desc-cell">
                                <span className="queue-desc-name">
                                  {g.counterparty_name || '(No counterparty)'}
                                </span>
                                <span className="t-meta muted num" style={{ flexShrink: 0 }}>
                                  &middot; {formatCount(g.count)}
                                </span>
                                {g.fuzzy_duplicate_count > 0 && (
                                  <span className="tag tag-warning">Duplicate?</span>
                                )}
                                {isInAndOut && (
                                  <span className="tag">In and out</span>
                                )}
                              </div>
                            </td>
                            <td className="money">
                              {isInAndOut ? (
                                <Figure
                                  money={g.outflow_total}
                                  functionalCurrency={funcCurrency}
                                  showCurrency={gIdx === 0}
                                  mode="unsigned"
                                />
                              ) : (
                                <Figure
                                  money={moneyFromMinor(netMinor, funcCurrency)}
                                  functionalCurrency={funcCurrency}
                                  showCurrency={gIdx === 0}
                                  mode="signed"
                                  showPlus
                                />
                              )}
                            </td>
                            <td className="col-category" onClick={(e) => e.stopPropagation()}>
                              {gAcct ? (
                                <div className="t-meta truncate" title={`${gAcct.code} ${gAcct.name}`}>
                                  {gAcct.name}
                                </div>
                              ) : (
                                <button
                                  type="button"
                                  className="acct-choose-btn"
                                  onClick={() => {
                                    setSelectedKey(gKey);
                                    window.requestAnimationFrame(() => pickerRef.current?.focus());
                                  }}
                                >
                                  <span>Choose category</span>
                                  <IconChevron size={13} />
                                </button>
                              )}
                            </td>
                          </tr>

                          {isOpen &&
                            rows.map((row) => {
                              const rKey = `row:${row.id}`;
                              const rChoice = rowAccountOverride[row.id] ?? gChoice;
                              const rAcct = rChoice ? accountMap.get(rChoice) : null;
                              return (
                                <tr
                                  key={rKey}
                                  aria-selected={selectedKey === rKey}
                                  style={{ cursor: 'pointer' }}
                                  onClick={() => {
                                    setSelectedKey(rKey);
                                    setInspectorMode('preview');
                                    if (window.innerWidth < 1200) setMobileInspectorOpen(true);
                                  }}
                                >
                                  <td style={{ textAlign: 'center', padding: '7px 8px' }} onClick={(e) => e.stopPropagation()}>
                                    <input
                                      type="checkbox"
                                      aria-label={`Select ${row.memo || row.counterparty_name}`}
                                      checked={Boolean(checkedIds[row.id])}
                                      onChange={(e) =>
                                        setCheckedIds((prev) => ({ ...prev, [row.id]: e.target.checked }))
                                      }
                                    />
                                  </td>
                                  <td className="date muted" style={{ padding: '7px 10px' }}>
                                    {formatDateCompact(row.transaction_date)}
                                  </td>
                                  <td>
                                    <div className="queue-desc-cell">
                                      <span className="queue-desc-name">
                                        {row.memo || row.counterparty_name}
                                      </span>
                                      {row.fuzzy_duplicate_of && (
                                        <span className="tag tag-warning">Duplicate?</span>
                                      )}
                                    </div>
                                  </td>
                                  <td className="money">
                                    <Figure
                                      money={row.amount}
                                      functionalCurrency={funcCurrency}
                                      mode="signed"
                                      showPlus
                                    />
                                  </td>
                                  <td className="col-category" onClick={(e) => e.stopPropagation()}>
                                    {rAcct ? (
                                      <div className="t-meta truncate" title={`${rAcct.code} ${rAcct.name}`}>
                                        {rAcct.name}
                                      </div>
                                    ) : (
                                      <button
                                        type="button"
                                        className="acct-choose-btn"
                                        onClick={() => {
                                          setSelectedKey(rKey);
                                          window.requestAnimationFrame(() => pickerRef.current?.focus());
                                        }}
                                      >
                                        <span>Choose category</span>
                                        <IconChevron size={13} />
                                      </button>
                                    )}
                                  </td>
                                </tr>
                              );
                            })}
                        </Fragment>
                      );
                    })
                  )
                ) : flatRows.length === 0 ? (
                  <tr>
                    <td colSpan={5} className="muted" style={{ padding: '32px 16px' }}>
                      No transactions in {tab}.
                    </td>
                  </tr>
                ) : (
                  flatRows.map((row, idx) => (
                    <tr
                      key={row.id}
                      aria-selected={selectedKey === `row:${row.id}`}
                      style={{ cursor: 'pointer' }}
                      onClick={() => {
                        setSelectedKey(`row:${row.id}`);
                        if (window.innerWidth < 1200) setMobileInspectorOpen(true);
                      }}
                    >
                      <td />
                      <td className="date muted">{formatDateCompact(row.transaction_date)}</td>
                      <td className="truncate" style={{ fontWeight: 500 }}>
                        {row.counterparty_name || row.memo}
                      </td>
                      <td className="money">
                        <Figure
                          money={row.amount}
                          functionalCurrency={funcCurrency}
                          showCurrency={idx === 0}
                          mode="signed"
                          showPlus
                        />
                      </td>
                      <td className="col-category">
                        <span className={`tag ${row.status === 'posted' ? 'tag-positive' : ''}`}>
                          {row.status.charAt(0).toUpperCase() + row.status.slice(1)}
                        </span>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>

        {/* Mobile Two-Line 60px Rows inside Card (§6) */}
        <div className="card show-mobile">
          {loading ? (
            <div style={{ padding: '16px', display: 'flex', flexDirection: 'column', gap: '10px' }}>
              <span className="skel" style={{ width: '100%', height: '24px' }} />
              <span className="skel" style={{ width: '100%', height: '24px' }} />
            </div>
          ) : tab === 'unmatched' ? (
            visibleGroups.length === 0 ? (
              <div className="muted" style={{ padding: '24px 16px' }}>
                Bank review is clear.
              </div>
            ) : (
              visibleGroups.map((g) => {
                const netMinor = g.inflow_total.amount_minor - g.outflow_total.amount_minor;
                const isInAndOut =
                  netMinor === 0 && g.inflow_total.amount_minor > 0 && g.outflow_total.amount_minor > 0;
                return (
                  <button
                    key={g.counterparty_name}
                    type="button"
                    className="mobile-row"
                    onClick={() => {
                      setSelectedKey(`group:${g.counterparty_name}`);
                      setInspectorMode('preview');
                      if (!groupRows[g.counterparty_name]) void loadGroupRows(g.counterparty_name);
                      setMobileInspectorOpen(true);
                    }}
                  >
                    <span className="mobile-row-left">
                      <span className="truncate" style={{ fontWeight: 500 }}>
                        {g.counterparty_name || '(No counterparty)'}
                      </span>
                      <span className="t-meta muted">
                        {formatCount(g.count)} {g.count === 1 ? 'item' : 'items'}
                        {g.fuzzy_duplicate_count > 0 ? ' · Duplicate?' : ''}
                        {isInAndOut ? ' · In and out' : ''}
                      </span>
                    </span>
                    <span className="mobile-row-right">
                      <span className="num" style={{ fontWeight: 500 }}>
                        {isInAndOut ? (
                          <Figure
                            money={g.outflow_total}
                            functionalCurrency={funcCurrency}
                            showCurrency
                            mode="unsigned"
                          />
                        ) : (
                          <Figure
                            money={moneyFromMinor(netMinor, funcCurrency)}
                            functionalCurrency={funcCurrency}
                            showCurrency
                            mode="signed"
                            showPlus
                          />
                        )}
                      </span>
                    </span>
                  </button>
                );
              })
            )
          ) : flatRows.length === 0 ? (
            <div className="muted" style={{ padding: '24px 16px' }}>
              No transactions in {tab}.
            </div>
          ) : (
            flatRows.map((row) => (
              <button
                key={row.id}
                type="button"
                className="mobile-row"
                onClick={() => {
                  setSelectedKey(`row:${row.id}`);
                  setMobileInspectorOpen(true);
                }}
              >
                <span className="mobile-row-left">
                  <span className="truncate" style={{ fontWeight: 500 }}>
                    {row.counterparty_name || row.memo}
                  </span>
                  <span className="t-meta muted date">{formatDateCompact(row.transaction_date)}</span>
                </span>
                <span className="mobile-row-right">
                  <span className="num" style={{ fontWeight: 500 }}>
                    <Figure money={row.amount} functionalCurrency={funcCurrency} showCurrency mode="signed" showPlus />
                  </span>
                </span>
              </button>
            ))
          )}
        </div>

        {/* Sticky Desktop Inspector Card (>=1200px only; <1200px opens in 480px Drawer) */}
        <aside className="card split-inspector split-inspector-desktop hide-mobile" aria-label="Transaction inspector">
          {renderInspector(false)}
        </aside>
      </div>

      {/* Tablet (<1200px) & Mobile (<900px) 480px Inspector Drawer — autoFocusField=false keeps AccountPicker closed */}
      <Drawer
        open={mobileInspectorOpen}
        onClose={() => setMobileInspectorOpen(false)}
        icon={<IconBankReview size={18} />}
        title={
          checkedRows.length > 0 && tab === 'unmatched'
            ? `${formatCount(checkedRows.length)} selected`
            : activeGroup
              ? activeGroup.counterparty_name || 'Transaction group'
              : activeRow?.counterparty_name || activeRow?.memo || 'Review transaction'
        }
        size={480}
        autoFocusField={false}
      >
        <div style={{ display: 'flex', flexDirection: 'column', gap: '16px' }}>
          {renderInspector(true)}
        </div>
      </Drawer>

      {/* Native <dialog> 560px Import Statement Drawer (§6 & Worth fixing #3) */}
      <Drawer
        open={importOpen}
        onClose={() => setImportOpen(false)}
        title="Import statement"
        icon={<IconUpload size={18} />}
        subtitle="CSV, OFX, QFX, or QBO"
        size={560}
        footer={
          <>
            <button type="button" className="btn" onClick={() => setImportOpen(false)}>
              Close
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={!importSourceId || importRecords.length === 0 || importBusy}
              onClick={() => void handleCommitImport()}
            >
              {importBusy
                ? 'Importing…'
                : importRecords.length > 0
                  ? `Import ${formatCount(importRecords.length)} ${importRecords.length === 1 ? 'row' : 'rows'}`
                  : 'Import'}
            </button>
          </>
        }
      >
        <div className="field">
          <label className="field-label">Destination source</label>
          <select className="select" value={importSourceId} onChange={(e) => setImportSourceId(e.target.value)}>
            {sources.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name} ({s.ledger_account_code} · {s.adapter})
              </option>
            ))}
          </select>
        </div>

        <label
          className={`dropzone ${dragOver ? 'dropzone-over' : ''}`}
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragOver(false);
            const file = e.dataTransfer.files?.[0];
            if (file) void handleStatementFile(file);
          }}
        >
          <input
            type="file"
            accept=".csv,.ofx,.qfx,.qbo,text/csv"
            className="sr-only"
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) void handleStatementFile(file);
            }}
          />
          <div style={{ fontWeight: 600 }}>
            {importFilename ? importFilename : 'Drop a statement here, or choose a file'}
          </div>
          <div className="t-meta muted" style={{ marginTop: '4px' }}>
            We&rsquo;ll skip transactions you&rsquo;ve already imported.
          </div>
        </label>

        {importParsing && <div className="t-meta muted">Parsing statement…</div>}
        {importError && <div className="notice notice-danger">{importError}</div>}
        {importResult && <div className="notice notice-positive">{importResult}</div>}

        {importRecords.length > 0 && (
          <>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline' }} className="t-meta num">
              <span><strong>{formatCount(importRecords.length)}</strong> parsed rows</span>
              <span>
                In {formatInlineMoney(importSummary.inflows, funcCurrency)} &middot; Out{' '}
                {formatInlineMoney(importSummary.outflows, funcCurrency)}
              </span>
            </div>
            <div className="card">
              <table className="lt dense">
                <thead>
                  <tr>
                    <th style={{ position: 'static', width: '92px' }}>Date</th>
                    <th style={{ position: 'static' }}>Description</th>
                    <th className="money" style={{ position: 'static', width: '112px' }}>Amount</th>
                  </tr>
                </thead>
                <tbody>
                  {importRecords.slice(0, 50).map((r) => (
                    <tr key={r.external_id}>
                      <td className="date muted">{formatDateCompact(r.transaction_date)}</td>
                      <td className="truncate" style={{ maxWidth: '240px' }}>{r.counterparty_name || r.memo}</td>
                      <td className="money">
                        <Figure
                          money={moneyFromMinor(r.amount_minor, r.currency)}
                          functionalCurrency={funcCurrency}
                          mode="signed"
                          showPlus
                        />
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </Drawer>

      {/* Undo Hold Dock (pure CSS 6s countdown animation — zero per-frame React re-renders) */}
      {latestHold && (
        <div className="undo-dock-stage" role="status" aria-live="polite">
          <div className="undo-dock">
            <div className="undo-dock-row">
              <span>{latestHold.label}</span>
              <button type="button" className="btn btn-sm" onClick={undoLatest}>
                <IconUndo size={14} />
                <span>Undo</span>
              </button>
            </div>
            <div className="undo-dock-bar">
              <div key={latestHold.id} className="undo-dock-fill" />
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
