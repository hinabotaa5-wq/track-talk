"use client";
import { validateLength } from "@/lib/validate-length";
import { L } from "@/lib/i18n";

import { useState, type FormEvent } from "react";
import { Lock, Trash2 } from "lucide-react";
import { Button } from "./ui/button";
import { Textarea } from "./ui/textarea";
import { apiFetch, apiErrorText } from "@/lib/api";
import { formatDate, todayInTokyo } from "@/lib/format";
import { useActionLock } from "@/lib/use-action-lock";
import { deleteConfirmOptions, useConfirm } from "@/components/confirm-dialog";
import { senseCheer, senseNoteMaxLength, senseNotePlaceholder, type SenseNote, type SenseNoteStats } from "@/lib/sense-notes";

function SenseNoteFields({ body, onBody }: { body: string; onBody: (v: string) => void }) {
  return (
    <div className="space-y-2">
      <label className="block">
        <span className="sr-only">{L("今日の練習で感じた感覚")}</span>
        <Textarea
          value={body}
          onChange={(e) => onBody(e.target.value)}
          placeholder={L(senseNotePlaceholder)}
          rows={4}
          charLimit={senseNoteMaxLength}
        />
      </label>
      <p className="text-sm text-slate-200">{L("日付")}{" "}<time dateTime={todayInTokyo()}>{formatDate(todayInTokyo())}</time>
      </p>
    </div>
  );
}

// 今日の感覚を書く欄。書けるのはその日の分だけ(1日に1つ)。書けたら、ねぎらいの言葉を出す。
export function SenseNoteComposer({
  token,
  writtenToday,
  streak,
  onCreated,
}: {
  token: string | null;
  writtenToday: boolean;
  streak: number;
  onCreated: (note: SenseNote, stats: SenseNoteStats) => void;
}) {
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const [cheer, setCheer] = useState<string | null>(null);
  const lock = useActionLock();

  async function onSubmit(e: FormEvent) {
    e.preventDefault();
    const text = body.trim();
    if (!text) {
      setError(L("感じたことをひとこと書いてください"));
      return;
    }
    if ([...text].length > senseNoteMaxLength) {
      setError(L("{senseNoteMaxLength}文字までです", { senseNoteMaxLength }));
      return;
    }
    if (!lock.acquire()) return;
    setError("");
    try {
      const res = await apiFetch<{ note: SenseNote; stats: SenseNoteStats }>("/v1/me/sense-notes", {
        method: "POST",
        token,
        body: JSON.stringify({ body: text }),
      });
      setBody("");
      setCheer(senseCheer(res.stats));
      onCreated(res.note, res.stats);
    } catch (err) {
      setError(apiErrorText(err, L("保存できませんでした")));
    } finally {
      lock.release();
    }
  }

  if (cheer) {
    return (
      <div role="status" className="sense-cheer space-y-3 rounded-xl border border-sky-300/40 bg-sky-950/40 p-4 text-center">
        <p className="text-sm text-sky-100/90">{cheer}</p>
      </div>
    );
  }

  if (writtenToday) {
    return (
      <p className="rounded-xl border border-white/15 bg-white/8 p-3 text-center text-sm text-slate-200">
        {senseCheer({ streak })}
      </p>
    );
  }

  return (
    <form onSubmitCapture={validateLength} onSubmit={onSubmit} className="space-y-2">
      <SenseNoteFields body={body} onBody={setBody} />
      {error ? <p className="text-sm text-red-300">{error}</p> : null}
      <div className="flex items-center justify-between gap-3">
        <p className="flex items-center gap-1 text-xs text-slate-300">
          <Lock className="size-3.5" aria-hidden />{L("あなただけに見えます")}</p>
        <Button type="submit" disabled={lock.pending}>
          {lock.pending ? L("ためています…") : L("感覚をためる")}
        </Button>
      </div>
    </form>
  );
}

// 一覧の1件。書いたときの感覚をそのまま残すため、あとから直せない(消すことはできる)。
export function SenseNoteItem({
  note,
  token,
  onDeleted,
}: {
  note: SenseNote;
  token: string | null;
  onDeleted: (id: string, stats: SenseNoteStats) => void;
}) {
  const lock = useActionLock();
  const confirmDialog = useConfirm();
  const [deleteError, setDeleteError] = useState("");

  async function remove() {
    if (!(await confirmDialog(deleteConfirmOptions(L("この感覚メモ"))))) return;
    if (!lock.acquire()) return;
    try {
      const res = await apiFetch<{ stats: SenseNoteStats }>(`/v1/me/sense-notes/${note.id}`, { method: "DELETE", token });
      setDeleteError("");
      onDeleted(note.id, res.stats);
    } catch (err) {
      setDeleteError(apiErrorText(err, L("削除できませんでした")));
      lock.release();
    }
  }

  return (
    <div className="flex items-start gap-3 rounded-xl border border-white/20 glass bg-white/10 p-3">
      <div className="min-w-0 flex-1 space-y-1.5">
        {note.event_label ? (
          <span className="inline-block rounded-full border border-sky-300/40 bg-sky-400/15 px-2.5 py-0.5 text-xs font-semibold text-sky-100">
            {L(note.event_label)}
          </span>
        ) : null}
        <p className="whitespace-pre-wrap break-words text-sm leading-relaxed text-slate-100">{note.body}</p>
        {deleteError && <p role="alert" className="text-sm text-red-400">{deleteError}</p>}
      </div>
      <div className="flex shrink-0 gap-1">
        <button
          type="button"
          onClick={remove}
          disabled={lock.pending}
          aria-label={L("削除")}
          className="inline-flex size-9 items-center justify-center rounded-full text-red-300 transition hover:bg-red-950/40 active:scale-[0.98] disabled:opacity-50"
        >
          <Trash2 className="size-4" aria-hidden />
        </button>
      </div>
    </div>
  );
}

export function SenseNoteStatsRow({ stats }: { stats: SenseNoteStats }) {
  const items = [
    { label: L("連続"), value: stats.streak, unit: L("日") },
    { label: L("これまでの数"), value: stats.total, unit: L("個") },
  ];
  return (
    <dl className="grid grid-cols-2 gap-2">
      {items.map((item) => (
        <div key={item.label} className="rounded-xl border border-white/15 bg-white/8 px-2 py-2 text-center">
          <dt className="text-xs text-slate-300">{item.label}</dt>
          <dd className="font-bold text-slate-50">
            <span className="text-xl tabular-nums">{item.value}</span>
            <span className="ml-0.5 text-xs font-medium text-slate-300">{item.unit}</span>
          </dd>
        </div>
      ))}
    </dl>
  );
}
