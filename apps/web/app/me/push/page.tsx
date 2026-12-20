"use client";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import { PushPermissionGuide } from "@/components/push-permission-guide";
import { Button } from "@/components/ui/button";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { disablePushSubscription } from "@/lib/push";
import type { NotificationCategory, NotificationSetting } from "@/lib/types";
import { useActionLock } from "@/lib/use-action-lock";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { communityEnabled, injuryEnabled } from "@/lib/features";

function errorMessage(err: unknown, fallback: string) {
  return err instanceof ApiRequestError ? err.message : fallback;
}

const categoryLabels: Record<NotificationCategory, { title: string; detail: string }> = {
  comment: { get title() { return L("コメント・返信・いいね"); }, get detail() { return L("自分の投稿へのコメント・いいねと、自分のコメントへの返信"); } },
  practice: { get title() { return L("練習の参加"); }, get detail() { return L("参加申請、承認、解散したあとの評価のお願い"); } },
  recruitment: { get title() { return L("新しい募集"); }, get detail() { return L("ほかの人がチームの仲間や練習相手の募集を投稿したとき"); } },
  injury: { get title() { return L("ケガの経過報告"); }, get detail() { return L("「わかる」か保存をしたケガの投稿に経過報告があったとき"); } },
  review: { get title() { return L("スタンダード"); }, get detail() { return L("返答、補足、期限切れ、「役に立ちましたか」"); } },
  coaching: { get title() { return L("パーソナル指導・コーチ"); }, get detail() { return L("申し込み、承諾、開始、終了、メッセージ、コーチ登録の結果"); } },
  monthly: { get title() { return L("月1回の記録のお知らせ"); }, get detail() { return L("毎月1日に、大会の記録を残すお知らせ"); } },
  announcement: { get title() { return L("運営からのお知らせ"); }, get detail() { return L("新しい機能が使えるようになったときなど、運営から全員へのお知らせ"); } },
};

