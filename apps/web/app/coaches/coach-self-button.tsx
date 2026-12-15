"use client";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { useEffect, useState } from "react";
import { GraduationCap, PersonStanding } from "lucide-react";
import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";

// 一覧の右上に置く選手・コーチへの入口。運営者決定（2026-11-14／2026-11-17）で、ログイン状態・応募有無によらず常時出す。
// 円ボタンの中にアイコンと文字ラベル（選手／コーチ）を縦に置き、アイコンだけでは分からない形にしない。暗い円背景＋水色アイコン＋白ラベル（本体 #1876）。既定は 44px（size-11・アイコン size-5）で、コーチ一覧はこの形。
// 運営者決定（2026-12-05、本体 #1274）：特集ページだけ large 指定で 56px（size-14・アイコン size-7）に大きくする。件数バッジ・遷移先・ラベルは両形とも同じ。
// 未ログインで押した場合は遷移先（/player・/coach）側のガードでログイン画面へ出る。応募状態などの取得はしない。
// 運営者決定（2026-11-17、本体 #891）：自分が対応しないと進まない用事があるときだけ、その件数を円の右上にバッジで出す。
// 通知ベルの未読数とは別系統で、件数は GET /v1/me/coaching/action-counts（ログイン中だけ取得）。取得に失敗したらバッジを出さないだけ。
const circleButtonClassRest =
  "shrink-0 flex-col gap-0.5 items-center justify-center rounded-full border border-slate-600/60 bg-slate-800 text-white transition hover:border-sky-400/60 hover:bg-slate-700 active:scale-[0.98]";
// 円の大きさだけを切り替える（本体 #1252）。サイズ以外のクラスは両形で同一・同一順序。
const circleButtonClass = "relative inline-flex size-11 " + circleButtonClassRest;
const circleButtonClassLarge = "relative inline-flex size-14 " + circleButtonClassRest;
const iconClass = "size-5 shrink-0 text-sky-400";
const iconClassLarge = "size-7 shrink-0 text-sky-400";

type ActionCounts = { player_count: number; coach_count: number };

// ベルのバッジと同じ規則：100 以上は「99+」。
function badgeText(count: number) {
  if (count > 99) return "99+";
  return String(count);
}

function validCount(value: unknown) {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? Math.floor(value) : 0;
}

function CountBadge({ count }: { count: number }) {
  if (count < 1) return null;
  return (
    <span
      aria-hidden
      className="pointer-events-none absolute -right-1 -top-1 flex min-w-5 items-center justify-center rounded-full bg-red-600 px-1 text-xs font-bold leading-5 text-pure-white"
    >
      {badgeText(count)}
    </span>
  );
}

const noCounts = { player: 0, coach: 0 };

export function CoachSelfButton({ large = false }: { large?: boolean }) {
  const { session, token } = useAuth();
  // 本体 #1009：件数は「どの利用者の分か」と組で持ち、表示中の利用者と一致するときだけ出す。
  // キーは利用者 ID（session がなければ token）。同じ利用者の token 更新では消さずに取り直す。
  const userKey = token ? session?.user?.id ?? token : null;
  const [loaded, setCounts] = useState<{ key: string | null; player: number; coach: number }>({ key: null, ...noCounts });
  // ログアウト・利用者の切替直後は、前の件数を残さない。
  const counts = userKey && loaded.key === userKey ? loaded : noCounts;

  useEffect(() => {
    // 未ログインでは取得せず、バッジも出さない。
    if (!token || !userKey) return;
    let alive = true;
    const load = () => {
      apiFetch<ActionCounts>("/v1/me/coaching/action-counts", { token })
        .then((data) => {
          if (alive) setCounts({ key: userKey, player: validCount(data?.player_count), coach: validCount(data?.coach_count) });
        })
        // 失敗してもエラーは出さない。バッジを出さないだけで、遷移も妨げない。
        .catch(() => {
          if (alive) setCounts({ key: userKey, ...noCounts });
        });
    };
    const refresh = () => {
      if (document.visibilityState === "visible") load();
    };
    // 履歴キャッシュ（bfcache）から戻ったときも取り直す（本体 #1009）。
    const restored = (event: PageTransitionEvent) => {
      if (event.persisted) load();
    };
    load();
    document.addEventListener("visibilitychange", refresh);
    window.addEventListener("focus", refresh);
    window.addEventListener("pageshow", restored);
    return () => {
      alive = false;
      document.removeEventListener("visibilitychange", refresh);
      window.removeEventListener("focus", refresh);
      window.removeEventListener("pageshow", restored);
    };
  }, [token, userKey]);

  const playerLabel = counts.player > 0 ? L("選手（未対応{count}件）", { count: counts.player }) : L("選手");
  const coachLabel = counts.coach > 0 ? L("コーチ（未対応{count}件）", { count: counts.coach }) : L("コーチ");
  const circleClass = large ? circleButtonClassLarge : circleButtonClass;
  const icon = large ? iconClassLarge : iconClass;
  return (
    <div className="flex items-center gap-2">
      <Link href="/player" aria-label={playerLabel} className={circleClass}>
        <PersonStanding className={icon} aria-hidden />
        <span className="text-[10px] font-semibold leading-none tracking-tight text-white">{L("選手")}</span>
        <CountBadge count={counts.player} />
      </Link>
      <Link href="/coach" aria-label={coachLabel} className={circleClass}>
        <GraduationCap className={icon} aria-hidden />
        <span className="text-[10px] font-semibold leading-none tracking-tight text-white">{L("コーチ")}</span>
        <CountBadge count={counts.coach} />
      </Link>
    </div>
  );
}
