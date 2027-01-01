import type { MoneyDisplay } from './money';

export interface WhoAmI {
  id: string;
  label: string;
  email?: string;
  display_name?: string;
  auth_method?: 'local' | 'token' | 'password' | 'oidc' | 'proxy' | string;
  role: 'owner' | 'accountant' | 'bookkeeper' | 'agent_proposer' | 'read_only';
  pack: string;
  entity_scope?: string[];
  permissions: string[];
}

export interface AuthConfig {
  setup_required: boolean;
  password_enabled: boolean;
  oidc_enabled: boolean;
  oidc_display_name?: string;
  oidc_login_url?: string;
  proxy_auth_enabled: boolean;
  scim_enabled: boolean;
  local_owner_mode: boolean;
  public_url?: string;
}

export type UserStatus = 'invited' | 'active' | 'disabled';

export interface User {
  id: string;
  email: string;
  display_name: string;
  role: WhoAmI['role'];
  pack: string;
  entity_scope?: string[];
  status: UserStatus;
  expires_at?: string | null;
  pending_invite_expires_at?: string | null;
  external_id?: string | null;
  scim_managed: boolean;
  has_password: boolean;
  has_sso: boolean;
  created_by: string;
  created_at: string;
  updated_at: string;
  last_login_at?: string | null;
  disabled_at?: string | null;
}

export interface IssuedInvite {
  user: User;
  invite_id: string;
  invite_token: string;
  invite_path: string;
  invite_url: string;
  invite_expires_at: string;
}

export interface InvitePreview {
  email: string;
  display_name: string;
  role: WhoAmI['role'];
  pack: string;
  entity_scope?: string[];
  entity_names?: string[];
  access_expires_at?: string | null;
  invited_by: string;
  is_password_reset: boolean;
  expires_at: string;
}

export interface SessionAuthResponse {
  user: User;
  actor: WhoAmI;
}

export interface SetupOwnerInput {
  setup_code: string;
  display_name: string;
  email: string;
  password: string;
}

export interface SignInPasswordInput {
  email: string;
  password: string;
  remember?: boolean;
}

export interface AcceptInviteInput {
  display_name?: string;
  password: string;
  remember?: boolean;
}

export interface InviteUserInput {
  email: string;
  display_name?: string;
  role: WhoAmI['role'];
  pack?: string;
  entity_scope?: string[];
  entity_scope_mode?: 'all' | 'selected';
  expires_at?: string | null;
}

export interface UpdateUserInput {
  display_name?: string;
  role?: WhoAmI['role'];
  pack?: string;
  entity_scope?: string[];
  entity_scope_mode?: 'all' | 'selected';
  expires_at?: string | null;
  clear_expiry?: boolean;
  status?: UserStatus;
}

export interface Entity {
  id: string;
  slug: string;
  legal_name: string;
  country: string;
  entity_kind: 'operating' | 'elimination';
  entity_type: string;
  tax_form: string;
  parent_entity_id?: string | null;
  ownership_bps: number;
  consolidation_method: string;
  functional_currency: string;
  fiscal_year_start_month: number;
  default_basis: 'cash' | 'accrual';
  timezone: string;
  created_at: string;
}

export interface Account {
  id: string;
  entity_id: string;
  code: string;
  name: string;
  account_type: 'asset' | 'liability' | 'equity' | 'revenue' | 'expense';
  sub_type: string;
  parent_id?: string | null;
  currency: string;
  is_control_account: boolean;
  is_system: boolean;
  is_active: boolean;
  tax_line_code?: string | null;
  created_at: string;
}

export interface CreateAccountInput {
  code: string;
  name: string;
  account_type: Account['account_type'];
  sub_type?: string;
  currency?: string;
  tax_line_code?: string | null;
}

export interface Source {
  id: string;
  entity_id: string;
  entity_slug?: string;
  name: string;
  adapter: string;
  ledger_account_id?: string | null;
  ledger_account_code?: string | null;
  institution_name?: string | null;
  account_mask?: string | null;
  status: string;
  last_synced_at?: string | null;
  created_at: string;
}

