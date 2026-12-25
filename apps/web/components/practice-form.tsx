"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { useState, type FormEvent } from "react";
import { loginPathFrom } from "@/lib/safe-next";
import { useRouter } from "next/navigation";
import { practiceSchema } from "@/lib/validators";
import { appEvents } from "@/lib/practice-events";
import { PREFECTURES } from "@/lib/prefectures";
import { Input } from "./ui/input";
import { Textarea } from "./ui/textarea";
import { Button } from "./ui/button";
import { SubmittingProgress } from "./submitting-progress";
import type { Post } from "@/lib/types";
import { apiFetch, apiErrorText } from "@/lib/api";
import { fromJstInput, toJstInput } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import { usePostRequestKey } from "@/lib/use-post-request-key";
import { clearHomeFeeds } from "@/lib/home-feed-cache";
import { useAuth } from "./auth-provider";

const fieldClass = "mt-1";
const selectClass =
  "mt-1 w-full rounded-md border border-white/25 glass bg-white/10 px-3 py-2 text-base text-slate-100 outline-none focus:border-blue-400";

export function PracticeForm({ initial, returnTo }: { initial?: Post; returnTo?: "me" }) {
  const { token, session } = useAuth();
  const router = useRouter();
  const practice = initial?.practice;
  const [venue, setVenue] = useState(practice?.venue ?? "");
  const [startsAt, setStartsAt] = useState(practice ? toJstInput(practice.starts_at) : "");
  const [event, setEvent] = useState(practice?.event ?? "");
  const [prefecture, setPrefecture] = useState(practice?.prefecture ?? "");
  const [capacity, setCapacity] = useState(practice ? String(practice.capacity) : "");
  const [body, setBody] = useState(initial?.body ?? "");
  const [error, setError] = useState("");
  const { pending: submitting, acquire, release } = useActionLock();
  const postRequestKey = usePostRequestKey();

  async function onSubmit(formEvent: FormEvent) {
    formEvent.preventDefault();
    if (!session) {
      router.push(loginPathFrom(window.location));
      return;
    }
    setError("");
    const parsed = practiceSchema.safeParse({
      venue,
      starts_at: startsAt,
      event,
      prefecture,
      capacity: Number(capacity),
      body,
    });
    if (!parsed.success) {
      setError(parsed.error.issues[0]?.message ?? L("入力を確認してください"));
      return;
    }
    const when = fromJstInput(parsed.data.starts_at);
    if (Number.isNaN(when.getTime())) {
      setError(L("練習日時を入力してください"));
      return;
    }
    if (when.getTime() <= Date.now()) {
      setError(L("練習日時は現在より後にしてください"));
      return;
    }
    if (!acquire()) return;
    try {
      const payload = {
        kind: "practice",
        body: parsed.data.body,
        venue: parsed.data.venue,
        starts_at: when.toISOString(),
        event: parsed.data.event,
        event_other: "",
        prefecture: parsed.data.prefecture,
        capacity: parsed.data.capacity,
      };
      const post = initial
        ? await apiFetch<Post>(`/v1/posts/${initial.id}`, {
            method: "PATCH",
            token,
            body: JSON.stringify(payload),
          })
        : await apiFetch<Post>("/v1/posts", {
            method: "POST",
            token,
            body: JSON.stringify({ ...payload, request_key: postRequestKey() }),
          });
      clearHomeFeeds();
      // 編集のあとは編集画面を履歴から外し、ヘッダーの戻るで編集画面に戻らないようにする。
      (initial ? router.replace : router.push)(initial ? (returnTo === "me" ? `/posts/${post.id}?from=me` : `/posts/${post.id}`) : "/");
    } catch (e) {
      setError(apiErrorText(e, L("保存に失敗しました")));
      release();
    }
  }

  return (
    <form onSubmitCapture={validateLength} onSubmit={onSubmit} className="space-y-4">
      <label className="block text-sm font-medium">{L("都道府県")}<select className={selectClass} value={prefecture} onChange={(e) => setPrefecture(e.target.value)}>
          <option value="">{L("選んでください")}</option>
          {PREFECTURES.map((item) => (
            <option key={item.code} value={item.code}>
              {item.name}
            </option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">{L("練習場所")}<Input
          className={fieldClass}
          charLimit={80}
          placeholder={L("〇〇競技場")}
          value={venue}
          onChange={(e) => setVenue(e.target.value)}
        />
      </label>
      <label className="block min-w-0 text-sm font-medium">{L("練習日時")}<span className="mt-1 grid grid-cols-[minmax(0,1fr)]">
          <Input
            className="block w-full min-w-0 max-w-full"
            type="datetime-local"
            value={startsAt}
            min={toJstInput(new Date().toISOString())}
            onChange={(e) => setStartsAt(e.target.value)}
          />
        </span>
      </label>
      <label className="block text-sm font-medium">{L("種目")}<select className={selectClass} value={event} onChange={(e) => setEvent(e.target.value)}>
          <option value="">{L("選んでください")}</option>
          {appEvents.map((item) => (
            <option key={item.value} value={item.value}>
              {item.label}
            </option>
          ))}
        </select>
      </label>
      <label className="block text-sm font-medium">{L("募集人数")}<Input
          className={fieldClass}
          type="number"
          inputMode="numeric"
          min={1}
          max={99}
          placeholder="3"
          value={capacity}
          onChange={(e) => setCapacity(e.target.value)}
        />
      </label>
      <label className="block text-sm font-medium">{L("詳細")}<Textarea rows={8} className="mt-1" charLimit={2000} value={body} onChange={(e) => setBody(e.target.value)} />
      </label>
      {submitting ? <SubmittingProgress label={initial ? L("投稿を更新しています") : L("投稿を送信しています")} /> : null}
      {error ? <p className="text-sm text-red-400">{error}</p> : null}
      <Button type="submit" className="w-full" disabled={submitting}>
        {submitting ? (initial ? L("更新しています") : L("送っています")) : initial ? L("更新する") : L("投稿する")}
      </Button>
    </form>
  );
}
