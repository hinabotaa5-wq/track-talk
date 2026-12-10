"use client";

import { L } from "@/lib/i18n";
import Link from "next/link";
import { Rule } from "@/components/legal-prose";
import { injuryEnabled, senseSummaryEnabled } from "@/lib/features";
import { CoachInviteLink } from "@/components/coach-invite-link";


export function GuideView() {
  return (
    <div className="mx-auto max-w-2xl space-y-7">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("TrackTalkの利用ガイド")}</h1>
        <p className="text-sm leading-relaxed text-slate-300">{L("陸上の話をしたいとき、大会を探すとき、練習の気づきを残したいときに。下の4つのタブから使えます。")}</p>
      </div>
      <Rule title={L("大会：日程と実況を探す")}>
        <p>{L("月や地域を選んで大会を探します。詳しい開催情報は主催者の案内を確認してください。")}</p>
      </Rule>
      <Rule title={L("メモ：自分の感覚と記録を残す")}>
        <p>{L("練習で感じたことは「感覚」に、競技会の結果は「記録」に残します。メモや記録の内容は本人だけが見られます。自己ベストを更新した人数は、個人がわからない形で集計し、5人以上の種目だけログインした利用者に表示します。感覚メモを書くとビンに玉がたまり、練習の積み重ねを振り返れます。感覚と記録の両タブで同じカレンダーを使い、感覚メモは青、記録は黄色の印で表示します。日付を押すと、その日の感覚と記録をまとめて確認できます。記録は同じ日・種目でも1本ずつ残せます。ラウンドは任意の自由記入で、記録会などは空欄のまま保存できます。グラフは種目ごとに切り替えられ、「全種目」では各種目のグラフを小さく並べて表示します。グラフの点を押すと、その記録の日付が出ます。")}</p>
        {senseSummaryEnabled ? <p>{L("感覚が6個たまると「6個の感覚をまとめる」でAIによるふりかえりを作れます。未要約の感覚を保存した順に6個ずつAnthropic（米国）のAI「Claude」へ送り、元の感覚もまとめと一緒に保存します。送った内容はAIの学習には使われません。詳しくはプライバシーポリシーを確認してください。")}</p> : null}
      </Rule>
      <Rule title={L("コーチ：スタンダードを申し込む・コーチに登録する")}>
        <p>{L("スタンダードは開始していて、コーチを選んで申し込めます。チケットの販売は終了しました。")}</p>
        <p>{L("コーチの登録は招待制です。運営から招待コードを受け取った方は、「コーチ専用画面」で招待コードを入力すると、運営が用意したプロフィールで登録できます。未ログインの場合はログイン（または新規登録）してから「コーチ専用画面」へ進んでください。")}</p>
        <CoachInviteLink />
      </Rule>
      {injuryEnabled ? (
        <Rule title={L("ケガ：経験や復帰までの経過を共有する")}>
          <p>{L("自分のケガに合うグループに入り、段階に合わせて気持ちや経過を共有できます。グループの中の投稿は参加者だけに表示され、フィードには出ません。公開される集計は個人がわからない形です。")}</p>
          <p>{L("投稿や集計は診断・治療の代わりにはなりません。症状や復帰の判断は医療の専門家に相談してください。")}</p>
        </Rule>
      ) : null}
      <Rule title={L("通知・マイページ・困ったとき")}>
        <p>{L("ヘッダーのベルから通知、人のアイコンからマイページを開けます。自分の投稿や保存した投稿、プロフィールや通知の設定はマイページにあります。最後に開いたメインタブは、同じブラウザで次回起動時に復元します。")}</p>
        <p>{L("不具合や要望はヘッダーの箱アイコンの「なんでも書いてね」へ。返信が必要な連絡はマイページの「お問い合わせ」から送ってください。不適切な投稿には通報を使えます。")}</p>
        <p>{L("アカウントを乗っ取られたかもしれないときは、")}<Link href="/contact" className="text-blue-300 underline">{L("運営者・お問い合わせ")}</Link>{L("のページの案内に沿ってメールでお知らせください。")}</p>
        <p><Link href="/guidelines" className="text-blue-300 underline">{L("コミュニティガイドライン")}</Link>{L("と")}<Link href="/terms" className="text-blue-300 underline">{L("利用規約")}</Link>{L("、")}<Link href="/privacy" className="text-blue-300 underline">{L("プライバシーポリシー")}</Link>{L("も確認してください。")}</p>
      </Rule>
    </div>
  );
}
