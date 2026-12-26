import type { Metadata, Viewport } from "next";
import { Suspense, type ReactNode } from "react";
import { Geist } from "next/font/google";
import { preconnect } from "react-dom";
import "./globals.css";
import { AuthProvider } from "@/components/auth-provider";
import { ProfileGate } from "@/components/profile-gate";
import { AccountMfaGate } from "@/components/account-mfa-gate";
import { CoachEmailCodeGate } from "@/components/coach-email-code-gate";
import { Header } from "@/components/header";
import { SkipLink } from "@/components/skip-link";
import { BottomNav } from "@/components/bottom-nav";
import { RegisterFlowLinks } from "@/components/register-flow";
import { registerFlowStartupScript } from "@/lib/register-flow-startup";
import { HashAnchorScroll } from "@/components/hash-anchor-scroll";
import { ScrollTopOnTabChange } from "@/components/scroll-top-on-tab-change";
import { LastTabRestorer } from "@/components/last-tab-restorer";
import { ResumeRecovery } from "@/components/resume-recovery";
import { lastTabStartupScript } from "@/lib/last-tab";
import { pendingLinkStartupScript } from "@/lib/pending-link-startup";
import { themeColors, themeStartupScript } from "@/lib/theme";
import { headCleanupScript } from "@/lib/head-cleanup";
import { PendingLinkReset } from "@/components/pending-link-reset";
import { ScreenLoader } from "@/components/screen-loader";
import { CompetitionPrefetch } from "@/components/competition-prefetch";
import { LeaveGuardProvider } from "@/components/leave-guard";
import { ConfirmProvider } from "@/components/confirm-dialog";
import { ThemeSync } from "@/components/theme-sync";
import { InstallGuide } from "@/components/install-guide";
import { LocaleProvider } from "@/components/locale-provider";
import { localeStartupScript } from "@/lib/i18n";
import { CaretGuard } from "@/components/caret-guard";
import { siteNameKatakana, siteTitle, siteDescription, siteName, siteUrl } from "@/lib/site";
import { siteDescriptionEn } from "@/lib/metadata-en";
import { JsonLd } from "@/components/json-ld";
import { umamiBeforeSendScript } from "@/lib/analytics";
import { UmamiScript } from "@/components/umami-script";
import { ProductAnalytics } from "@/components/product-analytics";
import { ServiceWorkerRegister } from "@/components/service-worker-register";

import { StartupSplash } from "@/components/startup-splash";
import { startupImages } from "@/lib/startup-images";

const geistSans = Geist({
  variable: "--font-geist-sans",
  subsets: ["latin"],
  preload: false,
});

export const metadata: Metadata = {
  metadataBase: new URL(siteUrl),
  title: {
    default: siteTitle,
    template: `%s｜${siteName}`,
  },
  description: siteDescription,
  applicationName: siteName,
  openGraph: {
    type: "website",
    siteName,
    locale: "ja_JP",
    title: siteTitle,
    description: siteDescription,
  },
  twitter: {
    card: "summary",
  },
  appleWebApp: {
    capable: true,
    title: "TrackTalk",
    startupImage: startupImages,
    // black-translucent だと iOS 26 のホーム画面アプリで、画面の下がステータスバーの高さ分だけ
    // 描かれずに空き、下に固定したバーも浮く(WebKit bug 301108)。ステータスバーは iOS に描かせる。
    statusBarStyle: "default",
  },
  verification: {
    google: "erl1lifh6-0oXq1ecreI-JSTA70vLV_03V2Cwx4b8_k",
  },
};

export const viewport: Viewport = {
  width: "device-width",
  initialScale: 1,
  viewportFit: "cover",
  // 検索中の仮想キーボードは投稿一覧を縮めずに上から重ねる。
  interactiveWidget: "overlays-content",
  // ヘッダーと同じ色。端末のダークモードに合わせて切り替える(globals.css の --background)。
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: themeColors.light },
    { media: "(prefers-color-scheme: dark)", color: themeColors.dark },
  ],
};