export interface SyncSummary {
  source_id: string;
  raw_events_stored: number;
  staged_new: number;
  pending_settled: number;
  duplicates_skipped: number;
  fuzzy_duplicates_flagged: number;
  rules_matched: number;
  next_cursor?: string;
}

export interface StagedTransaction {
  id: string;
  entity_id: string;
  entity_slug?: string;
  source_id: string;
  raw_event_id: string;
  external_id: string;
  pending_external_id?: string | null;
  status: 'pending' | 'unmatched' | 'matched' | 'proposed' | 'posted' | 'ignored';
  transaction_date: string;
  authorized_date?: string | null;
  amount: MoneyDisplay;
  fee_minor?: number;
  counterparty_name: string;
  memo: string;
  suggested_account_code?: string | null;
  suggested_rule_id?: string | null;
  matched_entry_id?: string | null;
  matched_entry_number?: number | null;
  proposal_id?: string | null;
  fuzzy_duplicate_of?: string | null;
  created_at: string;
  updated_at: string;
}

export interface StagedListPage {
  staged_transactions: StagedTransaction[];
  total: number;
  next_cursor?: string;
}

export interface StagedStatusCounts {
  pending: number;
  unmatched: number;
  matched: number;
  proposed: number;
  posted: number;
  ignored: number;
  total: number;
}

export interface StagedCounterpartyGroup {
  counterparty_name: string;
  count: number;
  outflow_total: MoneyDisplay;
  inflow_total: MoneyDisplay;
  suggested_account_code?: string | null;
  fuzzy_duplicate_count: number;
  foreign_currency_count: number;
  fee_count: number;
  locked_count: number;
  transfer_pair_count: number;
  postable_count: number;
  postable_total: MoneyDisplay;
  currency: string;
}

export interface StagedTransferPair {
  outflow_staged_id: string;
  inflow_staged_id: string;
  outflow_source_id: string;
  inflow_source_id: string;
  outflow_date: string;
  inflow_date: string;
  amount: MoneyDisplay;
}

export interface StagedSummary {
  entity_slug: string;
  currency: string;
  counts: StagedStatusCounts;
  groups: StagedCounterpartyGroup[];
  transfer_pairs: StagedTransferPair[];
  last_synced_at?: string | null;
}

export interface BulkPostItem {
  staged_id: string;
  target_account_code?: string;
  fee_account_code?: string;
  memo?: string;
  fx_rate?: string;
}

export interface BulkPostResultItem {
  staged_id: string;
  posted: boolean;
  entry?: JournalEntry;
  error?: string;
  code?: string;
  hint?: string;
}

export interface BulkPostResult {
  posted_count: number;
  failed_count: number;
  results: BulkPostResultItem[];
}

export interface CategorizationRule {
  id: string;
  entity_id: string;
  name: string;
  priority: number;
  match_counterparty?: string;
  match_memo?: string;
  direction: 'any' | 'inflow' | 'outflow';
  target_account_code: string;
  fee_account_code?: string | null;
  is_active: boolean;
  created_at: string;
}

export interface JournalLineInput {
  account_code: string;
  direction: 'debit' | 'credit';
  currency?: string;
  amount?: string;
  amount_minor?: number;
  fx_rate?: string;
  memo?: string;
}

export interface PostEntryInput {
  entry_date: string;
  entry_kind?: string;
  is_adjusting?: boolean;
  description: string;
  reference?: string;
  memo?: string;
  idempotency_key?: string;
  lines: JournalLineInput[];
}

export interface JournalLine {
  id?: string;
  line_no: number;
  account_id: string;
  account_code: string;
  account_name: string;
  direction: 'debit' | 'credit';
  native: MoneyDisplay;
  fx_rate_nanos: number;
  fx_rate: string;
  fx_rate_date: string;
  fx_rate_source: string;
  functional: MoneyDisplay;
  memo?: string;
  reconciliation_id?: string | null;
  cleared_at?: string | null;
}

