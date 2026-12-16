import { currentLocale, L } from "@/lib/i18n";
import Link from "next/link";

// 登録と、ログインから初めて利用する場合の同意を同じ文言にそろえる。
// 米国居住者（variant="us"）は日本語文書への同意を取らない。US 規約・
// プライバシー・消費者健康データは UsLegalConsentCheckboxes で別に同意を取り、
// ここでは国外提供（個人情報保護法28条）の同意だけを示す。ガイドラインは
// 英語版が無いため US 同意対象に含めない（仮置き）。
export function ServiceConsentText({ variant = "jp" }: { variant?: "jp" | "us" }) {
  if (variant === "us") {
    return <span>{L("国外への個人情報の提供に同意する")}</span>;
  }
  return (
    <span>
      {currentLocale() === "en" ? "I agree to the " : null}
      <Link href="/terms" className="text-blue-400 underline">{L("利用規約")}</Link>{L("・")}<Link href="/guidelines" className="text-blue-400 underline">{L("コミュニティガイドライン")}</Link>{L("・")}<Link href="/privacy" className="text-blue-400 underline">{L("プライバシーポリシー")}</Link>{L("と国外への個人情報の提供に同意する")}</span>
  );
}
