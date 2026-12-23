// URL、紹介コード、自由入力を保存しない。無効な値・保存不可は購入を妨げない。
const key = "tracktalk.purchase-source";
const lifetime = 24 * 60 * 60 * 1000;

function valid(code: unknown): code is "ad" | "dm" | "share" {
  return code === "ad" || code === "dm" || code === "share";
}

function current() {
  try {
    const raw = sessionStorage.getItem(key);
    if (!raw) return;
    const entry = JSON.parse(raw);
    const age = Date.now() - entry?.at;
    if (valid(entry?.code) && Number.isSafeInteger(entry.at) && age >= 0 && age < lifetime) {
      return entry.code;
    }
    sessionStorage.removeItem(key);
  } catch {
    // プライベートブラウズ等で利用できない場合は不明扱い。
  }
}

export function rememberPurchaseSource(search: URLSearchParams) {
  const values = search.getAll("tt_src");
  if (values.length !== 1 || !valid(values[0]) || current()) return;
  try {
    sessionStorage.setItem(key, JSON.stringify({ code: values[0], at: Date.now() }));
  } catch {
    // 計測が失敗しても申込みを続けられるようにする。
  }
}

export function purchaseSourceHeaders(): Record<string, string> {
  const code = current();
  return code ? { "X-TrackTalk-Source": code } : {};
}
