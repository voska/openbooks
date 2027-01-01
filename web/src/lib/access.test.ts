import { describe, expect, it } from 'vitest';
import {
  accessSummary,
  authSourceLabel,
  hasPartialGroupSelection,
  matchAccessPreset,
  userDisplayStatus,
} from './access';

const entities = [
  { id: 'e1', slug: 'bannerman', legal_name: 'Bannerman Advisory', parent_entity_id: null },
  { id: 'e2', slug: 'bannerman-labs', legal_name: 'Bannerman Labs', parent_entity_id: 'e1' },
  { id: 'e3', slug: 'personal', legal_name: 'Personal Holdings', parent_entity_id: null },
];

describe('accessSummary', () => {
  it('formats a scoped CPA with end date as one plain sentence', () => {
    const out = accessSummary({
      role: 'accountant',
      pack: 'tax-preparation',
      entityScope: ['bannerman'],
      expiresAt: '2027-04-30T12:00:00Z',
      entities,
    });
    expect(out).toBe('CPA / Tax preparer · Bannerman Advisory · until Apr 30, 2027');
  });

  it('uses Custom access when role and pack do not match a preset', () => {
    const out = accessSummary({
      role: 'accountant',
      pack: 'bank-sync',
      entityScope: ['bannerman', 'personal'],
      entities,
    });
    expect(out).toBe('Custom access · Bannerman Advisory, Personal Holdings');
  });

  it('always shows All companies and hides end date for owners', () => {
    const out = accessSummary({
      role: 'owner',
      pack: 'all',
      entityScope: ['bannerman'],
      expiresAt: '2027-04-30T12:00:00Z',
      entities,
    });
    expect(out).toBe('Owner · All companies');
  });

  it('matches all 4 presets cleanly', () => {
    expect(matchAccessPreset('accountant', 'tax-preparation')?.key).toBe('cpa');
    expect(matchAccessPreset('bookkeeper', 'all')?.key).toBe('bookkeeper');
    expect(matchAccessPreset('read_only', 'reporting-only')?.key).toBe('viewer');
    expect(matchAccessPreset('owner', 'all')?.key).toBe('owner');
    expect(matchAccessPreset('read_only', 'all')).toBeNull();
  });
});

describe('userDisplayStatus', () => {
  const now = Date.parse('2027-05-01T00:00:00Z');

  it('maps active, invited, link expired, access ended, and disabled with exact tones', () => {
    expect(userDisplayStatus({ status: 'active' }, now)).toEqual({
      label: 'Active',
      tone: 'positive',
    });
    expect(
      userDisplayStatus({ status: 'invited', pending_invite_expires_at: '2027-05-08T00:00:00Z' }, now),
    ).toEqual({
      label: 'Invited',
      tone: 'accent',
    });
    expect(
      userDisplayStatus({ status: 'invited', pending_invite_expires_at: '2027-04-20T00:00:00Z' }, now),
    ).toEqual({
      label: 'Link expired',
      tone: 'warning',
    });
    expect(userDisplayStatus({ status: 'active', expires_at: '2027-04-30T23:59:59Z' }, now)).toEqual({
      label: 'Access ended',
      tone: 'neutral',
    });
    expect(userDisplayStatus({ status: 'disabled', disabled_at: '2027-04-01T00:00:00Z' }, now)).toEqual({
      label: 'Disabled',
      tone: 'neutral',
    });
  });
});

describe('authSourceLabel and group selection', () => {
  it('renders plain text sign-in source labels', () => {
    expect(
      authSourceLabel(
        { scim_managed: true, has_sso: true, has_password: false, status: 'active' },
        { oidc_display_name: 'Okta' },
      ),
    ).toBe('Okta · synced');
    expect(
      authSourceLabel(
        { scim_managed: false, has_sso: true, has_password: false, status: 'active' },
        { oidc_display_name: 'Google' },
      ),
    ).toBe('Google');
    expect(
      authSourceLabel({ scim_managed: false, has_sso: false, has_password: true, status: 'active' }),
    ).toBe('Password');
  });

  it('detects when a parent company is selected without all its children', () => {
    expect(hasPartialGroupSelection(entities, ['bannerman'])).toBe(true);
    expect(hasPartialGroupSelection(entities, ['bannerman', 'bannerman-labs'])).toBe(false);
    expect(hasPartialGroupSelection(entities, ['personal'])).toBe(false);
  });
});
