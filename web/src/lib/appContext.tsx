import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { ApiError, api, getStoredToken, setStoredToken } from './api';
import type { AuthConfig, Entity, VerifyReport, WhoAmI } from './types';

export type ThemePref = 'system' | 'light' | 'dark';

const THEME_KEY = 'obk_theme';
const LAST_ENTITY_KEY = 'obk_last_entity';

export function getLastEntitySlug(): string | null {
  try {
    return localStorage.getItem(LAST_ENTITY_KEY);
  } catch {
    return null;
  }
}

export function setLastEntitySlug(slug: string): void {
  try {
    localStorage.setItem(LAST_ENTITY_KEY, slug);
  } catch {
    // ignore
  }
}

interface SidebarCounts {
  unmatched: number | null;
  pendingProposals: number | null;
}

interface VerifyState {
  report: VerifyReport | null;
  checkedAt: string | null;
  loading: boolean;
  error: string | null;
}

interface AppContextValue {
  booting: boolean;
  authConfig: AuthConfig | null;
  refreshAuthConfig: () => Promise<AuthConfig | null>;
  actor: WhoAmI | null;
  localOwnerMode: boolean;
  entities: Entity[];
  theme: ThemePref;
  setTheme: (pref: ThemePref) => void;
  signIn: (token: string, remember: boolean) => Promise<WhoAmI>;
  signInWithPassword: (email: string, password: string, remember: boolean) => Promise<WhoAmI>;
  completeSessionAuth: (actor: WhoAmI) => Promise<WhoAmI>;
  signOut: () => Promise<void>;
  refreshEntities: () => Promise<Entity[]>;
  can: (permission: string) => boolean;
  countsByEntity: Record<string, SidebarCounts>;
  refreshEntityCounts: (entitySlug: string) => Promise<void>;
  setEntityUnmatchedCount: (entitySlug: string, count: number) => void;
  setEntityProposalCount: (entitySlug: string, count: number) => void;
  verifyState: VerifyState;
  runVerify: () => Promise<VerifyReport | null>;
  paletteOpen: boolean;
  setPaletteOpen: (open: boolean) => void;
  /** Header action rendered on the right edge of the 48px main header (at most one primary button). */
  headerAction: ReactNode;
  setHeaderAction: (node: ReactNode) => void;
  hideDefaultCTA: boolean;
  setHideDefaultCTA: (hide: boolean) => void;
  headerSubtitle: string;
  setHeaderSubtitle: (text: string) => void;
}

const AppContext = createContext<AppContextValue | null>(null);

function applyThemeToDOM(pref: ThemePref): void {
  const prefersDark =
    typeof window !== 'undefined' &&
    window.matchMedia('(prefers-color-scheme: dark)').matches;
  const dark = pref === 'dark' || (pref === 'system' && prefersDark);
  if (dark) {
    document.documentElement.setAttribute('data-theme', 'dark');
  } else {
    document.documentElement.removeAttribute('data-theme');
  }
}

