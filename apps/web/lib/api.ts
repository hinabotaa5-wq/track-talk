import { currentLocale, hasEnglish, L } from "@/lib/i18n";
import type { ApiError } from "./types";
import { trackSuccessfulMutation } from "./analytics";

// 開発中のブラウザは /api の書き換えを通す。サーバーで描くときは相対パスを解決できないので、API を直に呼ぶ。
const API_BASE =
  process.env.NODE_ENV === "development" && typeof window !== "undefined"
    ? "/api"
    : ((typeof window === "undefined" ? process.env.API_INTERNAL_URL : undefined)
      ?? process.env.NEXT_PUBLIC_API_BASE_URL ?? "http://localhost:8080");

const unknownError = "処理に失敗しました。しばらくしてからもう一度試してください。";

function isApiError(value: unknown): value is ApiError {
  if (!value || typeof value !== "object" || !("error" in value)) return false;
  const error = (value as ApiError).error;
  return !!error && typeof error.code === "string" && typeof error.message === "string";
}

// 数値が差し込まれるエラー文のパターン（英語化 R-10）。辞書のテンプレート形
// （{days} / {yen}）で引く。新しい書式が増えたらここに足すこと。
const apiMessagePatterns: { pattern: RegExp; template: string; vars: (m: RegExpMatchArray) => Record<string, string> }[] = [
  {
    pattern: /^チケットの有効期限まであと(\d+)日以内です$/,
    template: "チケットの有効期限まであと{days}日以内です",
    vars: (m) => ({ days: m[1] }),
  },
  {
    pattern: /^失効後の返金を行いました。うち(\d+)円は Stripe では返せないため、振込などで返してから完了を記録してください$/,
    template: "失効後の返金を行いました。うち{yen}円は Stripe では返せないため、振込などで返してから完了を記録してください",
    vars: (m) => ({ yen: m[1] }),
  },
  // 項目名（利用者・コーチが付けた題名）が差し込まれる検証エラー（英語化残件レーンB）。
  // 題名そのものは訳さず、定型部分だけを英語にする。
  {
    pattern: /^「(.+)」を入力してください$/,
    template: "「{title}」を入力してください",
    vars: (m) => ({ title: m[1] }),
  },
  {
    pattern: /^「(.+)」は(\d+)文字以内で入力してください$/,
    template: "「{title}」は{max}文字以内で入力してください",
    vars: (m) => ({ title: m[1], max: m[2] }),
  },
  {
    pattern: /^「(.+)」はすべての回答に入っている項目なので、追加項目にはできません$/,
    template: "「{title}」はすべての回答に入っている項目なので、追加項目にはできません",
    vars: (m) => ({ title: m[1] }),
  },
  {
    pattern: /^今月の上限（([\d,]+)円）を超えます。今月はあと([\d,]+)円です。チケット購入と指名・添削のお支払いを合算します$/,
    template: "今月の上限（{limit}円）を超えます。今月はあと{left}円です。チケット購入と指名・添削のお支払いを合算します",
    vars: (m) => ({ limit: m[1], left: m[2] }),
  },
];

// API のエラー文（日本語）を表示言語に合わせる（本体 #530）。英語の辞書に無い文は、日本語を混ぜずに一般的な英語の文にする。
export function localizedApiMessage(message: string, status: number): string {
  if (currentLocale() !== "en") return L(message);
  if (hasEnglish(message)) return L(message);
  for (const { pattern, template, vars } of apiMessagePatterns) {
    const m = message.match(pattern);
    if (m && hasEnglish(template)) return L(template, vars(m));
  }
  if (status === 0) return L("通信に失敗しました。接続を確認してください。");
  if (status === 401) return "Please log in again.";
  if (status === 403) return "You can't do this.";
  if (status === 404) return "Not found. It may have been deleted.";
  if (status === 409) return "This has already changed. Reload the page and try again.";
  if (status === 429) return "Too many requests. Please wait a moment and try again.";
  if (status >= 400 && status < 500) return "This can't be done. Please check your input and try again.";
  return L(unknownError);
}

