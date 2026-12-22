import type { createClient } from "./supabase";

type SupabaseClient = NonNullable<ReturnType<typeof createClient>>;

// パスワードの変更・再設定・メールアドレス変更の確定が終わったら、この端末以外の
// セッションを失効させる（防御監査 AUT-FULL-09）。
// 乗っ取られた後に本人がパスワードを変えても、攻撃者のセッションが残り続けないようにするため。
// この端末のセッションは残す（scope: "others"）。
// 失効に失敗しても変更自体は完了しているので成功表示は妨げないが、失敗を成功と
// 同じに見せない（同種ミス M-3）。成否を返し、呼び出し側が警告と再試行導線を出す。
export async function revokeOtherSessions(supabase: SupabaseClient): Promise<boolean> {
  try {
    const { error } = await supabase.auth.signOut({ scope: "others" });
    if (error) {
      console.warn("failed to revoke other sessions", error);
      return false;
    }
    return true;
  } catch (e) {
    console.warn("failed to revoke other sessions", e);
    return false;
  }
}
