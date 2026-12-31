import type { SVGProps } from 'react';

export interface BrandMarkProps extends SVGProps<SVGSVGElement> {
  size?: number;
}

/**
 * OpenBooks v4 "Tied" BrandMark: rounded lagoon square containing two equal bars (=).
 */
export function BrandMark({ size = 24, ...props }: BrandMarkProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="none"
      aria-hidden="true"
      {...props}
    >
      <rect x="1" y="1" width="14" height="14" rx="4" fill="var(--accent)" />
      <rect x="4" y="5.25" width="8" height="2" rx="1" fill="var(--on-accent)" />
      <rect x="4" y="8.75" width="8" height="2" rx="1" fill="var(--on-accent)" />
    </svg>
  );
}

export interface TieIconProps extends SVGProps<SVGSVGElement> {
  size?: number;
  /** True when the server proved two sides agree; false shortens the lower bar. */
  tied?: boolean;
}

/**
 * Signature tie mark (=): replaces ✓ wherever the server proves two sides agree.
 * Always pair with text ("Balanced", "Books verified", "Out by $40.00").
 */
export function IconTie({ size = 16, tied = true, ...props }: TieIconProps) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 16 16"
      fill="currentColor"
      aria-hidden="true"
      {...props}
    >
      <rect x="2.5" y="4.75" width="11" height="2.25" rx="1.125" />
      <rect x="2.5" y="9" width={tied ? 11 : 6} height="2.25" rx="1.125" />
    </svg>
  );
}

export interface IconProps extends SVGProps<SVGSVGElement> {
  size?: number;
  active?: boolean;
}

const baseProps = (size: number): SVGProps<SVGSVGElement> => ({
  width: size,
  height: size,
  viewBox: '0 0 18 18',
  fill: 'none',
  stroke: 'currentColor',
  strokeWidth: Number(((1.6 * 18) / size).toFixed(2)),
  strokeLinecap: 'round',
  strokeLinejoin: 'round',
  'aria-hidden': true,
});

/* ---------- Primary Navigation & Core Domain Objects ---------- */

export function IconHome({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M2.75 8L9 2.75L15.25 8" />
      <path d="M4.25 7V14.5A1 1 0 0 0 5.25 15.5H12.75A1 1 0 0 0 13.75 14.5V7" />
      <path d="M7.5 15.5V11H10.5V15.5" />
    </svg>
  );
}

export function IconInbox({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 10.5L4.7 3.75A1.2 1.2 0 0 1 5.86 2.85H12.14A1.2 1.2 0 0 1 13.3 3.75L15 10.5" />
      <path d="M3 10.5H6.2L7.35 12.25H10.65L11.8 10.5H15V13.75A1.4 1.4 0 0 1 13.6 15.15H4.4A1.4 1.4 0 0 1 3 13.75V10.5Z" />
    </svg>
  );
}

/** Bank review: feed card with incoming review check. */
export function IconBankReview({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.5" y="4" width="13" height="10" rx="2" />
      <path d="M2.5 7.5H15.5" />
      <path d="M5.5 11H8.25" />
      <path d="M11 11.25L12 12.25L13.75 10.25" />
    </svg>
  );
}

/** Agent proposals: terminal prompt inside a rounded frame. */
export function IconProposals({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.75" y="3.5" width="12.5" height="11" rx="2" />
      <path d="M5.75 7.25L7.75 9L5.75 10.75M9.75 11H12.25" />
    </svg>
  );
}

export function IconTransactions({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 6.25H15M12 3.25L15 6.25L12 9.25" />
      <path d="M15 11.75H3M6 8.75L3 11.75L6 14.75" />
    </svg>
  );
}

/** All activity / General ledger running stream. */
export function IconActivity({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3.5 5H14.5M3.5 9H14.5M3.5 13H10.5" />
      <circle cx="13.75" cy="13" r="1.25" fill="currentColor" stroke="none" />
    </svg>
  );
}

/** Journal entry: open double-entry T-account. */
export function IconJournal({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 4.5H15M9 4.5V15M5 8.5H6.5M11.5 11.5H13" />
    </svg>
  );
}

/** Reimbursements / Expense claims: personal card voucher with return arrow. */
export function IconReimbursements({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 6.5A1.75 1.75 0 0 1 4.75 4.75H13.25A1.75 1.75 0 0 1 15 6.5V12A1.75 1.75 0 0 1 13.25 13.75H9.25" />
      <path d="M3 8H15" />
      <path d="M3 10.5V12.5A1.25 1.25 0 0 0 4.25 13.75H6.5" />
      <path d="M5.5 11.75L7.5 13.75L5.5 15.75" />
    </svg>
  );
}

