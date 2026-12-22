// 登録画面で「海外の事業者に預けること」にも同意してから登録を始めた印。
// 登録後に初めて /v1/me を読んだとき、この印があれば同意の画面を出さずにそのまま記録する。
//
// メールで登録する人は、同意した説明の版をアカウント(user_metadata)にも残す。確認メールを別のタブや
// 別の端末で開いても、もう一度同意の画面を出さずに記録できる。版は API の overseasConsentVersion とそろえる。
// API の版が先に上がっていたら記録されず、同意の画面で新しい版に同意してもらう。
// 2026-12-16: 説明文の「プライバシーポリシー第7条」参照にリンクを付けただけ
// （実質変更なし）ため版は上げない。版を上げると全員が再同意画面に送られる。
// 2026-12-23: 説明文の事業者一覧で、翻訳の委託先を Anthropic から OpenAI に書き分けた（感覚メモのまとめは
// Anthropic のまま）。預ける国（米国）は変わらないため版は上げない（運営者決定 2026-12-23）。
export const overseasConsentVersion = "overseas-2026-12-14";
const metadataKey = "overseas_consent_version";

export function signupConsentMetadata() {
  return { [metadataKey]: overseasConsentVersion };
}

export function signupConsentVersion(metadata: Record<string, unknown> | null | undefined) {
  const value = metadata?.[metadataKey];
  return typeof value === "string" && value !== "" ? value : null;
}

// Google で登録する人は user_metadata を渡せないので、同じタブの保存領域に1時間だけ印を置く。
const key = "tracktalk-overseas-consent";
const maxAgeMs = 60 * 60 * 1000;

export function rememberOverseasConsent(now = Date.now()) {
  try {
    sessionStorage.setItem(key, JSON.stringify({ version: overseasConsentVersion, expires: now + maxAgeMs }));
  } catch {
    // 保存できないときは、同意の画面で同意してもらう。
  }
}

export function takeOverseasConsent(now = Date.now()) {
  try {
    const value = sessionStorage.getItem(key);
    sessionStorage.removeItem(key);
    if (!value) return null;
    const receipt = JSON.parse(value);
    return receipt?.version === overseasConsentVersion && typeof receipt.expires === "number" && receipt.expires > now
      ? overseasConsentVersion
      : null;
  } catch {
    return null;
  }
}
