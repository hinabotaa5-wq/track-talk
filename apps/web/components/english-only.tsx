"use client";

import type { ReactNode } from "react";
import { useLocale } from "@/components/locale-provider";

// 英語表示のときだけ中身を出す。日本語文書の中の英語の補足文を、日本語表示で混ぜないために使う（#2316 1C-01）。
export function EnglishOnly({ children }: { children: ReactNode }) {
  const locale = useLocale();
  if (locale !== "en") return null;
  return <>{children}</>;
}
