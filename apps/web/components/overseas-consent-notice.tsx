"use client";

import Link from "next/link";
import { L } from "@/lib/i18n";
import { japanesePrivacyArticle7Href } from "@/lib/legal-links";

// 海外の事業者に個人情報を預けることへの同意(個人情報保護法28条)の前に示す説明。
// 登録画面と同意画面からリンクするプライバシーポリシー第7条に掲載。中身を変えたら API の overseasConsentVersion も上げる。
const usSystemReportUrl = "https://www.ppc.go.jp/enforcement/infoprovision/laws/offshore_report_america/";

export function OverseasConsentNotice({ fromRegister = false }: { fromRegister?: boolean }) {
  // 新規登録から開いたプライバシーポリシーでは下のメニューを出さない（#2551 修正6）。
  const privacyHref = fromRegister ? "/privacy?document=ja&from=register#article-7" : japanesePrivacyArticle7Href;
  return (
    <div className="space-y-2 text-sm leading-7 text-slate-300">
      <p>
        <span className="font-semibold text-slate-100">{L("預ける国:")} </span>
        {L("米国。ログインとデータベース（Supabase）、画像と動画（Cloudinary）、画面の配信（Netlify）、API（Google Cloud）、計測（Umami、PostHog）、自動操作の確認（Cloudflare）、通知の配信、支払い（Stripe）、感覚メモのまとめと言語の異なるコーチとのやりとりの翻訳（Anthropic）の事業者が米国の会社です。配信網（CDN）を使う事業者は、利用者に近い国のサーバーからも配信するため、処理する国を特定できません。")}
      </p>
      <p>
        <span className="font-semibold text-slate-100">{L("米国の個人情報の制度:")} </span>
        {L("日本の個人情報保護法にあたる、国全体で共通の法律はありません。金融（グラム・リーチ・ブライリー法）、医療（HIPAA）、電子通信（電子通信プライバシー法）など分野ごとの連邦の法律と、カリフォルニア州の消費者プライバシー法（CCPA）など州ごとの法律で守っています。個人情報保護委員会の調査では、OECD プライバシーガイドラインの8原則のうち、連邦の法律に規定が見当たらない原則があるとされています。米国は、APEC の越境プライバシールール（CBPR）に参加しています。")}
      </p>
      <p className="font-semibold text-slate-100">{L("契約と動画の保存")}</p>
      <p>{L("動画の保存先は米国の Cloudinary（Free プラン）です。運営者は Cloudinary と個人情報の取り扱いに関するデータ処理契約（DPA）を結んでいません。目的外利用の禁止、漏えい時の通知、Cloudinary の再委託先（サブプロセッサ）の変更に対する異議申立てについて、契約上の約束や手続はありません。Cloudinary は、自社の利用規約に基づき、サービスの提供・開発・サポートなどのためにデータを利用できます。")}</p>
      <p>{L("動画は米国に保存され、配信網（CDN）を通じて各国へ配信されます。アクセスログなどの保存期間は Cloudinary が定めます。削除操作の後、Cloudinary の災害復旧用コピーと運営者のバックアップが消えるまで、削除操作から最大で60日程度かかることがあります。")}</p>
      <p>{L("運営者は、動画の表示範囲を制限し、削除を実施するなどの管理を行います。非公開動画の再生に使う署名付きリンクに有効期限はありません。リンクを入手した人が再生できる場合があるため、運営者はアプリ内で動画やリンクを表示する相手を制限します。")}</p>
      <p>{L("動画のウイルス検査用の Cloudinary アドオン（Perception Point、米国）は、現在 TrackTalk に接続しておらず、動画を送信していません。今後利用する場合は、送信先と取り扱いの説明を更新し、新しい内容への同意を得た後に送信を開始します。")}</p>
      <p>{L("その他の事業者による取り扱いは、")}<Link href={privacyHref} className="text-blue-300 underline">{L("プライバシーポリシー第7条")}</Link>{L("の各事業者の説明をご覧ください。")}</p>
      <p>
        {L("くわしくは、")}{" "}
        <a href={usSystemReportUrl} target="_blank" rel="noreferrer" className="text-blue-300 underline">
          {L("個人情報保護委員会「外国における個人情報の保護に関する制度等の調査（米国）」")}
        </a>{" "}
        {L("と、")}<Link href={privacyHref} className="text-blue-300 underline">{L("プライバシーポリシー第7条")}</Link>{L("をご覧ください。")}
      </p>
    </div>
  );
}
