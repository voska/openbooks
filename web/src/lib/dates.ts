const MONTHS_SHORT = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

export function todayISO(): string {
  const now = new Date();
  const y = now.getFullYear();
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

/** Compute fiscal year start YYYY-MM-DD from entity.fiscal_year_start_month relative to asOfISO. */
export function fiscalYearStartISO(
  fiscalYearStartMonth: number,
  asOfISO: string = todayISO(),
): string {
  const fyMonth =
    fiscalYearStartMonth >= 1 && fiscalYearStartMonth <= 12 ? fiscalYearStartMonth : 1;
  const [yStr, mStr] = asOfISO.split('-');
  const year = parseInt(yStr ?? '2026', 10);
  const month = parseInt(mStr ?? '1', 10);
  const startYear = month >= fyMonth ? year : year - 1;
  return `${startYear}-${String(fyMonth).padStart(2, '0')}-01`;
}

export type ReportPeriodPreset = 'mtd' | 'qtd' | 'ytd' | 'last-month' | 'last-year' | 'all';

function pad2(n: number): string {
  return String(n).padStart(2, '0');
}

function lastDayOfMonth(year: number, month1Based: number): number {
  return new Date(Date.UTC(year, month1Based, 0)).getUTCDate();
}

/** Return the ISO date YYYY-MM-DD offset by deltaDays (UTC calendar arithmetic). */
export function addDaysISO(isoDate: string, deltaDays: number): string {
  const parts = isoDate.slice(0, 10).split('-');
  if (parts.length !== 3) return isoDate;
  const y = parseInt(parts[0] ?? '2026', 10);
  const m = parseInt(parts[1] ?? '1', 10);
  const d = parseInt(parts[2] ?? '1', 10);
  const dt = new Date(Date.UTC(y, m - 1, d + deltaDays));
  return `${dt.getUTCFullYear()}-${pad2(dt.getUTCMonth() + 1)}-${pad2(dt.getUTCDate())}`;
}

/** Return the ISO date YYYY-MM-DD immediately after isoDate (UTC calendar arithmetic). */
export function addOneDayISO(isoDate: string): string {
  return addDaysISO(isoDate, 1);
}

/** Return the ISO date YYYY-MM-DD immediately before isoDate (UTC calendar arithmetic). */
export function subtractOneDayISO(isoDate: string): string {
  return addDaysISO(isoDate, -1);
}

/** Subtract calendar months cleanly, clamping day-of-month to the target month's last day. */
export function subtractMonthsISO(isoDate: string, months: number): string {
  const parts = isoDate.slice(0, 10).split('-');
  if (parts.length !== 3) return isoDate;
  const y = parseInt(parts[0] ?? '2026', 10);
  const m = parseInt(parts[1] ?? '1', 10);
  const d = parseInt(parts[2] ?? '1', 10);
  const totalMonths = y * 12 + (m - 1) - months;
  const targetYear = Math.floor(totalMonths / 12);
  const targetMonth = (totalMonths % 12 + 12) % 12 + 1;
  const clampedDay = Math.min(d, lastDayOfMonth(targetYear, targetMonth));
  return `${targetYear}-${pad2(targetMonth)}-${pad2(clampedDay)}`;
}

/** Compute deterministic YYYY-MM-DD [from, to] ranges for 1-click report/GL presets. */
export function reportPeriodPresetRange(
  preset: ReportPeriodPreset,
  fiscalYearStartMonth: number,
  asOfISO: string = todayISO(),
): { from: string; to: string } {
  const [yStr, mStr] = asOfISO.split('-');
  const year = parseInt(yStr ?? '2026', 10);
  const month = parseInt(mStr ?? '1', 10);

  switch (preset) {
    case 'mtd':
      return { from: `${year}-${pad2(month)}-01`, to: asOfISO };
    case 'qtd': {
      const qStartMonth = Math.floor((month - 1) / 3) * 3 + 1;
      return { from: `${year}-${pad2(qStartMonth)}-01`, to: asOfISO };
    }
    case 'ytd':
      return { from: fiscalYearStartISO(fiscalYearStartMonth, asOfISO), to: asOfISO };
    case 'last-month': {
      const prevYear = month === 1 ? year - 1 : year;
      const prevMonth = month === 1 ? 12 : month - 1;
      const endDay = lastDayOfMonth(prevYear, prevMonth);
      return {
        from: `${prevYear}-${pad2(prevMonth)}-01`,
        to: `${prevYear}-${pad2(prevMonth)}-${pad2(endDay)}`,
      };
    }
    case 'last-year': {
      const prevYear = year - 1;
      return { from: `${prevYear}-01-01`, to: `${prevYear}-12-31` };
    }
    case 'all':
      return { from: '', to: asOfISO };
  }
}

/** Format "2026-11-30" as "Nov 30, 2026". */
export function formatDateLong(iso?: string | null): string {
  if (!iso) return '';
  const parts = iso.slice(0, 10).split('-');
  if (parts.length !== 3) return iso;
  const y = parts[0];
  const m = parseInt(parts[1] ?? '1', 10);
  const d = parseInt(parts[2] ?? '1', 10);
  const mon = MONTHS_SHORT[m - 1] ?? parts[1];
  return `${mon} ${d}, ${y}`;
}

/** Format "2026-12-14" as "Dec 14" (or "Dec 14, 25" if a different year). */
export function formatDateCompact(iso?: string | null, referenceYear?: number): string {
  if (!iso) return '';
  const parts = iso.slice(0, 10).split('-');
  if (parts.length !== 3) return iso;
  const y = parseInt(parts[0] ?? '2026', 10);
  const m = parseInt(parts[1] ?? '1', 10);
  const d = parseInt(parts[2] ?? '1', 10);
  const mon = MONTHS_SHORT[m - 1] ?? parts[1];
  const refY = referenceYear ?? new Date().getFullYear();
  if (y !== refY) {
    return `${mon} ${d}, ${String(y).slice(-2)}`;
  }
  return `${mon} ${d}`;
}

/** Format an RFC3339 timestamp into 24-hour local HH:MM ("14:02"). */
export function formatTimeHHMM(rfc3339?: string | null): string {
  if (!rfc3339) return '';
  const dt = new Date(rfc3339);
  if (Number.isNaN(dt.getTime())) return '';
  return `${String(dt.getHours()).padStart(2, '0')}:${String(dt.getMinutes()).padStart(2, '0')}`;
}

/** Format tax_form code cleanly for the entity switcher menu. */
export function formatTaxForm(taxForm: string): string {
  switch (taxForm) {
    case 'schedule_c':
      return 'Schedule C';
    case '1120':
      return 'Form 1120';
    case '1120s':
      return 'Form 1120-S';
    case '1065':
      return 'Form 1065';
    case 'disregarded_sub':
      return 'Disregarded sub';
    case 'elimination':
      return 'Elimination';
    case 'non_us':
      return 'Non-US';
    default:
      return taxForm;
  }
}
