"use client";

import { validateLength } from "@/lib/validate-length";
import { assessRegistrationAge, passwordAuthError, prepareSignupChallenge, signupWithPassword } from "@/lib/password-auth-api";
import { ApiRequestError } from "@/lib/api";
import { authUnavailableMessage, captchaNotReadyMessage } from "@/lib/auth-errors";
import { detectBrowserLocale, t, L } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import { rememberNextPath } from "@/lib/safe-next";
import { rememberPostOnboardingNext } from "@/lib/post-onboarding-next";
import { createClient } from "@/lib/supabase";
import { checkPwnedPassword, pwnedCheckUnavailableMessage, pwnedPasswordMessage } from "@/lib/pwned-password";
import { useActionLock } from "@/lib/use-action-lock";
import { loginSchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm, useWatch } from "react-hook-form";
import { GoogleSignInButton } from "@/components/google-sign-in-button";
import { OverseasProvisionConsentText, ServiceConsentText } from "@/components/service-consent-text";
import { OverseasConsentNotice } from "@/components/overseas-consent-notice";
import { documentConsentMetadata, rememberDocumentConsent, rememberUsDocumentConsent, usDocumentConsentMetadata } from "@/lib/document-consent";
import { UsLegalConsentCheckboxes } from "@/components/us-legal-consent";
import { UsOrderingNotOpenNotice, useUSPurchaseOpen } from "@/components/us-ordering-notice";
import { rememberOverseasConsent, signupConsentMetadata } from "@/lib/overseas-consent";
import { rememberSignupSentEmail } from "@/lib/signup-sent";
import { registrationStates, registrationTerritories, rememberGoogleJapanRegistration, usPurchasePausedStates } from "@/lib/registration-residence";
import { useCaptcha } from "@/components/auth-captcha";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState, type FormEvent } from "react";
import type { z } from "zod";

// 利用規約などを読みに行って戻ってきても、入れたメールアドレス・パスワード・同意のチェックが消えないよう、
// 画面を離れる間だけメモリに置いておく(パスワードを含むので、ブラウザの保存領域には書かない。再読み込みで消える)。
type ResidenceCountry = "" | "JP" | "US" | "other";
type Draft = { email: string; password: string; agreed: boolean; overseasAgreed?: boolean; country: ResidenceCountry; state: string };
const emptyDraft: Draft = { email: "", password: "", agreed: false, overseasAgreed: false, country: "", state: "" };
let draft = emptyDraft;

function saveDraft(next: Draft) {
  draft = next;
}

