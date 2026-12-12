/** @vitest-environment jsdom */
import { createHash, webcrypto } from "node:crypto";
import { createServerClient } from "@supabase/ssr";
import { afterEach, expect, it, vi } from "vitest";
import { prepareSignupChallenge, signupWithPassword, updatePassword } from "./password-auth-api";

afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
});

it("preserves the PKCE verifier for the Supabase SSR confirmation callback", async () => {
  const url = "https://signup-fixture.supabase.co";
  vi.stubEnv("NEXT_PUBLIC_SUPABASE_URL", url);
  vi.stubGlobal("crypto", webcrypto);
  const attempt = await prepareSignupChallenge();
  const capture = vi.fn<typeof fetch>(async () => new Response("{}", {
    status: 400,
    headers: { "Content-Type": "application/json" },
  }));
  const auth = createServerClient(url, "test-anon", {
    global: { fetch: capture },
    cookies: {
      getAll: () => document.cookie.split("; ").filter(Boolean).map((entry) => {
        const [name, value] = entry.split("=");
        return { name, value: decodeURIComponent(value) };
      }),
      setAll: () => {},
    },
  }).auth;
  try {
    await auth.exchangeCodeForSession("test-auth-code");
    const [request, init] = capture.mock.calls[0];
    expect(String(request)).toContain("/auth/v1/token?grant_type=pkce");
    const payload = JSON.parse(String(init?.body));
    expect(payload.auth_code).toBe("test-auth-code");
    expect(createHash("sha256").update(payload.code_verifier).digest("base64url")).toBe(attempt.challenge);
  } finally {
    attempt.clear();
  }
});

it("uses the signup API and distinguishes password change from recovery", async () => {
  const upstream = vi.fn<typeof fetch>()
    .mockResolvedValueOnce(new Response('{"status":"accepted"}', { status: 200 }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  vi.stubGlobal("fetch", upstream);
  const signup = { country: "JP" as const, email: "runner@example.test", password: "test-password", code_challenge: "test-challenge", data: {} };
  await expect(signupWithPassword(signup)).resolves.toEqual({ status: "accepted" });
  await updatePassword("test-access", "test-new-password", "test-current-password");
  await updatePassword("test-recovery-access", "test-new-password");
  const [[signupURL, signupInit], [changeURL, changeInit], [resetURL, resetInit]] = upstream.mock.calls;
  expect(signupURL).toMatch(/\/v1\/auth\/signup$/);
  expect(JSON.parse(String(signupInit?.body))).toEqual(signup);
  expect(changeURL).toMatch(/\/v1\/me\/password$/);
  expect(JSON.parse(String(changeInit?.body))).toEqual({ password: "test-new-password", current_password: "test-current-password" });
  expect(changeInit?.headers).toMatchObject({ Authorization: "Bearer test-access" });
  expect(resetURL).toBe(changeURL);
  expect(JSON.parse(String(resetInit?.body))).toEqual({ password: "test-new-password" });
  expect(resetInit?.headers).toMatchObject({ Authorization: "Bearer test-recovery-access" });
});
