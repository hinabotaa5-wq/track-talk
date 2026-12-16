"use client";
import { LoadedReferralCard } from "@/components/coaching-referral";

import { PageLoading } from "@/components/page-loading";

import { useAuth } from "@/components/auth-provider";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useRef, useState } from "react";
import { AtSign, Bell, ChevronRight, FileText, HeartPulse, KeyRound, LogOut, Mail, MapPin, ScrollText, Shield, ShieldCheck, Smartphone, UserRoundPen, UserX, type LucideIcon } from "lucide-react";
import { createClient } from "@/lib/supabase";
import { coachingEnabled, injuryEnabled } from "@/lib/features";
import { preloadFeaturedCoachDetails } from "@/lib/featured-coaches";
import { useActionLock } from "@/lib/use-action-lock";
import { signOutOnThisDevice } from "@/lib/sign-out";
import { useConfirm } from "@/components/confirm-dialog";
import { t, L, type Locale } from "@/lib/i18n";
import { privacyHrefForResidence, termsHrefForResidence } from "@/lib/legal-links";
import { useResidenceCountry } from "@/components/us-legal-consent";
import { useLocale } from "@/components/locale-provider";
import { PushPermissionGuide } from "@/components/push-permission-guide";
import { ThemeSwitch } from "@/components/theme-switch";

// 無料コミュニティは本番にないため、自分の投稿・保存した投稿の入口は出さない（本体 #1842）。
// 過去データと /me/posts・/me/saved のルート自体は削除しない。
const accountLinks = [
  { href: "/me/injury", get label() { return L("自分のケガ履歴"); }, icon: HeartPulse },
  { href: "/me/profile", get label() { return L("種目の変更"); }, icon: UserRoundPen },
  { href: "/me/residence", get label() { return L("居住国の変更"); }, icon: MapPin },
  { href: "/me/privacy", get label() { return L("プライバシーの請求"); }, icon: Shield },
  { href: "/me/email", get label() { return L("メールアドレスの変更"); }, icon: AtSign },
  { href: "/me/password", get label() { return L("パスワードの変更"); }, icon: KeyRound },
  { href: "/me/security", get label() { return L("二段階認証"); }, icon: ShieldCheck },
] as const;

// 規約・プライバシーは申告居住国で切り替える（米国居住者は表示言語にかかわらず
// 英語文書、日本居住者は英語表示でも日本語文書）。ガイドラインは英語表示でも
// 参考訳として読めるため常に出す。
function infoLinks(locale: Locale, residenceCountry: string) {
  return [
    { href: "/guide", label: L("利用ガイド"), icon: FileText },
    { href: "/me/contact", label: L("お問い合わせ"), icon: Mail },
    { href: "/guidelines", label: L("ガイドライン"), icon: ScrollText },
    { href: termsHrefForResidence(residenceCountry, locale), label: L("利用規約"), icon: FileText },
    { href: privacyHrefForResidence(residenceCountry, locale), label: L("プライバシーポリシー"), icon: Shield },
  ];
}

const menuRowClass =
  "flex min-h-12 w-full items-center gap-3 px-4 text-left text-sm font-medium text-slate-100 transition-colors hover:bg-white/12 active:bg-slate-500/15 disabled:opacity-50";

// マイページ内は運営者決定（2026-11-14）で全項目ブルーに統一する。機能割当色は他画面の仕様で、本ページには適用しない。サイズ・角丸・濃さは .tile で同一。
function MenuLink({ href, label, icon: Icon }: { href: string; label: string; icon: LucideIcon }) {
  return (
    <Link href={href} className={menuRowClass}>
      <span className="tile tile-blue" aria-hidden>
        <Icon className="size-4" />
      </span>
      <span className="flex-1">{label}</span>
      <ChevronRight className="size-4 shrink-0 text-slate-400" aria-hidden />
    </Link>
  );
}

