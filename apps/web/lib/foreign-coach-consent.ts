// 海外コーチへの選手データ提供の特定同意（本体 #1557）。
// 文面の正本は components/foreign-coach-consent.tsx。版とチェック文言は API
// （foreign_provision.go の foreignCoachConsentVersion / foreignCoachConsentLabel）と
// 一致させる。文面を変えたら版を上げ、API 側の定数も合わせる。
export const foreignCoachConsentVersion = "foreign-coach-2026-12b";
export const foreignCoachConsentLabel = "上記の内容を確認し、このコーチへ私のデータを渡すことに同意します";

// 特定同意の対象は日本国外のコーチ全員（英国も運用統一で同じ同意と記録を残す）。
export function isForeignCoach(countryCode: string | null | undefined): boolean {
  return !!countryCode && countryCode !== "JP";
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
