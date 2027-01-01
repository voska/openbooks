import type {
  AcceptInviteInput,
  Account,
  AddClaimLineInput,
  AgingReport,
  Attachment,
  AttachmentLink,
  AuditEvent,
  AuthConfig,
  BalanceSheetReport,
  BulkPostItem,
  BulkPostResult,
  CashFlowReport,
  CategorizationRule,
  ConsolidatedTrialBalanceReport,
  Counterparty,
  CreateAccountInput,
  CreateClaimInput,
  CreateCounterpartyInput,
  CreateDocumentInput,
  CreateEntityInput,
  CreateScheduleInput,
  CreateSourceInput,
  Dimension,
  DimensionValue,
  Document,
  Entity,
  EntryListPage,
  EntryPreview,
  ExpenseClaim,
  ExpenseClaimLine,
  GeneralLedgerRow,
  IngestRecord,
  InvitePreview,
  InviteUserInput,
  IssuedInvite,
  IssuedToken,
  IssueTokenInput,
  JournalEntry,
  MonthlyProfitReport,
  PeriodLock,
  PostEntryInput,
  ProfitAndLossReport,
  Proposal,
  Reconciliation,
  RecordPaymentInput,
  Report1099,
  SanityCheckReport,
  Schedule,
  ScheduleRun,
  SessionAuthResponse,
  SetupOwnerInput,
  SignInPasswordInput,
  Source,
  StagedListPage,
  StagedSummary,
  StagedTransaction,
  SyncSummary,
  TokenRecord,
  TrialBalanceReport,
  UpdateUserInput,
  User,
  VerifyReport,
  WhoAmI,
} from './types';

const TOKEN_LOCAL_KEY = 'obk_web_token';
const TOKEN_SESSION_KEY = 'obk_web_token_session';

export class ApiError extends Error {
  status: number;
  code: string;
  detail: string;
  hint: string;

  constructor(status: number, detail: string, code = '', hint = '') {
    super(detail || `HTTP ${status}`);
    this.status = status;
    this.code = code;
    this.detail = detail || `HTTP ${status}`;
    this.hint = hint;
  }
}

export function getStoredToken(): string | null {
  try {
    return sessionStorage.getItem(TOKEN_SESSION_KEY) ?? localStorage.getItem(TOKEN_LOCAL_KEY);
  } catch {
    return null;
  }
}

export function setStoredToken(token: string | null, persist = true): void {
  try {
    sessionStorage.removeItem(TOKEN_SESSION_KEY);
    localStorage.removeItem(TOKEN_LOCAL_KEY);
    if (token) {
      if (persist) {
        localStorage.setItem(TOKEN_LOCAL_KEY, token);
      } else {
        sessionStorage.setItem(TOKEN_SESSION_KEY, token);
      }
    }
  } catch {
    // ignore storage errors in restricted environments
  }
}

async function parseError(res: Response): Promise<ApiError> {
  const ct = res.headers.get('content-type') ?? '';
  if (ct.includes('json')) {
    try {
      const body = (await res.json()) as {
        type?: string;
        title?: string;
        detail?: string;
        errors?: Array<{ message?: string; location?: string }>;
      };
      const hint = body.errors?.find((e) => e.location === 'hint')?.message ?? body.errors?.[0]?.message ?? '';
      const code = body.type?.split(':').pop() ?? '';
      return new ApiError(res.status, body.detail || body.title || res.statusText, code, hint);
    } catch {
      // fall through
    }
  }
  const text = (await res.text().catch(() => '')).trim();
  return new ApiError(res.status, text || res.statusText);
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  tokenOverride?: string | null;
  skipAuth?: boolean;
  headers?: Record<string, string>;
  signal?: AbortSignal;
}

