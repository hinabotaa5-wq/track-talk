// 理由コードはサーバの判定結果。画面では日本語で出す（本体 #1812）。
const reasonLabels: Record<string, string> = {
  coach_matrix_missing: "判定表が未登録",
  wise_identity_unverified: "Wiseの本人確認が未完了",
  work_location_unconfirmed: "勤務地が未確認",
  california_work_not_allowed: "カリフォルニア勤務は販売不可",
  reassessment_pending: "再判定待ち",
  tax_status_unconfirmed: "税務身分が未確認",
  final_consent_incomplete: "最終同意が未完了",
  ny_aggregate_unverifiable: "NYの実支払いを換算できません",
  ny_written_contract_required: "NY書面契約が必要",
  withholding_setup_incomplete: "源泉徴収体制が未構築",
};
export function reasonLabel(code: string) {
  if (reasonLabels[code]) return reasonLabels[code];
  const m = code.match(/^(.+)_(fail|pending)$/);
  if (m) return `${m[1].toUpperCase()}判定が${m[2] === "fail" ? "不合格" : "未了"}`;
  return code;
}
