"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch } from "@/lib/api";
import type { Referral } from "@/lib/coaching-coupons";
import { formatDateTime } from "@/lib/format";
import { trackEvent } from "@/lib/analytics";
import { currentLocale, L } from "@/lib/i18n";
import { createReferralStoryImage, STORY_FILE_NAME, STORY_MIME } from "@/lib/referral-story-image";

// ReferralWarning は、紹介コード割引が使えない理由（#2088）。
export type ReferralWarning = false | "invalid" | "counted" | "self" | "not_first_purchase";

export async function checkReferralInput(code: string, token: string | null): Promise<"ok" | Exclude<ReferralWarning, false>> {
  if (!code.trim()) return "ok";
  const result = await apiFetch<{ valid: boolean; already_counted?: boolean; reason?: string }>("/v1/coaching/referrals/check", {
    method: "POST", token, body: JSON.stringify({ code: code.trim() }),
  });
  if (result.valid) return "ok";
  if (result.reason === "already_counted" || result.already_counted) return "counted";
  if (result.reason === "self" || result.reason === "not_first_purchase") return result.reason;
  return "invalid";
}

// useReferralCheck は、入力中の紹介コードを少し待ってから確かめる（本番点検 12/22）。
// 確かめ終わって使えると分かったコードだけ "ok" にし、それまでは割引を見せない（"checking"）。
// 使えないコードは理由を返し、確定を押す前に欄の下へ出す。確定時の checkReferralInput はそのまま残す。
export type ReferralCheckStatus = "empty" | "checking" | "unchecked" | "ok" | Exclude<ReferralWarning, false>;

export function useReferralCheck(code: string, token: string | null, enabled: boolean, delayMs = 400): ReferralCheckStatus {
  const trimmed = enabled && [...code.trim()].length <= 32 ? code.trim() : "";
  const [checked, setChecked] = useState<{ code: string; status: ReferralCheckStatus } | null>(null);
  useEffect(() => {
    if (!trimmed) return;
    let active = true;
    const timer = window.setTimeout(() => {
      checkReferralInput(trimmed, token)
        .then((status) => { if (active) setChecked({ code: trimmed, status }); })
        // 確かめられないとき（通信失敗）は割引も警告も見せない。確定時にもう一度確かめる。
        .catch(() => { if (active) setChecked({ code: trimmed, status: "unchecked" }); });
    }, delayMs);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [trimmed, token, delayMs]);
  if (!trimmed) return "empty";
  return checked?.code === trimmed ? checked.status : "checking";
}

export function referralWarningOf(status: ReferralCheckStatus): ReferralWarning {
  return status === "empty" || status === "checking" || status === "unchecked" || status === "ok" ? false : status;
}

// useMyReferral は、自分の紹介コードの周（有効な周、なければ直近に終了した周）を読む。
// 読み込み前・失敗時は loaded=false のまま。
// 本体 #1009：読んだ値は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ返す（切替直後は未読込扱い）。
// キーは利用者 ID。session が取れない（Provider の外など）ときは token にフォールバックする。
// 履歴キャッシュ（bfcache）から戻ったとき（pageshow の persisted）にも取り直す。
const notLoaded = { loaded: false, referral: null };
function useMyReferral(token: string | null | undefined) {
  const { session } = useAuth();
  const userKey = token ? session?.user?.id ?? token : null;
  const [state, setState] = useState<{ key: string | null; loaded: boolean; referral: Referral | null }>({ key: null, ...notLoaded });
  useEffect(() => {
    if (!token || !userKey) return;
    let active = true;
    const load = () => {
      apiFetch<{ referral: Referral | null }>("/v1/me/coaching/referral", { token })
        .then((data) => { if (active) setState({ key: userKey, loaded: true, referral: data.referral ?? null }); })
        .catch(() => { if (active) setState({ key: userKey, ...notLoaded }); });
    };
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) load();
    };
    load();
    window.addEventListener("pageshow", restored);
    return () => {
      active = false;
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey]);
  if (!userKey || state.key !== userKey) return notLoaded;
  return { loaded: state.loaded, referral: state.referral };
}

