"use client";
import { L } from "@/lib/i18n";

import { foreignCoachConsentLabel, isForeignCoach } from "@/lib/foreign-coach-consent";

// 海外コーチへの選手データ提供の特定同意（本体 #1557）。指名コーチが海外コーチのときだけ
// 申込画面に出し、チェックなしでは申し込めない。文面が正本で、版は
// lib/foreign-coach-consent.ts（API の foreignCoachConsentVersion と一致させる）。
// 渡す項目は申込みの種類（kind）ごとの実表示に合わせる。ニックネームはパーソナル指導
// （contract）でのみ渡る。

export type ForeignCoachConsentKind = "standard" | "premium" | "contract" | "consultation";

const usSystemReportUrl = "https://www.ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america/";

function countryName(countryCode: string): string {
  if (countryCode === "US") return L("米国");
  if (countryCode === "GB") return L("英国");
  return countryCode;
}

function itemsText(kind: ForeignCoachConsentKind): string {
  switch (kind) {
    case "standard":
      return L("動画、種目、相談内容・見てほしい点、PB、目標タイム、風速、体のコンディション（ケガ・体調に関する情報を含む場合があります）、意識していること、動画の中でどの選手か");
    case "premium":
      return L("動画、種目、PB、目標タイム、グループのテーマと意識・目的、レースタイム、風速、体のコンディション（ケガ・体調に関する情報を含む場合があります）、練習の目的、動画の中でどの選手か");
    case "contract":
      return L("ニックネーム、種目、目標、いまの記録、申込みのメッセージ、18歳未満かどうか、やりとりの文章と動画、大会名・日程・会場などの申込み項目");
    case "consultation":
      return L("質問の文章、動画、回答への確認の文章");
  }
}

export function ForeignCoachConsent({ coachName, countryCode, kind, checked, onChange, disabled }: {
  coachName: string;
  countryCode: string | null | undefined;
  kind: ForeignCoachConsentKind;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  if (!isForeignCoach(countryCode)) return null;
  const country = countryName(countryCode as string);
  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm" data-testid="foreign-coach-consent">
      <p className="font-semibold text-slate-100">{L("海外のコーチへのデータの提供について")}</p>
      <p className="leading-6 text-slate-200">
        {L("担当コーチの{name}さんは{country}に住んでいます。申し込むと、次のデータをこのコーチへ渡します：{items}。", { name: coachName, country, items: itemsText(kind) })}
      </p>
      <p className="leading-6 text-slate-200">
        {L("やりとりの翻訳のため、文章は米国の Anthropic（Claude API）を経由します。提供の記録（同意の内容、提供先のコーチと所在国、渡した項目、提供した日）は、最後の提供から3年間保存し、退会したあともその期間は保持します。")}
      </p>
      {countryCode === "US" ? (
        <p className="leading-6 text-slate-200">
          {L("米国の個人情報の制度については、")}
          <a href={usSystemReportUrl} target="_blank" rel="noreferrer" className="text-blue-300 underline">
            {L("個人情報保護委員会「外国における個人情報の保護に関する制度等の調査（米国）」")}
          </a>
          {L("と、プライバシーポリシー第7条をご覧ください。")}
        </p>
      ) : null}
      {countryCode === "GB" ? (
        <p className="leading-6 text-slate-200">
          {L("英国は、日本の個人情報保護法と同等水準の保護がある国として定められています。")}
        </p>
      ) : null}
      <label className="flex items-start gap-2 font-semibold text-slate-100">
        <input
          type="checkbox"
          className="mt-1 size-4 shrink-0"
          checked={checked}
          disabled={disabled}
          onChange={(e) => onChange(e.target.checked)}
        />
        <span>{L(foreignCoachConsentLabel)}</span>
      </label>
    </div>
  );
}