export interface JournalEntry {
  id: string;
  entity_id: string;
  entity_slug?: string;
  entry_number: number;
  entry_date: string;
  status: string;
  entry_kind: string;
  is_adjusting: boolean;
  description: string;
  reference?: string | null;
  memo?: string | null;
  reverses_entry_id?: string | null;
  intercompany_pair_id?: string | null;
  posted_by?: string | null;
  approved_by?: string | null;
  posted_at?: string | null;
  created_at: string;
  total_debit: MoneyDisplay;
  total_credit: MoneyDisplay;
  lines: JournalLine[];
}

export interface EntryListPage {
  entries: JournalEntry[];
  total: number;
  next_cursor?: string;
}

export interface EntryPreview {
  entity_slug: string;
  entry_date: string;
  balanced: boolean;
  period_locked: boolean;
  total_debit: MoneyDisplay;
  total_credit: MoneyDisplay;
  lines: JournalLine[];
  validation_errors?: string[];
}

export interface Proposal {
  id: string;
  entity_id: string;
  entity_slug?: string;
  kind: string;
  status: 'pending' | 'approved' | 'rejected';
  payload: PostEntryInput;
  proposer_id: string;
  proposer_label?: string;
  proposer_role: string;
  proposed_at: string;
  reviewer_id?: string | null;
  reviewer_label?: string | null;
  reviewer_role?: string | null;
  review_note?: string | null;
  resolved_at?: string | null;
  posted_entry_id?: string | null;
}

export interface PeriodLock {
  id: string;
  entity_id: string;
  entity_slug?: string;
  lock_through_date: string;
  mode: 'soft_close' | 'hard_close';
  locked_by: string;
  locked_at: string;
  reason: string;
  reopened_by?: string | null;
  reopened_at?: string | null;
  reopen_reason?: string | null;
}

export interface ReportLine {
  code: string;
  name: string;
  account_type: Account['account_type'];
  sub_type: string;
  tax_line_code?: string | null;
  amount: MoneyDisplay;
}

export interface ProfitAndLossReport {
  entity_slug: string;
  from_date: string;
  to_date: string;
  basis: 'cash' | 'accrual';
  exclude_adjusting: boolean;
  currency: string;
  revenue: ReportLine[];
  cogs: ReportLine[];
  operating_expenses: ReportLine[];
  total_revenue: MoneyDisplay;
  total_cogs: MoneyDisplay;
  gross_profit: MoneyDisplay;
  total_expenses: MoneyDisplay;
  net_income: MoneyDisplay;
}

export interface MonthlyProfitBucket {
  month: string; // YYYY-MM
  from_date: string; // YYYY-MM-DD
  to_date: string; // YYYY-MM-DD
  revenue: MoneyDisplay;
  expenses: MoneyDisplay;
  net_income: MoneyDisplay;
  closed: boolean;
}

export interface MonthlyProfitReport {
  entity_slug: string;
  from_date: string;
  to_date: string;
  basis: 'cash' | 'accrual';
  currency: string;
  closed_through_date?: string | null;
  total_revenue: MoneyDisplay;
  total_expenses: MoneyDisplay;
  net_income: MoneyDisplay;
  months: MonthlyProfitBucket[];
}

export interface BalanceSheetReport {
  entity_slug: string;
  as_of: string;
  currency: string;
  assets: ReportLine[];
  liabilities: ReportLine[];
  equity: ReportLine[];
  current_net_income: MoneyDisplay;
  total_assets: MoneyDisplay;
  total_liabilities: MoneyDisplay;
  total_equity: MoneyDisplay;
  total_liabilities_and_equity: MoneyDisplay;
  balanced: boolean;
}

export interface TrialBalanceRow {
  code: string;
  name: string;
  account_type: Account['account_type'];
  sub_type: string;
  tax_line_code?: string | null;
  debit: MoneyDisplay;
  credit: MoneyDisplay;
  net: MoneyDisplay;
}

export interface TrialBalanceReport {
  entity_slug: string;
  as_of: string;
  currency: string;
  exclude_adjusting: boolean;
  balanced: boolean;
  total_debit: MoneyDisplay;
  total_credit: MoneyDisplay;
  accounts: TrialBalanceRow[];
}

