"use client";

import dynamic from "next/dynamic";

// 特集の環境変数が入っているのに特集コーチが1人もいないときだけ使う一覧（本体 #1165、featured-body.tsx）。
// 一覧のタブのアニメーション用ライブラリなどを、特集ページの起動時に読み込まないよう分けて読む。
export const LazyCoachesView = dynamic(() => import("../coaches/page-view").then((m) => m.CoachesView));
