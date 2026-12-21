"use client";
import { L } from "@/lib/i18n";

import { Button } from "@/components/ui/button";
import { revokeOtherSessions } from "@/lib/revoke-other-sessions";
import { createClient } from "@/lib/supabase";
import { useEffect, useState } from "react";

// パスワード変更・再設定・メールアドレス変更のあと、他の端末のログアウトに
// 失敗したときだけ出す警告と再試行（同種ミス M-3）。
// 変更自体の成功は妨げないが、失敗を成功と同じ表示にしない。
export function RevokeOthersNotice({ failed }: { failed: boolean }) {
  const [state, setState] = useState<"failed" | "retrying" | "done">("failed");
  // 次の変更でまた失敗したら、前回の「完了」を残さない。
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect -- 新しい失敗で前回の完了表示を消すため
    if (failed) setState("failed");
  }, [failed]);

  if (!failed) return null;
  if (state === "done") {
    return <p className="text-sm text-emerald-300">{L("他の端末ではログアウトしました。")}</p>;
  }

  async function retry() {
    const supabase = createClient();
    if (!supabase) return;
    setState("retrying");
    const ok = await revokeOtherSessions(supabase);
    setState(ok ? "done" : "failed");
  }

  return (
    <div className="space-y-2 rounded-xl border border-amber-400/40 bg-amber-500/15 p-3">
      <p className="text-sm text-slate-200">
        {L("他の端末ではまだログアウトできていません。心当たりのない端末が残っている可能性があるので、もう一度試してください。")}
      </p>
      <Button type="button" variant="secondary" disabled={state === "retrying"} onClick={() => void retry()}>
        {L("他の端末をログアウトする")}
      </Button>
    </div>
  );
}
