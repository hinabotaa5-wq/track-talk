"use client";

import { FormError } from "@/components/form-error";
import { PageLoading } from "@/components/page-loading";
import { GateSignOutButton } from "@/components/gate-sign-out-button";
import Link from "next/link";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { t, L } from "@/lib/i18n";
import { useLocale } from "@/components/locale-provider";
import { appEvents } from "@/lib/practice-events";
import { birthYearMissing, profileEvents, profileIncomplete } from "@/lib/profile-gate";
import { takePostOnboardingNext } from "@/lib/post-onboarding-next";
import { trackEvent } from "@/lib/analytics";
import { isReservedNickname, reservedNicknameMessage } from "@/lib/reserved-nickname";
import { birthYearError, currentJstYear, nicknameSchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import type { z } from "zod";

export default function ProfilePage() {
  const { session, token, profile, loading, refreshProfile } = useAuth();
  // 表示言語はブラウザ言語の自動判定（運営者決定 2026-11-13）。UIからは変えられない。
  // 登録直後（オンボーディング中）の確定時に、その時点の自動判定結果をアカウントの初期値として保存する。
  const locale = useLocale();
  const router = useRouter();
  const [message, setMessage] = useState("");
  const [error, setError] = useState("");
  // 生まれた年（本体 #1045）。年の情報がまだない人にだけ欄を出し、登録したら二度と出さない。
  const [birthYear, setBirthYear] = useState("");
  const [birthYearMessage, setBirthYearMessage] = useState("");
  const form = useForm<z.infer<typeof nicknameSchema>>({
    resolver: zodResolver(nicknameSchema),
    defaultValues: { nickname: "", events: [] },
  });
  const nickname = useWatch({ control: form.control, name: "nickname" });
  const events = useWatch({ control: form.control, name: "events" });
  const eventsMessage = form.formState.errors.events?.message;
  const hasProfileEvents = profileEvents(profile).length > 0;
  const overLimit = Array.from(nickname).length > 10;

  useEffect(() => {
    if (!loading && !session) router.replace("/login?next=/me/profile");
  }, [loading, session, router]);

  // 決め終えた人を初回の行き先へ送る処理（onSubmit）と、下の「?onboarding を外す」処理が競合しないための印。
  const [leavingAfterOnboarding, setLeavingAfterOnboarding] = useState(false);

  // 完成済みの人が「?onboarding=1」付きで開いたときは、ヘッダーが消えて出口が無くなる（UX-1）。
  // クエリを外した通常のプロフィール画面に置き換え、ヘッダーを出す。未完成の人は初回の流れなので、そのまま残す。
  useEffect(() => {
    if (loading || !profile || leavingAfterOnboarding || profileIncomplete(profile)) return;
    if (new URLSearchParams(window.location.search).has("onboarding")) router.replace("/me/profile");
  }, [loading, profile, leavingAfterOnboarding, router]);

  useEffect(() => {
    if (!profile) return;
    form.reset({
      nickname: profile.nickname ?? "",
      events: profileEvents(profile),
    });
  }, [profile, form]);

  async function onSubmit(values: z.infer<typeof nicknameSchema>) {
    if (!token) return;
    setMessage("");
    setError("");
    if (!profile?.is_admin && values.nickname !== profile?.nickname && isReservedNickname(values.nickname)) {
      form.setError("nickname", { type: "reserved", message: reservedNicknameMessage });
      return;
    }
    // ニックネーム・種目・生まれた年のどれかがまだの人が決め終えたら、ほかの画面へ進めるのでホームへ送る。
    const firstTime = profileIncomplete(profile);
    // 表示言語の初期値は、ニックネームか種目がまだの登録直後だけ保存する（年だけがまだの既存の人は変えない）。
    const onboarding = !profile?.nickname?.trim() || !hasProfileEvents;
    const needsYear = birthYearMissing(profile);
    setBirthYearMessage("");
    if (needsYear) {
      const problem = birthYearError(birthYear);
      if (problem) {
        setBirthYearMessage(problem);
        return;
      }
    }
    const body: Record<string, unknown> = { ...values };
    if (onboarding) body.locale = locale;
    if (needsYear) body.birth_year = Number(birthYear);
    try {
      await apiFetch("/v1/me", {
        method: "PATCH",
        token,
        body: JSON.stringify(body),
      });
      if (firstTime) {
        trackEvent("onboarding_completed");
        setLeavingAfterOnboarding(true);
      }
      await refreshProfile();
      if (firstTime) {
        router.replace(takePostOnboardingNext() ?? "/coaching");
        return;
      }
      setMessage(t(locale, "profile.saved"));
    } catch (e) {
      if (e instanceof ApiRequestError && e.code === "nickname_reserved") {
        form.setError("nickname", { type: "reserved", message: e.message });
        return;
      }
      if (e instanceof ApiRequestError && e.fields?.birth_year) {
        setBirthYearMessage(e.fields.birth_year);
        return;
      }
      if (e instanceof ApiRequestError && e.fields?.events) {
        form.setError("events", { type: "server", message: e.fields.events });
        return;
      }
      setError(e instanceof ApiRequestError ? e.message : L("更新に失敗しました。"));
    }
  }

  const incomplete = profileIncomplete(profile);
  const askBirthYear = birthYearMissing(profile);
  // ニックネームと種目は決めてあり、生まれた年だけがまだの人（以前から使っている人）。
  const onlyBirthYear = askBirthYear && !!profile?.nickname?.trim() && hasProfileEvents;
  // 生まれた年の選択肢（本体 #1205）。API と同じく日本時間の今年から 1900 までの降順。
  const birthYearOptions = askBirthYear ? Array.from({ length: currentJstYear() - 1900 + 1 }, (_, i) => String(currentJstYear() - i)) : [];

  if (loading || !session) {
    return <PageLoading screen label={t(locale, "common.loading")} />;
  }

  return (
    <div className="mx-auto max-w-md space-y-4">
      <h1 className="text-2xl font-bold">{onlyBirthYear ? t(locale, "profile.birthYearTitle") : incomplete ? t(locale, "profile.onboardingTitle") : t(locale, "profile.settingsTitle")}</h1>
      {onlyBirthYear ? <p className="text-sm text-slate-200">{t(locale, "profile.birthYearOnlyHint")}</p> : incomplete ? <p className="text-sm text-slate-200">{t(locale, "profile.onboardingHint")}</p> : null}
      <form onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <Input placeholder={t(locale, "profile.nickname")} aria-label={t(locale, "profile.nickname")} {...form.register("nickname")} />
        {overLimit ? (
          <FormError message={L("10文字以内で入力してください")} />
        ) : form.formState.errors.nickname ? (
          <p role="alert" className="text-sm text-red-400">{form.formState.errors.nickname.message}</p>
        ) : null}
        <fieldset
          className="min-w-0 space-y-1"
          aria-describedby={eventsMessage ? "profile-events-hint profile-events-error" : "profile-events-hint"}
        >
          <legend className="text-sm font-medium">{t(locale, "profile.event")}</legend>
          <p id="profile-events-hint" className="text-xs text-slate-300">{L("複数選べます")}</p>
          <div className="flex flex-wrap gap-2">
            {appEvents.map(({ value, label }) => {
              const selected = events.includes(value);
              return (
                <button
                  key={value}
                  type="button"
                  aria-pressed={selected}
                  onClick={() => form.setValue("events", selected ? events.filter((event) => event !== value) : [...events, value], {
                    shouldValidate: form.formState.isSubmitted,
                  })}
                  className={`rounded-full border px-3 py-1.5 text-sm transition active:scale-[0.98] ${
                    selected ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"
                  }`}
                >
                  {label}
                </button>
              );
            })}
          </div>
          {eventsMessage ? <p id="profile-events-error" role="alert" className="text-sm text-red-400">{eventsMessage}</p> : null}
        </fieldset>
        {askBirthYear ? (
          <div className="space-y-1">
            <label className="block text-sm font-medium">
              {t(locale, "profile.birthYear")}
              <select
                name="birth_year"
                className="mt-1 w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none focus:border-blue-400"
                autoComplete="bday-year"
                value={birthYear}
                onChange={(e) => setBirthYear(e.target.value)}
                aria-invalid={birthYearMessage ? true : undefined}
              >
                <option value="" className="text-slate-900">
                  {t(locale, "profile.birthYearPlaceholder")}
                </option>
                {birthYearOptions.map((year) => (
                  <option key={year} value={year} className="text-slate-900">
                    {year}
                  </option>
                ))}
              </select>
            </label>
            <p className="text-xs text-slate-300">{t(locale, "profile.birthYearHint")}</p>
            {birthYearMessage ? <p role="alert" className="text-sm text-red-400">{birthYearMessage}</p> : null}
          </div>
        ) : null}
        <FormError message={error} />
        {message ? <p className="text-sm text-emerald-400">{message}</p> : null}
        <Button type="submit" className="w-full" disabled={form.formState.isSubmitting}>
          {t(locale, "common.save")}
        </Button>
      </form>
      {/* 登録が済むまでヘッダーが出ず、ほかの画面にも進めないので、この画面に出口を置く（全体監査 #1418）。 */}
      {incomplete ? (
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2" data-testid="profile-gate-exits">
          <GateSignOutButton />
          <Link href="/me/delete" className="text-sm text-slate-400 underline transition active:scale-[0.98]">{L("退会の手続き")}</Link>
        </div>
      ) : null}
    </div>
  );
}