export default function MePage() {
  const { session, profile, profileLoading, token, sessionLoading: loading, ensureProfile } = useAuth();
  const router = useRouter();
  const userId = session?.user?.id;
  const currentProfile = profile?.id === userId ? profile : null;
  const logoutLock = useActionLock();
  const confirmDialog = useConfirm();
  const [logoutError, setLogoutError] = useState("");
  // ログアウト中は、未ログインのリダイレクトでホームへの移動を上書きしない。
  const leaving = useRef(false);

  async function logout() {
    if (!userId) return;
    if (!(await confirmDialog({ title: L("ログアウトしますか？"), confirmLabel: L("ログアウト") }))) return;
    if (!logoutLock.acquire()) return;
    leaving.current = true;
    setLogoutError("");
    let discardFeaturedPreload: (() => void) | undefined;
    try {
      const supabase = createClient();
      if (!supabase) throw new Error(L("認証を読み込めませんでした"));
      if (coachingEnabled) discardFeaturedPreload = preloadFeaturedCoachDetails();
      await signOutOnThisDevice(userId, async () => {
        const { error } = await supabase.auth.signOut({ scope: "local" });
        // SDK は通信エラーでも端末のセッションを削除する。残っている場合だけ再試行を案内する。
        if (error && (await supabase.auth.getSession()).data.session) throw error;
      });
      router.replace("/coaching");
      router.refresh();
    } catch {
      discardFeaturedPreload?.();
      leaving.current = false;
      setLogoutError(L("ログアウトできませんでした。もう一度お試しください。"));
      logoutLock.release();
    }
  }

  // マイページを開いたとき、プロフィールが未取得のまま止まっていれば取り直す(#504)。
  useEffect(() => {
    if (userId) ensureProfile();
  }, [userId, ensureProfile]);

  useEffect(() => {
    if (!loading && !session && !leaving.current) router.replace("/login");
  }, [loading, session, router]);

  const locale = useLocale();
  const residenceCountry = useResidenceCountry(token);
  if (loading) {
    // セッション確認中も静的メニューは先に出す（#1573）。個人情報・管理者項目は出さない。
    return (
      <div className="mx-auto max-w-2xl space-y-4" aria-busy="true">
        <h1 className="text-xl font-bold text-slate-100">{t(locale, "mypage.title")}</h1>
        <ThemeSwitch />
        <nav aria-label={L("アカウント")} className="divide-y divide-slate-500/20 app-card overflow-hidden">
          {accountLinks.filter((item) => injuryEnabled || item.href !== "/me/injury").map((item) => (
            <MenuLink key={item.href} {...item} />
          ))}
          {infoLinks(locale, residenceCountry).map((item) => (
            <MenuLink key={item.href} {...item} />
          ))}
        </nav>
        <p role="status" className="sr-only">{t(locale, "common.loading")}</p>
      </div>
    );
  }
  if (!session) {
    return <PageLoading screen label={t(locale, "common.loading")} />;
  }

  return (
    <div className="mx-auto max-w-2xl space-y-4">
      <h1 className="text-xl font-bold text-slate-100">{t(locale, "mypage.title")}</h1>
      <ThemeSwitch />
      <LoadedReferralCard token={token} />
      <nav aria-label={L("アカウント")} className="divide-y divide-slate-500/20 app-card overflow-hidden">
        {currentProfile?.is_admin ? (
          <MenuLink href="/admin" label={L("アプリ管理")} icon={Shield} />
        ) : !currentProfile && profileLoading ? (
          <div role="status" aria-busy="true" className="flex min-h-12 items-center gap-3 px-4">
            <span className="size-4 rounded bg-white/15 motion-safe:animate-pulse" aria-hidden="true" />
            <span className="h-3 w-24 rounded bg-white/15 motion-safe:animate-pulse" aria-hidden="true" />
            <span className="sr-only">{L("プロフィールを確認中")}</span>
          </div>
        ) : null}
        {accountLinks.filter((item) => injuryEnabled || item.href !== "/me/injury").map((item) => (
          <MenuLink key={item.href} {...item} />
        ))}
        {token && userId ? (
          <PushPermissionGuide
            key={userId}
            userId={userId}
            renderControl={(status, activate, busy) => {
              if (status === "granted" || status === "unsupported" || status === null) {
                return <MenuLink href="/me/push" label={L("通知")} icon={Bell} />;
              }
              return (
                <button type="button" className={menuRowClass} disabled={busy} onClick={activate}>
                  <span className="tile tile-blue" aria-hidden>
                    <Bell className="size-4" />
                  </span>
                  <span className="flex-1">
                    <span className="block">{L("通知設定")}</span>
                    {status === "denied" ? (
                      <span className="text-xs text-slate-300">{L("通知がオフになっています")}</span>
                    ) : null}
                  </span>
                  <ChevronRight className="size-4 shrink-0 text-slate-400" aria-hidden />
                </button>
              );
            }}
          />
        ) : <MenuLink href="/me/push" label={L("通知")} icon={Bell} />}
        <MenuLink href="/me/install" label={L("ホーム画面に追加して使う")} icon={Smartphone} />
        {infoLinks(locale, residenceCountry).map((item) => (
          <MenuLink key={item.href} {...item} />
        ))}
        <Link href="/me/delete" className={menuRowClass}>
          <span className="tile tile-blue" aria-hidden>
            <UserX className="size-4" />
          </span>
          <span className="flex-1">{L("退会する")}</span>
          <ChevronRight className="size-4 shrink-0 text-slate-400" aria-hidden />
        </Link>
        <button type="button" onClick={logout} disabled={logoutLock.pending} className={menuRowClass}>
          <span className="tile tile-blue" aria-hidden>
            <LogOut className="size-4" />
          </span>
          <span className="flex-1">{L("ログアウト")}</span>
        </button>
      </nav>
      {logoutError ? <p role="alert" className="text-sm text-red-400">{logoutError}</p> : null}
    </div>
  );
}