function Switch({ checked, label, disabled, onChange }: { checked: boolean; label: string; disabled: boolean; onChange: (next: boolean) => void }) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative h-7 w-12 shrink-0 rounded-full transition disabled:opacity-50 ${checked ? "bg-blue-600" : "bg-white/25"}`}
    >
      <span className={`absolute top-1 size-5 rounded-full bg-white transition-all ${checked ? "left-6" : "left-1"}`} />
    </button>
  );
}

// 通知の種類ごとに、ベル(アプリ内)とプッシュを切り替える。設定はアカウントごとで、どの端末にも効く。
function NotificationSettings({ token }: { token: string | null }) {
  const [settings, setSettings] = useState<NotificationSetting[] | null>(null);
  const [saving, setSaving] = useState<NotificationCategory | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!token) return;
    apiFetch<{ settings: NotificationSetting[] }>("/v1/me/notification-settings", { token })
      .then((data) => setSettings(data.settings))
      .catch(() => setError(L("通知の設定を読み込めませんでした")));
  }, [token]);

  async function update(next: NotificationSetting) {
    if (!token || saving) return;
    const before = settings;
    setSaving(next.category);
    setError("");
    setSettings((current) => current?.map((item) => (item.category === next.category ? next : item)) ?? current);
    try {
      await apiFetch<NotificationSetting>(`/v1/me/notification-settings/${next.category}`, {
        method: "PUT",
        token,
        body: JSON.stringify({ in_app: next.in_app, push: next.push }),
      });
    } catch (err) {
      setSettings(before);
      setError(errorMessage(err, L("設定を保存できませんでした")));
    } finally {
      setSaving(null);
    }
  }

  return (
    <section aria-labelledby="notification-kinds" className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-4">
      <h2 id="notification-kinds" className="text-base font-semibold text-slate-100">{L("通知の種類")}</h2>
      <p className="text-sm text-slate-200">{L("種類ごとに、アプリ内(ベルの一覧)とプッシュ(この画面でオンにした端末)を選べます。")}</p>
      {settings === null && !error ? <PageLoading label={L("読み込み中...")} /> : null}
      {settings ? (
        <ul className="divide-y divide-white/15">
          <li className="flex items-center gap-3 pb-2 text-xs text-slate-300" aria-hidden>
            <span className="flex-1" />
            <span className="w-12 text-center">{L("アプリ内")}</span>
            <span className="w-12 text-center">{L("プッシュ")}</span>
          </li>
          {settings.filter((item) => (injuryEnabled || item.category !== "injury") && (communityEnabled || !["comment", "practice", "recruitment"].includes(item.category))).map((item) => {
            const label = categoryLabels[item.category] ?? { title: item.category, detail: "" };
            return (
              <li key={item.category} className="flex items-center gap-3 py-3">
                <div className="flex-1">
                  <p className="text-sm font-medium text-slate-100">{label.title}</p>
                  <p className="text-xs text-slate-300">{label.detail}</p>
                </div>
                <Switch
                  checked={item.in_app}
                  label={L("{title}: アプリ内", { title: label.title })}
                  disabled={saving !== null}
                  onChange={(next) => void update({ ...item, in_app: next })}
                />
                <Switch
                  checked={item.push}
                  label={L("{title}: プッシュ", { title: label.title })}
                  disabled={saving !== null}
                  onChange={(next) => void update({ ...item, push: next })}
                />
              </li>
            );
          })}
        </ul>
      ) : null}
      <p className="text-xs text-slate-300">{L("お支払い・返金・送金、保護者の同意、運営からの連絡、受付中のコーチへの添削の依頼は、大事な知らせなのでオフにできません。")}</p>
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
    </section>
  );
}

// 通知の設定。プッシュは端末ごとにオン・オフし、届く種類はアカウントで選ぶ。
export default function PushSettingsPage() {
  const { session, token, loading, pushStatus, setPushEnabled } = useAuth();
  const router = useRouter();
  const userId = session?.user?.id;
  const { acquire, release, pending } = useActionLock();
  // null は確かめている途中。
  const enabled = pushStatus === "checking" ? null : pushStatus === "on";
  const [message, setMessage] = useState("");

  useEffect(() => {
    if (!loading && !session) router.replace("/login?next=/me/push");
  }, [loading, session, router]);

  async function disable() {
    if (!acquire()) return;
    setMessage("");
    try {
      if (!userId) return;
      await disablePushSubscription(userId);
      setPushEnabled(false);
      setMessage(L("この端末では通知を受け取りません"));
    } catch (err) {
      setMessage(errorMessage(err, L("通知をオフにできませんでした")));
    } finally {
      release();
    }
  }

  async function test() {
    if (!acquire()) return;
    setMessage("");
    try {
      const { sent } = await apiFetch<{ sent: number }>("/v1/me/push-subscriptions/test", { method: "POST", token });
      setMessage(sent > 0 ? L("テストの通知を送りました") : L("通知を送れる端末がありません。もう一度オンにしてください。"));
    } catch (err) {
      setMessage(errorMessage(err, L("テストの通知を送れませんでした")));
    } finally {
      release();
    }
  }

  if (loading || !userId || !token) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{L("通知")}</h1>
      <div className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-4">
        <h2 className="text-base font-semibold text-slate-100">{L("この端末のプッシュ通知")}</h2>
        <p className="text-sm text-slate-200">{L("オンにすると、下で選んだ種類の通知をこの端末へ送ります。オン・オフは端末ごとです。")}</p>
        <p className="text-sm font-medium text-slate-100">
          {enabled === null ? L("確かめています...") : enabled ? L("この端末: オン") : L("この端末: オフ")}
        </p>
        {enabled ? (
          <>
            <Button type="button" variant="ghost" className="w-full" disabled={pending} onClick={() => void test()}>{L("テストの通知を送る")}</Button>
            <Button type="button" variant="secondary" className="w-full" disabled={pending} onClick={() => void disable()}>{L("この端末の通知をオフにする")}</Button>
          </>
        ) : (
          <PushPermissionGuide
            key={userId}
            userId={userId}
            onEnabled={() => {
              setPushEnabled(true);
              setMessage(L("この端末で通知を受け取れるようになりました"));
            }}
            renderControl={(status, activate, busy) => (
              <Button
                type="button"
                className="w-full"
                disabled={pending || busy || enabled === null || status === null || status === "unsupported"}
                onClick={() => {
                  setMessage("");
                  activate();
                }}
              >
                {status === "denied" ? L("通知がオフになっています")
                  : status === "unsupported" ? L("このブラウザは通知に対応していません")
                  : status === "granted" ? L("この端末で通知をオンにする")
                  // iPhone・iPad でホーム画面未追加のときは、この場では許可できず追加案内になる。
                  // ボタンの文言もそれに合わせ、「通知を受け取る」と出して案内だけ出る形にしない。
                  : status === "install" ? L("ホーム画面に追加して通知を受け取る")
                  : L("通知を受け取る")}
              </Button>
            )}
          />
        )}
        {message ? <p className="text-sm text-slate-300">{message}</p>
          : pushStatus === "failed" && !enabled ? <p className="text-sm text-slate-300">{L("通知を登録できませんでした。この端末で通知をもう一度オンにしてください。")}</p>
          : null}
      </div>
      <NotificationSettings token={token} />
    </div>
  );
}
