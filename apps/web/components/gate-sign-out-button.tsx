"use client";
import { L } from "@/lib/i18n";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { signOutOnThisDevice } from "@/lib/sign-out";
import { gateLoginPath } from "@/lib/safe-next";
import { authUnavailableMessage } from "@/lib/auth-errors";
import { useActionLock } from "@/lib/use-action-lock";

// 同意やプロフィールの登録が済むまでほかの画面へ進めない画面の出口（全体監査 #1418 の別判断）。
// この端末だけログアウトして、ログイン画面へ戻す。ログアウトのしかたはマイページ・二段階認証の画面と同じ。
export function GateSignOutButton({ label, beforeLeave }: { label?: string; beforeLeave?: (go: () => void) => boolean }) {
  const { session } = useAuth();
  const router = useRouter();
  const [error, setError] = useState("");
  const { pending, acquire, release } = useActionLock();

  async function signOut() {
    const { createClient } = await import("@/lib/supabase");
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!session) {
      setError(L("ログインの有効期限が切れました。もう一度ログインしてください。"));
      return;
    }
    if (!acquire()) return;
    setError("");
    try {
      await signOutOnThisDevice(session.user.id, async () => {
        const { error } = await supabase.auth.signOut({ scope: "local" });
        if (error && (await supabase.auth.getSession()).data.session) throw error;
      });
      router.replace(gateLoginPath(window.location));
    } catch {
      setError(L("ログアウトできませんでした。もう一度お試しください。"));
    } finally {
      release();
    }
  }

  // 入力中の画面では、既存の離脱確認（LeaveGuard）を通してから出る。
  function onClick() {
    if (beforeLeave?.(() => void signOut())) return;
    void signOut();
  }

  return (
    <div className="space-y-1">
      <button type="button" onClick={onClick} disabled={pending || !session} className="text-sm text-slate-400 underline transition active:scale-[0.98]">{label ?? L("ログアウトする")}</button>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </div>
  );
}
