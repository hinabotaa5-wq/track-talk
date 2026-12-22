"use client";

import { usePathname, useRouter } from "next/navigation";
import { useEffect, useRef } from "react";
import { apiFetch } from "@/lib/api";
import { currentDocumentConsent, currentUsDocumentConsent, signupDocumentConsentVersions, signupUsDocumentConsentVersions, takeDocumentConsent, takeUsDocumentConsent, type DocumentConsentVersions, type UsDocumentConsentVersions } from "@/lib/document-consent";
import { detectBrowserLocale } from "@/lib/i18n";
import { signupConsentVersion, takeOverseasConsent } from "@/lib/overseas-consent";
import { mustCompleteProfile, mustConsentDocuments, mustConsentOverseas } from "@/lib/profile-gate";
import { clearGoogleJapanRegistration, googleJapanRegistrationPending } from "@/lib/registration-residence";
import { rememberPostOnboardingNext } from "@/lib/post-onboarding-next";
import { useAuth } from "./auth-provider";

// 登録直後やログイン直後は、セッションがまだ安定せず、同意の自動記録が
// 一度だけの試行だと失敗したまま同意の画面に送られてしまうことがある。
// 記録元（メタデータ／同じタブの保存）がある間は、読み直した結果を見て数回まで試す。
const maxRecordAttempts = 3;

type ConsentSources = { version: string | null; documents: DocumentConsentVersions | null; usDocuments: UsDocumentConsentVersions | null };

