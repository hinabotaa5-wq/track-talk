"use client";

import Link from "next/link";
import { Fragment, type ReactNode } from "react";
import { Rule } from "@/components/legal-prose";
import { L } from "@/lib/i18n";
import { privacyHref, termsHref } from "@/lib/legal-links";
import { apiOssLicenses, webOssLicenses, type OssLicenseEntry } from "@/lib/oss-licenses.generated";

// OSS ライセンス表記（本体 #2317）。一覧は lib/oss-licenses.generated.ts（scripts/generate-oss-licenses.mjs で生成）。
// 注記3件の文面は運営者確定のもの。言い換えない。

const linkClass = "text-blue-300 underline";

// 文中の URL をリンクにする（文字列はそのまま保つ）。
function withLinks(text: string): ReactNode[] {
  return text.split(/(https:\/\/[^\s）)]+)/).map((part, index) =>
    index % 2 === 1 ? (
      <a key={index} href={part} className={linkClass} target="_blank" rel="noopener noreferrer">{part}</a>
    ) : (
      <Fragment key={index}>{part}</Fragment>
    ),
  );
}

// SPDX 式（例：(MPL-2.0 OR Apache-2.0)）は文字列のまま出し、識別子ごとに SPDX のライセンス本文へリンクする。
export function LicenseExpression({ expression }: { expression: string }) {
  return (
    <>
      {expression.split(/([()\s]+)/).map((token, index) => {
        if (!token || /^[()\s]+$/.test(token) || token === "AND" || token === "OR" || token === "WITH") {
          return <Fragment key={index}>{token}</Fragment>;
        }
        return (
          <a key={index} href={`https://spdx.org/licenses/${token}.html`} className={`${linkClass} inline-flex min-h-6 items-center`} target="_blank" rel="noopener noreferrer">
            {token}
          </a>
        );
      })}
    </>
  );
}

function LicenseList({ entries, testId }: { entries: readonly OssLicenseEntry[]; testId: string }) {
  return (
    <ul className="space-y-1" data-testid={testId}>
      {entries.map((entry) => (
        <li key={`${entry.name}@${entry.version}`} className="[overflow-wrap:anywhere]">
          <span className="text-slate-100">{entry.name}</span> <span>{entry.version}</span> — <LicenseExpression expression={entry.license} />
        </li>
      ))}
    </ul>
  );
}

export function OssLicensesView() {
  return (
    <div className="mx-auto max-w-2xl space-y-6 [overflow-wrap:anywhere]">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("OSSライセンス表記")}</h1>
        <p className="text-sm leading-7 text-slate-300">{L("TrackTalk は次のオープンソースソフトウェアを利用しています。各ソフトウェアは、それぞれのライセンス条件の下で提供されています。")}</p>
      </div>

      <Rule title={L("注記")}>
        <p>{withLinks(L("画像処理に sharp および libvips（LGPL-3.0-or-later）を利用しています。改変せずに利用しており、libvips のソースコードは https://github.com/libvips/libvips 、sharp のソースコードは https://github.com/lovell/sharp で入手できます。"))}</p>
        <p>{L("sharp と libvips は実行環境ごとに別のパッケージとして配布されているため、一覧には複数のプラットフォーム分（@img/sharp-*）が載っています。実際に配置されるのは、実行環境に合う1つ分です。")}</p>
        <p>{withLinks(L("caniuse-lite は CC-BY-4.0 の下で提供されています（https://github.com/browserslist/caniuse-lite ）。"))}</p>
        <p>{L("dompurify は MPL-2.0 または Apache-2.0 のいずれかを選択できる条件で提供されており、TrackTalk では Apache-2.0 を選択します。")}</p>
      </Rule>

      <Rule title={L("Web（ブラウザ側）")}>
        <LicenseList entries={webOssLicenses} testId="oss-web" />
      </Rule>

      <Rule title={L("API（サーバー側）")}>
        <LicenseList entries={apiOssLicenses} testId="oss-api" />
      </Rule>

      <nav className="flex flex-wrap gap-x-4 gap-y-2 text-sm text-blue-300 underline [&>a]:inline-flex [&>a]:min-h-6 [&>a]:items-center">
        <Link href={termsHref()}>{L("利用規約")}</Link>
        <Link href={privacyHref()}>{L("プライバシーポリシー")}</Link>
        <Link href="/contact">{L("運営者・お問い合わせ")}</Link>
      </nav>
    </div>
  );
}