export function ReferralInput({ code, onChange, warning, checking = false, applied = false, disabled, token }: {
  code: string;
  onChange: (value: string) => void;
  warning: ReferralWarning;
  checking?: boolean;
  // 使えると確認できたコードだけ true（本体 #2282）。成否が分かるよう適用済みを明示する。
  applied?: boolean;
  disabled?: boolean;
  token?: string | null;
}) {
  const mine = useMyReferral(token);
  // 有効な紹介コードを持たない人が紹介コードを入れたときだけ、その購入では自分のコードが出ないことを添える（本体 #686）。
  const noOwnCode = mine.loaded && !mine.referral?.active && code.trim() !== "" && !warning;
  return <div className="space-y-1">
    <label className="block text-sm">
      {L("紹介コード")}
      <Input type="text" className="mt-1"
        autoComplete="off" autoCapitalize="characters" name="referral_code" charLimit={32} hideCounter value={code} disabled={disabled}
        onChange={(event) => onChange(event.target.value)} />
    </label>
    <p className="text-xs">{L("初回購入で紹介コードを入力すると20%OFFになります。クーポンとは併用できません。クーポンを選ぶと紹介コード割引は使えず、その購入は紹介として数えられません。")}</p>
    <ReferralResult warning={warning} checking={checking} applied={applied} />
    {noOwnCode ? <p className="text-xs">{L("紹介コードを使って購入すると、この購入ではあなたの紹介コードは発行されません。")}</p> : null}
  </div>;
}

export function ReferralResult({warning,checking,applied}: {warning:ReferralWarning;checking?:boolean;applied?:boolean}) {
  return <>
    {warning === "counted" ? <p role="status" className="text-xs text-amber-300">{L("この紹介コードの紹介者には、あなたの購入がすでに数えられているため、割引は使えません。コードを外して定価で購入する場合は、もう一度確定してください。")}</p>
      : warning === "self" ? <p role="status" className="text-xs text-amber-300">{L("自分の紹介コードは使えません。コードを外して定価で購入する場合は、もう一度確定してください。")}</p>
      : warning === "not_first_purchase" ? <p role="status" className="text-xs text-amber-300">{L("紹介コードの20%割引は初回購入だけ使えます。コードを外して定価で購入する場合は、もう一度確定してください。")}</p>
      : warning ? <p role="status" className="text-xs text-amber-300">{L("この紹介コードは使えません。コードを外して定価で購入する場合は、もう一度確定してください。")}</p> : null}
    {checking && !warning ? <p role="status" className="text-xs text-slate-300">{L("紹介コードを確認しています")}</p> : null}
    {applied && !warning && !checking ? <p role="status" className="text-xs font-semibold text-emerald-300">{L("紹介コードを適用しました（20%OFF）")}</p> : null}
  </>;
}

// 共有ボタンで送るリンク先はコーチ特集（本体 #2272。紹介コードは共有文中で渡し、購入時に入力する）。
const REFERRAL_SHARE_URL = "https://track-talk.netlify.app/coaching";

// 新規付与の条件。付与済みの固定額は実際に発行した条件を表示する。
const referralHeadline = () => L("友達もあなたも20%OFF！");
const referralBody = () => L("誰かがこの紹介コードを使って購入するとあなたは20%オフのクーポンがもらえます");
// クーポンの条件。API の referralRewardTerms と同じ（必ず揃える）。
const couponTerms = () => L("20%OFFクーポン1枚：最低利用額・割引上限なし／有効化から6か月有効／付与された本人だけが使えます／現金への払戻しはできません／1回の申込に1枚まで／紹介コードの割引とは併用できません");

export function LoadedReferralCard({ token, variant = "full" }: { token: string | null; variant?: "full" | "compact" }) {
  const { referral } = useMyReferral(token);
  if (referral) return <ReferralCard referral={referral} variant={variant} />;
  return null;
}

const isAbortError = (error: unknown) => (error as { name?: unknown } | null)?.name === "AbortError";

// 画像をダウンロードさせる。object URL はダウンロードが始まってから解放する。
function downloadImage(blob: Blob) {
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = STORY_FILE_NAME;
  link.rel = "noopener";
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
}

