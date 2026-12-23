/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { AuthProvider, isAccountDeletedError, sanitizeCachedProfile, useAuth } from "./auth-provider";

const state = vi.hoisted(() => ({
  callback: null as null | ((event: string, session: unknown) => void),
  unsubscribe: vi.fn(),
  signOut: vi.fn(async () => ({ error: null })),
  fetch: vi.fn(),
}));
vi.mock("@/lib/supabase", () => ({ createClient: () => ({ auth: {
  signOut: state.signOut,
  onAuthStateChange: (callback: typeof state.callback) => {
    state.callback = callback;
    return { data: { subscription: { unsubscribe: state.unsubscribe } } };
  },
} }) }));
vi.mock("@/lib/api", () => ({ apiFetch: state.fetch }));

afterEach(() => { vi.unstubAllEnvs(); vi.clearAllMocks(); state.callback = null; });

it("keeps the page usable during auth startup, loads the initial profile once, and unsubscribes", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://example.supabase.co");
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  state.fetch.mockResolvedValue({ id: "user-1", event: "100m" });
  const container = document.createElement("div");
  const root = createRoot(container);
  function Page() {
    const { token, profile, loading } = useAuth();
    return <><button>検索</button><span>{loading ? "loading" : `${token}:${profile?.id ?? "guest"}`}</span></>;
  }
  try {
    await act(async () => root.render(<AuthProvider><Page /></AuthProvider>));
    expect(container.querySelector("button")?.disabled).toBe(false);
    expect(container.textContent).toContain("loading");
    expect(state.callback).toBeTypeOf("function");
    await act(async () => state.callback?.("INITIAL_SESSION", { user: { id: "fixture" }, access_token: "token-1" }));
    expect(state.fetch).toHaveBeenCalledExactlyOnceWith("/v1/me", { token: "token-1", signal: expect.any(AbortSignal) });
    expect(container.textContent).toContain("token-1:user-1");
    await act(async () => state.callback?.("SIGNED_OUT", null));
    expect(container.textContent).toContain("null:guest");
  } finally {
    await act(async () => root.unmount());
  }
  expect(state.unsubscribe).toHaveBeenCalledOnce();
});

it("プロフィールが遅くてもセッションを先に使え、ログアウト後の遅い応答は捨てる", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://example.supabase.co");
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  let finish!: (profile: unknown) => void;
  state.fetch.mockReturnValue(new Promise((resolve) => { finish = resolve; }));
  const container = document.createElement("div");
  const root = createRoot(container);
  function Page() {
    const { sessionLoading, loading, token, profile } = useAuth();
    return <span>{`${sessionLoading}:${loading}:${token}:${profile?.id ?? "none"}`}</span>;
  }
  try {
    await act(async () => root.render(<AuthProvider><Page /></AuthProvider>));
    await act(async () => state.callback?.("INITIAL_SESSION", { user: { id: "fixture" }, access_token: "token-1" }));
    expect(container.textContent).toBe("false:true:token-1:none");
    await act(async () => state.callback?.("SIGNED_OUT", null));
    await act(async () => finish({ id: "previous-user" }));
    expect(container.textContent).toBe("false:false:null:none");
  } finally { await act(async () => root.unmount()); }
});

it("表示言語（ブラウザ判定）と profiles.locale が違うときだけ同期する", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://example.supabase.co");
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  Object.defineProperty(window.navigator, "language", { value: "en-US", configurable: true });
  Object.defineProperty(window.navigator, "languages", { value: ["en-US"], configurable: true });
  state.fetch.mockImplementation(async (path: string) => (
    path === "/v1/me/locale"
      ? { id: "user-1", event: "100m", locale: "en" }
      : { id: "user-1", event: "100m", locale: "ja" }
  ));
  const container = document.createElement("div");
  const root = createRoot(container);
  function Page() {
    const { profile } = useAuth();
    return <span>{profile?.locale ?? "none"}</span>;
  }
  try {
    await act(async () => root.render(<AuthProvider><Page /></AuthProvider>));
    await act(async () => state.callback?.("INITIAL_SESSION", { user: { id: "fixture" }, access_token: "token-1" }));
    expect(state.fetch).toHaveBeenCalledWith("/v1/me/locale", {
      method: "PATCH",
      token: "token-1",
      body: JSON.stringify({ locale: "en" }),
    });
    expect(container.textContent).toBe("en");
  } finally {
    await act(async () => root.unmount());
  }
});

