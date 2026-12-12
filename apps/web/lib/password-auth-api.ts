import type { Session } from "@supabase/supabase-js";
import { ApiRequestError, apiErrorText, apiFetch } from "./api";
import { L } from "./i18n";
import { pwnedPasswordMessage } from "./pwned-password";

// 登録APIの応答は、新規でも既存のアドレスでも同じ形（status のみ）。
// 確認メールなしでセッションが返る設定のときだけトークンが付く。
type SignupResponse = Partial<Pick<Session, "access_token" | "refresh_token">> & {
  status: string;
};

function encodePKCE(bytes: Uint8Array) {
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

export async function prepareSignupChallenge() {
  const url = process.env.NEXT_PUBLIC_SUPABASE_URL;
  if (!url) throw new Error("Missing auth URL");
  const verifier = encodePKCE(crypto.getRandomValues(new Uint8Array(32)));
  const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(verifier));
  const challenge = encodePKCE(new Uint8Array(digest));

  // The SSR auth callback reads this Supabase PKCE cookie to exchange the confirmation code.
  const name = `sb-${new URL(url).hostname.split(".")[0]}-auth-token-code-verifier`;
  const value = encodeURIComponent(JSON.stringify(verifier));
  const options = `path=/; samesite=lax${location.protocol === "https:" ? "; secure" : ""}`;
  document.cookie = `${name}=${value}; ${options}; max-age=86400`;
  return {
    challenge,
    clear() {
      if (document.cookie.split("; ").includes(`${name}=${value}`)) {
        document.cookie = `${name}=; ${options}; max-age=0`;
      }
    },
  };
}

export function signupWithPassword(input: {
  email: string;
  password: string;
  captcha_token?: string;
  code_challenge: string;
  data: Record<string, unknown>;
  country: "JP" | "US";
  state?: string;
  age_proof?: string;
}) {
  return apiFetch<SignupResponse>("/v1/auth/signup", { method: "POST", body: JSON.stringify(input) });
}

export function assessRegistrationAge(state: string, dateOfBirth: FormDataEntryValue | null) {
  return apiFetch<{ age_proof: string }>("/v1/age-assessments", {
    method: "POST",
    body: JSON.stringify({ country: "US", state, date_of_birth: dateOfBirth }),
  });
}

export function updatePassword(token: string, password: string, currentPassword?: string) {
  return apiFetch<void>("/v1/me/password", {
    method: "POST",
    token,
    body: JSON.stringify({ password, current_password: currentPassword }),
  });
}

export function passwordAuthError(error: unknown) {
  return error instanceof ApiRequestError && error.code === "password_pwned"
    ? L(pwnedPasswordMessage)
    : apiErrorText(error, L("処理に失敗しました。もう一度試してください。"));
}
