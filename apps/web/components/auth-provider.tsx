"use client";

import type { Session } from "@supabase/supabase-js";
import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import type { Profile } from "@/lib/types";
import { apiFetch } from "@/lib/api";
import { detectBrowserLocale } from "@/lib/i18n";
import { clearAppBadge } from "@/lib/app-badge";
import { clearCompetitions } from "@/lib/competition-list";
import { clearDomesticMajors } from "@/lib/domestic-majors";
import { clearMajorHosts } from "@/lib/major-hosts";
import { clearSavedFeeds } from "@/lib/home-feed-cache";
import { refreshPushSubscription } from "@/lib/push";
import { clearPersonalStorage } from "@/lib/sign-out";

type AuthState = {
  session: Session | null;
  profile: Profile | null;
  profileLoading: boolean;
  loading: boolean;
  sessionLoading: boolean;
  token: string | null;
  refreshProfile: () => Promise<void>;
  // プロフィールが未取得のまま止まっているときだけ取り直す(取得済み・取得中なら何もしない)。
  ensureProfile: () => void;
  pushStatus: "checking" | "on" | "off" | "failed";
  setPushEnabled: (enabled: boolean) => void;
};

// /v1/me が返らないまま止まったら打ち切る(復帰直後の端末では、通信が戻らず待ち続けることがある)。
const PROFILE_TIMEOUT_MS = 15_000;
// 一時的な失敗のあとの取り直しの間隔。使い切ったら、アプリの復帰・通信の回復・マイページの表示で取り直す。
const PROFILE_RETRY_DELAYS_MS = [1_000, 3_000, 10_000];

const PROFILE_CACHE_KEY = "tracktalk-profile-cache";

// プロフィールをタブ内だけに残し、次回表示では即描画して裏で再検証する（#1573）。
// 保存するのはプロフィール本体だけで、トークン等の認証情報は含めない。
// キャッシュのプロフィールは前回のログインの状態なので、確認ゲートの要否は安全側に倒す。
// 前回確認済みだったコーチ・管理者が、読み直しの前に一瞬素通しにならないようにする。
// 読み直した結果が届けば上書きされる（コーチは確認済みならコード送信なしで外れる）。
export function sanitizeCachedProfile(profile: Profile): Profile {
  return {
    ...profile,
    ...(profile.coach_email_login_code ? { coach_email_verification_required: true } : {}),
    ...(profile.is_admin ? { mfa_required: true } : {}),
  };
}

function readProfileCache(userId: string | null): Profile | null {
  if (!userId) return null;
  try {
    const raw = window.sessionStorage.getItem(PROFILE_CACHE_KEY);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as Profile;
    return parsed && parsed.id === userId ? sanitizeCachedProfile(parsed) : null;
  } catch { return null; }
}
function writeProfileCache(profile: Profile | null) {
  try {
    if (profile) window.sessionStorage.setItem(PROFILE_CACHE_KEY, JSON.stringify(profile));
    else window.sessionStorage.removeItem(PROFILE_CACHE_KEY);
  } catch { /* 保存領域が使えない端末ではキャッシュなしで動く。 */ }
}

// 退会済みアカウントの専用コード。通常の401・一時的な失敗ではセッションを捨てない。
export function isAccountDeletedError(err: unknown) {
  const e = err as { status?: unknown; code?: unknown } | null;
  return e?.status === 401 && e?.code === "account_deleted";
}

function isTransientProfileError(err: unknown) {
  const status = (err as { status?: unknown } | null)?.status;
  if (typeof status !== "number") return true;
  return status === 0 || status === 408 || status === 429 || status >= 500;
}

