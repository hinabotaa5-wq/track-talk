"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { createClient } from "@/lib/supabase";
import { useActionLock } from "@/lib/use-action-lock";
import { unsubscribePushOnThisDevice } from "@/lib/sign-out";
import { clearHomeFeeds, clearSavedFeeds } from "@/lib/home-feed-cache";
import type { CoachApplication, CoachStatus } from "@/lib/types";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState, type FormEvent } from "react";

const confirmPhrase = "退会する";
export default function DeleteAccountPage() {
  const { session, token, loading } = useAuth();
  const router = useRouter();
  const leaving = useRef(false);
  const [phrase, setPhrase] = useState("");
  const [error, setError] = useState("");
  const { pending: submitting, acquire, release } = useActionLock();
  const [authLeft, setAuthLeft] = useState(false);
  const [coachLoadError, setCoachLoadError] = useState(false);
  const [coachReload, setCoachReload] = useState(0);
  // 退会後のログアウトに失敗したら、成功したように見せず再試行を出す（M-9）。
  const [leaveError, setLeaveError] = useState("");
  const [leaveDest, setLeaveDest] = useState("");
  // コーチとして活動中なら、退会しなくてもコーチだけをやめられることを案内する。
  const [coachStatus, setCoachStatus] = useState<CoachStatus | null>(null);
  const coaching = coachStatus === "approved" || coachStatus === "pending";

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ application: CoachApplication | null }>("/v1/coach/me", { token })
      .then((d) => {
        if (!cancelled) {
          setCoachStatus(d?.application?.status ?? null);
          setCoachLoadError(false);
        }
      })
      .catch(() => {
        // 前段の取得失敗を「コーチではない」と同じ表示にしない。
        if (!cancelled) setCoachLoadError(true);
      });
    return () => {
      cancelled = true;
    };
  }, [token, coachReload]);

  useEffect(() => {
    if (!loading && !session && !leaving.current) router.replace("/login");
  }, [loading, session, router]);

  async function leave(done: string) {
    leaving.current = true;
    setLeaveError("");
    // 退会で消えた投稿が、ホームの一覧に残らないようにする。
    clearHomeFeeds();
    clearSavedFeeds();
    // この端末の通知の購読を外す。再びログインしたときは通知を有効にし直す必要がある。
    await unsubscribePushOnThisDevice(null);
    const supabase = createClient();
    // 退会後はアカウント自体が消えている（または残っていてもこの端末だけ出る）ので
    // global ではなく local で出し、セッションが残っていないか確かめる（M-9）。
    let signedOut = false;
    if (supabase) {
      try {
        const { error: signOutError } = await supabase.auth.signOut({ scope: "local" });
        if (!signOutError) {
          const { data } = await supabase.auth.getSession();
          signedOut = !data.session;
        }
      } catch {
        signedOut = false;
      }
    }
    if (!signedOut) {
      setLeaveDest(done);
      setLeaveError(L("この端末からログアウトできませんでした。ログインしたままの状態が残っている可能性があるので、もう一度試してください。"));
      return;
    }
    router.replace(done);
    router.refresh();
  }

  async function onSubmit(event: FormEvent) {
    event.preventDefault();
    if (phrase !== L(confirmPhrase) || !session || !acquire()) return;
    setError("");
    try {
      const result = await apiFetch<{ auth_deleted: boolean }>("/v1/me", {
        method: "DELETE",
        token,
        body: JSON.stringify({ confirm: confirmPhrase }),
      });
      if (!result.auth_deleted) {
        setAuthLeft(true);
        return;
      }
      await leave("/goodbye");
    } catch (err) {
      if (err instanceof ApiRequestError) {
        setError(err.fields?.confirm || err.message);
      } else {
        setError(L("退会に失敗しました"));
      }
      release();
    }
  }

  if (loading || !session) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  if (leaveError) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        <h1 className="text-2xl font-bold">{L("退会")}</h1>
        <p className="text-sm text-red-400">{leaveError}</p>
        <p className="text-sm text-slate-300">{L("この端末の通知は止めました。再びログインしたときは、マイページの通知の設定で有効にし直してください。")}</p>
        <Button type="button" className="w-full" onClick={() => void leave(leaveDest || "/goodbye")}>{L("もう一度ログアウトする")}</Button>
      </div>
    );
  }

  if (authLeft) {
    return (
      <div className="mx-auto max-w-md space-y-4">
        <h1 className="text-2xl font-bold">{L("退会")}</h1>
        <p className="text-sm text-slate-300">{L("投稿・コメントなどのデータは削除しました。ログイン用アカウントは削除できなかったため、同じメールアドレスで再びログインできることがあります。")}</p>
        <p className="text-sm text-slate-300">{L("ログアウトするとこの端末の通知は止まります。再びログインしたときは、マイページの通知の設定で有効にし直してください。")}</p>
        <Button type="button" className="w-full" onClick={() => void leave("/coaching")}>{L("ログアウトしてコーチ一覧へ")}</Button>
      </div>
    );
  }

  const ready = phrase === L(confirmPhrase);

  return (
    <div className="mx-auto max-w-md space-y-6">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("退会")}</h1>
        <p className="text-sm text-slate-300">{L("退会すると、次のデータが削除され、元に戻せません。")}</p>
        <Link href="/me/privacy" className="block text-sm text-blue-300 underline">{L("プライバシーの請求")}</Link>
      </div>
      {coachLoadError ? (
        <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/15 p-3 text-sm text-slate-300">
          <p>{L("コーチの登録状態を読み込めませんでした。コーチとして活動している場合の案内が表示されていないことがあります。")}</p>
          <Button type="button" variant="secondary" onClick={() => setCoachReload((n) => n + 1)}>{L("もう一度読み込む")}</Button>
        </div>
      ) : null}
      {coachStatus ? (
        <div className="space-y-2 rounded-xl border border-blue-400/40 bg-blue-500/15 p-3 text-sm text-slate-300">
          <p>{L("まだ送金していないコーチの報酬があるあいだは退会できません。報酬の状態は報酬・口座の画面で確認できます。")}{" "}
            <Link href="/coach/payouts" className="text-blue-300 underline">{L("報酬・口座")}</Link>
          </p>
          {coaching ? (
            <p className="text-slate-300">{L("コーチだけをやめたいときは、退会しなくても大丈夫です。")}{" "}
              <Link href="/coach/withdraw" className="text-blue-300 underline">{L("コーチをやめる")}</Link>
            </p>
          ) : null}
        </div>
      ) : null}
      <p className="text-sm text-slate-300">{L("退会すると、やりとりの動画を見返せなくなります。相手が退会した場合も同じです。")}</p>
      <ul className="list-disc space-y-1 pl-5 text-sm text-slate-300">
        <li>{L("過去の投稿、コメント、レビュー、いいね、保存と、通知")}</li>
        <li>{L("感覚メモと競技会の記録")}</li>
        <li>{L("過去のケガのグループへの参加、回答、段階の記録と一言")}</li>
        <li>{L("過去の練習への参加と評価。あなたが作った練習の投稿も削除されます")}</li>
        <li>{L("お問い合わせ（商品のリクエストを含みます）、コーチの登録内容と顔写真、あなたが送った通報")}</li>
        <li>{L("ログインに使うアカウント")}</li>
      </ul>
      <p className="text-sm text-slate-300">{L("他の人の過去の投稿は残ります。あなたの過去の投稿についたコメントも、投稿といっしょに削除されます。進行中の指導の契約や未解決の対応がある場合は、先に対応を終える必要があり、終わっていないときは退会できません。対応が終わったあとに退会すると、選手として受けた指導の文章は見返せなくなります。")}</p>
      <p className="font-semibold text-white">{L("退会後は回答文を見られなくなります。")}</p>
      <p className="text-sm text-slate-300">{L("コーチが退会した場合、選手は対象の回答文を引き続き見返せます。コーチ名は表示されなくなります。")}</p>
      <p className="text-sm text-slate-300">{L("取引、同意、対応に必要な通報の記録は、プライバシーポリシーに定める期間、退会後も保持します。")}</p>
      <p className="text-sm text-slate-300">{L("18歳未満の場合、保護者の同意の記録、従来の購入の都度の申告の記録、新しい購入前チェックを含む購入の都度の申告の記録、取引に関する記録は、事実の証明と紛争対応のため退会後も23歳になる月の末日まで保管し、期間が過ぎたら削除します。生まれた年だけ登録した方は、詳細が分からないため23歳になる年の12月末日まで保管します。退会済みで生年月も生まれた年も分からない記録は、最後の取引（取引がない場合は最後の宣言）から5年間保管します。")}</p>
      <p className="text-sm text-slate-300">{L("取引条件の明示（継続プランの契約ごとに示した取引条件の記録）と精算記録は、取引に関する記録として退会後も保管し、作成した年の翌年3月16日から数えて7年と、契約が終わった日から数えて7年のうち、遅い方を過ぎたら削除します。")}</p>
      {coaching ? (
        <p className="text-sm text-slate-300">{L("コーチとして登録した氏名・住所・電話番号（海外コーチへの提供記録と特定商取引法の表記のためのもの）は、提供記録・開示請求・紛争の対応のため退会後も残し、最後の取引と退会の遅いほうから5年間保管します。提供記録の保存期間が終わるまでは保持する場合があり、その後に削除します。")}</p>
      ) : null}
      <form onSubmit={onSubmit} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("確認のため「退会する」と入力")}</span>
          <Input
            value={phrase}
            onChange={(event) => setPhrase(event.target.value)}
            autoComplete="off"
          />
        </label>
        {error ? <p className="text-sm text-red-400">{error}</p> : null}
        <Button type="submit" variant="danger" className="w-full" disabled={!ready || submitting}>{L("退会する")}</Button>
      </form>
    </div>
  );
}