/** Receipt / Evidence vault: serrated-bottom receipt slip. */
export function IconReceipt({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M4.25 2.75H13.75V15.25L11.75 13.85L9.75 15.25L8.25 13.85L6.25 15.25L4.25 13.85V2.75Z" />
      <path d="M6.75 6.25H11.25M6.75 9.25H11.25M6.75 11.75H9.25" />
    </svg>
  );
}

export function IconDocuments({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="3.25" y="2.5" width="11.5" height="13" rx="2" />
      <path d="M6 6.5H12M6 9.5H12M6 12.5H9.25" />
    </svg>
  );
}

/** Customer Invoice: page with large upward arrow (receivable). */
export function IconInvoice({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="3.25" y="2.5" width="11.5" height="13" rx="2" />
      <path d="M9 12.25V6M6.25 8.75L9 6L11.75 8.75" />
    </svg>
  );
}

/** Vendor Bill: matching page with large downward arrow (payable). */
export function IconBill({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="3.25" y="2.5" width="11.5" height="13" rx="2" />
      <path d="M9 5.75V12M6.25 9.25L9 12L11.75 9.25" />
    </svg>
  );
}

/** Contacts (top-level nav): two-person directory silhouette. */
export function IconContacts({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="7" cy="6.25" r="2.5" />
      <path d="M2.5 14.5C2.5 12.1 4.45 10.5 7 10.5C9.55 10.5 11.5 12.1 11.5 14.5" />
      <circle cx="12.5" cy="6.75" r="1.9" />
      <path d="M12.75 10.75C14.35 11 15.5 12.25 15.5 14.25" />
    </svg>
  );
}

/** Customer: single person silhouette with crisp collar. */
export function IconCustomer({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="9" cy="6.25" r="2.75" />
      <path d="M3.75 14.75C3.75 12.1 6.05 10.5 9 10.5C11.95 10.5 14.25 12.1 14.25 14.75" />
    </svg>
  );
}

/** Vendor: storefront / supplier facade. */
export function IconVendor({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 7.5L4.2 3.5H13.8L15 7.5" />
      <path d="M3 7.5C3 8.6 3.9 9.25 5 9.25C6.1 9.25 7 8.6 7 7.5C7 8.6 7.9 9.25 9 9.25C10.1 9.25 11 8.6 11 7.5C11 8.6 11.9 9.25 13 9.25C14.1 9.25 15 8.6 15 7.5" />
      <path d="M4.25 9.25V14.75H13.75V9.25" />
      <path d="M7.5 14.75V11.5H10.5V14.75" />
    </svg>
  );
}

/** People (owners & employees): badge / ID card with person. */
export function IconPerson({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.75" y="3.5" width="12.5" height="11" rx="2" />
      <circle cx="7" cy="8.25" r="1.5" />
      <path d="M4.75 12.25C5.1 11.15 5.95 10.65 7 10.65C8.05 10.65 8.9 11.15 9.25 12.25" />
      <path d="M11 7.75H13.25M11 10.5H12.75" />
    </svg>
  );
}

/* ---------- Reports & Financial Statements ---------- */

export function IconReports({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 14.75H15" />
      <path d="M5 12V8.75M9 12V4.5M13 12V7" />
    </svg>
  );
}

/** Profit & Loss: upward performance line on axis. */
export function IconPnL({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 14.5H15" />
      <path d="M3.5 11.5L7 8L9.75 10.25L14.5 4.75" />
      <path d="M11.75 4.75H14.5V7.5" />
    </svg>
  );
}

/** Balance Sheet: balanced twin scales. */
export function IconBalanceSheet({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M9 3.25V14.75M6 14.75H12M3.5 6H14.5" />
      <path d="M4.75 6L3 10.25H6.5L4.75 6Z" />
      <path d="M13.25 6L11.5 10.25H15L13.25 6Z" />
    </svg>
  );
}

/** Trial Balance: two equal ledger columns checked. */
export function IconTrialBalance({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3.25 4.5H7.75M10.25 4.5H14.75" />
      <path d="M3.25 8H7.75M10.25 8H14.75" />
      <path d="M3.25 11.5H7.75M10.25 11.5H14.75" />
      <path d="M3.25 14.5H14.75" />
    </svg>
  );
}

/** Cash Flow: liquid inflow/outflow wave. */
export function IconCashFlow({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M2.75 7C4.25 5.25 6.25 5.25 7.75 7C9.25 8.75 11.25 8.75 12.75 7L15 5" />
      <path d="M12.25 5H15V7.75" />
      <path d="M2.75 12.5C4.25 10.75 6.25 10.75 7.75 12.5C9.25 14.25 11.25 14.25 12.75 12.5L15 10.5" />
    </svg>
  );
}

