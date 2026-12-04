import { L } from "@/lib/i18n";
import { athleteText, coachText, coachTexts, originalTextClass } from "@/lib/coaching-display";
import { clarifyReasonLabels } from "@/lib/review";
import type { ReviewResponse } from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import { PremiumSummarySections } from "@/components/premium-review";
import type { ReactNode } from "react";

// 回答ドキュメントに出すコーチ（顔写真と名前）。コーチ本人の画面では渡さない。
export type ReviewResponseCoach = { nickname: string | null; photo_url: string } | null | undefined;

// コーチの返答。利用者とコーチの両方の画面で使う。
// 並びは回答の型（本体 #1067）：良い点→改善点→おすすめのドリル→コーチなら明日から何をするか（hitokoto）→見本動画（→確認質問と補足）。
// 互換：2026-11-25 の型（本体 #1013）で書かれた返答のキュー・成功の目安・次に撮る動画は、値があるときだけ
// 従来の見出しのまま 改善点の後（キュー）・ドリルの後（成功の目安→次に撮る動画）に出す。新しい返答では null なので出ない。
// hitokoto が無い過去の返答は「コーチなら明日から何をするか」の節を出さない。
// プレミアム（本体 #1053 補足）は型が別で、グループごとの記入を出し、最後（末尾）に「まとめ」を出す。
// 1回プランは会話ではなく完結した回答なので、項目ごとの吹き出しに分けず1枚の回答ドキュメントとして出す（本体 #984）。
// 海外コーチの回答3点は、和訳があれば和訳を主に・原文を直下に併記する（本体 #916）。コーチ本人の画面（viewer="coach"）は原文だけ。
export function ReviewResponseView({ response, viewer = "requester", coach }: { response: ReviewResponse; viewer?: "requester" | "coach"; coach?: ReviewResponseCoach }) {
  if (response.hidden) {
    return (
      <section className="rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm text-slate-200">{L("この返答は運営が非表示にしました。")}</section>
    );
  }
  const mine = viewer === "coach";
  // プレミアム（本体 #1053 補足）は、グループごとの記入と最後のまとめだけを出す（スタンダードの型の欄はない）。
  const premium = Array.isArray(response.sections);
  const good = coachText(response.good_point ?? "", response.good_point_ja, { mine });
  const fixes = premium ? [] : coachTexts(response.fix_points, response.fix_points_ja, { mine });
  const drill = coachText(response.drill ?? "", response.drill_ja, { mine });
  const name = mine ? L("あなたの回答") : coach?.nickname ? L("{v0}コーチの回答", { v0: coach.nickname }) : L("コーチの回答");
  return (
    <article aria-label={L("コーチの回答")} className="space-y-5 rounded-2xl border border-white/20 glass bg-white/5 p-4">
      <header className="flex items-center gap-3 border-b border-white/15 pb-3">
        {!mine && coach?.photo_url ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={coach.photo_url} alt="" className="h-11 w-11 shrink-0 rounded-full object-cover" />
        ) : null}
        <div className="min-w-0">
          <h2 className="text-lg font-bold">{name}</h2>
          <p className="text-sm text-slate-300">
            {L("回答日")} <time dateTime={response.created_at}>{formatDateTime(response.created_at)}</time>
          </p>
        </div>
      </header>
      {premium ? (<>
        <PremiumSummarySections sections={response.sections ?? []} />
        {response.summary ? (
          <div data-testid="premium-summary">
            <DocSection title={L("まとめ")} tone="text-violet-300">
              <p className="whitespace-pre-wrap text-slate-100">{response.summary}</p>
            </DocSection>
          </div>
        ) : null}
      </>) : (<>
      <DocSection title={L("良い点")} tone="text-emerald-300">
        <p className="whitespace-pre-wrap text-slate-100">{good.text}</p>
        {good.original !== null ? <p lang="en" className={originalTextClass}>{good.original}</p> : null}
      </DocSection>
      {fixes.map((fix, i) => (
        <DocSection key={i} title={L("改善点{v0}", { v0: fixes.length > 1 ? ` ${i + 1}` : "" })} tone="text-amber-300">
          <p className="whitespace-pre-wrap text-slate-100">{fix.text}</p>
          {fix.original !== null ? <p lang="en" className={originalTextClass}>{fix.original}</p> : null}
        </DocSection>
      ))}
      {response.cue ? (
        <DocSection title={L("キュー")} tone="text-amber-300">
          <p className="whitespace-pre-wrap text-slate-100">{response.cue}</p>
        </DocSection>
      ) : null}
      <DocSection title={L("おすすめのドリル")} tone="text-blue-300">
        <p className="whitespace-pre-wrap text-slate-100">{drill.text}</p>
        {drill.original !== null ? <p lang="en" className={originalTextClass}>{drill.original}</p> : null}
      </DocSection>
      {response.success_criteria ? (
        <DocSection title={L("成功の目安")} tone="text-emerald-300">
          <p className="whitespace-pre-wrap text-slate-100">{response.success_criteria}</p>
        </DocSection>
      ) : null}
      {response.next_video ? (
        <DocSection title={L("次に撮る動画")} tone="text-slate-300">
          <p className="whitespace-pre-wrap text-slate-100">{response.next_video}</p>
        </DocSection>
      ) : null}
      {response.hitokoto ? (
        <DocSection title={L("コーチなら明日から何をするか")} tone="text-violet-300">
          <p className="whitespace-pre-wrap text-slate-100">{response.hitokoto}</p>
        </DocSection>
      ) : null}
      {/* 追加項目（本体 #1086）。固定項目の後にタイトル付きで出す。タイトル・本文とも訳さず原文のまま。 */}
      {(response.offer_items ?? []).map((item, i) => (
        <DocSection key={`${i}-${item.title}`} title={item.title} tone="text-sky-300">
          <p className="whitespace-pre-wrap text-slate-100">{item.body}</p>
        </DocSection>
      ))}
      </>)}
      {response.demo_video_url ? (
        <DocSection title={L("見本動画")} tone="text-slate-300">
          {/* 見どころ（本体 #1177）。見てから再生できるよう動画の上に出す。無い返答（000207 より前）では文だけ出さない。訳さず原文のまま。 */}
          {response.demo_video_note ? <p className="whitespace-pre-wrap text-slate-100" data-testid="demo-video-note">{response.demo_video_note}</p> : null}
          <video src={response.demo_video_url} controls playsInline preload="metadata" className="mx-auto w-full max-w-[260px] max-h-[300px] rounded-lg bg-black" />
        </DocSection>
      ) : null}
      {/* 返却後の無料の確認質問と補足（本体 #1181）。新しい質問は自由記述だけで理由が無く、見出しは「確認質問」だけ。
          廃止前に保存された理由付きの質問は、従来どおり「確認質問（理由）」で出す。
          海外コーチのペアでは、質問（選手が書く）は英訳、補足（コーチが書く）は和訳を主に、原文を直下に併記する。 */}
      {response.clarify_requested_at || response.clarify_reason || response.clarify_body ? (
        <ClarifySection response={response} viewer={viewer} />
      ) : null}
    </article>
  );
}