export interface ConsolidatedRow {
  code: string;
  name: string;
  account_type: Account['account_type'];
  parent: MoneyDisplay;
  subsidiaries: MoneyDisplay;
  eliminations: MoneyDisplay;
  consolidated: MoneyDisplay;
}

export interface ConsolidatedTrialBalanceReport {
  parent_slug: string;
  subsidiary_slugs: string[];
  elimination_slugs?: string[];
  as_of: string;
  currency: string;
  auto_eliminated: boolean;
  parent_balanced: boolean;
  subsidiaries_balanced: boolean;
  eliminations_balanced: boolean;
  balanced: boolean;
  parent_diff: MoneyDisplay;
  subsidiaries_diff: MoneyDisplay;
  eliminations_diff: MoneyDisplay;
  consolidated_diff: MoneyDisplay;
  total_debit: MoneyDisplay;
  total_credit: MoneyDisplay;
  rows: ConsolidatedRow[];
}

export interface CashFlowReport {
  entity_slug: string;
  from_date: string;
  to_date: string;
  currency: string;
  net_income: MoneyDisplay;
  operating_cash_flow: MoneyDisplay;
  investing_cash_flow: MoneyDisplay;
  financing_cash_flow: MoneyDisplay;
  net_change_in_cash: MoneyDisplay;
  opening_cash: MoneyDisplay;
  ending_cash: MoneyDisplay;
  tied_out: boolean;
}

export interface GeneralLedgerRow {
  line_id: string;
  entry_id: string;
  entry_number: number;
  entry_date: string;
  entry_kind: string;
  is_adjusting: boolean;
  account_code: string;
  account_name: string;
  direction: 'debit' | 'credit';
  native: MoneyDisplay;
  fx_rate: string;
  functional: MoneyDisplay;
  running_balance: MoneyDisplay;
  description: string;
  reference?: string | null;
  memo?: string;
  reconciled: boolean;
}

export interface Vendor1099Row {
  counterparty_code: string;
  counterparty_name: string;
  tax_classification: string;
  w9_status: string;
  has_tin: boolean;
  reportable_total: MoneyDisplay;
  excluded_card_total: MoneyDisplay;
  meets_threshold: boolean;
  missing_w9_alert: boolean;
}

export interface Report1099 {
  entity_slug: string;
  tax_year: number;
  currency: string;
  threshold: MoneyDisplay;
  rule_citation: string;
  vendors: Vendor1099Row[];
  filing_required_count: number;
  missing_w9_count: number;
}

export interface SanityCheckItem {
  name: string;
  severity: 'fatal' | 'warning';
  passed: boolean;
  detail: string;
}

export interface SanityCheckReport {
  entity_slug: string;
  tax_year: number;
  ready: boolean;
  checks: SanityCheckItem[];
}

export interface Reconciliation {
  id: string;
  entity_id: string;
  entity_slug?: string;
  account_id: string;
  account_code: string;
  statement_start_date: string;
  statement_end_date: string;
  statement_opening: MoneyDisplay;
  statement_ending: MoneyDisplay;
  cleared_balance: MoneyDisplay;
  variance: MoneyDisplay;
  status: 'draft' | 'finalized';
  finalized_by?: string | null;
  finalized_at?: string | null;
  created_by: string;
  created_at: string;
}

export interface VerifyCheck {
  name: string;
  status: 'pass' | 'fail';
  detail: string;
}

export interface VerifyReport {
  healthy: boolean;
  dialect: string;
  entity_count: number;
  account_count: number;
  posted_entries: number;
  audit_rows: number;
  audit_head_hash: string;
  checks: VerifyCheck[];
}

export interface AuditEvent {
  seq: number;
  id: string;
  entity_id?: string | null;
  actor_id: string;
  actor_label?: string;
  actor_role: string;
  action: string;
  resource_type: string;
  resource_id: string;
  prev_hash: string;
  row_hash: string;
  created_at: string;
}