// 「インスタ共有用」：紹介コード入りのストーリー画像を作り、共有シート（なければダウンロード）へ渡す（本体 #2541）。
// 共有シートを閉じたとき（AbortError）は何もしない。生成に失敗したときだけステータスに出す。
// Safari は navigator.share をユーザー操作の直後にしか許さないため、画像はボタンが見えてからの空き時間に
// 先に作っておき、押したときは待たずに共有シートを開く（再監査 U-1）。間に合わなかったときだけ待ってから渡す。
type StoryImageEntry = { key: string; promise: Promise<Blob>; blob?: Blob };

function useStoryImageShare(code: string, active: boolean, setStatus: (status: string) => void) {
  const [busy, setBusy] = useState(false);
  const busyRef = useRef(false);
  const entryRef = useRef<StoryImageEntry | null>(null);
  // 同じ言語・同じコードの画像は1回だけ作る。失敗したら次に押したときに作り直す。
  const prepare = useCallback((): StoryImageEntry => {
    const locale = currentLocale();
    const key = `${locale}:${code}`;
    const current = entryRef.current;
    if (current && current.key === key) return current;
    const entry: StoryImageEntry = { key, promise: createReferralStoryImage(code, locale) };
    entry.promise.then((blob) => { entry.blob = blob; }, () => { if (entryRef.current === entry) entryRef.current = null; });
    entryRef.current = entry;
    return entry;
  }, [code]);
  // 先作りは「インスタ共有用」ボタンが画面（とその少し外）に入ってから始める。共有しない人の大半は
  // ボタンまで見ないので、表示のたびに画像を作らずに済む（再監査 P-1）。ボタンが見えてから押すまでの間に
  // 作り終わるので、押したときは従来どおり待たずに共有シートを開ける（U-1 は維持）。
  // IntersectionObserver が無い環境では、従来どおり表示後の空き時間に作る。
  const [button, setButton] = useState<HTMLButtonElement | null>(null);
  const [seen, setSeen] = useState(false);
  const visible = seen || typeof IntersectionObserver !== "function";
  useEffect(() => {
    if (!active || !button || visible) return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) {
        setSeen(true);
        observer.disconnect();
      }
    }, { rootMargin: "200px 0px" });
    observer.observe(button);
    return () => observer.disconnect();
  }, [active, button, visible]);
  useEffect(() => {
    if (!active || !visible) return;
    const idle = window as Window & {
      requestIdleCallback?: (callback: () => void, options?: { timeout: number }) => number;
      cancelIdleCallback?: (id: number) => void;
    };
    if (typeof idle.requestIdleCallback === "function") {
      const id = idle.requestIdleCallback(() => { prepare(); }, { timeout: 3000 });
      return () => idle.cancelIdleCallback?.(id);
    }
    const id = window.setTimeout(() => { prepare(); }, 500);
    return () => window.clearTimeout(id);
  }, [active, visible, prepare]);
  // 押し始め（指が触れた・フォーカスした）時点でまだ無ければ、その場で作り始める。
  const warm = () => { prepare(); };
  const deliver = async (blob: Blob) => {
    const file = new File([blob], STORY_FILE_NAME, { type: STORY_MIME });
    if (typeof navigator.share === "function" && typeof navigator.canShare === "function" && navigator.canShare({ files: [file] })) {
      try {
        await navigator.share({ files: [file] });
        trackEvent("story_image_shared");
        return;
      } catch (error) {
        if (isAbortError(error)) return;
      }
    }
    downloadImage(blob);
    trackEvent("story_image_downloaded");
  };
  const share = async () => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusy(true);
    try {
      const entry = prepare();
      let blob = entry.blob;
      if (!blob) {
        try {
          blob = await entry.promise;
        } catch {
          setStatus(L("画像を作れませんでした"));
          return;
        }
      }
      // 作り済みなら、ここまで await を挟まずに共有シートを開く。
      await deliver(blob);
    } finally {
      busyRef.current = false;
      setBusy(false);
    }
  };
  return { busy, share, attach: setButton, warm };
}