export function AppProvider({ children }: { children: ReactNode }) {
  const [booting, setBooting] = useState(true);
  const [authConfig, setAuthConfig] = useState<AuthConfig | null>(null);
  const [actor, setActor] = useState<WhoAmI | null>(null);
  const [localOwnerMode, setLocalOwnerMode] = useState(false);
  const [entities, setEntities] = useState<Entity[]>([]);
  const [countsByEntity, setCountsByEntity] = useState<Record<string, SidebarCounts>>({});
  const [verifyState, setVerifyState] = useState<VerifyState>({
    report: null,
    checkedAt: null,
    loading: false,
    error: null,
  });
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [headerAction, setHeaderAction] = useState<ReactNode>(null);
  const [hideDefaultCTA, setHideDefaultCTA] = useState(false);
  const [headerSubtitle, setHeaderSubtitle] = useState('');

  const [theme, setThemeState] = useState<ThemePref>(() => {
    try {
      const saved = localStorage.getItem(THEME_KEY);
      if (saved === 'light' || saved === 'dark' || saved === 'system') return saved;
    } catch {
      // ignore
    }
    return 'system';
  });

  const verifyInFlightRef = useRef(false);

  const setTheme = useCallback((pref: ThemePref) => {
    setThemeState(pref);
    try {
      if (pref === 'system') {
        localStorage.removeItem(THEME_KEY);
      } else {
        localStorage.setItem(THEME_KEY, pref);
      }
    } catch {
      // ignore
    }
    applyThemeToDOM(pref);
  }, []);

  useEffect(() => {
    applyThemeToDOM(theme);
    if (theme !== 'system') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = () => applyThemeToDOM('system');
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, [theme]);

  const refreshEntities = useCallback(async (): Promise<Entity[]> => {
    const list = await api.listEntities();
    setEntities(list);
    return list;
  }, []);

  const refreshAuthConfig = useCallback(async (): Promise<AuthConfig | null> => {
    try {
      const cfg = await api.authConfig();
      setAuthConfig(cfg);
      return cfg;
    } catch {
      return null;
    }
  }, []);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const cfgPromise = api.authConfig().catch(() => null);
        const stored = getStoredToken();
        if (stored) {
          try {
            const [me, cfg] = await Promise.all([
              api.whoami({ tokenOverride: stored }),
              cfgPromise,
            ]);
            if (cancelled) return;
            if (cfg) setAuthConfig(cfg);
            setActor(me);
            setLocalOwnerMode(me.auth_method === 'local');
            const ents = await api.listEntities();
            if (!cancelled) setEntities(ents);
            return;
          } catch (err) {
            if (err instanceof ApiError && err.status === 401) {
              setStoredToken(null);
            }
          }
        }

        const cfg = await cfgPromise;
        if (!cancelled && cfg) setAuthConfig(cfg);

        try {
          // Authenticates via HttpOnly obk_session cookie, trusted reverse-proxy headers, or local owner mode.
          const me = await api.whoami({ skipAuth: true });
          if (cancelled) return;
          setActor(me);
          setLocalOwnerMode(me.auth_method === 'local');
          const ents = await api.listEntities();
          if (!cancelled) setEntities(ents);
        } catch {
          if (!cancelled) {
            setActor(null);
            setLocalOwnerMode(false);
          }
        }
      } finally {
        if (!cancelled) setBooting(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const signIn = useCallback(async (token: string, remember: boolean): Promise<WhoAmI> => {
    const clean = token.trim();
    const me = await api.whoami({ tokenOverride: clean });
    setStoredToken(clean, remember);
    setActor(me);
    setLocalOwnerMode(me.auth_method === 'local');
    const ents = await api.listEntities();
    setEntities(ents);
    return me;
  }, []);

  const completeSessionAuth = useCallback(async (me: WhoAmI): Promise<WhoAmI> => {
    setStoredToken(null);
    setActor(me);
    setLocalOwnerMode(me.auth_method === 'local');
    const ents = await api.listEntities().catch(() => []);
    setEntities(ents);
    return me;
  }, []);

  const signInWithPassword = useCallback(
    async (email: string, password: string, remember: boolean): Promise<WhoAmI> => {
      const res = await api.signInPassword({ email: email.trim(), password, remember });
      return completeSessionAuth(res.actor);
    },
    [completeSessionAuth],
  );

  const signOut = useCallback(async () => {
    setStoredToken(null);
    try {
      await api.signOutSession();
    } catch {
      // ignore network failure on sign-out and clear local state anyway
    }
    setActor(null);
    setLocalOwnerMode(false);
    setEntities([]);
    setCountsByEntity({});
    setPaletteOpen(false);
    setVerifyState({ report: null, checkedAt: null, loading: false, error: null });
  }, []);

  const can = useCallback(
    (permission: string): boolean => {
      if (!actor || !Array.isArray(actor.permissions)) return false;
      return actor.permissions.includes(permission);
    },
    [actor],
  );

  const refreshEntityCounts = useCallback(async (entitySlug: string) => {
    if (!entitySlug) return;
    try {
      const [sum, props] = await Promise.all([
        api.stagedSummary(entitySlug).catch(() => null),
        api.listProposals(entitySlug, 'pending').catch(() => null),
      ]);
      setCountsByEntity((prev) => ({
        ...prev,
        [entitySlug]: {
          unmatched: sum ? sum.counts.unmatched : (prev[entitySlug]?.unmatched ?? null),
          pendingProposals: props ? props.length : (prev[entitySlug]?.pendingProposals ?? null),
        },
      }));
    } catch {
      // ignore background count errors
    }
  }, []);

  const setEntityUnmatchedCount = useCallback((entitySlug: string, count: number) => {
    setCountsByEntity((prev) => ({
      ...prev,
      [entitySlug]: {
        unmatched: count,
        pendingProposals: prev[entitySlug]?.pendingProposals ?? null,
      },
    }));
  }, []);

  const setEntityProposalCount = useCallback((entitySlug: string, count: number) => {
    setCountsByEntity((prev) => ({
      ...prev,
      [entitySlug]: {
        unmatched: prev[entitySlug]?.unmatched ?? null,
        pendingProposals: count,
      },
    }));
  }, []);

  const runVerify = useCallback(async (): Promise<VerifyReport | null> => {
    if (verifyInFlightRef.current) return null;
    verifyInFlightRef.current = true;
    setVerifyState((prev) => ({ ...prev, loading: true, error: null }));
    try {
      const rep = await api.verify();
      const nowISO = new Date().toISOString();
      setVerifyState({ report: rep, checkedAt: nowISO, loading: false, error: null });
      return rep;
    } catch (err) {
      const msg = err instanceof ApiError ? err.detail : 'Verification request failed';
      setVerifyState((prev) => ({ ...prev, loading: false, error: msg }));
      return null;
    } finally {
      verifyInFlightRef.current = false;
    }
  }, []);

  useEffect(() => {
    if (actor && !verifyState.report && !verifyState.loading) {
      void runVerify();
    }
  }, [actor, verifyState.report, verifyState.loading, runVerify]);

  const value = useMemo<AppContextValue>(
    () => ({
      booting,
      authConfig,
      refreshAuthConfig,
      actor,
      localOwnerMode,
      entities,
      theme,
      setTheme,
      signIn,
      signInWithPassword,
      completeSessionAuth,
      signOut,
      refreshEntities,
      can,
      countsByEntity,
      refreshEntityCounts,
      setEntityUnmatchedCount,
      setEntityProposalCount,
      verifyState,
      runVerify,
      paletteOpen,
      setPaletteOpen,
      headerAction,
      setHeaderAction,
      hideDefaultCTA,
      setHideDefaultCTA,
      headerSubtitle,
      setHeaderSubtitle,
    }),
    [
      booting,
      authConfig,
      refreshAuthConfig,
      actor,
      localOwnerMode,
      entities,
      theme,
      setTheme,
      signIn,
      signInWithPassword,
      completeSessionAuth,
      signOut,
      refreshEntities,
      can,
      countsByEntity,
      refreshEntityCounts,
      setEntityUnmatchedCount,
      setEntityProposalCount,
      verifyState,
      runVerify,
      paletteOpen,
      headerAction,
      hideDefaultCTA,
      headerSubtitle,
    ],
  );

  return <AppContext.Provider value={value}>{children}</AppContext.Provider>;
}

export function useApp(): AppContextValue {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp must be used inside AppProvider');
  return ctx;
}

/** Convenience hook for pages to mount their single primary CTA into the 48px Shell header. */
export function usePageHeader(
  action: ReactNode,
  subtitle = '',
  opts?: { hideDefaultCTA?: boolean },
) {
  const { setHeaderAction, setHeaderSubtitle, setHideDefaultCTA } = useApp();
  const hide = Boolean(opts?.hideDefaultCTA);
  useEffect(() => {
    setHeaderAction(action);
    setHeaderSubtitle(subtitle);
    setHideDefaultCTA(hide);
    return () => {
      setHeaderAction(null);
      setHeaderSubtitle('');
      setHideDefaultCTA(false);
    };
  }, [action, subtitle, hide, setHeaderAction, setHeaderSubtitle, setHideDefaultCTA]);
}
