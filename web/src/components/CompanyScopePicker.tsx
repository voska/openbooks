import { useMemo } from 'react';
import { hasPartialGroupSelection } from '../lib/access';
import type { Entity } from '../lib/types';
import { buildEntityTree } from './Shell';

export interface CompanyScopePickerProps {
  entities: Entity[];
  mode: 'all' | 'selected';
  selectedSlugs: string[];
  onChange: (mode: 'all' | 'selected', slugs: string[]) => void;
  lockedAll?: boolean;
  lockedHint?: string;
  disabled?: boolean;
  showSlugs?: boolean;
  idPrefix: string;
}

/**
 * Shared company scope radio group + checklist used in Invite person, Person drawer,
 * and Issue API key drawers.
 */
export function CompanyScopePicker({
  entities,
  mode,
  selectedSlugs,
  onChange,
  lockedAll = false,
  lockedHint = 'Owners have access to all companies.',
  disabled = false,
  showSlugs = false,
  idPrefix,
}: CompanyScopePickerProps) {
  const entityTree = useMemo(() => buildEntityTree(entities), [entities]);
  const effectiveMode: 'all' | 'selected' = lockedAll ? 'all' : mode;
  const partialGroup = useMemo(
    () => effectiveMode === 'selected' && hasPartialGroupSelection(entities, selectedSlugs),
    [effectiveMode, entities, selectedSlugs],
  );

  const toggleSlug = (slug: string) => {
    if (disabled || lockedAll) return;
    const next = selectedSlugs.includes(slug)
      ? selectedSlugs.filter((s) => s !== slug)
      : [...selectedSlugs, slug];
    onChange('selected', next);
  };

  return (
    <div className="field">
      <span className="field-label">Companies</span>
      <div className="choice-group" role="radiogroup" aria-label="Companies">
        <label
          className={`choice-row ${effectiveMode === 'all' ? 'choice-row-selected' : ''} ${
            disabled ? 'choice-row-disabled' : ''
          }`}
        >
          <input
            type="radio"
            name={`${idPrefix}-scope`}
            checked={effectiveMode === 'all'}
            disabled={disabled}
            onChange={() => onChange('all', selectedSlugs)}
          />
          <span className="choice-copy">
            <span className="choice-title">All companies, including ones you add later</span>
          </span>
        </label>

        <label
          className={`choice-row ${effectiveMode === 'selected' ? 'choice-row-selected' : ''} ${
            disabled || lockedAll ? 'choice-row-disabled' : ''
          }`}
        >
          <input
            type="radio"
            name={`${idPrefix}-scope`}
            checked={effectiveMode === 'selected'}
            disabled={disabled || lockedAll}
            onChange={() => onChange('selected', selectedSlugs)}
          />
          <span className="choice-copy">
            <span className="choice-title">Only these companies</span>
          </span>
        </label>

        {!lockedAll && effectiveMode === 'selected' && (
          <div className="company-checklist">
            {entityTree.map(({ entity: ent, isChild }) => {
              const checked = selectedSlugs.includes(ent.slug);
              return (
                <label
                  key={ent.id}
                  className={`company-check-row ${isChild ? 'company-check-child' : ''} ${
                    disabled ? 'choice-row-disabled' : ''
                  }`}
                >
                  <input
                    type="checkbox"
                    checked={checked}
                    disabled={disabled}
                    onChange={() => toggleSlug(ent.slug)}
                  />
                  <span className="truncate" style={{ fontWeight: 500 }}>
                    {ent.legal_name}
                  </span>
                  {showSlugs && <span className="t-meta muted mono">{ent.slug}</span>}
                </label>
              );
            })}
            {selectedSlugs.length === 0 && (
              <span className="t-meta text-danger">Choose at least one company.</span>
            )}
            {partialGroup && (
              <span className="t-meta muted">
                Consolidated reports need every company in the group.
              </span>
            )}
          </div>
        )}
      </div>

      {lockedAll && <span className="t-meta muted">{lockedHint}</span>}
    </div>
  );
}
