"use client";

import { useState } from "react";
import { useConfirm } from "@/components/confirm-dialog";
import { Button } from "@/components/ui/button";
import { ApiRequestError, apiErrorText, apiFetch } from "@/lib/api";
import type { AdminReport } from "@/lib/types";

// 保存期間を過ぎたものの削除が、未対応の通報で止まっている種別は、
// 終えたあとに消える対象になることを確認文で伝える（本体 #1555）。
const retentionNotes: Partial<Record<AdminReport["target_type"], string>> = {
  coaching_message: "保存期間を過ぎたやりとりは、このあと消える対象になります。",
  coaching_consultation: "保存期間を過ぎた相談と動画は、このあと消える対象になります。",
  review_response: "保存期間を過ぎた添削の動画は、このあと消える対象になります。",
};

// 通報の対応を終えるボタン。全対象種別で出し、対象が削除済みでも出す。
// 非表示とは独立した操作で、終えても対象の表示・非表示は変わらない。
export function ReportCloseActions({
  report,
  token,
  onClosed,
}: {
  report: AdminReport;
  token: string | null;
  onClosed?: () => void;
}) {
  const [done, setDone] = useState(false);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const confirmDialog = useConfirm();

  if (report.status !== "open") return null;

  async function close() {
    if (pending || done) return;
    const note = retentionNotes[report.target_type];
    const ok = await confirmDialog({
      title: "この通報の対応を終えますか？",
      body: `画面からは未対応に戻せません。${note ?? ""}`,
      confirmLabel: "対応を終える",
    });
    if (!ok) return;
    setPending(true);
    setError("");
    try {
      await apiFetch(`/v1/admin/reports/${report.id}/close`, { method: "POST", token });
      setDone(true);
      onClosed?.();
    } catch (err) {
      if (err instanceof ApiRequestError && err.status === 404) {
        // 一覧に出ている通報が消えていることは実質ないので、404 は
        // 別の画面・タブで既に終えていた（もう未対応でない）と読む。
        setDone(true);
        setNotice("すでに終えています");
        onClosed?.();
      } else {
        setError(apiErrorText(err, "対応を終えられませんでした"));
      }
    } finally {
      setPending(false);
    }
  }

  return (
    <>
      {done ? null : (
        <Button type="button" variant="secondary" disabled={pending} onClick={() => void close()} className="px-3 py-1.5 text-xs">
          対応を終える
        </Button>
      )}
      {notice ? <span className="text-sm text-slate-300">{notice}</span> : null}
      {error ? (
        <span role="alert" className="text-sm text-red-400">
          {error}
        </span>
      ) : null}
    </>
  );
}
