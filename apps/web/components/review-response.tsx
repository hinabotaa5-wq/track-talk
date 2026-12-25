import { reviewPlainText } from "@/lib/review-plain-text";
import { AnnotationPhotoList } from "@/components/annotation-photos";
import { CoachingVideo } from "@/components/coaching-video";
import { L } from "@/lib/i18n";
import { athleteText, coachText, coachTexts, originalTextClass, type DisplayedText, type TranslationState } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { clarifyReasonLabels } from "@/lib/review";
import type { PremiumFormat, PremiumVideoGroup, ReviewResponse } from "@/lib/types";
import { formatDateTime } from "@/lib/format";
import { PremiumSummarySections } from "@/components/premium-review";
import type { ReactNode } from "react";

// 回答ドキュメントに出すコーチ（顔写真と名前）。コーチ本人の画面では渡さない。
export type ReviewResponseCoach = { name: string | null; photo_url: string } | null | undefined;

// コーチの返答。利用者とコーチの両方の画面で使う。
// 並びは回答の型（本体 #1067）：良い点→改善点→おすすめのドリル→コーチなら明日から何をするか（hitokoto）→見本動画（→確認質問と補足）。
// 互換：2026-11-25 の型（本体 #1013）で書かれた返答のキュー・成功の目安・次に撮る動画は、値があるときだけ
// 従来の見出しのまま 改善点の後（キュー）・ドリルの後（成功の目安→次に撮る動画）に出す。新しい返答では null なので出ない。
// hitokoto が無い過去の返答は「コーチなら明日から何をするか」の節を出さない。
// プレミアム（本体 #1053、#2285 で動画単位）は型が別で、動画ごとの記入を出す。旧依頼だけ最後（末尾）に「まとめ」も出す。
// 1回プランは会話ではなく完結した回答なので、項目ごとの吹き出しに分けず1枚の回答ドキュメントとして出す（本体 #984）。
// 海外コーチの回答は、和訳があれば和訳を主に・原文を直下に併記する（本体 #916）。
// 表示状態（本体 #1567）に応じて自動翻訳ラベル・準備中・失敗を回答ブロックで1回だけ出す。
// コーチ本人の画面（viewer="coach"）と対象外は原文だけ。
export function ReviewResponseView({ response, viewer = "requester", coach, premiumGroups, premiumVideosPurgedNote, premiumFormat }: { response: ReviewResponse; viewer?: "requester" | "coach"; coach?: ReviewResponseCoach; premiumGroups?: PremiumVideoGroup[]; premiumVideosPurgedNote?: string | null; premiumFormat?: PremiumFormat }) {
  if (response.hidden) {
    return (
      <section className="rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm text-slate-200">{L("この返答は運営が非表示にしました。")}</section>
    );
  }
  const mine = viewer === "coach";
  // プレミアムは動画ごとの記入だけを出す（旧依頼はグループごとの記入とまとめ。スタンダードの型の欄はない）。
  const premium = Array.isArray(response.sections);
  const good = coachText(response.good_point ?? "", response.good_point_ja, response.good_point_en, { mine, state: response.good_point_ja_translation_state, altState: response.good_point_en_translation_state });
  const fixes = premium ? [] : coachTexts(response.fix_points, response.fix_points_ja, response.fix_points_en, { mine, state: response.fix_points_ja_translation_state, altState: response.fix_points_en_translation_state });
  const drill = coachText(response.drill ?? "", response.drill_ja, response.drill_en, { mine, state: response.drill_ja_translation_state, altState: response.drill_en_translation_state });
  const cue = response.cue ? coachText(response.cue, response.cue_ja, response.cue_en, { mine, state: response.cue_ja_translation_state, altState: response.cue_en_translation_state }) : null;
  const success = response.success_criteria ? coachText(response.success_criteria, response.success_criteria_ja, response.success_criteria_en, { mine, state: response.success_criteria_ja_translation_state, altState: response.success_criteria_en_translation_state }) : null;
  const nextVideo = response.next_video ? coachText(response.next_video, response.next_video_ja, response.next_video_en, { mine, state: response.next_video_ja_translation_state, altState: response.next_video_en_translation_state }) : null;
  const hitokoto = response.hitokoto ? coachText(response.hitokoto, response.hitokoto_ja, response.hitokoto_en, { mine, state: response.hitokoto_ja_translation_state, altState: response.hitokoto_en_translation_state }) : null;
  const summary = response.summary ? coachText(response.summary, response.summary_ja, response.summary_en, { mine, state: response.summary_ja_translation_state, altState: response.summary_en_translation_state }) : null;
  const demoNote = response.demo_video_note ? coachText(response.demo_video_note, response.demo_video_note_ja, response.demo_video_note_en, { mine, state: response.demo_video_note_ja_translation_state, altState: response.demo_video_note_en_translation_state }) : null;
  const offerItems = (response.offer_items ?? []).map((item) => ({
    title: coachText(item.title, item.title_ja, item.title_en, { mine, state: item.title_ja_translation_state, altState: item.title_en_translation_state }),
    body: coachText(item.body, item.body_ja, item.body_en, { mine, state: item.body_ja_translation_state, altState: item.body_en_translation_state }),
  }));
  const sectionStates: TranslationState[] = (response.sections ?? []).flatMap((sec) => [
    // テーマ名は選手の文（コーチ画面で英訳）、本文はコーチの文（選手画面で和訳）。
    athleteText(sec.title, sec.title_en, sec.title_ja, { mine: viewer === "requester", state: sec.title_en_translation_state, altState: sec.title_ja_translation_state }).state,
    coachText(sec.body, sec.body_ja, sec.body_en, { mine, state: sec.body_ja_translation_state, altState: sec.body_en_translation_state }).state,
  ]);
  const blockStates: TranslationState[] = premium
    ? [...sectionStates, ...(summary ? [summary.state] : []), ...(demoNote ? [demoNote.state] : [])]
    : [good.state, ...fixes.map((f) => f.state), drill.state,
       ...[cue, success, nextVideo, hitokoto, demoNote].flatMap((d) => (d ? [d.state] : [])),
       ...offerItems.flatMap((i) => [i.title.state, i.body.state])];
  const name = mine ? L("あなたの回答") : coach?.name ? L("{v0}コーチの回答", { v0: coach.name }) : L("コーチの回答");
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
      <TranslationNotices states={blockStates} />
      {premium ? (<>
        <PremiumSummarySections sections={response.sections ?? []} viewer={viewer} groups={premiumGroups} purgedNote={premiumVideosPurgedNote} annotationPhotos={response.annotation_photos ?? []} format={premiumFormat} />
        {summary ? (
          <div data-testid="premium-summary">
            <DocSection title={L("まとめ")} tone="text-violet-300">
              <ShownText shown={summary} />
            </DocSection>
          </div>
        ) : null}
      </>) : (<>
      <DocSection title={L("良い点")} tone="text-emerald-300">
        <ShownText shown={good} />
      </DocSection>
      {fixes.map((fix, i) => (
        <DocSection key={i} title={L("改善点{v0}", { v0: fixes.length > 1 ? ` ${i + 1}` : "" })} tone="text-amber-300">
          <ShownText shown={fix} />
        </DocSection>
      ))}
      {cue ? (
        <DocSection title={L("キュー")} tone="text-amber-300">
          <ShownText shown={cue} />
        </DocSection>
      ) : null}
      <DocSection title={L("おすすめのドリル")} tone="text-blue-300">
        <ShownText shown={drill} />
      </DocSection>
      {success ? (
        <DocSection title={L("成功の目安")} tone="text-emerald-300">
          <ShownText shown={success} />
        </DocSection>
      ) : null}
      {nextVideo ? (
        <DocSection title={L("次に撮る動画")} tone="text-slate-300">
          <ShownText shown={nextVideo} />
        </DocSection>
      ) : null}
      {hitokoto ? (
        <DocSection title={L("コーチなら明日から何をするか")} tone="text-violet-300">
          <ShownText shown={hitokoto} />
        </DocSection>
      ) : null}
      {/* 追加項目（本体 #1086）。固定項目の後にタイトル付きで出す。 */}
      {offerItems.map((item, i) => (
        <DocSection key={`${i}-${reviewPlainText(item.title.text)}`} title={reviewPlainText(item.title.text)} tone="text-sky-300">
          <ShownText shown={item.body} />
          {item.title.original !== null ? <p lang={item.title.originalLang} className={originalTextClass}>{L("原文")}: {reviewPlainText(item.title.original)}</p> : null}
        </DocSection>
      ))}
      {/* 注釈写真（本体 #2052）。コーチが動画のコマに描き込んだ写真。手書きの文字は翻訳しない。 */}
      <AnnotationPhotoList photos={(response.annotation_photos ?? []).filter((photo) => photo.group_position === null)} />
      </>)}
      {/* 見本動画（本体 #1177）は本体 #2052 で新しい回答には付かない。既存の回答だけ表示に残す。 */}
      {response.demo_video_url ? (
        <DocSection title={L("見本動画")} tone="text-slate-300">
          {/* 見どころ（本体 #1177）。見てから再生できるよう動画の上に出す。無い返答（000207 より前）では文だけ出さない。 */}
          {demoNote ? <div data-testid="demo-video-note"><ShownText shown={demoNote} /></div> : null}
          <CoachingVideo src={response.demo_video_url} controls playsInline preload="metadata" className="mx-auto w-full max-w-[260px] max-h-[300px] rounded-lg bg-black" />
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

// ShownText は主表示（訳または原文）と、併記する原文（言語属性つき）を出す。
function ShownText({ shown }: { shown: DisplayedText }) {
  return (
    <>
      <p className="whitespace-pre-wrap text-slate-100">{reviewPlainText(shown.text)}</p>
      {shown.original !== null ? <p lang={shown.originalLang} className={originalTextClass}>{L("原文")}: {reviewPlainText(shown.original)}</p> : null}
    </>
  );
}

function ClarifySection({ response, viewer }: { response: Extract<ReviewResponse, { hidden: false }>; viewer: "requester" | "coach" }) {
  const reason = response.clarify_reason ? clarifyReasonLabels[response.clarify_reason] : null;
  const question = athleteText(response.clarify_body ?? "", response.clarify_body_en, response.clarify_body_ja, { mine: viewer === "requester", state: response.clarify_body_en_translation_state, altState: response.clarify_body_ja_translation_state });
  const answer = coachText(response.clarification ?? "", response.clarification_ja, response.clarification_en, { mine: viewer === "coach", state: response.clarification_ja_translation_state, altState: response.clarification_en_translation_state });
  return (
    <DocSection title={reason ? L("確認質問（{v0}）", { v0: reason }) : L("確認質問")} tone="text-slate-300">
      <TranslationNotices states={[question.state, answer.state]} />
      {response.clarify_body ? <ShownText shown={question} /> : null}
      {response.clarification ? (
        <>
          <h4 className="pt-1 text-xs font-semibold text-slate-300">{reason ? L("補足（「{v0}」への答え）", { v0: reason }) : L("コーチの補足")}</h4>
          <ShownText shown={answer} />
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
