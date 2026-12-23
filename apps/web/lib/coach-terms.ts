import { usLegalVersions } from "./us-legal";

// 海外コーチ向け Terms of Engagement の版。文面（app/legal/coach-terms）を
// 変えたら上げ、API（work_order.go の coachTermsVersion）も合わせる。
// 招待コード登録時の同意記録と work order の版表示に使う。
export const coachTermsVersion = "2026-12-23b";

// 招待コード登録で送るコーチ条件への同意。海外コーチについては API が
// coach_terms と us_coach_addendum の同意を同意ログに記録する。
export function coachTermsConsentBody(language: "ja" | "en") {
  return {
    coach_terms_consent: true,
    coach_terms_version: coachTermsVersion,
    coach_addendum_version: usLegalVersions.coachAddendum,
    coach_terms_language: language,
  };
}