it("cached profile does not flash past the coach/admin gates before reload", () => {
  const cached = {
    id: "user-1",
    coach_email_login_code: true,
    coach_email_verification_required: false,
    is_admin: true,
    mfa_required: false,
  } as Parameters<typeof sanitizeCachedProfile>[0];
  const sanitized = sanitizeCachedProfile(cached);
  expect(sanitized.coach_email_verification_required).toBe(true);
  expect(sanitized.mfa_required).toBe(true);
  const plain = { id: "user-2" } as Parameters<typeof sanitizeCachedProfile>[0];
  expect(sanitizeCachedProfile(plain).coach_email_verification_required).toBeUndefined();
  expect(sanitizeCachedProfile(plain).mfa_required).toBeUndefined();
});

it("同じトークンで INITIAL_SESSION と SIGNED_IN が続けて届いても /v1/me は1回だけ取る（点検 L1）", async () => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://example.supabase.co");
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  let finish!: (profile: unknown) => void;
  state.fetch.mockReturnValueOnce(new Promise((resolve) => { finish = resolve; })).mockResolvedValue({ id: "user-1", event: "100m" });
  const container = document.createElement("div");
  const root = createRoot(container);
  function Page() {
    const { loading, token, profile } = useAuth();
    return <span>{`${loading}:${token}:${profile?.id ?? "none"}`}</span>;
  }
  const session = { user: { id: "user-1" }, access_token: "token-1" };
  try {
    await act(async () => root.render(<AuthProvider><Page /></AuthProvider>));
    await act(async () => state.callback?.("INITIAL_SESSION", session));
    // 取得中に同じトークンの SIGNED_IN が届く。
    await act(async () => state.callback?.("SIGNED_IN", session));
    await act(async () => finish({ id: "user-1", event: "100m" }));
    expect(container.textContent).toBe("false:token-1:user-1");
    // 取得済みのあとに同じトークンで届いても取り直さない。
    await act(async () => state.callback?.("SIGNED_IN", session));
    expect(state.fetch.mock.calls.filter(([path]) => path === "/v1/me")).toHaveLength(1);
    // トークンが変わったら取り直す。
    await act(async () => state.callback?.("TOKEN_REFRESHED", { ...session, access_token: "token-2" }));
    expect(state.fetch.mock.calls.filter(([path]) => path === "/v1/me")).toHaveLength(2);
    expect(container.textContent).toBe("false:token-2:user-1");
  } finally { await act(async () => root.unmount()); }
});

it("退会済み401ではこの端末のセッションを破棄し、通常の401では破棄しない", async () => {
  expect(isAccountDeletedError({ status: 401, code: "account_deleted" })).toBe(true);
  expect(isAccountDeletedError({ status: 401, code: "unauthorized" })).toBe(false);
  expect(isAccountDeletedError({ status: 500, code: "account_deleted" })).toBe(false);
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", "https://example.supabase.co");
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_ANON_KEY", "test-key");
  state.fetch.mockRejectedValue(Object.assign(new Error("deleted"), { status: 401, code: "account_deleted" }));
  const container = document.createElement("div");
  const root = createRoot(container);
  function Page() {
    const { token, profile } = useAuth();
    return <span>{`${token}:${profile?.id ?? "guest"}`}</span>;
  }
  try {
    await act(async () => root.render(<AuthProvider><Page /></AuthProvider>));
    await act(async () => state.callback?.("INITIAL_SESSION", { user: { id: "user-1" }, access_token: "token-1" }));
    expect(container.textContent).toBe("null:guest");
    expect(state.signOut).toHaveBeenCalledExactlyOnceWith({ scope: "local" });
    // 退会済みは取り直さない。
    expect(state.fetch.mock.calls.filter(([path]) => path === "/v1/me")).toHaveLength(1);
  } finally { await act(async () => root.unmount()); }
});
