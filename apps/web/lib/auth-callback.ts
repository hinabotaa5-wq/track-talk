import { L } from "./i18n";
// /auth/callback に来たときの失敗の種類。ログイン画面の ?error= に入れて、出す文言を選ぶ。
// メールのリンク(登録の確認・メールアドレスの変更)も Google ログインも、同じ /auth/callback に戻ってくる。
export type CallbackError = "google" | "link-expired" | "other-browser" | "email-change-failed";

// Supabase から戻ってきた URL の時点でわかる失敗。code があって error が無ければ null(交換に進む)。
export function callbackParamsError(params: URLSearchParams): CallbackError | null {
  // メールのリンクの期限切れや使用済みは、error_code=otp_expired で戻ってくる。
  if (params.get("error_code") === "otp_expired") return "link-expired";
  if (params.get("error") || params.get("error_description") || !params.get("code")) return "google";
  return null;
}

// code の交換に失敗したとき。Google ログインは同じブラウザで戻ってくるので、ここで失敗するのは
// ほとんどが、メールのリンクを登録したのとは別のブラウザ(メールアプリの中のブラウザなど)で開いたとき。
// このときも Supabase 側でメールアドレスの確認は済んでいる。
export const callbackExchangeError: CallbackError = "other-browser";

export const callbackErrorMessages: Record<string, string> = {
  get config() { return L("Supabase の公開設定がありません。"); },
  get google() { return L("Googleログインに失敗しました。"); },
  get "link-expired"() { return L("メールのリンクの有効期限が切れているか、すでに使われています。ログインできないときは、もう一度登録するか、パスワードを再設定してください。"); },
  get "other-browser"() { return L("このブラウザではログインを完了できませんでした。メールのリンクから来た場合、メールアドレスの確認は済んでいます。メールアドレスとパスワードでログインしてください。"); },
  // メールアドレス変更の確認リンクで失敗したとき。変更が済んだとは言えないので、再申込みを案内する。
  get "email-change-failed"() { return L("メールアドレスの変更を確認できませんでした。リンクの有効期限が切れているか、すでに使われているか、変更を申し込んだのとは別のブラウザで開いた可能性があります。いまのメールアドレスでログインし、メールアドレスの変更画面からもう一度申し込んでください。"); },
};
