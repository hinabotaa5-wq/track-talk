import { L } from "./i18n";
// /auth/callback に来たときの失敗の種類。ログイン画面の ?error= に入れて、出す文言を選ぶ。
// メールのリンク(登録の確認・メールアドレスの変更)も Google ログインも、同じ /auth/callback に戻ってくる。
// どの導線から来たかは、戻り先 URL の flow で受け取る。flow が無い古いリンクは戻り先から推測する。
export type CallbackFlow = "google" | "signup" | "email-change" | "unknown";
export type CallbackError =
  | "config"
  | "google"
  | "google-cancelled"
  | "link-expired"
  | "signup-link-expired"
  | "other-browser"
  | "signup-other-browser"
  | "email-change-failed";

export function callbackFlow(params: URLSearchParams, destinationPath: string): CallbackFlow {
  const flow = params.get("flow");
  if (flow === "google" || flow === "signup" || flow === "email-change") return flow;
  // flow を付けていなかった頃のメールアドレス変更リンク。戻り先で判別する。
  if (destinationPath === "/me/email") return "email-change";
  return "unknown";
}

// 期限切れ・使用済みのリンクで出す文言は、導線ごとに次の一手が違う。
function expiredError(flow: CallbackFlow): CallbackError {
  if (flow === "signup") return "signup-link-expired";
  if (flow === "email-change") return "email-change-failed";
  return "link-expired";
}

// 認証基盤から戻ってきた URL の時点でわかる失敗。code があって error が無ければ null(交換に進む)。
export function callbackParamsError(params: URLSearchParams, flow: CallbackFlow = "unknown"): CallbackError | null {
  // メールのリンクの期限切れや使用済みは、error_code=otp_expired で戻ってくる。
  if (params.get("error_code") === "otp_expired") return expiredError(flow);
  if (params.get("error") || params.get("error_description") || !params.get("code")) {
    if (flow === "signup" || flow === "email-change") return expiredError(flow);
    // Google の画面でやめたときは、失敗ではなくキャンセルとして案内する。
    if (flow === "google" && params.get("error") === "access_denied") return "google-cancelled";
    return "google";
  }
  return null;
}

// code の交換に失敗したとき。Google ログインは同じブラウザで戻ってくるので、交換の失敗は
// Google 側の失敗として出す。メールのリンクは、申し込んだのとは別のブラウザ
// (メールアプリの中のブラウザなど)で開いたときにここで失敗する。
export function callbackExchangeError(flow: CallbackFlow): CallbackError {
  if (flow === "google") return "google";
  if (flow === "signup") return "signup-other-browser";
  if (flow === "email-change") return "email-change-failed";
  return "other-browser";
}

export const callbackErrorMessages: Record<string, string> = {
  // 内部のサービス名は出さない。利用者が次にできることだけを書く。
  get config() { return L("いまはログインできません。しばらくしてからもう一度試してください。"); },
  get google() { return L("Googleログインに失敗しました。もう一度試してください。"); },
  get "google-cancelled"() { return L("Googleログインがキャンセルされました。ログインする場合は、もう一度試してください。"); },
  get "link-expired"() { return L("メールのリンクの有効期限が切れているか、すでに使われています。確認メールを再送するか、パスワードを再設定してください。"); },
  get "signup-link-expired"() { return L("登録の確認リンクの有効期限が切れているか、すでに使われています。登録画面からもう一度登録すると、確認メールを再送できます。すでに登録が済んでいる場合は、メールアドレスとパスワードでログインしてください。"); },
  get "other-browser"() { return L("このブラウザではログインを完了できませんでした。メールのリンクから来た場合は、申し込んだのと同じブラウザでリンクを開き直すか、メールアドレスとパスワードでログインしてください。"); },
  get "signup-other-browser"() { return L("このブラウザでは登録を完了できませんでした。メールアドレスの確認は済んでいる場合があります。メールアドレスとパスワードでログインしてください。ログインできないときは、登録を申し込んだのと同じブラウザで確認リンクを開き直してください。"); },
  // メールアドレス変更の確認リンクで失敗したとき。変更が済んだとは言えないので、再申込みを案内する。
  get "email-change-failed"() { return L("メールアドレスの変更を確認できませんでした。リンクの有効期限が切れているか、すでに使われているか、変更を申し込んだのとは別のブラウザで開いた可能性があります。いまのメールアドレスでログインし、メールアドレスの変更画面からもう一度申し込んでください。"); },
};

// 期限切れの文面に添える再送・やり直しの導線。ログイン画面でリンクとして出す。
export function callbackErrorRecoveryLinks(code: string | null): { href: string; label: string }[] {
  if (code === "signup-link-expired" || code === "link-expired" || code === "other-browser" || code === "signup-other-browser") {
    return [
      { href: "/register", label: L("登録画面から確認メールを再送する") },
      { href: "/reset-password", label: L("パスワードを再設定する") },
    ];
  }
  return [];
}
