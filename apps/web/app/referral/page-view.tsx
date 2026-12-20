"use client";

import type { ComponentType, ReactNode } from "react";
import { Copy, Gift, GraduationCap, Keyboard, Ticket } from "lucide-react";
import { L } from "@/lib/i18n";
import { YenPriceNote } from "@/components/yen-price-note";
import { ReferralConditions } from "@/components/referral-conditions";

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
  { icon: Ticket, title: "購入すると紹介コードがもらえます", body: "コードはマイページに表示されます。" },
  { icon: Copy, title: "コードを友達に送る", body: "マイページからコピーや共有で送れます。" },
  { icon: GraduationCap, title: "友達がコーチを選んで申し込む", body: "スタンダードでもプレミアムでも大丈夫です。" },
  { icon: Keyboard, title: "友達が購入時にコードを入力する", body: "入力しないと紹介になりません。友達は初回購入が20%OFFになります。" },
  { icon: Gift, title: "コーチの回答が来たら、あなたにクーポン", body: "友達1人ごとに20%OFFクーポン1枚。回答が返却された時点で使えます。最低利用額・割引上限はありません。" },
];

const notes = [
  "紹介コードの入力は任意です。空欄でも購入できます。",
  "紹介コードの20%割引は、そのアカウントの初回購入だけ使えます。使えない場合は理由が表示され、コードを外して定価で購入するか確認してから進みます。",
  "自分の紹介コードは、自分の購入には使えません。",
  "同じ友達は、同じ紹介者には1回だけ数えられます。",
  "対象はスタンダードとプレミアムのカード購入です。クーポンを使った申込みは紹介の対象外で、紹介コード割引とクーポンは併用できません。",
  "クーポンは、有効化されてから6か月有効です。もらった本人だけが使えます。現金への払戻しはできません。友達の購入が返金・チャージバックされた場合は、クーポンの取り消しや相殺が行われます。",
  "20%OFFクーポンは最低利用額・割引上限なしで使えます。1回の申込に使えるのは1枚までです。",
  "発行済みの25%OFFクーポンと固定額クーポンは、発行時の条件のまま有効期限まで使えます。",
];

export function ReferralGuideView() {
  return (
    <div className="mx-auto max-w-2xl space-y-8">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("友達もあなたも20%OFF！")}</h1>
        {/* 本体 #1612：バナーから移した条件文。タイトル直下・紹介の流れの前に置く。 */}
        <ReferralConditions />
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

    </div>
  );
}
