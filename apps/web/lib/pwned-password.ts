// 漏洩済みパスワードの登録ブロック（本体 #429）。
// Have I Been Pwned の Pwned Passwords range API で照合する。
// Supabase の Leaked Password Protection は Pro 限定のため、Free のまま同じ照合を自前で行う。
// k-anonymity のため送るのは SHA-1 の先頭5文字だけで、残りは手元で照合する。
// パスワード・ハッシュ（全体・接頭辞を含む）はログに残さない。

export const pwnedPasswordMessage =
  "このパスワードは漏洩情報に含まれているため使えません。別のパスワードを設定してください。";

export const pwnedCheckUnavailableMessage =
  "パスワードの安全性を確認できませんでした。しばらくしてからもう一度試してください。";

// Issue の目安（2〜3秒）の範囲内。登録フローを遅くしない。
const pwnedCheckTimeoutMs = 2500;

async function sha1HexText(text: string): Promise<string> {
  const bytes = await crypto.subtle.digest("SHA-1", new TextEncoder().encode(text));
  return Array.from(new Uint8Array(bytes))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("")
    .toUpperCase();
}

// range API の応答（"接尾辞:件数" の改行区切り）に探す接尾辞があるか。切り出してテストする。
export function matchesPwnedRangeBody(body: string, suffix: string): boolean {
  const want = suffix.toUpperCase();
  for (const line of body.split("\n")) {
    const head = line.split(":")[0]?.trim().toUpperCase();
    if (head && head === want) return true;
  }
  return false;
}

type PwnedDeps = {
  fetchFn?: typeof fetch;
  hashFn?: (text: string) => Promise<string>;
  timeoutMs?: number;
};

export type PwnedCheckResult = "clean" | "pwned" | "unavailable";

// 漏洩照合は三値で返す。届かない・エラー・タイムアウト・非200は "unavailable" で、
// 呼び出し側は設定を止めて再試行を案内する（fail-closed、同種ミス M-14）。
// 以前の isPwnedPassword は検査不能を通していた（fail-open）ため廃止した。
// 登録・変更・再設定は API 側でも同じ照合を fail-closed で行うので、
// ここで止めても API の判定より緩くなることはない。
export async function checkPwnedPassword(password: string, deps: PwnedDeps = {}): Promise<PwnedCheckResult> {
  if (!password) return "unavailable";
  const fetchFn = deps.fetchFn ?? fetch;
  const hashFn = deps.hashFn ?? sha1HexText;
  const timeoutMs = deps.timeoutMs ?? pwnedCheckTimeoutMs;
  let hash: string;
  try {
    hash = await hashFn(password);
  } catch {
    return "unavailable";
  }
  const prefix = hash.slice(0, 5);
  const suffix = hash.slice(5);
  if (prefix.length !== 5 || suffix.length === 0) return "unavailable";
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const res = await fetchFn(`https://api.pwnedpasswords.com/range/${prefix}`, {
      headers: { "Add-Padding": "true" },
      signal: controller.signal,
    });
    if (!res.ok) return "unavailable";
    const body = await res.text();
    return matchesPwnedRangeBody(body, suffix) ? "pwned" : "clean";
  } catch {
    return "unavailable";
  } finally {
    clearTimeout(timer);
  }
}