export interface IngestRecord {
  external_id: string;
  transaction_date: string;
  posted_date?: string;
  amount_minor: number;
  currency: string;
  direction?: string;
  counterparty_name?: string;
  memo?: string;
  status?: string;
  fee_minor?: number;
}

export interface CreateSourceInput {
  name: string;
  adapter: string;
  ledger_account_code: string;
  fee_account_code?: string;
  currency?: string;
  credentials_json?: string;
}

export interface CreateEntityInput {
  slug: string;
  legal_name: string;
  entity_type: string;
  tax_form: string;
  functional_currency?: string;
  default_basis?: 'cash' | 'accrual';
  fiscal_year_start_month?: number;
  parent_entity_id?: string | null;
  seed_default_chart?: boolean;
}

export interface Counterparty {
  id: string;
  entity_id: string;
  entity_slug?: string;
  code: string;
  name: string;
  email?: string;
  is_customer: boolean;
  is_vendor: boolean;
  is_owner: boolean;
  is_employee: boolean;
  default_currency: string;
  payment_terms_days: number;
  is_1099_eligible: boolean;
  tax_classification: string;
  w9_status: string;
  has_tin: boolean;
  is_active: boolean;
  created_at: string;
}

export interface CreateCounterpartyInput {
  code: string;
  name: string;
  email?: string;
  is_customer?: boolean;
  is_vendor?: boolean;
  is_owner?: boolean;
  is_employee?: boolean;
  default_currency?: string;
  payment_terms_days?: number;
  is_1099_eligible?: boolean;
  tax_classification?: string;
  w9_status?: string;
  tin?: string;
}

export interface DocumentLine {
  id: string;
  line_no: number;
  account_code: string;
  description: string;
  native: MoneyDisplay;
  functional: MoneyDisplay;
  tax_minor?: number;
}

export interface Document {
  id: string;
  entity_id: string;
  entity_slug?: string;
  doc_type: 'estimate' | 'invoice' | 'credit_note' | 'bill' | 'vendor_credit';
  doc_number: string;
  counterparty_id: string;
  counterparty_name?: string;
  status: 'draft' | 'issued' | 'partial' | 'paid' | 'void';
  issue_date: string;
  due_date: string;
  native_total: MoneyDisplay;
  functional_total: MoneyDisplay;
  tax_total: MoneyDisplay;
  fx_rate_nanos: number;
  fx_rate: string;
  fx_rate_date: string;
  memo?: string;
  posted_entry_id?: string | null;
  void_entry_id?: string | null;
  created_by: string;
  created_at: string;
  lines?: DocumentLine[];
}

export interface CreateDocumentInput {
  doc_type: 'estimate' | 'invoice' | 'credit_note' | 'bill' | 'vendor_credit';
  doc_number?: string;
  counterparty_code: string;
  issue_date: string;
  due_date?: string;
  currency?: string;
  fx_rate?: string;
  memo?: string;
  lines: Array<{
    account_code: string;
    description: string;
    amount: string;
    tax_amount?: string;
  }>;
}

export interface RecordPaymentInput {
  direction: 'inflow' | 'outflow';
  counterparty_code: string;
  bank_account_code: string;
  payment_date: string;
  payment_method: string;
  currency?: string;
  amount: string;
  fx_rate?: string;
  reference?: string;
  memo?: string;
  allocations?: Array<{
    document_id: string;
    amount: string;
  }>;
}

export interface AgingBucketRow {
  document_id: string;
  doc_number: string;
  counterparty_name: string;
  issue_date: string;
  due_date: string;
  days_past_due: number;
  bucket: 'current' | '1-30' | '31-60' | '61-90' | '90+';
  open_native: MoneyDisplay;
  open_functional: MoneyDisplay;
}

export interface AgingReport {
  entity_slug: string;
  side: 'ar' | 'ap';
  as_of: string;
  currency: string;
  current: MoneyDisplay;
  days_1_30: MoneyDisplay;
  days_31_60: MoneyDisplay;
  days_61_90: MoneyDisplay;
  days_90_plus: MoneyDisplay;
  total_open: MoneyDisplay;
  items: AgingBucketRow[];
}

