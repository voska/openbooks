import type { AuthConfig, Entity, User, WhoAmI } from './types';

export type AccessPresetKey = 'cpa' | 'bookkeeper' | 'viewer' | 'owner';

export interface AccessPreset {
  key: AccessPresetKey;
  label: string;
  description: string;
  role: WhoAmI['role'];
  pack: string;
}

/**
 * Plain-English access presets shared across Invite, Person drawer, Invite page,
 * People list, and Account menu.
 */
export const ACCESS_PRESETS: readonly AccessPreset[] = [
  {
    key: 'cpa',
    label: 'CPA / Tax preparer',
    description:
      "Sees the books, reveals taxpayer IDs, downloads the CPA packet and posts adjusting entries. Can't change day-to-day entries.",
    role: 'accountant',
    pack: 'tax-preparation',
  },
  {
    key: 'bookkeeper',
    label: 'Bookkeeper',
    description:
      "Posts entries, reviews bank transactions, and handles invoices and bills. Can't reveal taxpayer IDs or close periods.",
    role: 'bookkeeper',
    pack: 'all',
  },
  {
    key: 'viewer',
    label: 'Read-only viewer',
    description: "Sees reports, the ledger and attached files. Can't change anything.",
    role: 'read_only',
    pack: 'reporting-only',
  },
  {
    key: 'owner',
    label: 'Owner',
    description: 'Full access, including inviting people.',
    role: 'owner',
    pack: 'all',
  },
];

/** Roles available for human accounts (agent_proposer is for API keys only). */
export const PEOPLE_ROLES: readonly WhoAmI['role'][] = [
  'owner',
  'accountant',
  'bookkeeper',
  'read_only',
];

export function matchAccessPreset(role: string, pack?: string | null): AccessPreset | null {
  const normPack = pack || 'all';
  return ACCESS_PRESETS.find((p) => p.role === role && p.pack === normPack) ?? null;
}

export function accessPresetLabel(role: string, pack?: string | null): string {
  return matchAccessPreset(role, pack)?.label ?? 'Custom access';
}

export function formatAccessDate(iso?: string | null): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso.slice(0, 10);
  return dt.toLocaleDateString('en-US', {
    month: 'short',
    day: 'numeric',
    year: 'numeric',
  });
}

export function formatShortDay(iso?: string | null): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return iso.slice(0, 10);
  const now = new Date();
  if (dt.getFullYear() === now.getFullYear()) {
    return dt.toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
  }
  return dt.toLocaleDateString('en-US', { month: 'short', day: 'numeric', year: 'numeric' });
}

export function formatCompanyScope(
  role: string,
  entityScope?: string[] | null,
  entities: readonly Pick<Entity, 'slug' | 'legal_name'>[] = [],
  entityNames?: string[] | null,
): string {
  if (role === 'owner' || !entityScope || entityScope.length === 0) {
    return 'All companies';
  }
  const resolved =
    entityNames && entityNames.length === entityScope.length
      ? entityNames
      : entityScope.map((slug) => {
          const found = entities.find((e) => e.slug === slug);
          return found ? found.legal_name : slug;
        });

  if (resolved.length === 1) return resolved[0]!;
  if (resolved.length === 2) return `${resolved[0]}, ${resolved[1]}`;
  return `${resolved[0]} + ${resolved.length - 1} more`;
}

export interface AccessSummaryInput {
  role: string;
  pack?: string | null;
  entityScope?: string[] | null;
  expiresAt?: string | null;
  entities?: readonly Pick<Entity, 'slug' | 'legal_name'>[];
  entityNames?: string[] | null;
  includeExpiry?: boolean;
}

export interface AccessParts {
  title: string;
  detail: string;
}

/**
 * Splits access into two deliberate lines (preset title + scope/expiry detail)
 * so tables, mobile rows, banners, and invite cards never break awkwardly mid-phrase.
 */
export function accessParts(input: AccessSummaryInput): AccessParts {
  const title = accessPresetLabel(input.role, input.pack);
  const scope = formatCompanyScope(
    input.role,
    input.entityScope,
    input.entities ?? [],
    input.entityNames,
  );
  const detailParts = [scope];
  if (input.includeExpiry !== false && input.role !== 'owner' && input.expiresAt) {
    const formatted = formatAccessDate(input.expiresAt);
    if (formatted) {
      detailParts.push(`until ${formatted}`);
    }
  }
  return { title, detail: detailParts.join(' · ') };
}

/**
 * Single plain sentence of access used across the entire app:
 * e.g. "CPA / Tax preparer · Bannerman Advisory · until Apr 30, 2027"
 */
export function accessSummary(input: AccessSummaryInput): string {
  const { title, detail } = accessParts(input);
  return `${title} · ${detail}`;
}

export interface UserDisplayStatus {
  label: 'Active' | 'Invited' | 'Link expired' | 'Access ended' | 'Disabled';
  tone: 'positive' | 'accent' | 'warning' | 'neutral';
}

export function userDisplayStatus(
  user: Pick<User, 'status' | 'disabled_at' | 'expires_at' | 'pending_invite_expires_at'>,
  nowMs: number = Date.now(),
): UserDisplayStatus {
  if (user.status === 'disabled' || user.disabled_at) {
    return { label: 'Disabled', tone: 'neutral' };
  }
  if (user.expires_at && nowMs > Date.parse(user.expires_at)) {
    return { label: 'Access ended', tone: 'neutral' };
  }
  if (user.status === 'invited') {
    if (user.pending_invite_expires_at && nowMs > Date.parse(user.pending_invite_expires_at)) {
      return { label: 'Link expired', tone: 'warning' };
    }
    return { label: 'Invited', tone: 'accent' };
  }
  return { label: 'Active', tone: 'positive' };
}

export function authSourceLabel(
  user: Pick<User, 'scim_managed' | 'has_sso' | 'has_password' | 'status'>,
  authConfig?: Pick<AuthConfig, 'oidc_display_name'> | null,
): string {
  const provider = authConfig?.oidc_display_name || 'SSO';
  if (user.scim_managed) {
    return `${authConfig?.oidc_display_name || 'SCIM'} · synced`;
  }
  if (user.has_sso && user.has_password) {
    return `${provider}, Password`;
  }
  if (user.has_sso) {
    return provider;
  }
  if (user.has_password) {
    return 'Password';
  }
  return user.status === 'invited' ? 'Not signed in yet' : '–';
}

/** Local YYYY-MM-DD value for an RFC3339 expiry timestamp (for date inputs). */
export function expiryInputDate(iso?: string | null): string {
  if (!iso) return '';
  const dt = new Date(iso);
  if (Number.isNaN(dt.getTime())) return '';
  const y = dt.getFullYear();
  const m = String(dt.getMonth() + 1).padStart(2, '0');
  const d = String(dt.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

/**
 * Checks whether any checked parent company has at least one unchecked child company,
 * so the UI can warn that consolidated reports need every company in the group.
 */
export function hasPartialGroupSelection(
  entities: readonly Pick<Entity, 'id' | 'slug' | 'parent_entity_id'>[],
  selectedSlugs: readonly string[],
): boolean {
  const selected = new Set(selectedSlugs);
  for (const ent of entities) {
    if (!selected.has(ent.slug)) continue;
    const children = entities.filter((c) => c.parent_entity_id === ent.id);
    if (children.length > 0 && children.some((c) => !selected.has(c.slug))) {
      return true;
    }
  }
  return false;
}
