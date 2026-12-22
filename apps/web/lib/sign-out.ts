import { apiFetch } from "./api";
import { clearPushBinding, currentPushSession, deletePushBinding, ensurePushWorker, withPushDeviceLock } from "./push";

// ログアウト・退会のときに、この端末に残る前の人のものを片付ける。共有の端末で次の人に見えないようにする。

// 人ごとの localStorage のキー(ケガの復帰のお祝いを出したか、レビューの足のサイズなど)。端末の設定(言語など)は残す。
// 動画添削の申込みの下書き（本体 #1182）とコーチ回答の下書き（本体 #2092）も、入力した人のものなので消す。
// PostHog の匿名識別子（ph_<key>_posthog）も、退会・ログアウトで消して同じ端末の次の人に引き継がない（穴調査 6-9、本体 #2059）。
const personalKeyPrefixes = ["injury-celebrated:", "review-attrs", "review-request-draft:", "coach-answer-draft:", "post-onboarding-next:", "ph_"];

export function clearPersonalStorage(storage: Pick<Storage, "length" | "key" | "removeItem">) {
  const keys: string[] = [];
  for (let i = 0; i < storage.length; i++) {
    const key = storage.key(i);
    if (key && personalKeyPrefixes.some((prefix) => key.startsWith(prefix))) keys.push(key);
  }
  for (const key of keys) storage.removeItem(key);
}

// ブラウザの購読は次のログインで使えるように残し、アカウントとの紐付けを外す。
export async function signOutOnThisDevice(userId: string, signOut: () => Promise<void>) {
  // push の紐付け解除が失敗しても、端末のセッション終了（signOut）には必ず到達する。
  // 解除の失敗でログアウト自体ができなくなる形にしない（本体 #2226）。
  let signedOut = false;
  const doSignOut = async () => {
    if (signedOut) return;
    signedOut = true;
    await signOut();
  };
  try {
    await withPushDeviceLock(async () => {
      try {
        const session = await currentPushSession(userId);
        const registration = await navigator.serviceWorker?.getRegistration("/");
        const subscription = await registration?.pushManager.getSubscription();
        if (subscription && session) {
          await ensurePushWorker();
          await clearPushBinding();
          await deletePushBinding(session.access_token, subscription.endpoint);
        } else {
          await clearPushBinding();
        }
      } catch {
        console.warn("failed to clear push binding on sign out");
      }
      await doSignOut();
    });
  } catch (error) {
    // ロック取得自体が失敗してもセッション終了は試みる。signOut 済みなら元のエラーを返す。
    if (signedOut) throw error;
    await doSignOut();
  }
}

// この端末の通知の購読を外す。API に知らせないと、ログアウトしたあとも前の人あての通知(保護者の同意や
// 添削の依頼など)がこの端末に届き続ける。token が無い(退会したあと)ときは、ブラウザ側だけ外す。
export async function unsubscribePushOnThisDevice(token: string | null) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    await Promise.race([
      removePushSubscription(token),
      new Promise<void>((resolve) => { timer = setTimeout(resolve, 2000); }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

async function removePushSubscription(token: string | null) {
  if (typeof navigator === "undefined" || !navigator.serviceWorker) return;
  try {
    await clearPushBinding();
    const registration = await navigator.serviceWorker.getRegistration();
    const subscription = await registration?.pushManager.getSubscription();
    if (!subscription) return;
    const unsubscribe = subscription.unsubscribe().catch(() => undefined);
    if (token) {
      await apiFetch<void>("/v1/me/push-subscriptions", {
        method: "DELETE",
        token,
        signal: AbortSignal.timeout(1500),
        body: JSON.stringify({ endpoint: subscription.endpoint }),
      }).catch(() => undefined);
    }
    await unsubscribe;
  } catch {
    // 通知を外せなくてもログアウトは止めない。
  }
}