export default function RegisterPage() {
  const router = useRouter();
  const [error, setError] = useState("");
  // 表示言語はブラウザ言語の自動判定（運営者決定 2026-11-13）。登録画面の言語選択は廃止。
  const shown = useLocale();
  const [agreed, setAgreed] = useState(draft.agreed);
  // 国外への個人情報の提供は、規約などとは別のチェックで同意を取る（#2316 1H-04）。米国居住者はこれだけを出す。
  const [overseasAgreed, setOverseasAgreed] = useState(draft.overseasAgreed ?? false);
  // 米国居住の登録では US 規約・プライバシーと CHDPP への同意も別々に取る。
  const [usAgreed, setUsAgreed] = useState(false);
  const [usHealthAgreed, setUsHealthAgreed] = useState(false);
  const [country, setCountry] = useState(draft.country);
  const [state, setState] = useState(draft.state);
  const [ageProof, setAgeProof] = useState("");
  const { pending, acquire, release } = useActionLock();
  const captcha = useCaptcha();
  const form = useForm<z.infer<typeof loginSchema>>({
    resolver: zodResolver(loginSchema),
    defaultValues: { email: draft.email, password: draft.password },
  });

  const email = useWatch({ control: form.control, name: "email" });
  const password = useWatch({ control: form.control, name: "password" });
  const supportedUSState = country === "US" && registrationStates.some(([code]) => code === state);
  const usPurchaseOpen = useUSPurchaseOpen(country === "US");
  // 消費者健康データ同意は WA/NV 居住のときだけ出す（#1837。販売停止州でも登録自体は従来どおり）。
  const healthConsentRequired = country === "US" && (state === "WA" || state === "NV");
  // 日本居住者は規約など（agreed）と国外提供（overseasAgreed）の両方、米国居住者は国外提供と米国向け文書への同意が要る。
  const consentReady = overseasAgreed && (country === "US" ? usAgreed && (!healthConsentRequired || usHealthAgreed) : agreed);
  const unsupportedResidence = country === "other" || (country === "US" && state !== "" && !supportedUSState);

  useEffect(() => {
    rememberPostOnboardingNext(new URLSearchParams(window.location.search).get("next"));
  }, []);

  useEffect(() => {
    saveDraft({ email: email ?? "", password: password ?? "", agreed, overseasAgreed, country, state });
  }, [email, password, agreed, overseasAgreed, country, state]);

  function resetAgeCheck() {
    setAgeProof("");
    setError("");
  }

  async function onAgeCheck(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!supportedUSState || !acquire()) return;
    const ageForm = event.currentTarget;
    const dob = new FormData(ageForm).get("date_of_birth");
    setError("");
    try {
      const { age_proof } = await assessRegistrationAge(state, dob);
      setAgeProof(age_proof);
    } catch (error) {
      setError(passwordAuthError(error));
    } finally {
      ageForm.reset();
      release();
    }
  }

  async function onSubmit(values: z.infer<typeof loginSchema>) {
    if (country !== "JP" && (country !== "US" || !supportedUSState || !ageProof)) {
      setError(L("居住国を選んでから登録してください。"));
      return;
    }
    if (!consentReady) {
      setError(country === "US"
        ? L("登録には米国向け利用規約・米国向けプライバシーポリシーと、海外の事業者に預けることへの同意が必要です。")
        : L("登録には利用規約・ガイドライン・プライバシーポリシーと、海外の事業者に預けることへの同意が必要です。"));
      return;
    }
    const supabase = createClient();
    if (!supabase) {
      setError(authUnavailableMessage());
      return;
    }
    if (!captcha.ready) {
      setError(captchaNotReadyMessage());
      return;
    }
    if (!acquire()) return;
    setError("");
    let pkce: Awaited<ReturnType<typeof prepareSignupChallenge>> | undefined;
    try {
      const pwned = await checkPwnedPassword(values.password);
      if (pwned !== "clean") {
        setError(L(pwned === "pwned" ? pwnedPasswordMessage : pwnedCheckUnavailableMessage));
        return;
      }
      // 戻り先は確認リンクの URL（flow=signup）にも載る。クッキーは予備として24時間残す。
      rememberNextPath("/me/profile?onboarding=1", 86400);
      rememberOverseasConsent();
      // 米国居住者は日本語文書への同意を取らない（R-01）。
      if (country === "US") rememberUsDocumentConsent();
      else rememberDocumentConsent();
      pkce = await prepareSignupChallenge();
      const data = await signupWithPassword({
        email: values.email,
        password: values.password,
        captcha_token: captcha.captchaToken,
        code_challenge: pkce.challenge,
        data: { ...signupConsentMetadata(), locale: detectBrowserLocale(), ...(country === "US" ? usDocumentConsentMetadata() : documentConsentMetadata()) },
        country,
        ...(country === "US" ? { state, age_proof: ageProof } : {}),
      });
      saveDraft(emptyDraft);
      if (data.access_token && data.refresh_token) {
        pkce.clear();
        const { error } = await supabase.auth.setSession({
          access_token: data.access_token,
          refresh_token: data.refresh_token,
        });
        if (error) throw error;
        router.replace("/me/profile?onboarding=1");
        return;
      }
      // すでに登録済みのアドレスでも、新規と同じく送信済みの画面へ進める。
      // ここで分けると、登録済みかどうかが画面から分かってしまうため。
      rememberSignupSentEmail(values.email);
      router.push("/register/sent");
    } catch (error) {
      pkce?.clear();
      if (country === "US" && error instanceof ApiRequestError && (
        error.code === "age_assessment_required" || error.code === "auth_rejected"
      )) {
        setAgeProof("");
        setError(L("年齢確認をもう一度行ってください"));
      } else {
        setError(passwordAuthError(error));
      }
    } finally {
      captcha.reset();
      release();
    }
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{t(shown, "register.title")}</h1>
      <fieldset disabled={pending} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span>{t(shown, "register.residenceCountry")}</span>
          <select
            className="block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2"
            value={country}
            onChange={(event) => {
              setCountry(event.target.value as ResidenceCountry);
              setState("");
              setUsAgreed(false);
              setUsHealthAgreed(false);
              resetAgeCheck();
            }}
          >
            <option value="">{t(shown, "register.selectResidence")}</option>
            <option value="JP">{t(shown, "register.residenceJP")}</option>
            <option value="US">{t(shown, "register.residenceUS")}</option>
            <option value="other">{t(shown, "register.residenceOther")}</option>
          </select>
        </label>
        {country === "US" ? (
          <label className="block space-y-1 text-sm">
            <span>{t(shown, "register.residenceState")}</span>
            <select
              className="block w-full rounded-md border border-white/20 bg-slate-900 px-3 py-2"
              value={state}
              onChange={(event) => {
                setState(event.target.value);
                setUsHealthAgreed(false);
                resetAgeCheck();
              }}
              aria-required="true"
            >
              <option value="">{t(shown, "register.selectResidence")}</option>
              <optgroup label={t(shown, "register.statesAndDC")}>
                {registrationStates.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
              </optgroup>
              <optgroup label={t(shown, "register.territories")}>
                {registrationTerritories.map(([code, name]) => <option key={code} value={code}>{name}</option>)}
              </optgroup>
            </select>
          </label>
        ) : null}
        {country === "US" && usPurchaseOpen === false ? <UsOrderingNotOpenNotice /> : null}
        {country === "US" && usPurchasePausedStates.includes(state) ? (
          <p role="note" data-testid="us-state-purchase-paused" className="text-sm text-amber-200">{L("この州にお住まいの方は、現在お申し込み（購入）いただけません。登録はできます。")}</p>
        ) : null}
      </fieldset>
      {unsupportedResidence ? <p role="alert" className="text-sm text-red-400">{L("この居住地からは登録できません")}</p> : null}
      {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
      {supportedUSState && !ageProof ? (
        <form onSubmitCapture={validateLength} method="post" onSubmit={onAgeCheck} className="space-y-3">
          <label className="block space-y-1 text-sm">
            <span>{t(shown, "register.dateOfBirth")}</span>
            <span className="block text-xs text-slate-300">{t(shown, "register.dateOfBirthHint")}</span>
            <Input name="date_of_birth" type="date" required disabled={pending} />
          </label>
          <Button type="submit" className="w-full" disabled={pending}>{t(shown, "register.verifyAge")}</Button>
        </form>
      ) : null}
      {country === "JP" || (supportedUSState && ageProof) ? (
      <form onSubmitCapture={validateLength} method="post" onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{t(shown, "register.email")}</span>
          <Input charLimit={254} type="email" autoComplete="email" aria-label={t(shown, "register.email")} placeholder={t(shown, "register.email")} {...form.register("email")} />
        </label>
        {form.formState.errors.email ? <p className="text-sm text-red-400">{form.formState.errors.email.message}</p> : null}
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{t(shown, "register.password")}</span>
          <Input type="password" autoComplete="new-password" aria-label={t(shown, "register.password")} placeholder={t(shown, "register.password")} {...form.register("password")} />
        </label>
        {form.formState.errors.password ? <p className="text-sm text-red-400">{form.formState.errors.password.message}</p> : null}
        <details className="space-y-2 text-sm">
          <summary className="cursor-pointer text-blue-300">{L("国外への個人情報の提供について")}</summary>
          <OverseasConsentNotice />
        </details>
        {country !== "US" ? (
          <label className="flex cursor-pointer items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-1 size-4 shrink-0 accent-blue-600"
              checked={agreed}
              onChange={(e) => setAgreed(e.target.checked)}
            />
            <ServiceConsentText variant="jp" />
          </label>
        ) : null}
        <label className="flex cursor-pointer items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1 size-4 shrink-0 accent-blue-600"
            checked={overseasAgreed}
            onChange={(e) => setOverseasAgreed(e.target.checked)}
          />
          <OverseasProvisionConsentText />
        </label>
        {country === "US" ? (
          <UsLegalConsentCheckboxes
            termsPrivacyChecked={usAgreed}
            healthChecked={usHealthAgreed}
            onTermsPrivacyChange={setUsAgreed}
            onHealthChange={setUsHealthAgreed}
            disabled={pending}
            showHealthConsent={healthConsentRequired}
          />
        ) : null}
        {captcha.widget}
        <Button type="submit" className="w-full" disabled={pending || !consentReady || !captcha.ready}>
          {t(shown, "register.submit")}
        </Button>
      </form>
      ) : null}
      {country === "JP" ? (
        <GoogleSignInButton
          nextPath="/me/profile?onboarding=1"
          label={t(shown, "register.google")}
          disabled={pending || !consentReady}
          onStart={() => {
            rememberOverseasConsent();
            rememberDocumentConsent();
            rememberGoogleJapanRegistration();
          }}
        />
      ) : null}
      <p className="text-sm">
        {t(shown, "register.hasAccount")} <Link href="/login" className="inline-block text-blue-400 transition active:scale-[0.98]">{t(shown, "register.login")}</Link>
      </p>
    </div>
  );
}
