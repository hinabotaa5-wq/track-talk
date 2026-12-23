// 海外コーチへの選手データ提供の特定同意（本体 #1557）。
// 文面の正本は components/foreign-coach-consent.tsx。版とチェック文言は API
// （foreign_provision.go の foreignCoachConsentVersion / foreignCoachConsentLabel）と
// 一致させる。文面を変えたら版を上げ、API 側の定数も合わせる。
export const foreignCoachConsentVersion = "foreign-coach-2026-12f";
export const foreignCoachConsentLabel = "上記を確認し、このコーチへのデータ提供に同意します";

// 特定同意の対象は日本国外のコーチ全員（英国も運用統一で同じ同意と記録を残す）。
export function isForeignCoach(countryCode: string | null | undefined): boolean {
  return !!countryCode && countryCode !== "JP";
}

// 申込者ごとに特定同意を求めるか。日本国外のコーチなら、申込者の居住国を問わず求める
// （米国居住×米国コーチも求める。#2316 X-01 で 2026-12-22 の例外を戻した）。
// 居住国は呼び出し側の互換のため受け取るが、判定には使わない（文面の出し分けは
// components/foreign-coach-consent.tsx が居住国で行う）。API は isForeignCoach で判定する。
export function foreignConsentRequired(_residenceCountry: string | null | undefined, coachCountry: string | null | undefined): boolean {
  return isForeignCoach(coachCountry);
}

export type ForeignCoachConsentBody = {
  foreign_coach_consent?: boolean;
  foreign_coach_consent_version?: string;
};

// 申込リクエストに足す本文。海外コーチのときだけ同意を送る（国内・未選択では送らない）。
export function foreignCoachConsentBody(required: boolean, checked: boolean): ForeignCoachConsentBody {
  if (!required) return {};
  return { foreign_coach_consent: checked, foreign_coach_consent_version: foreignCoachConsentVersion };
}