async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = {
    Accept: 'application/json',
    ...(opts.headers ?? {}),
  };
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json';
  }
  if (!opts.skipAuth) {
    const token = opts.tokenOverride !== undefined ? opts.tokenOverride : getStoredToken();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
  }

  const res = await fetch(path, {
    method: opts.method ?? 'GET',
    headers,
    body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
    signal: opts.signal,
  });

  if (!res.ok) {
    throw await parseError(res);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

const enc = encodeURIComponent;

function qs(params: Record<string, string | number | boolean | undefined | null>): string {
  const sp = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== null && v !== '') {
      sp.set(k, String(v));
    }
  }
  const str = sp.toString();
  return str ? `?${str}` : '';
}

export const api = {
  authConfig(): Promise<AuthConfig> {
    return request<AuthConfig>('/v1/auth/config', { skipAuth: true });
  },

  setupOwner(input: SetupOwnerInput): Promise<SessionAuthResponse> {
    return request<SessionAuthResponse>('/v1/auth/setup', {
      method: 'POST',
      body: input,
      skipAuth: true,
    });
  },

  signInPassword(input: SignInPasswordInput): Promise<SessionAuthResponse> {
    return request<SessionAuthResponse>('/v1/auth/session', {
      method: 'POST',
      body: input,
      skipAuth: true,
    });
  },

  signOutSession(): Promise<{ signed_out: boolean }> {
    return request<{ signed_out: boolean }>('/v1/auth/session', {
      method: 'DELETE',
      skipAuth: true,
    });
  },

  previewInvite(token: string): Promise<InvitePreview> {
    return request<InvitePreview>(`/v1/auth/invites/${enc(token)}`, { skipAuth: true });
  },

  acceptInvite(token: string, input: AcceptInviteInput): Promise<SessionAuthResponse> {
    return request<SessionAuthResponse>(`/v1/auth/invites/${enc(token)}/accept`, {
      method: 'POST',
      body: input,
      skipAuth: true,
    });
  },

  listUsers(): Promise<User[]> {
    return request<{ users: User[] }>('/v1/users').then((r) => r.users ?? []);
  },

  inviteUser(input: InviteUserInput): Promise<IssuedInvite> {
    return request<IssuedInvite>('/v1/users/invite', { method: 'POST', body: input });
  },

  reinviteUser(id: string): Promise<IssuedInvite> {
    return request<IssuedInvite>(`/v1/users/${enc(id)}/reinvite`, { method: 'POST' });
  },

  updateUser(id: string, input: UpdateUserInput): Promise<User> {
    return request<User>(`/v1/users/${enc(id)}`, { method: 'PATCH', body: input });
  },

  revokeUserSessions(id: string): Promise<{ revoked: boolean; user_id: string }> {
    return request<{ revoked: boolean; user_id: string }>(`/v1/users/${enc(id)}/revoke-sessions`, {
      method: 'POST',
    });
  },

  whoami(opts?: { tokenOverride?: string | null; skipAuth?: boolean }): Promise<WhoAmI> {
    return request<WhoAmI>('/v1/whoami', opts);
  },

  verify(): Promise<VerifyReport> {
    return request<VerifyReport>('/v1/verify');
  },

  listAuditLog(entity?: string, limit = 50): Promise<AuditEvent[]> {
    return request<{ events: AuditEvent[] }>(`/v1/audit-log${qs({ entity, limit })}`).then(
      (r) => r.events ?? [],
    );
  },

  listEntities(): Promise<Entity[]> {
    return request<{ entities: Entity[] }>('/v1/entities').then((r) => r.entities ?? []);
  },

  createEntity(input: CreateEntityInput): Promise<Entity> {
    return request<Entity>('/v1/entities', { method: 'POST', body: input });
  },

  listTokens(): Promise<TokenRecord[]> {
    return request<{ tokens: TokenRecord[] }>('/v1/tokens').then((r) => r.tokens ?? []);
  },

  listPacks(): Promise<string[]> {
    return request<{ packs: Array<{ key: string }> }>('/v1/packs').then((r) =>
      r.packs.map((p) => p.key),
    );
  },

  createToken(input: IssueTokenInput): Promise<IssuedToken> {
    return request<IssuedToken>('/v1/tokens', { method: 'POST', body: input });
  },

  revokeToken(id: string): Promise<{ revoked: boolean; id: string }> {
    return request<{ revoked: boolean; id: string }>(`/v1/tokens/${enc(id)}/revoke`, {
      method: 'POST',
    });
  },

  listAccounts(entity: string, includeInactive = false): Promise<Account[]> {
    return request<{ accounts: Account[] }>(
      `/v1/entities/${enc(entity)}/accounts${qs({ include_inactive: includeInactive || undefined })}`,
    ).then((r) => r.accounts ?? []);
  },

  createAccount(entity: string, input: CreateAccountInput): Promise<Account> {
    return request<Account>(`/v1/entities/${enc(entity)}/accounts`, {
      method: 'POST',
      body: input,
    });
  },

  archiveAccount(entity: string, code: string): Promise<Account> {
    return request<Account>(`/v1/entities/${enc(entity)}/accounts/${enc(code)}/archive`, {
      method: 'POST',
      body: {},
    });
  },

  updateAccountTaxMap(entity: string, code: string, taxLineCode: string | null): Promise<Account> {
    return request<Account>(`/v1/entities/${enc(entity)}/accounts/${enc(code)}/tax-map`, {
      method: 'PATCH',
      body: { tax_line_code: taxLineCode },
    });
  },

  listSources(entity: string): Promise<Source[]> {
    return request<{ sources: Source[] }>(`/v1/entities/${enc(entity)}/sources`).then(
      (r) => r.sources ?? [],
    );
  },

  createSource(entity: string, input: CreateSourceInput): Promise<Source> {
    return request<Source>(`/v1/entities/${enc(entity)}/sources`, {
      method: 'POST',
      body: input,
    });
  },

  syncSource(entity: string, sourceId: string): Promise<SyncSummary> {
    return request<SyncSummary>(`/v1/entities/${enc(entity)}/sources/${enc(sourceId)}/sync`, {
      method: 'POST',
      body: {},
    });
  },

  parseStatement(
    entity: string,
    body: { filename: string; content: string; currency?: string },
  ): Promise<IngestRecord[]> {
    return request<{ records: IngestRecord[] }>(
      `/v1/entities/${enc(entity)}/statements/parse`,
      { method: 'POST', body },
    ).then((r) => r.records ?? []);
  },

  ingestSourceBatch(
    entity: string,
    sourceId: string,
    records: IngestRecord[],
  ): Promise<SyncSummary> {
    return request<SyncSummary>(`/v1/entities/${enc(entity)}/sources/${enc(sourceId)}/ingest`, {
      method: 'POST',
      body: { records },
    });
  },

  listRules(entity: string): Promise<CategorizationRule[]> {
    return request<{ rules: CategorizationRule[] }>(`/v1/entities/${enc(entity)}/rules`).then(
      (r) => r.rules ?? [],
    );
  },

  stagedSummary(entity: string): Promise<StagedSummary> {
    return request<StagedSummary>(`/v1/entities/${enc(entity)}/staged-transactions/summary`);
  },

  listStaged(
    entity: string,
    params: {
      status?: string;
      source_id?: string;
      counterparty?: string;
      counterparty_filter?: boolean;
      q?: string;
      cursor?: string;
      limit?: number;
    },
  ): Promise<StagedListPage> {
    return request<StagedListPage>(
      `/v1/entities/${enc(entity)}/staged-transactions${qs({
        status: params.status,
        source_id: params.source_id,
        counterparty: params.counterparty,
        counterparty_filter: params.counterparty_filter || undefined,
        q: params.q,
        cursor: params.cursor,
        limit: params.limit ?? 100,
      })}`,
    );
  },

  postStaged(
    entity: string,
    stagedId: string,
    body: {
      target_account_code?: string;
      fee_account_code?: string;
      memo?: string;
      fx_rate?: string;
    },
  ): Promise<JournalEntry> {
    return request<JournalEntry>(
      `/v1/entities/${enc(entity)}/staged-transactions/${enc(stagedId)}/post`,
      { method: 'POST', body },
    );
  },

  bulkPostStaged(entity: string, items: BulkPostItem[]): Promise<BulkPostResult> {
    return request<BulkPostResult>(`/v1/entities/${enc(entity)}/staged-transactions/bulk-post`, {
      method: 'POST',
      body: { items },
    });
  },

  matchStaged(entity: string, stagedId: string, entryId: string): Promise<StagedTransaction> {
    return request<StagedTransaction>(
      `/v1/entities/${enc(entity)}/staged-transactions/${enc(stagedId)}/match`,
      { method: 'POST', body: { entry_id: entryId } },
    );
  },

  ignoreStaged(entity: string, stagedId: string, reason?: string): Promise<StagedTransaction> {
    return request<StagedTransaction>(
      `/v1/entities/${enc(entity)}/staged-transactions/${enc(stagedId)}/ignore`,
      { method: 'POST', body: { reason: reason ?? '' } },
    );
  },

  createRule(
    entity: string,
    input: {
      name: string;
      match_counterparty?: string;
      match_memo?: string;
      direction?: 'any' | 'inflow' | 'outflow';
      target_account_code: string;
      fee_account_code?: string | null;
    },
  ): Promise<CategorizationRule> {
    return request<CategorizationRule>(`/v1/entities/${enc(entity)}/rules`, {
      method: 'POST',
      body: input,
    });
  },

  listEntries(
    entity: string,
    params: { from?: string; to?: string; q?: string; cursor?: string; limit?: number } = {},
  ): Promise<EntryListPage> {
    return request<EntryListPage>(
      `/v1/entities/${enc(entity)}/entries${qs({
        from: params.from,
        to: params.to,
        q: params.q,
        cursor: params.cursor,
        limit: params.limit ?? 50,
      })}`,
    );
  },

  getEntry(entity: string, entryId: string): Promise<JournalEntry> {
    return request<JournalEntry>(`/v1/entities/${enc(entity)}/entries/${enc(entryId)}`);
  },

  listCounterparties(entity: string): Promise<Counterparty[]> {
    return request<{ counterparties: Counterparty[] }>(
      `/v1/entities/${enc(entity)}/counterparties`,
    ).then((r) => r.counterparties ?? []);
  },

  createCounterparty(entity: string, input: CreateCounterpartyInput): Promise<Counterparty> {
    return request<Counterparty>(`/v1/entities/${enc(entity)}/counterparties`, {
      method: 'POST',
      body: input,
    });
  },

  revealCounterpartyTIN(entity: string, code: string): Promise<{ code: string; tin: string }> {
    return request<{ code: string; tin: string }>(
      `/v1/entities/${enc(entity)}/counterparties/${enc(code)}/reveal-tin`,
      { method: 'POST', body: {} },
    );
  },

  /* ---------- Reimbursements / Expense Claims ---------- */

  listExpenseClaims(entity: string, status?: string): Promise<ExpenseClaim[]> {
    return request<{ claims: ExpenseClaim[] }>(
      `/v1/entities/${enc(entity)}/expense-claims${qs({ status })}`,
    ).then((r) => r.claims ?? []);
  },

  getExpenseClaim(entity: string, id: string): Promise<ExpenseClaim> {
    return request<ExpenseClaim>(`/v1/entities/${enc(entity)}/expense-claims/${enc(id)}`);
  },

  createExpenseClaim(entity: string, input: CreateClaimInput): Promise<ExpenseClaim> {
    return request<ExpenseClaim>(`/v1/entities/${enc(entity)}/expense-claims`, {
      method: 'POST',
      body: input,
    });
  },

  addExpenseClaimLine(
    entity: string,
    claimId: string,
    input: AddClaimLineInput,
  ): Promise<ExpenseClaimLine> {
    return request<ExpenseClaimLine>(
      `/v1/entities/${enc(entity)}/expense-claims/${enc(claimId)}/lines`,
      { method: 'POST', body: input },
    );
  },

  submitExpenseClaim(entity: string, claimId: string): Promise<ExpenseClaim> {
    return request<ExpenseClaim>(
      `/v1/entities/${enc(entity)}/expense-claims/${enc(claimId)}/submit`,
      { method: 'POST', body: {} },
    );
  },

  approveExpenseClaim(
    entity: string,
    claimId: string,
    payableAccountCode?: string,
  ): Promise<{ claim: ExpenseClaim; entry: JournalEntry }> {
    return request<{ claim: ExpenseClaim; entry: JournalEntry }>(
      `/v1/entities/${enc(entity)}/expense-claims/${enc(claimId)}/approve`,
      {
        method: 'POST',
        body: payableAccountCode ? { payable_account_code: payableAccountCode } : {},
      },
    );
  },

  settleExpenseClaim(
    entity: string,
    claimId: string,
    body: { bank_account_code?: string; payable_account_code?: string; settle_date?: string },
  ): Promise<{ claim: ExpenseClaim; entry: JournalEntry }> {
    return request<{ claim: ExpenseClaim; entry: JournalEntry }>(
      `/v1/entities/${enc(entity)}/expense-claims/${enc(claimId)}/settle`,
      { method: 'POST', body },
    );
  },

  /* ---------- Receipts & Evidence Vault (Attachments) ---------- */

  listAttachments(entity: string, unlinked?: boolean): Promise<Attachment[]> {
    return request<{ attachments: Attachment[] }>(
      `/v1/entities/${enc(entity)}/attachments${qs({ unlinked: unlinked || undefined })}`,
    ).then((r) => r.attachments ?? []);
  },

  getAttachment(entity: string, id: string): Promise<Attachment> {
    return request<Attachment>(`/v1/entities/${enc(entity)}/attachments/${enc(id)}`);
  },

  async uploadAttachment(
    entity: string,
    file: File,
    extractedText?: string,
  ): Promise<Attachment> {
    const token = getStoredToken();
    const headers: Record<string, string> = {
      Accept: 'application/json',
      'Content-Type': file.type || 'application/octet-stream',
      'X-Filename': `UTF-8''${encodeURIComponent(file.name || 'receipt.bin')}`,
    };
    if (extractedText && extractedText.trim()) {
      headers['X-Extracted-Text'] = `UTF-8''${encodeURIComponent(extractedText.trim().slice(0, 2000))}`;
    }
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
    const res = await fetch(`/v1/entities/${enc(entity)}/attachments`, {
      method: 'POST',
      headers,
      body: file,
    });
    if (!res.ok) {
      throw await parseError(res);
    }
    return (await res.json()) as Attachment;
  },

  async fetchAttachmentBlob(entity: string, id: string): Promise<Blob> {
    const token = getStoredToken();
    const headers: Record<string, string> = {};
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
    const res = await fetch(`/v1/entities/${enc(entity)}/attachments/${enc(id)}/content`, {
      headers,
    });
    if (!res.ok) {
      throw await parseError(res);
    }
    return await res.blob();
  },

  linkAttachment(
    entity: string,
    id: string,
    targetType: string,
    targetId: string,
  ): Promise<AttachmentLink> {
    return request<AttachmentLink>(`/v1/entities/${enc(entity)}/attachments/${enc(id)}/links`, {
      method: 'POST',
      body: { target_type: targetType, target_id: targetId },
    });
  },

  unlinkAttachment(
    entity: string,
    id: string,
    targetType: string,
    targetId: string,
  ): Promise<{ unlinked: boolean }> {
    return request<{ unlinked: boolean }>(
      `/v1/entities/${enc(entity)}/attachments/${enc(id)}/links${qs({
        target_type: targetType,
        target_id: targetId,
      })}`,
      { method: 'DELETE' },
    );
  },

  /* ---------- Schedules ---------- */

  listSchedules(entity: string): Promise<Schedule[]> {
    return request<{ schedules: Schedule[] }>(
      `/v1/entities/${enc(entity)}/schedules`,
    ).then((r) => r.schedules ?? []);
  },

  createSchedule(entity: string, input: CreateScheduleInput): Promise<Schedule> {
    return request<Schedule>(`/v1/entities/${enc(entity)}/schedules`, {
      method: 'POST',
      body: input,
    });
  },

  runSchedulePeriod(
    entity: string,
    scheduleId: string,
    body: { period_key: string; run_date: string },
  ): Promise<ScheduleRun> {
    return request<ScheduleRun>(
      `/v1/entities/${enc(entity)}/schedules/${enc(scheduleId)}/run`,
      { method: 'POST', body },
    );
  },

  /* ---------- Dimensions ---------- */

  listDimensions(entity: string): Promise<Dimension[]> {
    return request<{ dimensions: Dimension[] }>(
      `/v1/entities/${enc(entity)}/dimensions`,
    ).then((r) => r.dimensions ?? []);
  },

  createDimension(
    entity: string,
    input: { slug: string; name: string },
  ): Promise<Dimension> {
    return request<Dimension>(`/v1/entities/${enc(entity)}/dimensions`, {
      method: 'POST',
      body: input,
    });
  },

  createDimensionValue(
    entity: string,
    slug: string,
    input: { code: string; name?: string },
  ): Promise<DimensionValue> {
    return request<DimensionValue>(
      `/v1/entities/${enc(entity)}/dimensions/${enc(slug)}/values`,
      { method: 'POST', body: input },
    );
  },

  listDocuments(
    entity: string,
    params: { doc_type?: string; status?: string } = {},
  ): Promise<Document[]> {
    return request<{ documents: Document[] }>(
      `/v1/entities/${enc(entity)}/documents${qs(params)}`,
    ).then((r) => r.documents ?? []);
  },

  getDocument(entity: string, id: string): Promise<Document> {
    return request<Document>(`/v1/entities/${enc(entity)}/documents/${enc(id)}`);
  },

  createDocument(entity: string, input: CreateDocumentInput): Promise<Document> {
    return request<Document>(`/v1/entities/${enc(entity)}/documents`, {
      method: 'POST',
      body: input,
    });
  },

  issueDocument(entity: string, id: string): Promise<{ document: Document; entry?: JournalEntry }> {
    return request<{ document: Document; entry?: JournalEntry }>(
      `/v1/entities/${enc(entity)}/documents/${enc(id)}/issue`,
      { method: 'POST', body: {} },
    );
  },

  voidDocument(entity: string, id: string, reason?: string): Promise<Document> {
    return request<Document>(`/v1/entities/${enc(entity)}/documents/${enc(id)}/void`, {
      method: 'POST',
      body: { reason: reason ?? '' },
    });
  },

  recordPayment(entity: string, input: RecordPaymentInput): Promise<unknown> {
    return request(`/v1/entities/${enc(entity)}/payments`, {
      method: 'POST',
      body: input,
    });
  },

  aging(entity: string, side: 'ar' | 'ap', asOf?: string): Promise<AgingReport> {
    return request<AgingReport>(
      `/v1/entities/${enc(entity)}/reports/aging${qs({ side, as_of: asOf })}`,
    );
  },

  previewEntry(entity: string, input: PostEntryInput, signal?: AbortSignal): Promise<EntryPreview> {
    return request<EntryPreview>(`/v1/entities/${enc(entity)}/entries/preview`, {
      method: 'POST',
      body: input,
      signal,
    });
  },

  postEntry(entity: string, input: PostEntryInput, idempotencyKey?: string): Promise<JournalEntry> {
    const headers: Record<string, string> = {};
    if (idempotencyKey) {
      headers['Idempotency-Key'] = idempotencyKey;
    }
    return request<JournalEntry>(`/v1/entities/${enc(entity)}/entries`, {
      method: 'POST',
      body: input,
      headers,
    });
  },

  proposeEntry(entity: string, input: PostEntryInput): Promise<Proposal> {
    return request<Proposal>(`/v1/entities/${enc(entity)}/proposals`, {
      method: 'POST',
      body: input,
    });
  },

  reverseEntry(
    entity: string,
    entryId: string,
    body: { reverse_date?: string; reason?: string },
  ): Promise<JournalEntry> {
    return request<JournalEntry>(`/v1/entities/${enc(entity)}/entries/${enc(entryId)}/reverse`, {
      method: 'POST',
      body,
    });
  },

  listProposals(entity: string, status?: string): Promise<Proposal[]> {
    return request<{ proposals: Proposal[] }>(
      `/v1/entities/${enc(entity)}/proposals${qs({ status })}`,
    ).then((r) => r.proposals ?? []);
  },

  approveProposal(
    entity: string,
    proposalId: string,
    note?: string,
  ): Promise<{ proposal: Proposal; entry: JournalEntry }> {
    return request<{ proposal: Proposal; entry: JournalEntry }>(
      `/v1/entities/${enc(entity)}/proposals/${enc(proposalId)}/approve`,
      { method: 'POST', body: { note: note ?? '' } },
    );
  },

  rejectProposal(entity: string, proposalId: string, note?: string): Promise<Proposal> {
    return request<Proposal>(`/v1/entities/${enc(entity)}/proposals/${enc(proposalId)}/reject`, {
      method: 'POST',
      body: { note: note ?? '' },
    });
  },

  listPeriodLocks(entity: string, activeOnly = false): Promise<PeriodLock[]> {
    return request<{ period_locks: PeriodLock[] }>(
      `/v1/entities/${enc(entity)}/period-locks${qs({ active_only: activeOnly || undefined })}`,
    ).then((r) => r.period_locks ?? []);
  },

  lockPeriod(
    entity: string,
    body: { through_date: string; mode: 'soft_close' | 'hard_close'; reason?: string },
  ): Promise<PeriodLock> {
    return request<PeriodLock>(`/v1/entities/${enc(entity)}/period-locks`, {
      method: 'POST',
      body,
    });
  },

  reopenPeriod(entity: string, lockId: string, reason: string): Promise<PeriodLock> {
    return request<PeriodLock>(
      `/v1/entities/${enc(entity)}/period-locks/${enc(lockId)}/reopen`,
      { method: 'POST', body: { reason } },
    );
  },

  profitAndLoss(
    entity: string,
    params: { from: string; to: string; basis?: 'cash' | 'accrual'; exclude_adjusting?: boolean },
  ): Promise<ProfitAndLossReport> {
    return request<ProfitAndLossReport>(
      `/v1/entities/${enc(entity)}/reports/pnl${qs({
        from: params.from,
        to: params.to,
        basis: params.basis,
        exclude_adjusting: params.exclude_adjusting || undefined,
      })}`,
    );
  },

  monthlyProfitAndLoss(
    entity: string,
    params: { from: string; to: string; basis?: 'cash' | 'accrual'; exclude_adjusting?: boolean },
  ): Promise<MonthlyProfitReport> {
    return request<MonthlyProfitReport>(
      `/v1/entities/${enc(entity)}/reports/pnl/monthly${qs({
        from: params.from,
        to: params.to,
        basis: params.basis,
        exclude_adjusting: params.exclude_adjusting || undefined,
      })}`,
    );
  },

  balanceSheet(entity: string, asOf?: string): Promise<BalanceSheetReport> {
    return request<BalanceSheetReport>(
      `/v1/entities/${enc(entity)}/reports/balance-sheet${qs({ as_of: asOf })}`,
    );
  },

  trialBalance(
    entity: string,
    params: { as_of?: string; exclude_adjusting?: boolean } = {},
  ): Promise<TrialBalanceReport> {
    return request<TrialBalanceReport>(
      `/v1/entities/${enc(entity)}/reports/trial-balance${qs({
        as_of: params.as_of,
        exclude_adjusting: params.exclude_adjusting || undefined,
      })}`,
    );
  },

  consolidatedTrialBalance(
    parent: string,
    asOf?: string,
    eliminate = true,
  ): Promise<ConsolidatedTrialBalanceReport> {
    return request<ConsolidatedTrialBalanceReport>(
      `/v1/group/reports/trial-balance${qs({
        parent,
        as_of: asOf,
        eliminate: eliminate ? 'true' : 'false',
      })}`,
    );
  },

  cashFlow(entity: string, from: string, to: string): Promise<CashFlowReport> {
    return request<CashFlowReport>(
      `/v1/entities/${enc(entity)}/reports/cash-flow${qs({ from, to })}`,
    );
  },

  generalLedger(
    entity: string,
    params: { from?: string; to?: string; account?: string } = {},
  ): Promise<GeneralLedgerRow[]> {
    return request<{ rows: GeneralLedgerRow[] }>(
      `/v1/entities/${enc(entity)}/reports/general-ledger${qs(params)}`,
    ).then((r) => r.rows ?? []);
  },

  report1099(entity: string, year: number): Promise<Report1099> {
    return request<Report1099>(`/v1/entities/${enc(entity)}/reports/1099${qs({ year })}`);
  },

  sanityCheck(entity: string, year: number): Promise<SanityCheckReport> {
    return request<SanityCheckReport>(
      `/v1/entities/${enc(entity)}/reports/sanity-check${qs({ year })}`,
    );
  },

  async downloadCPAPacket(
    entity: string,
    year: number,
    basis: 'cash' | 'accrual',
    override: boolean,
  ): Promise<{ blob: Blob; filename: string }> {
    const token = getStoredToken();
    const headers: Record<string, string> = {};
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
    const url = `/v1/entities/${enc(entity)}/exports/cpa-packet${qs({
      year,
      basis,
      override: override ? 'true' : undefined,
    })}`;
    const res = await fetch(url, { headers });
    if (!res.ok) {
      throw await parseError(res);
    }
    const blob = await res.blob();
    const disp = res.headers.get('content-disposition') ?? '';
    const m = disp.match(/filename="([^"]+)"/);
    const filename = m?.[1] ?? `${entity}-${year}-cpa-packet.zip`;
    return { blob, filename };
  },

  listReconciliations(entity: string, accountCode?: string): Promise<Reconciliation[]> {
    return request<{ reconciliations: Reconciliation[] }>(
      `/v1/entities/${enc(entity)}/reconciliations${qs({ account_code: accountCode })}`,
    ).then((r) => r.reconciliations ?? []);
  },

  startReconciliation(
    entity: string,
    body: {
      account_code: string;
      statement_start_date: string;
      statement_end_date: string;
      statement_opening: string;
      statement_ending: string;
    },
  ): Promise<Reconciliation> {
    return request<Reconciliation>(`/v1/entities/${enc(entity)}/reconciliations`, {
      method: 'POST',
      body,
    });
  },

  finalizeReconciliation(
    entity: string,
    reconId: string,
    lineIds: string[],
  ): Promise<Reconciliation> {
    return request<Reconciliation>(
      `/v1/entities/${enc(entity)}/reconciliations/${enc(reconId)}/finalize`,
      { method: 'POST', body: { line_ids: lineIds } },
    );
  },
};
