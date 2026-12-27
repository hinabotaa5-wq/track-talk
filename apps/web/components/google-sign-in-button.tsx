"use client";
import { L } from "@/lib/i18n";

import { authErrorMessage, authUnavailableMessage, genericAuthErrorMessage } from "@/lib/auth-errors";
import { rememberNextPath, safeNextPath } from "@/lib/safe-next";
import { createClient } from "@/lib/supabase";
import { clearGoogleJapanRegistration } from "@/lib/registration-residence";
import { useActionLock } from "@/lib/use-action-lock";
import { Button } from "@/components/ui/button";
import { useEffect, useState } from "react";

function GoogleLogo() {
  return (
    <svg viewBox="0 0 48 48" aria-hidden="true" className="size-4 shrink-0">
      <path
        fill="#EA4335"
        d="M24 9.5c3.54 0 6.71 1.22 9.21 3.6l6.85-6.85C35.9 2.38 30.47 0 24 0 14.62 0 6.51 5.38 2.56 13.22l7.98 6.19C12.43 13.72 17.74 9.5 24 9.5z"
      />
      <path
        fill="#4285F4"
        d="M46.98 24.55c0-1.57-.15-3.09-.38-4.55H24v9.02h12.94c-.58 2.96-2.26 5.48-4.78 7.18l7.73 6c4.51-4.18 7.09-10.36 7.09-17.65z"
      />
      <path
        fill="#FBBC05"
        d="M10.53 28.59c-.48-1.45-.76-2.99-.76-4.59s.27-3.14.76-4.59l-7.98-6.19C.92 16.46 0 20.12 0 24c0 3.88.92 7.54 2.56 10.78l7.97-6.19z"
      />
      <path
        fill="#34A853"
        d="M24 48c6.48 0 11.93-2.13 15.89-5.81l-7.73-6c-2.15 1.45-4.92 2.3-8.16 2.3-6.26 0-11.57-4.22-13.47-9.91l-7.98 6.19C6.51 42.62 14.62 48 24 48z"
      />
    </svg>
  );
}

export function GoogleSignInButton({
  nextPath,
  label = L("Googleでログイン"),
  disabled = false,
  onStart,
}: {
  nextPath?: string;
  label?: string;
  disabled?: boolean;
  // Google へ移る直前に呼ぶ(登録画面で、同意した印を残すため)。
  onStart?: () => void;
}) {
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  useEffect(() => {
    function restored(event: PageTransitionEvent) {
      if (event.persisted) release();
    }
    window.addEventListener("pageshow", restored);
    return () => window.removeEventListener("pageshow", restored);
  }, [release]);

  async function signIn() {
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      clearGoogleJapanRegistration();
      onStart?.();
      // 戻り先はクッキー（600秒）だけに頼らず、戻り先 URL 自体に載せる。
      // Google の画面で時間がかかっても、失敗しても、戻り先を失わないため。
      // クッキーは予備として残す。
      const next = safeNextPath(nextPath);
      if (nextPath) rememberNextPath(next);
      const params = new URLSearchParams({ flow: "google" });
      if (next !== "/") params.set("next", next);
      const { error: err } = await supabase.auth.signInWithOAuth({
        provider: "google",
        options: { redirectTo: `${window.location.origin}/auth/callback?${params.toString()}` },
      });
      if (err) {
        clearGoogleJapanRegistration();
        release();
        setError(authErrorMessage(err));
      }
      // 成功時は Google へ移るので、ロックは解放しない（キャッシュ復元時に解放する）。
    } catch {
      clearGoogleJapanRegistration();
      release();
      setError(genericAuthErrorMessage());
    }
  }

  return (
    <div className="space-y-2">
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button
        type="button"
        variant="secondary"
        className="w-full gap-2"
        disabled={pending || disabled}
        onClick={signIn}
      >
        <GoogleLogo />
        {label}
      </Button>
    </div>
  );
}
