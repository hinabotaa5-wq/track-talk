"use client";
import { L } from "@/lib/i18n";

import { foreignCoachConsentLabel, foreignConsentRequired } from "@/lib/foreign-coach-consent";
import { japanesePrivacyArticle7Href } from "@/lib/legal-links";
import Link from "next/link";

// 海外コーチへの選手データ提供の特定同意（本体 #1557）。指名コーチが海外コーチのときだけ
// 申込画面に出し、チェックなしでは申し込めない。文面が正本で、版は
// lib/foreign-coach-consent.ts（API の foreignCoachConsentVersion と一致させる）。
// 渡す項目は申込みの種類（kind）ごとの実表示に合わせる。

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
      return L("動画・種目・質問文・PBなど");
    case "premium":
      return L("動画・種目・質問文・PBなど");
    case "contract":
      return L("種目・目標・メッセージ・動画など");
    case "consultation":
      return L("質問文・動画など");
  }
}

export function ForeignCoachConsent({ coachName, countryCode, residenceCountry, kind, checked, onChange, disabled }: {
  coachName: string;
  countryCode: string | null | undefined;
  // 申込者の申告居住国。米国居住の方には、運営者が日本の事業者であることが分かる文面にする（#2316 X-01）。
  residenceCountry?: string | null;
  kind: ForeignCoachConsentKind;
  checked: boolean;
  onChange: (checked: boolean) => void;
  disabled?: boolean;
}) {
  if (!foreignConsentRequired(residenceCountry, countryCode)) return null;
  const country = countryName(countryCode as string);
  // 米国居住の方から見ると米国のコーチは「海外」ではないので、日本の運営者から日本国外のコーチへ渡す、と書く。
  const usResident = residenceCountry === "US";
  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/10 p-3 text-sm" data-testid="foreign-coach-consent">
      <p className="font-semibold text-slate-100">{usResident ? L("日本国外のコーチへのデータの提供について") : L("海外のコーチへのデータの提供について")}</p>
      <p className="leading-6 text-slate-200">
        {usResident
          ? L("TrackTalkは日本の運営者が運営しています。{name}さんは{country}に住んでいます。申込み内容（{items}）を、日本の運営者から日本国外に住むこのコーチへ渡します。", { name: coachName, country, items: itemsText(kind) })
          : L("{name}さんは{country}に住んでいます。申込み内容（{items}）をこのコーチへ渡します。", { name: coachName, country, items: itemsText(kind) })}
        {countryCode === "GB" ? L("英国は日本の個人情報保護法と同等水準の保護がある国として定められています。") : null}
      </p>
      {countryCode === "US" ? (
        <p className="leading-6 text-slate-200">
          {L("米国の制度は")}
          <a href={usSystemReportUrl} target="_blank" rel="noreferrer" className="text-blue-300 underline">
            {L("個人情報保護委員会の調査")}
          </a>
          {L("と")}<Link href={japanesePrivacyArticle7Href} className="text-blue-300 underline">{L("プライバシーポリシー第7条")}</Link>{L("をご覧ください。")}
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
