import { reviewPlainText } from "@/lib/review-plain-text";
import { CoachingVideo } from "@/components/coaching-video";
import { L, videoCountLabel } from "@/lib/i18n";
import { athleteText, coachText, originalTextClass, type DisplayedText } from "@/lib/coaching-display";
import { TranslationNotices } from "@/components/translation-notice";
import { AnnotationPhotoList } from "@/components/annotation-photos";
import type { ReviewAnnotationPhoto } from "@/lib/types";
import type { PremiumFormat, PremiumSection, PremiumVideoGroup } from "@/lib/types";

// プレミアム（本体 #1053、#2285 で動画単位）の表示部品。選手・コーチの両方の画面で使う。
// 新規は動画ごとに、既存の旧依頼はグループごとに表示する。選手の記入はコーチ画面で英訳を主に、
// コーチの記入は選手画面で和訳を主に出す（本体 #1567）。

// 一覧・詳細で、その依頼がプレミアムだと分かる印。
// スタンダードにも同じ形の印を出し、一覧では両プランが同じ形で並ぶ（本体 #2094）。
export function StandardBadge() {
  return (
    <span data-testid="standard-badge" className="inline-flex shrink-0 items-center rounded-full border border-white/30 bg-white/10 px-2 py-0.5 text-[11px] font-bold text-slate-200">
      {L("スタンダード")}
    </span>
  );
}

export function PremiumBadge() {
  return (
    <span data-testid="premium-badge" className="inline-flex shrink-0 items-center rounded-full border border-blue-400/50 bg-blue-500/15 px-2 py-0.5 text-[11px] font-bold text-blue-300">
      {L("プレミアム")}
    </span>
  );
}

function Shown({ shown, className }: { shown: DisplayedText; className: string }) {
  return (
    <>
      <p className={className}>{reviewPlainText(shown.text)}</p>
      {shown.original !== null ? <p lang={shown.originalLang} className={originalTextClass}>{reviewPlainText(shown.original)}</p> : null}
    </>
  );
}