/** AR / AP Aging: clock dial. */
export function IconAging({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="9" cy="9" r="6" />
      <path d="M9 5.5V9L11.5 10.5" />
    </svg>
  );
}

/** 1099 Tax Summary: compliance document with percent/tax mark. */
export function IconTax1099({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="3.25" y="2.5" width="11.5" height="13" rx="2" />
      <path d="M6.5 11.5L11.5 6.5" />
      <circle cx="7" cy="6.75" r="0.85" fill="currentColor" stroke="none" />
      <circle cx="11" cy="11.25" r="0.85" fill="currentColor" stroke="none" />
    </svg>
  );
}

/** CPA Packet: export archive box. */
export function IconPackage({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 6.25L9 3L15 6.25V12.25L9 15.5L3 12.25V6.25Z" />
      <path d="M3 6.25L9 9.5L15 6.25M9 9.5V15.5" />
    </svg>
  );
}

/* ---------- Accounting & Settings ---------- */

export function IconAccounting({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.75" y="3" width="12.5" height="12" rx="2" />
      <path d="M2.75 7H15.25M9 7V15" />
    </svg>
  );
}

/** Chart of accounts: structured numbered tree hierarchy. */
export function IconAccounts({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3.5 4.25H14.5" />
      <path d="M5.25 4.25V13.25H7.5" />
      <path d="M5.25 8.75H7.5" />
      <path d="M9.75 8.75H14.5M9.75 13.25H14.5" />
    </svg>
  );
}

/** Schedules (prepaid, rev-rec, depreciation): calendar grid. */
export function IconSchedule({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.75" y="3.75" width="12.5" height="11.5" rx="2" />
      <path d="M6 2.25V4.75M12 2.25V4.75M2.75 7.5H15.25" />
      <path d="M6 10.5H8M10 10.5H12M6 13H8" />
    </svg>
  );
}

/** Reconcile & close: verified circle check. */
export function IconReconcile({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="9" cy="9" r="6" />
      <path d="M6.25 9.25L8.25 11.25L12 7" />
    </svg>
  );
}

/** Period lock: padlock. */
export function IconPeriodLock({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="3.75" y="8" width="10.5" height="7" rx="1.75" />
      <path d="M6 8V5.75A3 3 0 0 1 12 5.75V8" />
    </svg>
  );
}

/** Audit log: integrity shield. */
export function IconAudit({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M9 2.5L14.5 4.75V9C14.5 12.25 12.15 14.55 9 15.5C5.85 14.55 3.5 12.25 3.5 9V4.75L9 2.5Z" />
      <path d="M6.75 9.1L8.35 10.7L11.5 7.4" />
    </svg>
  );
}

export function IconSettings({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="9" cy="9" r="2.5" />
      <path d="M9 2.5V4.2M9 13.8V15.5M2.5 9H4.2M13.8 9H15.5M4.4 4.4L5.6 5.6M12.4 12.4L13.6 13.6M13.6 4.4L12.4 5.6M5.6 12.4L4.4 13.6" />
    </svg>
  );
}

/** Bank / Cash account / Bank source: classical three-pillar facade. */
export function IconBank({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M2.75 6.75L9 3L15.25 6.75H2.75Z" />
      <path d="M4.75 6.75V13.25M9 6.75V13.25M13.25 6.75V13.25" />
      <path d="M2.75 14.75H15.25" />
    </svg>
  );
}

/** Credit card account: plain card silhouette (no checkmark). */
export function IconCard({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="2.5" y="4" width="13" height="10" rx="2" />
      <path d="M2.5 7.5H15.5" />
      <path d="M5.25 11H8.25" />
    </svg>
  );
}

/** Categorization rules: clean horizontal sliders. */
export function IconRules({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 5.25H7.25M10.75 5.25H15" />
      <circle cx="9" cy="5.25" r="1.75" />
      <path d="M3 12.75H10.25M13.75 12.75H15" />
      <circle cx="12" cy="12.75" r="1.75" />
    </svg>
  );
}

/** Dimensions (class, department, project): analytical tag. */
export function IconDimensions({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 3.75A.75.75 0 0 1 3.75 3H8.15A1.5 1.5 0 0 1 9.21 3.44L14.56 8.79A1.5 1.5 0 0 1 14.56 10.91L10.91 14.56A1.5 1.5 0 0 1 8.79 14.56L3.44 9.21A1.5 1.5 0 0 1 3 8.15V3.75Z" />
      <circle cx="6.25" cy="6.25" r="0.9" fill="currentColor" stroke="none" />
    </svg>
  );
}

