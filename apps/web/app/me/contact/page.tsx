"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";
import { ListTruncationNote, LoadError } from "@/components/load-error";

import { useAuth } from "@/components/auth-provider";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { apiFetch, apiErrorText } from "@/lib/api";
import { formatDateTime } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import type { Inquiry, Meta } from "@/lib/types";
import { inquiryCategories, inquiryCategoryLabels, inquirySchema } from "@/lib/validators";
import { zodResolver } from "@hookform/resolvers/zod";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useForm, useWatch } from "react-hook-form";
import type { z } from "zod";

type Values = z.infer<typeof inquirySchema>;

export default function ContactPage() {
  const { session, token, loading } = useAuth();
  const router = useRouter();
  const [inquiries, setInquiries] = useState<Inquiry[]>([]);
  const [historyTotal, setHistoryTotal] = useState<number | null>(null);
  const [historyError, setHistoryError] = useState("");
  const [historyAttempt, setHistoryAttempt] = useState(0);
  const [error, setError] = useState("");
  const [sentTo, setSentTo] = useState("");
  const { pending, acquire, release } = useActionLock();
  const form = useForm<Values>({
    resolver: zodResolver(inquirySchema),
    defaultValues: { category: "bug", email: "", subject: "", body: "" },
  });

  // 特商法の表記のページから来たときは、開示請求を選んだ状態にする。
  // 依頼詳細から来たときは、依頼IDを件名・本文に初期入力して紐づける（本体 #2282。
  // UUID形式のときだけ受ける。編集・削除は自由）。
  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    if (params.get("category") === "disclosure") {
      form.setValue("category", "disclosure");
    }
    const requestID = params.get("request")?.trim() ?? "";
    if (/^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/.test(requestID)) {
      if (!form.getValues("subject")) form.setValue("subject", L("依頼についての問い合わせ"));
      if (!form.getValues("body")) form.setValue("body", L("対象の依頼ID: {id}\n\n", { id: requestID }));
    }
  }, [form]);

  // 返信先はログイン中メールを初期入力する（本体 #2282。変更は自由）。
  const sessionEmail = session?.user?.email ?? "";
  useEffect(() => {
    if (sessionEmail && !form.getValues("email")) form.setValue("email", sessionEmail);
  }, [form, sessionEmail]);

  useEffect(() => {
    if (!loading && !session) {
      const here = window.location.pathname + window.location.search;
      router.replace(`/login?next=${encodeURIComponent(here)}`);
    }
  }, [loading, session, router]);

  // 送信履歴は最新50件まで。全件数がそれを超えるときは打ち切りを出す（下の注記）。
  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    apiFetch<{ inquiries: Inquiry[]; meta: Meta }>("/v1/me/inquiries?per_page=50", { token })
      .then((d) => {
        if (cancelled) return;
        setHistoryError("");
        setHistoryTotal(typeof d.meta?.total === "number" ? d.meta.total : null);
        setInquiries((current) => {
          const shown = new Set(current.map((inquiry) => inquiry.id));
          return [...current, ...(d.inquiries ?? []).filter((inquiry) => !shown.has(inquiry.id))];
        });
      })
      .catch(() => {
        if (!cancelled) setHistoryError(L("送信履歴の取得に失敗しました"));
      });
    return () => {
      cancelled = true;
    };
  }, [token, historyAttempt]);

  const replyEmail = useWatch({ control: form.control, name: "email" });

  async function onSubmit(values: Values) {
    if (!acquire()) return;
    setError("");
    setSentTo("");
    try {
      const created = await apiFetch<Inquiry>("/v1/me/inquiries", {
        method: "POST",
        token,
        body: JSON.stringify(values),
      });
      setInquiries((current) => [created, ...current]);
      setHistoryTotal((current) => (current === null ? current : current + 1));
      form.reset({ category: values.category, email: values.email, subject: "", body: "" });
      // 返信がどの宛先へ行くかを、送信直後にも明示する。
      setSentTo(created.contact_email ?? values.email);
    } catch (err) {
      setError(apiErrorText(err, L("送信に失敗しました")));
    } finally {
      release();
    }
  }

  if (loading || !session) {
    return <PageLoading screen label={L("読み込み中...")} />;
  }

  return (
    <div className="mx-auto max-w-md space-y-8">
      <div className="space-y-2">
        <h1 className="text-2xl font-bold">{L("お問い合わせ")}</h1>
        <p className="text-sm text-slate-200">{L("不具合やアカウントの相談を運営へ送れます。")}</p>
      </div>
      <form onSubmitCapture={validateLength} onSubmit={form.handleSubmit(onSubmit)} className="space-y-3">
        <label className="block space-y-1 text-sm">
          <span className="text-slate-300">{L("種類")}</span>
          <select
            className="w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none focus:border-blue-400"
            {...form.register("category")}
          >
            {/* 開示請求は、特商法の表記のページを公開しているので常に選べる。 */}
            {inquiryCategories.map((category) => (
              <option key={category} value={category}>
                {inquiryCategoryLabels[category]}
              </option>
            ))}
          </select>
        </label>
        <Input charLimit={254} type="email" autoComplete="email" placeholder={L("返信先のメールアドレス")} aria-label={L("返信先のメールアドレス")} aria-invalid={form.formState.errors.email ? true : undefined} {...form.register("email")} />
        {replyEmail?.trim() ? (
          <p className="text-xs text-slate-300">{L("返信は {email} へ送ります。送信前に確認してください。", { email: replyEmail.trim() })}</p>
        ) : null}
        {form.formState.errors.email ? (
          <p role="alert" className="text-sm text-red-400">{form.formState.errors.email.message}</p>
        ) : null}
        <Input charLimit={80} placeholder={L("件名")} aria-label={L("件名")} aria-invalid={form.formState.errors.subject ? true : undefined} {...form.register("subject")} />
        {form.formState.errors.subject ? (
          <p role="alert" className="text-sm text-red-400">{form.formState.errors.subject.message}</p>
        ) : null}
        <Textarea charLimit={2000} rows={6} placeholder={L("内容")} aria-label={L("内容")} aria-invalid={form.formState.errors.body ? true : undefined} {...form.register("body")} />
        {form.formState.errors.body ? (
          <p role="alert" className="text-sm text-red-400">{form.formState.errors.body.message}</p>
        ) : null}
        {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
        {sentTo ? <p className="text-sm text-blue-400">{L("送信しました。返信は {email} へ送ります。", { email: sentTo })}</p> : null}
        <Button type="submit" className="w-full" disabled={pending}>{L("送信")}</Button>
      </form>
      <section className="space-y-3">
        <h2 className="text-lg font-semibold">{L("送信履歴")}</h2>
        {historyError ? (
          <LoadError message={historyError} onRetry={() => { setHistoryError(""); setHistoryAttempt((value) => value + 1); }} />
        ) : null}
        <ListTruncationNote shown={inquiries.length} total={historyTotal} />
        {!historyError && inquiries.length === 0 ? (
          <p className="text-sm text-slate-200">{L("まだお問い合わせはありません")}</p>
        ) : (
          <ul className="space-y-3">
            {inquiries.map((item) => (
              <li key={item.id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3">
                <p className="text-xs text-slate-200">
                  {inquiryCategoryLabels[item.category]} · {formatDateTime(item.created_at)}
                </p>
                <p className="font-medium">{item.subject}</p>
                <p className="text-xs text-slate-300">{item.contact_email ? L("返信先: {email}", { email: item.contact_email }) : L("返信先: 登録なし")}</p>
                <p className="whitespace-pre-wrap text-sm text-slate-300">{item.body}</p>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}