function ClarifySection({ response, viewer }: { response: Extract<ReviewResponse, { hidden: false }>; viewer: "requester" | "coach" }) {
  const reason = response.clarify_reason ? clarifyReasonLabels[response.clarify_reason] : null;
  const question = athleteText(response.clarify_body ?? "", response.clarify_body_en, { mine: viewer === "requester" });
  const answer = coachText(response.clarification ?? "", response.clarification_ja, { mine: viewer === "coach" });
  return (
    <DocSection title={reason ? L("確認質問（{v0}）", { v0: reason }) : L("確認質問")} tone="text-slate-300">
      {response.clarify_body ? (
        <>
          <p className="whitespace-pre-wrap text-slate-100">{question.text}</p>
          {question.original !== null ? <p lang="ja" className={originalTextClass}>{question.original}</p> : null}
        </>
      ) : null}
      {response.clarification ? (
        <>
          <h4 className="pt-1 text-xs font-semibold text-slate-300">{reason ? L("補足（「{v0}」への答え）", { v0: reason }) : L("コーチの補足")}</h4>
          <p className="whitespace-pre-wrap text-slate-100">{answer.text}</p>
          {answer.original !== null ? <p lang="en" className={originalTextClass}>{answer.original}</p> : null}
        </>
      ) : viewer === "requester" ? (
        <p className="pt-1 text-sm text-slate-300">{L("コーチの補足を待っています")}</p>
      ) : null}
    </DocSection>
  );
}

function DocSection({ title, tone, children }: { title: string; tone: string; children: ReactNode }) {
  return (
    <section className="space-y-1 text-base break-words">
      <h3 className={`text-lg font-semibold ${tone}`}>{title}</h3>
      {children}
    </section>
  );
}