/** Companies / Entities: crisp office building with two clean window lines. */
export function IconCompany({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3.5 15V3.75A1 1 0 0 1 4.5 2.75H11.5A1 1 0 0 1 12.5 3.75V15" />
      <path d="M12.5 8H14.5A1 1 0 0 1 15.5 9V15" />
      <path d="M2.5 15H16" />
      <path d="M6.25 6.5H9.75M6.25 10H9.75" />
    </svg>
  );
}

/** API Keys: key silhouette. */
export function IconKey({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="6.25" cy="9" r="3" />
      <path d="M9.25 9H15.25M12.75 9V11.25M15 9V11.25" />
    </svg>
  );
}

/* ---------- Utility & Action Icons ---------- */

export function IconUpload({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M9 12V3.75M5.75 6.75L9 3.5L12.25 6.75M3.25 13V13.75A1.25 1.25 0 0 0 4.5 15H13.5A1.25 1.25 0 0 0 14.75 13.75V13" />
    </svg>
  );
}

export function IconDownload({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M9 3.5V11.75M5.75 8.75L9 12L12.25 8.75M3.25 13V13.75A1.25 1.25 0 0 0 4.5 15H13.5A1.25 1.25 0 0 0 14.75 13.75V13" />
    </svg>
  );
}

export function IconPaperclip({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M13.5 8.25L8.2 13.55A3.25 3.25 0 0 1 3.6 8.95L9.65 2.9A2.15 2.15 0 0 1 12.7 5.95L6.85 11.8A1.05 1.05 0 0 1 5.35 10.3L10.4 5.25" />
    </svg>
  );
}

export function IconLink({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M7.5 10.5L10.5 7.5" />
      <path d="M6.75 12.75L5.5 14A2.65 2.65 0 0 1 1.75 10.25L3 9" />
      <path d="M11.25 5.25L12.5 4A2.65 2.65 0 0 1 16.25 7.75L15 9" />
    </svg>
  );
}

export function IconEye({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M2.25 9C3.65 6.2 6.05 4.75 9 4.75C11.95 4.75 14.35 6.2 15.75 9C14.35 11.8 11.95 13.25 9 13.25C6.05 13.25 3.65 11.8 2.25 9Z" />
      <circle cx="9" cy="9" r="2" />
    </svg>
  );
}

export function IconEyeOff({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3 3L15 15" />
      <path d="M7.6 7.6A2 2 0 0 0 10.4 10.4" />
      <path d="M4.6 5.9C3.6 6.7 2.8 7.75 2.25 9C3.65 11.8 6.05 13.25 9 13.25C10.35 13.25 11.55 12.95 12.6 12.4M14.75 10.6C15.15 10.1 15.5 9.58 15.75 9C14.35 6.2 11.95 4.75 9 4.75C8.4 4.75 7.82 4.82 7.28 4.95" />
    </svg>
  );
}

export function IconMore({ size = 18, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="4.25" cy="9" r="1.1" fill="currentColor" stroke="none" />
      <circle cx="9" cy="9" r="1.1" fill="currentColor" stroke="none" />
      <circle cx="13.75" cy="9" r="1.1" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function IconSearch({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <circle cx="8" cy="8" r="4.75" />
      <path d="M11.6 11.6L15 15" />
    </svg>
  );
}

export function IconChevron({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M5.25 7.25L9 11L12.75 7.25" />
    </svg>
  );
}

export function IconChevronRight({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M7.25 5.25L11 9L7.25 12.75" />
    </svg>
  );
}

export function IconCheck({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M3.75 9.5L7.25 13L14.25 5.5" />
    </svg>
  );
}

export function IconCopy({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <rect x="6.5" y="6.5" width="8.25" height="8.25" rx="1.75" />
      <path d="M11.5 3.25H4.75A1.5 1.5 0 0 0 3.25 4.75V11.5" />
    </svg>
  );
}

export function IconUndo({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M6.5 3.75L3.25 7L6.5 10.25M3.25 7H11A3.5 3.5 0 0 1 11 14H7.75" />
    </svg>
  );
}

export function IconSync({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M14.75 9A5.75 5.75 0 0 1 4.4 12.5M3.25 9A5.75 5.75 0 0 1 13.6 5.5M13.75 2.75V5.75H10.75M4.25 15.25V12.25H7.25" />
    </svg>
  );
}

export function IconPlus({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M9 3.75V14.25M3.75 9H14.25" />
    </svg>
  );
}

export function IconX({ size = 16, ...rest }: IconProps) {
  return (
    <svg {...baseProps(size)} {...rest}>
      <path d="M4.75 4.75L13.25 13.25M13.25 4.75L4.75 13.25" />
    </svg>
  );
}
