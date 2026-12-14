"use client";

import Link from "next/link";
import type { ComponentType, ReactNode } from "react";
import { Copy, Gift, GraduationCap, Keyboard, Ticket } from "lucide-react";
import { L } from "@/lib/i18n";
import { YenPriceNote } from "@/components/yen-price-note";

// 紹介特典（¥1,000 クーポン2枚、本体 #1031・#1623）の説明ページ（本体 #823）。ログイン不要の静的ページで、データ取得はしない。
type Step = { icon: ComponentType<{ className?: string; "aria-hidden"?: boolean }>; title: string; body: string };

function StepCard({ step, index, children }: { step: Step; index: number; children?: ReactNode }) {
  const Icon = step.icon;
  return (
    <li className="app-card rounded-xl p-4">
      <div className="flex items-start gap-3">
        <span className="flex size-11 shrink-0 items-center justify-center rounded-full bg-yellow-400 text-slate-900">
          <Icon className="size-6" aria-hidden />
        </span>
        <span className="min-w-0">
          <span className="block font-bold">
            <span className="mr-1">{index + 1}.</span>
            {L(step.title)}
          </span>
          <span className="block text-sm leading-relaxed">{L(step.body)}</span>
        </span>
      </div>
      {children}
    </li>
  );
}

const steps: Step[] = [
  { icon: Ticket, title: "購入すると、あなたの紹介コードが発行されます", body: "購入完了の画面と、購入後のマイページに、あなたの紹介コード（6文字）が表示されます。" },
  { icon: Copy, title: "紹介コードを友達に伝える", body: "マイページで、紹介コードをコピーしたり共有ボタンで送ったりできます。" },
  { icon: GraduationCap, title: "友達がコーチを選んで、申し込みに進む", body: "友達は、スタンダードかプレミアムの購入で申し込めます。" },
  { icon: Keyboard, title: "友達が、購入の手続きで紹介コードを入力して購入を完了する", body: "「紹介コード」の欄に、受け取ったコードを入力します。入力しないと、紹介として数えられません。購入が完了すると、紹介してくれた方に「1人分」として数えられます。" },
  { icon: Gift, title: "友達2人が購入すると、¥1,000クーポン2枚（合計2,000円分）をプレゼント", body: "あと何人かは、マイページで確認できます。クーポンは3,000円以上の申込みで使うと、お支払いの額から1,000円差し引かれます（1回の申込に1枚まで）。" },
];

const notes = [
  "紹介コードの入力は任意です。空欄でも購入できます。",
  "使えない紹介コードを入力しても、購入は止まりません（紹介として数えられないだけです）。",
  "自分の紹介コードは、自分の購入には使えません。",
  "同じ友達は、同じ紹介者には1回だけ数えられます。",
  "対象はスタンダードの都度払いと、プレミアムの定価でのカード購入です。クーポンを使った申込みは対象外です。",
  "¥1,000クーポンは、プレゼントされてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。",
  "¥1,000クーポンは、3,000円以上の申込みで使えます。1回の申込に使えるのは1枚までです。",
];

export function ReferralGuideView() {
  return (
    <div className="mx-auto max-w-2xl space-y-8">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("2人に紹介すると2,000円分無料！")}</h1>
        {/* 本体 #1612：バナーから移した条件文。タイトル直下・紹介の流れの前に置く。 */}
        <p className="text-sm leading-relaxed">{L("3,000円以上の申込みで使える¥1,000クーポン2枚・有効期限6か月・本人のみ・1回の申込に1枚まで")}</p>
        <p className="text-sm font-semibold leading-relaxed">{L("紹介コードを使って購入すると、この購入ではあなたの紹介コードは発行されません。")}</p>
        <YenPriceNote />
      </div>

      <section className="space-y-3">
        <h2 className="text-lg font-bold">{L("紹介の流れ")}</h2>
        <ol className="space-y-3">
          {steps.map((step, index) => <StepCard key={step.title} step={step} index={index} />)}
        </ol>
      </section>

      <section className="space-y-2">
        <h2 className="text-base font-bold">{L("注意点")}</h2>
        <ul className="list-disc space-y-1 pl-5 text-sm leading-relaxed">
          {notes.map((note) => (
            <li key={note}>{L(note)}</li>
          ))}
        </ul>
      </section>

      <div className="flex flex-col gap-3">
        <Link href="/coaching" className="app-card rounded-xl px-4 py-3 text-center font-bold">
          {L("コーチ一覧へ")}
        </Link>
      </div>
    </div>
  );
}
