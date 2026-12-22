// 海外コーチへの選手データ提供の特定同意（本体 #1557）。
// 文面の正本は components/foreign-coach-consent.tsx。版とチェック文言は API
// （foreign_provision.go の foreignCoachConsentVersion / foreignCoachConsentLabel）と
// 一致させる。文面を変えたら版を上げ、API 側の定数も合わせる。
export const foreignCoachConsentVersion = "foreign-coach-2026-12e";
export const foreignCoachConsentLabel = "上記を確認し、このコーチへのデータ提供に同意します";

// 特定同意の対象は日本国外のコーチ全員（英国も運用統一で同じ同意と記録を残す）。
export function isForeignCoach(countryCode: string | null | undefined): boolean {
  return !!countryCode && countryCode !== "JP";
}

// 申込者ごとに特定同意を求めるか。米国居住の方が米国のコーチに申し込むときは求めない
// （2026-12-22 運営者決定）。API の foreignConsentRequired と同じ判定にする。
export function foreignConsentRequired(residenceCountry: string | null | undefined, coachCountry: string | null | undefined): boolean {
  if (!isForeignCoach(coachCountry)) return false;
  return !(residenceCountry === "US" && coachCountry === "US");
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
