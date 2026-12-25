"use client";

import { L, currentLocale } from "@/lib/i18n";
import Link from "next/link";
import { supportEmail } from "@/lib/operator";
import { privacyHref, termsHref } from "@/lib/legal-links";


export function ContactView() {
  return <div className="mx-auto max-w-2xl space-y-6 [overflow-wrap:anywhere]">
    <h1 className="text-2xl font-bold">{L("運営者・お問い合わせ")}</h1>
    <dl className="space-y-4 text-sm">
      <div><dt className="font-semibold">{L("サービス名")}</dt><dd className="mt-1 text-slate-300">TrackTalk</dd></div>
      <div><dt className="font-semibold">{L("運営者")}</dt><dd className="mt-1 text-slate-300">{L("TrackTalk運営者")}</dd></div>
      <div><dt className="font-semibold">{L("メールアドレス")}</dt><dd className="mt-1"><a href={`mailto:${supportEmail}`} className="text-blue-300 underline">{supportEmail}</a></dd><dd className="mt-1 text-slate-300">{L("通常は数日以内に返信します")}</dd></div>
    </dl>
    <section id="child-safety" className="scroll-mt-20 space-y-2 rounded-xl border border-amber-300/40 p-4 text-sm leading-6 text-slate-200">
      <h2 className="text-base font-semibold text-white">{L("未成年の安全に関する通報・相談")}</h2>
      <p className="font-semibold text-amber-100">{L("緊急時は、まず警察（110番）・児童相談所（189）に連絡してください。")}</p>
      <p>{L("コーチからサービス外（SNSのDMなど）で直接連絡が来たり、連絡先を聞かれたりしたら、応じずに運営へお知らせください。")}</p>
      <p>{L("選手本人や保護者を含め、アカウントがなくてもメールで通報できます。件名を「児童安全」としてください。")} <a className="text-blue-300 underline" href={`mailto:${supportEmail}?subject=${encodeURIComponent(L("児童安全"))}`}>{supportEmail}</a></p>
      <p>{L("コーチ名、依頼の時期と依頼ID（分かる場合）、何がいつ起きたか、サービス外での連絡の有無をお書きください。")}</p>
      <p>{L("未成年が関わる性的な画像は保存・転送しないでください。それ以外のスクリーンショットなどの証拠は削除せず保管してください。")}</p>
      <p>{L("運営が内容を確認し、必要に応じて関係機関と連携する場合があります。")}</p>
    </section>
    <p className="text-sm leading-7 text-slate-300">{L("ログインできない場合や、退会後のお問い合わせもメールで受け付けます。支払い・返金については、分かる範囲で購入日時や購入番号をお知らせください。パスワード、カード番号、保護者の同意ページのリンクは送らないでください。")}</p>
    <p className="text-sm leading-7 text-slate-300">{L("ログインしている場合は、マイページの")}<Link href="/me/contact" className="text-blue-300 underline">{L("お問い合わせ")}</Link>{L("も利用できます。")}</p>
    <section className="space-y-2">
      <h2 className="text-base font-semibold">{L("アカウントを乗っ取られたかもしれないとき")}</h2>
      <p className="text-sm leading-7 text-slate-300">{L("覚えのないログインや投稿、メールアドレスやパスワードの変更に気づいたときは、件名を「アカウント乗っ取りの申告」として、上のメールアドレスへお知らせください。できるだけ、ご登録のメールアドレスから送ってください。気づいた日時と、最後に普段どおり使えた日時を書いていただけると調査が早くなります。")}</p>
      <p className="text-sm leading-7 text-slate-300">{L("運営からパスワードや認証コードをお尋ねすることはありません。メールにも書かないでください。ご本人確認は、ご登録のメールアドレスでのやり取りで行います。")}</p>
    </section>
    <section className="space-y-2">
      <h2 className="text-base font-semibold">{L("脆弱性の報告")}</h2>
      <p className="text-sm leading-7 text-slate-300">{L("TrackTalkのセキュリティ上の問題を見つけたときは、件名を「脆弱性報告」として、上のメールアドレスへお知らせください。日本語・英語のどちらでも受け付けます。見つけた日時、対象の画面や機能、再現の手順を書いていただけると確認が早くなります。")}</p>
      <p className="text-sm leading-7 text-slate-300">{L("報告への報奨金はお支払いしていません。他の利用者の個人情報や、パスワード・認証コードなどの認証情報は送らないでください。確認のため、ご登録のメールアドレスから送っていただけると助かります。")}</p>
    </section>
    <section className="space-y-2 text-sm leading-7 text-slate-300">
      <h2 className="text-base font-semibold text-slate-100">{L("権利侵害・削除・発信者情報開示に関する申出")}</h2>
      <p>{L("TrackTalk上の表示（コーチのプロフィールや実績など）やサービス内のやり取りが、名誉・プライバシー・著作権・肖像権などを侵害しているとお考えの場合は、上のメールアドレスで削除・非表示・発信者情報開示の申出を受け付けます。アカウントがなくても申出できます。")}</p>
      <p>{L("件名を「権利侵害申出」とし、本文に次の項目をお書きください。")}</p>
      <ul className="list-disc pl-5">
        <li>{L("お名前と返信可能なメールアドレス")}</li>
        <li>{L("対象を特定できる情報（URL、コーチ名、画面名、日時、本文の引用など）")}</li>
        <li>{L("侵害されたと考える権利の種類")}</li>
        <li>{L("侵害と考える理由と事実関係")}</li>
        <li>{L("希望する措置（削除・非表示・発信者情報開示）")}</li>
      </ul>
      <p>{L("発信者情報の開示を求める場合は、開示を求める情報の範囲と、開示を求める正当な理由（損害賠償請求や差止めなどの目的）もお書きください。本人確認資料の提出をお願いする場合があります。")}</p>
      <p>{L("パスワード・認証コード・カード番号は送らないでください。")}</p>
      <p>{L("個人情報の晒し、未成年者の安全に関わる問題、脅迫などで緊急の場合は、件名に「緊急」と併記してください。生命・身体に危険がある場合は、まず警察（110番）などに連絡してください。")}</p>
    </section>
    <section id="coach" className="scroll-mt-20 space-y-2 text-sm leading-7 text-slate-300">
      <h2 className="text-base font-semibold text-slate-100">{L("コーチの方へ（書面交付の請求・業務委託の相談）")}</h2>
      <p>{L("取引条件の書面交付の請求や業務委託に関する相談・申出は、次のメールアドレスで受け付けます。")} <a className="text-blue-300 underline" href={`mailto:${supportEmail}`}>{supportEmail}</a></p>
      <p>{L("ログインしている場合は、マイページの")}<Link href="/me/contact" className="text-blue-300 underline">{L("お問い合わせ")}</Link>{L("も利用できます。")}</p>
      <p>{L("書面を請求する際は、登録メールアドレスと、依頼IDなど対象の依頼が分かる情報をお知らせください。")}</p>
      <p>{L("退会後も請求できます。退会後は、登録メールアドレスでのやり取りでご本人と確認できた場合に限り交付します。取引条件を第三者に渡すことはありません。")}</p>
    </section>
    <nav className="flex flex-wrap gap-x-4 gap-y-2 text-sm text-blue-300 underline [&>a]:inline-flex [&>a]:min-h-6 [&>a]:items-center">
      <Link href="/guide">{L("利用ガイド")}</Link>
      <Link href={currentLocale() === "en" ? "/en/coaching#coaching-faq" : "/coaching#coaching-faq"}>{L("よくある質問")}</Link>
      <Link href={termsHref()}>{L("利用規約")}</Link>
      <Link href={privacyHref()}>{L("プライバシーポリシー")}</Link>
      {currentLocale() === "ja" ? <Link href="/legal/commerce">{L("特定商取引法に基づく表記")}</Link> : null}
      <Link href="/legal/oss">{L("OSSライセンス表記")}</Link>
    </nav>
  </div>;
}