export class ApiRequestError extends Error {
  status: number;
  code: string;
  fields?: Record<string, string>;
  reasons?: string[];
  detections?: { field: string; terms: string[] }[];

  constructor(status: number, body: ApiError | string) {
    if (typeof body === "string") {
      super(localizedApiMessage(body, status));
      this.status = status;
      this.code = "unknown";
      return;
    }
    super(localizedApiMessage(body.error.message, status));
    this.status = status;
    this.code = body.error.code;
    this.reasons = Array.isArray(body.error.reasons) ? body.error.reasons : undefined;
    this.detections = Array.isArray((body.error as { detections?: unknown }).detections)
      ? (body.error as { detections: { field: string; terms: string[] }[] }).detections
      : undefined;
    this.fields = body.error.fields
      ? Object.fromEntries(Object.entries(body.error.fields).map(([key, text]) => [key, localizedApiMessage(text, status)]))
      : undefined;
  }
}

// 画面に出すエラーの文言。項目ごとの指摘があれば最初の1つ、なければ API のメッセージ、API 以外のエラーは fallback。
export function apiErrorText(err: unknown, fallback: string): string {
  if (err instanceof ApiRequestError) {
    const field = err.fields ? Object.values(err.fields)[0] : "";
    return field || err.message;
  }
  return fallback;
}

export async function apiFetch<T>(
  path: string,
  init: RequestInit & { token?: string | null } = {},
): Promise<T> {
  const { token, headers, ...rest } = init;
  // Registration uses the same-origin rewrite so the age session cookie survives a retry.
  const baseURL = typeof window !== "undefined" && path === "/v1/age-assessments" ? "" : API_BASE;
  let res: Response;
  try {
    res = await fetch(`${baseURL}${path}`, {
      ...rest,
      headers: {
        Accept: "application/json",
        ...(rest.body ? { "Content-Type": "application/json" } : {}),
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...headers,
      },
      // ふだんは毎回取りにいく。サーバーで描く公開の一覧だけ、next.revalidate を渡して取り置きを使える。
      ...(rest.next?.revalidate !== undefined ? {} : { cache: "no-store" as const }),
    });
  } catch {
    throw new ApiRequestError(0, {
      error: { code: "network", message: L("通信に失敗しました。接続を確認してください。") },
    });
  }
  if (res.status === 204) {
    trackSuccessfulMutation(path, rest.method);
    return undefined as T;
  }
  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!res.ok) {
    throw new ApiRequestError(
      res.status,
      isApiError(data) ? data : { error: { code: "unknown", message: L(unknownError) } },
    );
  }
  trackSuccessfulMutation(path, rest.method);
  return data as T;
}

// apiDownloadText は、テキストを返す API（やりとりのダウンロードなど）を読む。失敗したら ApiRequestError。
async function apiDownload(path: string, token: string | null): Promise<Response> {
  let res: Response;
  try {
    res = await fetch(`${API_BASE}${path}`, { headers: token ? { Authorization: `Bearer ${token}` } : {}, cache: "no-store" });
  } catch {
    throw new ApiRequestError(0, { error: { code: "network", message: L("通信に失敗しました。接続を確認してください。") } });
  }
  if (!res.ok) {
    let data: unknown = null;
    try {
      data = await res.json();
    } catch {
      data = null;
    }
    const body = data as ApiError | null;
    throw new ApiRequestError(res.status, body?.error ? body : L("ダウンロードできませんでした"));
  }
  return res;
}

export async function apiDownloadText(path: string, token: string | null): Promise<string> {
  return (await apiDownload(path, token)).text();
}

export async function apiDownloadBlob(path: string, token: string | null): Promise<Blob> {
  return (await apiDownload(path, token)).blob();
}