function ReferralCard({ referral, variant = "full" }: { referral: Referral; variant?: "full" | "compact" }) {
  const [copyStatus, setCopyStatus] = useState("");
  const { busy: storyBusy, share: shareStory, attach: attachStoryButton, warm: warmStory } = useStoryImageShare(referral.code, referral.active, setCopyStatus);
  const { code, active, granted_at, expires_at } = referral;
  const compact = variant === "compact";
  const fixed = referral.amount_yen != null && referral.amount_yen > 0 && !referral.discount_percent;
  const fixedReward = fixed
    ? L("¥{amount}クーポン{n}枚をプレゼントしました", { amount: referral.amount_yen?.toLocaleString("ja-JP") ?? "", n: referral.two_coupons ? 2 : 1 })
    : null;
  return <section className={compact ? "app-card space-y-1 rounded-xl p-3" : "app-card space-y-2 rounded-xl p-4"}>
    <h2 className={compact ? "text-sm font-semibold" : "font-semibold"}>{referralHeadline()}</h2>
    <p className={compact ? "text-xs" : "text-sm"}>{referralBody()}</p>
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <p className="text-sm">{L("あなたの紹介コード")} <strong className={active ? "font-mono tracking-wider" : "font-mono tracking-wider text-slate-500 line-through decoration-red-500 decoration-2"}>{code}</strong></p>
    </div>
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      {active ? <Button type="button" variant="secondary" className="shrink-0 whitespace-nowrap px-3" onClick={async () => {
        try {
          await navigator.clipboard.writeText(code);
          setCopyStatus(L("コピーしました"));
        } catch {
          setCopyStatus(L("紹介コードを選択してコピーしてください"));
        }
      }}>{L("コピー")}</Button> : null}
      {active ? <Button type="button" variant="secondary" className="shrink-0 whitespace-nowrap px-3" onClick={async () => {
        const text = L("TrackTalkでコーチにフォーム添削してもらえるよ。購入のときに紹介コード「{v0}」を入れてね。", { v0: code });
        if (typeof navigator.share === "function") {
          try {
            await navigator.share({ text, url: REFERRAL_SHARE_URL });
            return;
          } catch (error) {
            // 利用者が共有シートを閉じたときは何もしない（本体 #996）。
            if (isAbortError(error)) return;
          }
        }
        try {
          await navigator.clipboard.writeText(`${text}\n${REFERRAL_SHARE_URL}`);
          setCopyStatus(L("共有文をコピーしました"));
        } catch {
          setCopyStatus(L("共有できませんでした"));
        }
      }}>{L("共有")}</Button> : null}
      {active ? <Button type="button" variant="secondary" className="shrink-0 whitespace-nowrap px-3" ref={attachStoryButton} disabled={storyBusy} onPointerDown={warmStory} onFocus={warmStory} onClick={shareStory}>{L("インスタ共有用")}</Button> : null}
    </div>
    {active ? <p className="text-xs text-slate-400">{L("インスタ共有用の画像では、右下の点線の枠に @tracktalk.office をメンションしてね")}</p> : null}
    {copyStatus ? <p role="status" className="text-xs">{copyStatus}</p> : null}
    {fixedReward ? <p className="text-sm font-semibold">{fixedReward}</p> : null}
    {(referral.pending_count ?? 0) > 0 ? <p className="text-sm font-semibold">{L("付与待ちの20%OFFクーポン {v0}枚（コーチから回答が返却された時点で使えます）", { v0: referral.pending_count })}</p> : null}
    {(referral.available_count ?? 0) > 0 ? <p className="text-sm font-semibold">{L("使える20%OFFクーポン {v0}枚", { v0: referral.available_count })}</p> : null}
    {(referral.offset_yen ?? 0) > 0 ? <p className="text-sm">{L("相殺残高 ¥{v0}（次に紹介クーポンを使うとき、割引額から差し引かれます）", { v0: referral.offset_yen?.toLocaleString("ja-JP") })}</p> : null}
    {!compact && granted_at && expires_at ? <div className="space-y-1 text-xs">
      <p>{L("付与日 {v0}", { v0: formatDateTime(granted_at) })}</p>
      <p>{L("有効期限 {v0}", { v0: formatDateTime(expires_at) })}</p>
      <p>{fixed ? L("発行済みの固定額クーポンは、3,000円以上の申込みで有効期限まで使えます。") : couponTerms()}</p>
    </div> : null}
    {compact || active ? null : <p className="text-sm">{L("このコードは終了しました。紹介コードを使わずに購入すると、新しい紹介コードが発行されます。")}</p>}
  </section>;
}
