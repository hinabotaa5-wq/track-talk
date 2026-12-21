"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import type { CoachApplication } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";

// コーチだけをやめる（審査中なら応募を取り下げる）。アカウントは残る。
// アカウントごと消す退会は /me/delete で、こことは分けている。

const confirmPhrase = "コーチをやめる";

export default function CoachWithdrawPage() {
  const { session, token, loading, refreshProfile } = useAuth();
  const router = useRouter();
  const [application, setApplication] = useState<CoachApplication | null | undefined>(undefined);
  const [phrase, setPhrase] = useState("");
  const [error, setError] = useState("");
  const [done, setDone] = useState(false);
  const { pending: submitting, acquire, release } = useActionLock();
  const [reload, setReload] = useState(0);

  useEffect(() => {
    if (!loading && !session) router.replace("/login");
  }, [loading, session, router]);

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ application: CoachApplication | null }>("/v1/coach/me", { token })
      .then((d) => {
        if (!cancelled) setApplication(d.application);
      })
      .catch(() => {
        if (!cancelled) setError(L("読み込みに失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, reload]);

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (phrase !== L(confirmPhrase) || !session || !acquire()) return;
    setError("");
    try {
      const d = await apiFetch<{ application: CoachApplication }>("/v1/coach/me/withdraw", {
        method: "POST",
        token,
        body: JSON.stringify({ confirm: confirmPhrase }),
      });
      setApplication(d.application);
      setDone(true);
      // 成功後のプロフィール（コーチ表示など）が古いまま残らないように取り直す。
      void refreshProfile();
      router.refresh();
    } catch (err) {
      setError(err instanceof ApiRequestError ? err.fields?.confirm || err.message : L("コーチをやめられませんでした"));
    } finally {
      release();
    }
  }

  if (loading || !session || (application === undefined && !error)) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  if (done) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        <h1 className="text-2xl font-bold">{L("コーチをやめました")}</h1>
        <p className="text-sm text-slate-300">{L("アカウントはそのまま使えます。もう一度コーチとして活動するには、運営から招待コードを受け取って登録し直します。")}</p>
        <Link href="/coaching" className="block text-sm text-blue-300 underline">{L("コーチ一覧へ")}</Link>
      </div>
    );
  }

  const active = application?.status === "approved" || application?.status === "pending";
  if (!active) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        <h1 className="text-2xl font-bold">{L("コーチをやめる")}</h1>
        {error ? (
          <div className="space-y-2">
            <p className="text-sm text-red-400">{error}</p>
            <Button type="button" variant="secondary" onClick={() => { setError(""); setReload((n) => n + 1); }}>{L("もう一度読み込む")}</Button>
          </div>
        ) : <p className="text-sm text-slate-300">{L("いまはコーチとして活動していません。")}</p>}
        <Link href="/me" className="block text-sm text-blue-300 underline">{L("マイページへ")}</Link>
      </div>
    );
  }

  const pendingOnly = application?.status === "pending";
  const ready = phrase === L(confirmPhrase);

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{pendingOnly ? L("コーチ登録を取り下げる") : L("コーチをやめる")}</h1>
        <p className="text-sm text-slate-300">{L("コーチだけをやめます。アカウントは残り、投稿や記録もそのままで、一般の利用者として使い続けられます。")}</p>
      </div>
      <ul className="list-disc space-y-1 pl-5 text-sm text-slate-300">
        {pendingOnly ? (
          <li>{L("確認中のコーチ登録を取り下げます")}</li>
        ) : (
          <>
            <li>{L("コーチ一覧・プランから外れ、新しい依頼は届かなくなります")}</li>
            <li>{L("まだ返事をしていない添削の打診は、ほかのコーチに回ります")}</li>
            <li>{L("まだ送金していない報酬は、最低額に届かなくても翌月にまとめて送金します。送金が済むまでは、アカウントの退会はできません")}</li>
          </>
        )}
        <li>{L("顔写真は削除します")}</li>
        <li>{L("もう一度コーチになるには、運営から招待コードを受け取って登録し直します")}</li>
      </ul>
      {pendingOnly ? null : (
        <p className="text-sm text-slate-300">{L("進行中のパーソナル指導、添削中の依頼、対応中の追加相談があるあいだはやめられません。終わってから手続きしてください。")}</p>
      )}
      <form onSubmit={onSubmit} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("確認のため「{confirmPhrase}」と入力", { confirmPhrase: L(confirmPhrase) })}</span>
          <Input value={phrase} onChange={(event) => setPhrase(event.target.value)} autoComplete="off" />
        </label>
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" variant="danger" className="w-full" disabled={!ready || submitting}>
          {pendingOnly ? L("登録を取り下げる") : L("コーチをやめる")}
        </Button>
      </form>
      <p className="text-xs text-slate-400">{L("アカウントごと削除したいときは、")}<Link href="/me/delete" className="text-blue-300 underline">{L("退会")}</Link>{L("の手続きをしてください。")}</p>
    </div>
  );
}