// 動画単位では動画ごとに、旧依頼ではグループごとに出す（本体 #2285）。
// 動画単位の見出しは「動画n」で本数は添えず、記入欄のラベルも動画用にする。旧依頼は従来表示のまま。
// viewer は見る人の役割。選手本人の文は原文だけ、コーチ画面では英訳があれば英訳を主に・原文を併記する。
export function PremiumVideoGroups({ groups, purgedNote, viewer = "requester", format }: { groups: PremiumVideoGroup[]; purgedNote?: string | null; viewer?: "requester" | "coach"; format?: PremiumFormat }) {
  const videoFormat = format === "video";
  const mine = viewer === "requester";
  return (
    <div data-testid="premium-video-groups" className="space-y-4">
      {groups.map((group) => {
        const title = videoFormat
          ? { text: L("動画{n}", { n: group.position }), original: null, originalLang: undefined, state: "not_applicable" as const }
          : athleteText(group.title, group.title_en, group.title_ja, { mine, state: group.title_en_translation_state, altState: group.title_ja_translation_state });
        const focus = group.focus_note ? athleteText(group.focus_note, group.focus_note_en, group.focus_note_ja, { mine, state: group.focus_note_en_translation_state, altState: group.focus_note_ja_translation_state }) : null;
        const videoShown = group.videos.map((video) => ({
          subject: video.subject_description ? athleteText(video.subject_description, video.subject_description_en, video.subject_description_ja, { mine, state: video.subject_description_en_translation_state, altState: video.subject_description_ja_translation_state }) : null,
          condition: video.body_condition ? athleteText(video.body_condition, video.body_condition_en, video.body_condition_ja, { mine, state: video.body_condition_en_translation_state, altState: video.body_condition_ja_translation_state }) : null,
        }));
        const states = [title.state, ...(focus ? [focus.state] : []),
          ...videoShown.flatMap((v) => [v.subject?.state, v.condition?.state].filter((s) => s !== undefined))];
        return (
        <section key={group.position} data-testid={`premium-group-${group.position}`} aria-label={group.title} className="space-y-2">
          <h3 className="break-words text-sm font-bold text-blue-300">
            {reviewPlainText(title.text)}
            {videoFormat ? null : <span className="ml-1 text-xs font-normal text-slate-300">{videoCountLabel(group.videos.length)}</span>}
          </h3>
          {title.original !== null ? <p lang={title.originalLang} className={originalTextClass}>{reviewPlainText(title.original)}</p> : null}
          <TranslationNotices states={states} />
          {focus ? (
            <div className="space-y-0.5">
              <p className="text-xs font-semibold text-slate-300">{videoFormat ? L("この動画について見てほしいこと") : L("意識していること・目的・見てほしいこと")}</p>
              <Shown shown={focus} className="whitespace-pre-wrap break-words text-sm" />
            </div>
          ) : null}
          <ul className="space-y-3">
            {group.videos.map((video, i) => {
              const shown = videoShown[i];
              const rows: { label: string; shown?: DisplayedText; value?: string }[] = [
                ...(shown.subject ? [{ label: L("動画の中でどの選手か"), shown: shown.subject }] : []),
                ...(video.race_time ? [{ label: L("この時のタイム"), value: video.race_time }] : []),
                ...(video.wind_speed ? [{ label: L("風速"), value: video.wind_speed }] : []),
                ...(shown.condition ? [{ label: L("その時の体のコンディション"), shown: shown.condition }] : []),
              ];
              return (
                <li key={video.position} className="space-y-2 rounded-xl border border-white/15 bg-white/5 p-3">
                  {videoFormat ? null : <p className="break-words text-xs font-semibold text-slate-300">{L("{slot}の動画{n}", { slot: title.text, n: i + 1 })}</p>}
                  {video.video_url ? (
                    <CoachingVideo
                      src={video.video_url}
                      poster={video.thumbnail_url || undefined}
                      controls
                      playsInline
                      preload="metadata"
                      className={viewer === "coach" ? "mx-auto w-full max-w-[180px] max-h-[220px] rounded-xl bg-black object-contain" : "mx-auto w-full max-w-[260px] max-h-[300px] rounded-xl bg-black"}
                    />
                  ) : purgedNote ? (
                    <p className="text-xs text-slate-300">{purgedNote}</p>
                  ) : null}
                  {rows.length > 0 ? (
                    <dl className="space-y-1">
                      {rows.map((row) => (
                        <div key={row.label} className="space-y-0.5">
                          <dt className="text-xs font-semibold text-slate-300">{row.label}</dt>
                          <dd className="whitespace-pre-wrap break-words text-sm">
                            {reviewPlainText(row.shown ? row.shown.text : row.value)}
                            {row.shown?.original != null ? <span lang={row.shown.originalLang} className={`block ${originalTextClass}`}>{reviewPlainText(row.shown.original)}</span> : null}
                          </dd>
                        </div>
                      ))}
                    </dl>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </section>
        );
      })}
    </div>
  );
}

// 回答表示（選手側・コーチ本人の確認）で、各回答の直前に付ける質問文と動画（本体 #1882・#1893）。
// 何の動画への回答か分かるよう、記入欄と動画を同じ入れ物に束ねる。
// focus_note が無い旧データ、削除済み動画、既存6本・6グループでもそのまま出せる。
function PremiumAnswerGroupContext({ group, purgedNote, viewer, format }: { group: PremiumVideoGroup; purgedNote?: string | null; viewer: "requester" | "coach"; format?: PremiumFormat }) {
  const videoFormat = format === "video";
  const mine = viewer === "requester";
  const title = athleteText(group.title, group.title_en, group.title_ja, { mine, state: group.title_en_translation_state, altState: group.title_ja_translation_state });
  const focus = group.focus_note ? athleteText(group.focus_note, group.focus_note_en, group.focus_note_ja, { mine, state: group.focus_note_en_translation_state, altState: group.focus_note_ja_translation_state }) : null;
  const videoShown = group.videos.map((video) => ({
    subject: video.subject_description ? athleteText(video.subject_description, video.subject_description_en, video.subject_description_ja, { mine, state: video.subject_description_en_translation_state, altState: video.subject_description_ja_translation_state }) : null,
    condition: video.body_condition ? athleteText(video.body_condition, video.body_condition_en, video.body_condition_ja, { mine, state: video.body_condition_en_translation_state, altState: video.body_condition_ja_translation_state }) : null,
  }));
  const states = [...(focus ? [focus.state] : []),
    ...videoShown.flatMap((v) => [v.subject?.state, v.condition?.state].filter((state) => state !== undefined))];
  return (
    <div data-testid={`premium-answer-context-${group.position}`} className="space-y-2 rounded-xl border border-white/15 bg-white/5 p-3">
      <TranslationNotices states={states} />
      {focus ? (
        <div className="space-y-0.5">
          <p className="text-xs font-semibold text-slate-300">{videoFormat ? L("この動画について見てほしいこと") : L("意識していること・目的・見てほしいこと")}</p>
          <Shown shown={focus} className="whitespace-pre-wrap break-words text-sm" />
        </div>
      ) : null}
      <ul className="space-y-3">
        {group.videos.map((video, i) => {
          const shown = videoShown[i];
          const rows: { label: string; shown?: DisplayedText; value?: string }[] = [
            ...(shown.subject ? [{ label: L("動画の中でどの選手か"), shown: shown.subject }] : []),
            ...(video.race_time ? [{ label: L("この時のタイム"), value: video.race_time }] : []),
            ...(video.wind_speed ? [{ label: L("風速"), value: video.wind_speed }] : []),
            ...(shown.condition ? [{ label: L("その時の体のコンディション"), shown: shown.condition }] : []),
          ];
          return (
            <li key={video.position} className="space-y-2">
              {videoFormat ? null : <p className="break-words text-xs font-semibold text-slate-300">{L("{slot}の動画{n}", { slot: title.text, n: i + 1 })}</p>}
              {video.video_url ? (
                <CoachingVideo
                  src={video.video_url}
                  poster={video.thumbnail_url || undefined}
                  controls
                  playsInline
                  preload="metadata"
                  className="mx-auto w-full max-w-[260px] max-h-[300px] rounded-xl bg-black"
                />
              ) : purgedNote ? (
                <p className="text-xs text-slate-300">{purgedNote}</p>
              ) : null}
              {rows.length > 0 ? (
                <dl className="space-y-1">
                  {rows.map((row) => (
                    <div key={row.label} className="space-y-0.5">
                      <dt className="text-xs font-semibold text-slate-300">{row.label}</dt>
                      <dd className="whitespace-pre-wrap break-words text-sm">
                        {reviewPlainText(row.shown ? row.shown.text : row.value)}
                        {row.shown?.original != null ? <span lang={row.shown.originalLang} className={`block ${originalTextClass}`}>{reviewPlainText(row.shown.original)}</span> : null}
                      </dd>
                    </div>
                  ))}
                </dl>
              ) : null}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

// 返却の記入。動画単位では「動画n」、旧依頼ではテーマ名を見出しにして、API が返した分だけ出す。
// 見出しは選手の文（コーチ画面で英訳）、本文はコーチの文（選手画面で和訳）。動画単位の見出しは訳さない。
// groups を渡した表示（選手側・コーチ本人の確認）では、各回答の直前に同じ group_position の質問文と動画を付ける（本体 #1882・#1893）。
export function PremiumSummarySections({ sections, viewer = "requester", groups, purgedNote, annotationPhotos = [], format }: { sections: PremiumSection[]; viewer?: "requester" | "coach"; groups?: PremiumVideoGroup[]; purgedNote?: string | null; annotationPhotos?: ReviewAnnotationPhoto[]; format?: PremiumFormat }) {
  const videoFormat = format === "video";
  return (
    <>
      {sections.map((section) => {
        const title = videoFormat
          ? { text: L("動画{n}", { n: section.group_position }), original: null, originalLang: undefined }
          : athleteText(section.title, section.title_en, section.title_ja, { mine: viewer === "requester", state: section.title_en_translation_state, altState: section.title_ja_translation_state });
        const body = coachText(section.body, section.body_ja, section.body_en, { mine: viewer === "coach", state: section.body_ja_translation_state, altState: section.body_en_translation_state });
        const group = groups?.find((item) => item.position === section.group_position);
        return (
          <section key={section.group_position} data-testid={`premium-section-${section.group_position}`} className="space-y-2 text-sm break-words">
            <h3 className="text-xs font-semibold text-blue-300">{reviewPlainText(title.text)}</h3>
            {title.original !== null ? <p lang={title.originalLang} className={originalTextClass}>{reviewPlainText(title.original)}</p> : null}
            {group ? <PremiumAnswerGroupContext group={group} purgedNote={purgedNote} viewer={viewer} format={format} /> : null}
            <Shown shown={body} className="whitespace-pre-wrap text-slate-100" />
            {/* 注釈写真（本体 #2052）。動画単位では動画ごと、旧依頼ではグループごと。 */}
            <AnnotationPhotoList photos={annotationPhotos.filter((photo) => photo.group_position === section.group_position)} />
          </section>
        );
      })}
    </>
  );
}