const AuthContext = createContext<AuthState>({
  session: null,
  profile: null,
  profileLoading: false,
  loading: true,
  sessionLoading: true,
  token: null,
  refreshProfile: async () => {},
  ensureProfile: () => {},
  pushStatus: "checking",
  setPushEnabled: () => {},
});

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [session, setSession] = useState<Session | null>(null);
  const [profile, setProfile] = useState<Profile | null>(null);
  const [profileLoading, setProfileLoading] = useState(false);
  const [loading, setLoading] = useState(Boolean(
    process.env.NEXT_PUBLIC_SUPABASE_URL && process.env.NEXT_PUBLIC_SUPABASE_ANON_KEY,
  ));

  const [sessionLoading, setSessionLoading] = useState(loading);
  const [pushStatus, setPushStatus] = useState<AuthState["pushStatus"]>("checking");

  // 読み込みが重なったら(ログアウト直後に前のトークンの応答が遅れて届くなど)、最後に始めたものの結果だけを使う。
  const profileSeq = useRef(0);
  const profileRef = useRef<Profile | null>(null);
  const tokenRef = useRef<string | null>(null);
  const userIdRef = useRef<string | null>(null);
  const profileInFlight = useRef(false);
  // 一時的な失敗で取り直しを使い切り、プロフィールが無いまま止まっている。
  const profileStalled = useRef(false);
  const retryTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  // 退会済みを検知したときに、この端末のセッションだけを破棄するための参照。
  const signOutLocalRef = useRef<(() => Promise<unknown>) | null>(null);
  const lastProfileLoadAt = useRef(0);
  function applyProfile(next: Profile | null) {
    profileRef.current = next;
    setProfile(next);
  }
  // 一時的な失敗(通信できない・応答が返らない・サーバー側の失敗)のあとは、間をあけて取り直す。
  // 失敗のたびにプロフィールを捨てると、アプリの再起動(認証イベントの再発生)まで管理画面の入口が出なくなる(#504)。
  // ref と state の更新関数だけを使うので、描画をまたいで同じ関数でよい。
  const loadProfile = useCallback(async function load(
    token: string | null,
    userId: string | null,
    retryInitialUnauthorized = false,
    attempt = 0,
  ): Promise<void> {
    const seq = ++profileSeq.current;
    clearTimeout(retryTimer.current);
    profileStalled.current = false;
    tokenRef.current = token;
    userIdRef.current = token ? userId : null;
    if (!token) {
      profileInFlight.current = false;
      writeProfileCache(null);
      applyProfile(null);
      setProfileLoading(false);
      return;
    }
    // 別のアカウントの取得済みプロフィールは持ち越さない。
    if (profileRef.current && userId && profileRef.current.id !== userId) applyProfile(null);
    // 同じアカウントのキャッシュがあれば先に描画し、取得結果で上書きする。
    if (!profileRef.current) {
      const cached = readProfileCache(userId);
      if (cached) applyProfile(cached);
    }
    profileInFlight.current = true;
    lastProfileLoadAt.current = Date.now();
    setProfileLoading(true);
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), PROFILE_TIMEOUT_MS);
    try {
      const me = await apiFetch<Profile>("/v1/me", { token, signal: controller.signal });
      if (seq !== profileSeq.current) return;
      writeProfileCache(me);
      applyProfile(me);
    } catch (err) {
      if (seq !== profileSeq.current) return;
      if (isAccountDeletedError(err)) {
        // 別端末で退会したあとも、この端末の古いセッションでログイン中に
        // 見え続けないよう、プロフィールとセッションをここで破棄する。
        // signOut の成否にかかわらず画面は未ログインにし、端末側の保存も消す。
        writeProfileCache(null);
        applyProfile(null);
        tokenRef.current = null;
        userIdRef.current = null;
        setSession(null);
        try { clearPersonalStorage(window.localStorage); } catch { /* 保存領域が使えない端末では消すものもない。 */ }
        void signOutLocalRef.current?.().catch(() => { /* 画面は既に未ログイン。次回起動時にも再検知する。 */ });
      } else {
        // ログイン直後の未取得プロフィールに限り、最初の401を一度だけ取り直す。
        const retryUnauthorized = retryInitialUnauthorized && attempt === 0 && !profileRef.current
          && (err as { status?: unknown } | null)?.status === 401;
        if (!retryUnauthorized && !isTransientProfileError(err)) {
          writeProfileCache(null);
          applyProfile(null);
        } else if (attempt < PROFILE_RETRY_DELAYS_MS.length) {
          // 取り直しの間は確認中のまま。同じアカウントの取得済みプロフィールは消さない。
          retryTimer.current = setTimeout(() => {
            if (seq === profileSeq.current) void load(token, userId, false, attempt + 1);
          }, PROFILE_RETRY_DELAYS_MS[attempt]);
          return;
        } else {
          profileStalled.current = true;
        }
      }
    } finally {
      clearTimeout(timeout);
    }
    profileInFlight.current = false;
    setProfileLoading(false);
  }, []);
  // 通知の文面は生成側（API）が profiles.locale で決める。表示言語はブラウザ言語の
  // 自動判定だけなので、ログイン後に判定結果を profiles.locale へ同期し、英語表示の人に
  // 日本語の通知が届かないようにする。手動セレクタは追加しない。失敗しても画面は止めず、
  // 同じ組み合わせでは繰り返し送らない（次回ログイン時に再試行される）。
  const localeSyncAttempted = useRef<string | null>(null);
  const [localeSyncNonce, setLocaleSyncNonce] = useState(0);
  useEffect(() => {
    const token = session?.access_token;
    if (!token || !profile) return;
    if (profile.locale !== "ja" && profile.locale !== "en") return;
    const desired = detectBrowserLocale();
    if (profile.locale === desired) return;
    const attemptKey = `${profile.id}:${desired}`;
    if (localeSyncAttempted.current === attemptKey) return;
    localeSyncAttempted.current = attemptKey;
    const profileId = profile.id;
    void apiFetch<Profile>("/v1/me/locale", {
      method: "PATCH",
      token,
      body: JSON.stringify({ locale: desired }),
    }).then((updated) => {
      if (profileRef.current?.id !== profileId) return;
      writeProfileCache(updated);
      applyProfile(updated);
    }).catch(() => { /* 同期できなくても表示はブラウザ判定のまま。通知は次回同期後に追随する。 */ });
  }, [profile, session, localeSyncNonce]);

  // ブラウザ言語が変わったら、表示言語の追随に合わせて保存側も追随させる。
  useEffect(() => {
    const onLanguageChange = () => {
      localeSyncAttempted.current = null;
      setLocaleSyncNonce((n) => n + 1);
    };
    window.addEventListener("languagechange", onLanguageChange);
    return () => window.removeEventListener("languagechange", onLanguageChange);
  }, []);

  // 復帰時に取り直す。止まっている場合はすぐ、取得済みでも間隔をあけて再検証し、
  // 別端末での退会を開きっぱなしの画面でも検知できるようにする。
  // プロフィールが無いまま認証エラーで打ち切った場合は、復帰のたびに繰り返さない。
  const ensureProfile = useCallback(() => {
    const token = tokenRef.current;
    if (!token || profileInFlight.current) return;
    if (!profileStalled.current && (!profileRef.current || Date.now() - lastProfileLoadAt.current < 10_000)) return;
    void loadProfile(token, userIdRef.current);
  }, [loadProfile]);

  // アプリの復帰(バックグラウンドからの復帰・bfcache の復元・通信の回復)で、未取得のプロフィールを取り直す。
  useEffect(() => {
    const onVisible = () => { if (document.visibilityState === "visible") ensureProfile(); };
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("pageshow", ensureProfile);
    window.addEventListener("online", ensureProfile);
    return () => {
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("pageshow", ensureProfile);
      window.removeEventListener("online", ensureProfile);
    };
  }, [ensureProfile]);

  useEffect(() => {
    let active = true;
    let pushSyncTimer: ReturnType<typeof setTimeout> | undefined;
    let pushSyncSeq = 0;
    let unsubscribe: (() => void) | undefined;
    const invalidateProfile = () => { profileSeq.current++; clearTimeout(retryTimer.current); };
    // 認証 SDK のダウンロードを、タブや検索の操作準備の前提にしない。
    void import("@/lib/supabase").then(({ createClient }) => {
      if (!active) return;
      const supabase = createClient();
      signOutLocalRef.current = supabase
        ? () => supabase.auth.signOut({ scope: "local" })
        : null;
      if (!supabase) {
        setLoading(false);
        setSessionLoading(false);
        return;
      }
      // INITIAL_SESSION もここで受け取る。getSession と重ねてプロフィールを二重取得しない。
      const { data } = supabase.auth.onAuthStateChange((event, next) => {
        if (!active) return;
        setSession(next);
        setSessionLoading(false);
        // 通知の鍵を入れ替えたあとも届くよう、アプリを開いたときとログインしたときに購読を確かめる。
        if (!next || event === "INITIAL_SESSION" || event === "SIGNED_IN") {
          clearTimeout(pushSyncTimer);
          const seq = ++pushSyncSeq;
          const userId = next?.user.id ?? null;
          setPushStatus("checking");
          // 認証 SDK のコールバックを抜けてから、現在のセッションを読み直す。
          pushSyncTimer = setTimeout(() => {
            void refreshPushSubscription(userId).then(
              (enabled) => { if (active && seq === pushSyncSeq) setPushStatus(enabled ? "on" : "off"); },
              () => { if (active && seq === pushSyncSeq) setPushStatus("failed"); },
            );
          }, 0);
        }
        if (!next) {
          // 前のアカウントのバッジを残さない。未ログイン状態では付けない。
          void clearAppBadge();
          clearCompetitions();
          clearMajorHosts();
          clearDomesticMajors();
          clearSavedFeeds();
          try {
            clearPersonalStorage(window.localStorage);
          } catch {
            // 保存領域が使えない端末では、消すものもない。
          }
        }
        // 同じトークンでプロフィールを取得中・取得済みなら取り直さない。開いた直後は INITIAL_SESSION と
        // SIGNED_IN が続けて届き、以前は毎回 /v1/me を2回取っていた（点検 2026-12-22 L1）。
        // トークンが変わったとき（更新・別アカウント）は従来どおり取り直す。
        const nextToken = next?.access_token ?? null;
        if (nextToken && nextToken === tokenRef.current && next?.user?.id === userIdRef.current) {
          if (profileInFlight.current) return;
          if (profileRef.current) {
            setLoading(false);
            setSessionLoading(false);
            return;
          }
        }
        const retryInitialUnauthorized = event === "INITIAL_SESSION" || event === "SIGNED_IN";
        void loadProfile(next?.access_token ?? null, next?.user?.id ?? null, retryInitialUnauthorized).finally(() => {
          if (active) {
          setLoading(false);
          setSessionLoading(false);
        }
        });
      });
      unsubscribe = () => data.subscription.unsubscribe();
    }).catch(() => {
      if (active) {
          setLoading(false);
          setSessionLoading(false);
        }
    });
    return () => {
      active = false;
      signOutLocalRef.current = null;
      clearTimeout(pushSyncTimer);
      invalidateProfile();
      unsubscribe?.();
    };
  }, [loadProfile]);

  return (
    <AuthContext.Provider
      value={{
        session,
        profile,
        profileLoading,
        loading,
        sessionLoading,
        pushStatus,
        setPushEnabled: (enabled) => setPushStatus(enabled ? "on" : "off"),
        token: session?.access_token ?? null,
        refreshProfile: () => loadProfile(session?.access_token ?? null, session?.user?.id ?? null),
        ensureProfile,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  return useContext(AuthContext);
}
