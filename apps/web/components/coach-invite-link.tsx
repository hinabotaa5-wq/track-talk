"use client";

import { L } from "@/lib/i18n";
import Link from "next/link";
import { ArrowRight, KeyRound } from "lucide-react";

// コーチ登録は招待コードだけ（本体 #1202）。自力応募のボタン（旧 CoachApplyLink）に代わり、
// 招待コードを入力するコーチ画面（/coach）へ案内する。
export function CoachInviteLink() {
  return (
    <Link href="/coach" className="group flex min-h-16 items-center gap-3 rounded-2xl border border-blue-300/40 bg-blue-600 px-4 py-4 font-semibold text-pure-white shadow-sm transition hover:bg-blue-500 active:scale-[0.98]">
      <KeyRound className="size-6 shrink-0" aria-hidden />
      <span className="flex-1">{L("招待コードを入力する")}</span>
      <ArrowRight className="size-5 shrink-0 transition group-hover:translate-x-1" aria-hidden />
    </Link>
  );
}