export interface TokenRecord {
  id: string;
  label: string;
  prefix: string;
  role: string;
  pack: string;
  entity_scope?: string[];
  created_by: string;
  created_at: string;
  expires_at?: string | null;
  revoked_at?: string | null;
}

export interface IssuedToken extends TokenRecord {
  token: string;
}

export interface IssueTokenInput {
  label: string;
  role: string;
  pack?: string;
  entity_scope?: string[];
  entity_scope_mode?: 'all' | 'selected';
  expires_at?: string;
}

export interface ExpenseClaimLine {
  id: string;
  claim_id: string;
  line_no: number;
  expense_date: string;
  merchant: string;
  account_code: string;
  native: MoneyDisplay;
  fx_rate_nanos: number;
  fx_rate: string;
  fx_rate_date: string;
  fx_rate_source: string;
  functional: MoneyDisplay;
  business_purpose: string;
  attendees_or_trip?: string;
  payment_method?: string;
  de_minimis_flag: boolean;
  attachment_id?: string | null;
}

export interface ExpenseClaim {
  id: string;
  entity_id: string;
  entity_slug?: string;
  claim_number: number;
  claimant: string;
  title: string;
  claim_date: string;
  status: 'draft' | 'submitted' | 'approved' | 'settled';
  total_functional: MoneyDisplay;
  submitted_by?: string | null;
  submitted_at?: string | null;
  approved_by?: string | null;
  approved_at?: string | null;
  accrual_entry_id?: string | null;
  settlement_entry_id?: string | null;
  created_by: string;
  created_at: string;
  lines?: ExpenseClaimLine[];
}

export interface CreateClaimInput {
  claimant: string;
  title: string;
  claim_date?: string;
}

export interface AddClaimLineInput {
  expense_date: string;
  merchant: string;
  account_code: string;
  currency?: string;
  amount: string;
  fx_rate?: string;
  fx_rate_date?: string;
  fx_rate_source?: string;
  business_purpose: string;
  attendees_or_trip?: string;
  payment_method?: string;
  attachment_id?: string;
}

export interface AttachmentLink {
  attachment_id: string;
  target_type: string;
  target_id: string;
  created_by: string;
  created_at: string;
}

export interface Attachment {
  id: string;
  entity_id: string;
  entity_slug?: string;
  sha256: string;
  mime_type: string;
  byte_size: number;
  original_filename: string;
  storage_key: string;
  extracted_text?: string | null;
  uploaded_by: string;
  created_at: string;
  links?: AttachmentLink[];
}

export interface Schedule {
  id: string;
  entity_id: string;
  entity_slug?: string;
  name: string;
  schedule_kind: 'prepaid' | 'rev_rec' | 'depreciation' | 'recurring';
  debit_account_code: string;
  credit_account_code: string;
  total_amount: MoneyDisplay;
  total_periods: number;
  completed_periods: number;
  due_periods: number;
  next_period_amount?: MoneyDisplay;
  start_date: string;
  status: string;
  memo?: string;
  created_by: string;
  created_at: string;
}

export interface CreateScheduleInput {
  name: string;
  schedule_kind: 'prepaid' | 'rev_rec' | 'depreciation' | 'recurring';
  debit_account_code: string;
  credit_account_code: string;
  currency?: string;
  total_amount: string;
  total_periods: number;
  start_date: string;
  memo?: string;
}

export interface ScheduleRun {
  id: string;
  schedule_id: string;
  period_index: number;
  period_key: string;
  run_date: string;
  amount: MoneyDisplay;
  journal_entry_id: string;
  created_at: string;
}

export interface DimensionValue {
  id: string;
  entity_id: string;
  dimension_id: string;
  code: string;
  name: string;
  is_active: boolean;
  created_at: string;
}

export interface Dimension {
  id: string;
  entity_id: string;
  slug: string;
  name: string;
  values?: DimensionValue[];
  created_at: string;
}
