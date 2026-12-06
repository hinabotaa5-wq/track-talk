import type { createClient } from "./supabase";

type SupabaseClient = NonNullable<ReturnType<typeof createClient>>;

// パスワードの変更・再設定が終わったら、この端末以外のセッションを失効させる（防御監査 AUT-FULL-09）。
// 乗っ取られた後に本人がパスワードを変えても、攻撃者のセッションが残り続けないようにするため。
// この端末のセッションは残す（scope: "others"）。失効に失敗してもパスワードの変更自体は
// 完了しているので、呼び出し側の成功表示は妨げない（失敗は console に残す）。
export async function revokeOtherSessions(supabase: SupabaseClient): Promise<void> {
  try {
    const { error } = await supabase.auth.signOut({ scope: "others" });
    if (error) console.warn("failed to revoke other sessions", error);
  } catch (e) {
    console.warn("failed to revoke other sessions", e);
  }
}