export default function RootLayout({ children }: { children: ReactNode }) {
  preconnect("https://upload.wikimedia.org");
  preconnect("https://thumb.wikimedia.org");
  // ホーム画面に追加するダイアログが使うアプリアイコンを先読みする。通常の画面表示では
  // どこからも参照されないため、ダイアログを開いた瞬間に取りに行くと汎用の「T」アイコンが
  // 先に出てしまう（#1519）。manifest の icons と同じ2点を温める。
  // preload だと通常表示で使われず未使用警告が出るため、head の prefetch で温める（本体 #1813）。

  return (
    <html lang="ja" suppressHydrationWarning className={`${geistSans.variable} h-full antialiased`}>
      <head>
        <link rel="prefetch" as="image" href="/icons/tracktalk-192.png" />
        <link rel="prefetch" as="image" href="/icons/tracktalk-512.png" />
        {/* 配信側(Netlify)が head に差し込む改行を取り除く。最初に実行する(本体 #1290)。 */}
                <script dangerouslySetInnerHTML={{ __html: headCleanupScript }} />
        {/* マイページで選んだ表示(ライト・ダーク)を、画面を描く前に当てる。 */}
        <script dangerouslySetInnerHTML={{ __html: themeStartupScript }} />
        <script dangerouslySetInnerHTML={{ __html: pendingLinkStartupScript }} />
        {/* ブラウザ言語が英語の端末は、英語に切り替え終えるまで中身を隠す。 */}
        <script dangerouslySetInnerHTML={{ __html: localeStartupScript }} />
        {/* 新規登録から開いた規約類では、下部メニューを最初の描画から隠す。 */}
        <script dangerouslySetInnerHTML={{ __html: registerFlowStartupScript }} />
      </head>
      <body className="isolate flex min-h-full flex-col">
        <JsonLd data={{
          "@context": "https://schema.org",
          "@graph": [
            { "@type": "WebSite", name: siteName, alternateName: siteNameKatakana, url: siteUrl, description: [siteDescription, siteDescriptionEn], inLanguage: ["ja", "en"] },
            { "@type": "Organization", name: siteName, alternateName: siteNameKatakana, url: siteUrl, logo: `${siteUrl}/icons/tracktalk-512.png`, description: [siteDescription, siteDescriptionEn] },
          ],
        }} />
        {/* Umami より先に読み込ませる。送る URL から保護者のリンクのトークンを外す。 */}
        <script dangerouslySetInnerHTML={{ __html: umamiBeforeSendScript }} />
        {/* 管理画面・コーチ画面では読み込まない（#2189）。 */}
        <UmamiScript />
        <AuthProvider>
          <StartupSplash />
          {/* ロゴを描画してから復元する。Reactの起動は待たない。 */}
          <script dangerouslySetInnerHTML={{ __html: lastTabStartupScript }} />
          <ProductAnalytics />
          {/* 静的アセットのキャッシュ用。起動が済んでから登録する（本体 #1165）。 */}
          <ServiceWorkerRegister />
          <LeaveGuardProvider>
          <ConfirmProvider>
          <ProfileGate />
          <Suspense fallback={null}>
            <LastTabRestorer />
          </Suspense>
          <Suspense fallback={null}>
            <ResumeRecovery />
          </Suspense>
          <Suspense fallback={null}>
            <PendingLinkReset />
          </Suspense>
          <ThemeSync />
          <CompetitionPrefetch />
          <LocaleProvider>
          <SkipLink />
          <Header />
          <main className="mx-auto w-full max-w-5xl flex-1 px-4 py-6 has-[>.home-layout]:max-w-none max-md:has-[>.coach-launcher]:flex max-md:has-[>.coach-launcher]:flex-col" id="main-content" tabIndex={-1}>
            <AccountMfaGate><CoachEmailCodeGate>{children}</CoachEmailCodeGate></AccountMfaGate>
          </main>
          <ScreenLoader />
          <BottomNav />
          <RegisterFlowLinks />
          <HashAnchorScroll />
          <ScrollTopOnTabChange />
          <CaretGuard />
          <InstallGuide />
          </LocaleProvider>
          </ConfirmProvider>
          </LeaveGuardProvider>
        </AuthProvider>
      </body>
    </html>
  );
}
