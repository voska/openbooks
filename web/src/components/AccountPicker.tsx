import { useEffect, useMemo, useRef, useState } from 'react';
import type { Account } from '../lib/types';
import { IconChevron } from './Icons';

export interface AccountPickerProps {
  accounts: Account[];
  value: string;
  onChange: (code: string) => void;
  placeholder?: string;
  allowAll?: boolean;
  allLabel?: string;
  disabled?: boolean;
  inputRef?: React.RefObject<HTMLInputElement | null>;
  onCommit?: (code: string) => void;
  excludeAccountCodes?: string[];
  ariaLabel?: string;
}

export function AccountPicker({
  accounts,
  value,
  onChange,
  placeholder = 'Choose account…',
  allowAll = false,
  allLabel = 'All accounts',
  disabled = false,
  inputRef,
  onCommit,
  excludeAccountCodes,
  ariaLabel = 'Account',
}: AccountPickerProps) {
  const internalRef = useRef<HTMLInputElement | null>(null);
  const ref = inputRef ?? internalRef;
  const containerRef = useRef<HTMLDivElement | null>(null);
  const listRef = useRef<HTMLDivElement | null>(null);

  const excludeKey = (excludeAccountCodes ?? []).join('|');
  const excludedSet = useMemo(
    () => new Set(excludeKey ? excludeKey.split('|') : []),
    [excludeKey],
  );
  const selected = useMemo(() => accounts.find((a) => a.code === value) ?? null, [accounts, value]);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [highlightIdx, setHighlightIdx] = useState(-1);

  const activeAccounts = useMemo(
    () => accounts.filter((a) => a.is_active && !excludedSet.has(a.code)),
    [accounts, excludedSet],
  );

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    const matched = q
      ? activeAccounts.filter(
          (a) =>
            a.code.toLowerCase().includes(q) ||
            a.name.toLowerCase().includes(q) ||
            a.account_type.toLowerCase().includes(q),
        )
      : activeAccounts;
    return matched.slice(0, 80);
  }, [activeAccounts, query]);

  const entries = useMemo(() => {
    const items: Array<{ code: string; name: string; type: string }> = [];
    if (allowAll && (!query.trim() || allLabel.toLowerCase().includes(query.trim().toLowerCase()))) {
      items.push({ code: '', name: allLabel, type: '' });
    }
    for (const a of filtered) {
      items.push({ code: a.code, name: a.name, type: a.account_type });
    }
    return items;
  }, [allowAll, allLabel, query, filtered]);

  useEffect(() => {
    if (!open) return;
    if (query.trim()) {
      setHighlightIdx(entries.length > 0 ? 0 : -1);
    } else {
      const idx = entries.findIndex((it) => it.code === value);
      setHighlightIdx(idx);
    }
  }, [query, open, value, entries]);

  useEffect(() => {
    if (!open || highlightIdx < 0) return;
    const item = listRef.current?.querySelector<HTMLElement>(`[data-idx="${highlightIdx}"]`);
    item?.scrollIntoView({ block: 'nearest' });
  }, [open, highlightIdx]);

  useEffect(() => {
    if (!open) return;
    const handleOutside = (ev: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(ev.target as Node)) {
        setOpen(false);
        setQuery('');
      }
    };
    document.addEventListener('mousedown', handleOutside);
    return () => document.removeEventListener('mousedown', handleOutside);
  }, [open]);

  const displayValue = open
    ? query
    : selected
      ? `${selected.code} ${selected.name}`
      : value === '' && allowAll
        ? allLabel
        : value;

  const choose = (code: string, commit = false) => {
    onChange(code);
    setOpen(false);
    setQuery('');
    if (commit) {
      ref.current?.blur();
      onCommit?.(code);
    }
  };

  return (
    <div className="picker-wrap" ref={containerRef}>
      <input
        ref={ref}
        type="text"
        role="combobox"
        aria-label={ariaLabel}
        aria-expanded={open}
        aria-autocomplete="list"
        disabled={disabled}
        className="input picker-input"
        placeholder={placeholder}
        value={displayValue}
        onFocus={() => {
          setOpen(true);
          setQuery('');
        }}
        onChange={(e) => {
          setQuery(e.target.value);
          if (!open) setOpen(true);
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.preventDefault();
            setOpen(false);
            setQuery('');
            ref.current?.blur();
          } else if (e.key === 'ArrowDown') {
            e.preventDefault();
            if (!open) {
              setOpen(true);
            } else {
              setHighlightIdx((i) => Math.min(entries.length - 1, i + 1));
            }
          } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            setHighlightIdx((i) => Math.max(0, i - 1));
          } else if (e.key === 'Enter' && open && highlightIdx >= 0 && entries[highlightIdx]) {
            e.preventDefault();
            choose(entries[highlightIdx]!.code, true);
          }
        }}
      />
      <IconChevron size={13} className="picker-chevron" />

      {open && (
        <div className="picker-menu" role="listbox" ref={listRef}>
          {entries.length === 0 ? (
            <div className="t-small muted" style={{ padding: '8px 10px' }}>
              No matching accounts.
            </div>
          ) : (
            entries.map((it, idx) => (
              <button
                key={it.code || '__all__'}
                type="button"
                role="option"
                data-idx={idx}
                aria-selected={it.code === value}
                className={`picker-option ${idx === highlightIdx ? 'picker-option-active' : ''}`}
                onMouseEnter={() => setHighlightIdx(idx)}
                onMouseDown={(e) => {
                  e.preventDefault();
                  choose(it.code, false);
                }}
              >
                {it.code ? (
                  <span className="mono muted" style={{ width: '44px', flexShrink: 0 }}>
                    {it.code}
                  </span>
                ) : null}
                <span className="truncate" style={{ flex: 1 }}>
                  {it.name}
                </span>
                {it.type && <span className="t-small whisper">{it.type}</span>}
              </button>
            ))
          )}
        </div>
      )}
    </div>
  );
}
