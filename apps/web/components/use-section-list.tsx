"use client";

import { useEffect, useState } from "react";
import { L } from "@/lib/i18n";

// load は useCallback で固定する。利用者が変わったときは前の一覧を表示しない。
export function useSectionList<T>(load: () => Promise<T[]>) {
  const [attempt, setAttempt] = useState(0);
  const [result, setResult] = useState<{
    load: typeof load;
    attempt: number;
    items: T[] | null;
  }>();

  useEffect(() => {
    let cancelled = false;
    load().then(
      (items) => { if (!cancelled) setResult({ load, attempt, items }); },
      () => { if (!cancelled) setResult({ load, attempt, items: null }); },
    );
    return () => { cancelled = true; };
  }, [load, attempt]);

  const items = result?.load === load && result.attempt === attempt ? result.items : undefined;
  const reload = () => setAttempt((n) => n + 1);
  function update(change: (items: T[]) => T[]) {
    setResult((prev) => prev?.load === load && prev.attempt === attempt && prev.items
      ? { ...prev, items: change(prev.items) }
      : prev);
  }
  return { items, reload, update };
}

export function SectionLoadStatus({ failed, reload, label }: {
  failed: boolean;
  reload: () => void;
  label: string;
}) {
  return (
    <div className="space-y-2 text-sm">
      <p className="font-bold">{label}</p>
      {failed ? (
        <>
          <p role="alert" className="text-red-400">{L("読み込めませんでした")}</p>
          <button type="button" className="min-h-11 underline" onClick={reload}>{L("再読み込み")}</button>
        </>
      ) : <p role="status">{L("読み込み中...")}</p>}
    </div>
  );
}
