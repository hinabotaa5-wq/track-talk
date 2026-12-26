import { currentLocale, L } from "@/lib/i18n";
import Link from "next/link";

// 登録と、ログインから初めて利用する場合の同意を同じ文言にそろえる。
// 米国居住者（variant="us"）は日本語文書への同意を取らない。US 規約・
// プライバシー・消費者健康データは UsLegalConsentCheckboxes で別に同意を取り、
// ここでは国外提供（個人情報保護法28条）の同意だけを示す。日本居住者も国外提供は別のチェック
// （OverseasProvisionConsentText）にする（#2316 1H-04）。ガイドラインは
// 全文英訳があるが US 同意対象に含めない法務判断（document-consent.ts 参照）。
// 日本語文書へのリンクは ?document=ja で明示し、英語表示の日本居住者でも
// 同意対象の日本語文書そのものを読める形にする。
export function ServiceConsentText({ variant = "jp", fromRegister = false }: { variant?: "jp" | "us"; fromRegister?: boolean }) {
  // 新規登録から開いた規約系ページでは下のメニューを出さない（#2551 修正6）。
  const from = fromRegister ? "&from=register" : "";
  const fromOnly = fromRegister ? "?from=register" : "";
  if (variant === "us") {
    return <OverseasProvisionConsentText />;
  }
  return (
    <span>
      {currentLocale() === "en" ? "I agree to the " : null}
      <Link href={`/terms?document=ja${from}`} className="text-blue-400 underline">{L("利用規約")}</Link>{L("・")}<Link href={`/guidelines${fromOnly}`} className="text-blue-400 underline">{L("コミュニティガイドライン")}</Link>{L("・")}<Link href={`/privacy?document=ja${from}`} className="text-blue-400 underline">{L("プライバシーポリシー")}</Link>{L("に同意する。")}</span>
  );
}

// 国外への個人情報の提供（個人情報保護法28条）の同意は、規約などへの同意とは別のチェックで取る（#2316 1H-04）。
// 記録も従来から別（overseas_consent と document_consents）なので、既存の同意記録はそのまま有効。
export function OverseasProvisionConsentText() {
  return <span>{L("国外への個人情報の提供に同意する")}</span>;
}