// 海外の事業者に預けることへの同意と、種目を決めるまで、ほかの画面に進ませない。
// 以前から使っている人は、次に開いたときにここで止まる。
export function ProfileGate() {
  const { session, profile, loading, token, refreshProfile } = useAuth();
  const pathname = usePathname();
  const router = useRouter();
  const sources = useRef<ConsentSources | null>(null);
  const attempts = useRef(0);
  const recording = useRef(false);
  // 記録できた同意。プロフィールの読み直しが古いまま返っても、再送や試行回数の消費をしない。
  const recorded = useRef(new Set<string>());
  // 記録できたのに読み直しへ反映されないときの、読み直しだけの回数。
  const staleRefreshes = useRef(0);
  const staleTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  // 記録元・回数はアカウントごとに持つ。切り替えたら前の人の分を引き継がない。
  const owner = useRef<string | null>(null);
  const consentMissing = !loading && !!profile && (!profile.overseas_consent || !profile.documents_consent);
  const needsConsent = !loading && (mustConsentOverseas(pathname, profile) || mustConsentDocuments(pathname, profile));
  const blocked = !loading && !consentMissing && mustCompleteProfile(pathname, profile);

  useEffect(() => () => {
    if (staleTimer.current !== null) clearTimeout(staleTimer.current);
  }, []);

  const provider = session?.user?.app_metadata?.provider;
  useEffect(() => {
    if (!token || provider !== "google" || !googleJapanRegistrationPending()) return;
    let retry: ReturnType<typeof setTimeout>;
    let cancelled = false;
    const record = async (attempt: number) => {
      try {
        await apiFetch<void>("/v1/me/residence/google-registration", { method: "POST", token });
        if (!cancelled) clearGoogleJapanRegistration();
      } catch {
        if (!cancelled && attempt < maxRecordAttempts) {
          retry = setTimeout(() => void record(attempt + 1), 1000);
        }
      }
    };
    void record(1);
    return () => {
      cancelled = true;
      clearTimeout(retry);
    };
  }, [provider, token]);

  useEffect(() => {
    const userId = session?.user?.id ?? null;
    if (owner.current !== userId) {
      owner.current = userId;
      sources.current = null;
      attempts.current = 0;
      recorded.current = new Set();
      staleRefreshes.current = 0;
      if (staleTimer.current !== null) {
        clearTimeout(staleTimer.current);
        staleTimer.current = null;
        recording.current = false;
      }
    }
    if (consentMissing) {
      // セッションが届く前に判定すると、アカウントに残した記録元を見落とす。届くまで待つ。
      // トークンが無いまま送ると失敗して試行回数だけ消費するので、そちらも待つ。
      if (!session || !token) return;
      if (sources.current === null) {
        // 登録画面で同意して登録した人は、もう一度聞かずに記録する。
        // 確認メールを別のタブで開いた人は、アカウントに残した版で記録する(いまの版と違えば API が断り、同意の画面へ)。
        const fromTab = takeOverseasConsent();
        const version = signupConsentVersion(session.user.user_metadata) ?? fromTab;
        const tabDocuments = takeDocumentConsent();
        const documents = signupDocumentConsentVersions(session.user.user_metadata) ?? tabDocuments;
        const usDocuments = signupUsDocumentConsentVersions(session.user.user_metadata) ?? takeUsDocumentConsent();
        sources.current = { version, documents, usDocuments };
      }
      const { version, documents, usDocuments } = sources.current;
      // 送る処理は、実際に送ると決めてから作る（作った時点で送られてしまうため）。
      const pending: { key: string; run: () => Promise<void> }[] = [];
      if (!profile?.overseas_consent && version && !recorded.current.has("overseas")) {
        pending.push({ key: "overseas", run: () => apiFetch<void>("/v1/me/consents/overseas", { method: "POST", token, body: JSON.stringify({ version }) }) });
      }
      if (!profile?.documents_consent && currentDocumentConsent(documents) && !recorded.current.has("documents")) {
        pending.push({ key: "documents", run: () => apiFetch<void>("/v1/me/consents/documents", { method: "POST", token, body: JSON.stringify({ versions: documents, ...(currentUsDocumentConsent(usDocuments) ? { us_versions: usDocuments } : {}), language: detectBrowserLocale() }) }) });
      }
      // 米国居住の登録では日本語文書の記録元が無い。US 文書の版だけで記録する（R-01）。
      else if (!profile?.documents_consent && !documents && currentUsDocumentConsent(usDocuments) && !recorded.current.has("documents")) {
        pending.push({ key: "documents", run: () => apiFetch<void>("/v1/me/consents/documents", { method: "POST", token, body: JSON.stringify({ us_versions: usDocuments, language: detectBrowserLocale() }) }) });
      }
      const applicable =
        (!profile?.overseas_consent && !!version) ||
        (!profile?.documents_consent && (currentDocumentConsent(documents) || (!documents && currentUsDocumentConsent(usDocuments))));
      if (pending.length && !recording.current && attempts.current < maxRecordAttempts) {
        recording.current = true;
        void Promise.allSettled(pending.map((item) => item.run()))
          .then((results) => {
            let failed = false;
            results.forEach((result, i) => {
              if (result.status === "fulfilled") recorded.current.add(pending[i].key);
              else failed = true;
            });
            // 試行回数は、失敗した回だけ数える。記録できた回や古い読み直しで消費しない。
            if (failed) attempts.current += 1;
          })
          .finally(() => {
            // 読み直した結果で、もう一度ここを通る(記録できなかった人は同意の画面へ)。
            recording.current = false;
            void refreshProfile();
          });
      } else if (!pending.length && applicable && !recording.current && staleTimer.current === null && staleRefreshes.current < maxRecordAttempts) {
        // 記録はできたのに読み直しへ反映されていない。同意の画面へ送らず、読み直しだけ繰り返す。
        // 回数は実際に読み直したときに数える（描画のたびに消費しない）。
        recording.current = true;
        staleTimer.current = setTimeout(() => {
          staleTimer.current = null;
          staleRefreshes.current += 1;
          recording.current = false;
          void refreshProfile();
        }, 1000);
      }
      // 記録の途中・試行が残っている間は、同意の画面へ送らずに読み直しの結果を待つ。
      if (recording.current || (pending.length && attempts.current < maxRecordAttempts)) return;
      if (!pending.length && applicable && staleRefreshes.current < maxRecordAttempts) return;
    }
    if (recording.current || (!needsConsent && !blocked)) return;
    const next = `${pathname}${window.location.search}`;
    rememberPostOnboardingNext(next);
    if (needsConsent) router.replace(`/consent?next=${encodeURIComponent(next)}`);
    else router.replace("/me/profile?onboarding=1");
  }, [consentMissing, needsConsent, blocked, pathname, router, session, profile, token, refreshProfile]);

  return null;
}
