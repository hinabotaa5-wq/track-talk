"use client";
import { L } from "@/lib/i18n";

import { usePathname } from "next/navigation";
import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { profileGateRedirecting } from "@/lib/profile-gate";
import { TrackLanesMark } from "@/components/app-icon-mark";

// 起動画面の背景。テーマ(globals.css の --background)には連動させず、白で固定する。
// 表示中にテーマ(data-theme や端末のダークモード)が切り替わっても、背景の色が変わらないようにするため(本体 #1280)。
// manifest の background_color と iOS の起動画像の背景も同じ白で、OSの起動画面からアプリ内の起動画面へ
// 切り替わるときにも色が変わらない。ダーク表示は起動画面が消えたあとのコンテンツから効く。
export const startupSplashBackground = "#ffffff";
// 閉じるときのフェードの長さ。globals.css の transition と合わせる。
const fadeMs = 400;

// 初期HTMLにも含め、JavaScriptの読み込み中からロゴを表示する。
// ルートレイアウトに置くので、アプリ内のタブ移動では表示し直さない。
export function StartupSplash() {
  const { sessionLoading, profile } = useAuth();
  const pathname = usePathname();
  // ログインの確認(セッションの確定)が済んだら閉じる。プロフィール(/v1/me)の取得完了は待たない(本体 #1165)。
  // 登録したばかりでニックネームや同意がまだの人は、プロフィールが届いていて ProfileGate が決める画面へ移す
  // 前提の間は閉じない(ホームが一瞬見えてから移るのを防ぐ)。移れなかったときも、下の10秒で閉じる。
  // プロフィールがまだ届かないうちに閉じた場合は、届いたあと ProfileGate がすぐ移す。
  const holding = profileGateRedirecting(pathname, profile);
  const [phase, setPhase] = useState<"shown" | "leaving" | "gone">("shown");

  useEffect(() => {
    // 認証通信が失敗しても画面全体をふさぎ続けない。
    const timeout = window.setTimeout(() => setPhase((p) => (p === "shown" ? "leaving" : p)), 10000);
    return () => window.clearTimeout(timeout);
  }, []);

  useEffect(() => {
    if (sessionLoading || holding) return;
    const frame = window.requestAnimationFrame(() => setPhase((p) => (p === "shown" ? "leaving" : p)));
    return () => window.cancelAnimationFrame(frame);
  }, [sessionLoading, holding]);

  useEffect(() => {
    if (phase !== "leaving") return;
    // フェードを見せ終えてから外す。transitionend は省略される場合があるのでタイマーで待つ。
    const timeout = window.setTimeout(() => setPhase("gone"), fadeMs);
    return () => window.clearTimeout(timeout);
  }, [phase]);

  if (phase === "gone") return null;

  return (
    <div
      id="startup-splash"
      role="status"
      aria-label={L("TrackTalkを起動しています")}
      aria-busy={phase === "shown"}
      data-state={phase}
      style={{
        position: "fixed", inset: 0, zIndex: 2147483647,
        // 容器は全面を覆うだけにし、中央寄せはしない。容器の高さはモバイルの
        // ツールバーの出入りで変わり、grid 中央のロゴが上下に動いてしまうため。
        display: "block", background: startupSplashBackground, pointerEvents: "none",
        animation: "startup-splash-release 400ms 10s forwards",
      }}
    >
      {/* ロゴの位置は容器の高さではなく小さい側の画面高さ(50svh)を基準にする。
          ツールバーが隠れて容器が伸びても、最初の表示位置から動かない。
          svh 未対応の古い端末では globals.css の 50vh が替わりに効く。 */}
      <div
        id="startup-splash-logo"
        style={{
          position: "absolute", top: "50svh", left: "50%",
          transform: "translate(-50%, -50%)",
        }}
      >
        <TrackLanesMark width="192" height="192" />
      </div>
      <noscript><style>{"#startup-splash{display:none!important}"}</style></noscript>
    </div>
  );
}
