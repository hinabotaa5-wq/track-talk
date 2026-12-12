import { capturePosthog } from "./posthog";

// Umami に送る前に、ページの URL から秘密と検索語を外す。
// 保護者のページ(/guardian/{token})のトークンは、知っていれば保護者として同意やメッセージができてしまう。
// Umami の data-before-send は関数の名前で受け取るので、window に置く。インラインの script で読み込ませる。
export const umamiBeforeSendName = "umamiBeforeSend";

// コーチング画面には解析・トラッカーを置かない（US-09）。
// Umami の自動計測も、送信直前にここで止める。
export function isCoachingPath(pathname: string): boolean {
  const path = pathname.split(/[?#]/)[0];
  return ["/coaching", "/coaches", "/coach", "/admin/coaching", "/reviews"].some(
    (prefix) => path === prefix || path.startsWith(`${prefix}/`),
  );
}

export const umamiBeforeSendScript = `window.${umamiBeforeSendName}=function(type,payload){
  var hide=function(v){return typeof v==="string"?v.split(/[?#]/)[0].replace(/\\/guardian\\/(?!paid(?:[/?#]|$))[^/?#]+/g,"/guardian/:token"):v;};
  var coaching=function(v){if(typeof v!=="string")return false;var p=v.replace(/^https?:\\/\\/[^/]+/,"").split(/[?#]/)[0];return ["/coaching","/coaches","/coach","/admin/coaching","/reviews"].some(function(x){return p===x||p.indexOf(x+"/")===0;});};
  if(payload&&coaching(payload.url))return false;
  if(payload&&typeof payload.name==="string"&&payload.name.startsWith("push_")){
    return {website:payload.website,hostname:payload.hostname,url:hide(payload.url),name:payload.name};
  }
  if(payload){payload.url=hide(payload.url);payload.referrer=hide(payload.referrer);}
  return payload;
};`;

export type AnalyticsEvent =
  | "onboarding_completed"
  | "post_created"
  | "post_liked"
  | "search_submitted"
  | "race_record_created"
  | "race_record_updated"
  | "push_guide_shown"
  | "push_guide_accept"
  | "push_guide_later"
  | "push_permission_granted"
  | "push_permission_denied";

// 本文・検索語・アカウントIDを受け取らず、操作名だけを送る。
// 計測が拒否・遮断されても、保存や画面遷移を失敗させない。
export function trackEvent(event: AnalyticsEvent): void {
  if (typeof window === "undefined") return;
  if (!["track-talk.netlify.app"].includes(window.location.hostname)) return;
  if (isCoachingPath(window.location.pathname ?? "/")) return;
  // 通知案内は Umami の件数だけに残し、端末 ID を付ける PostHog には送らない。
  if (!event.startsWith("push_")) capturePosthog(event);
  const tracker = (window as Window & {
    umami?: { track: (name: string) => unknown };
  }).umami;
  try {
    if (tracker) void Promise.resolve(tracker.track(event)).catch(() => {});
  } catch {
    // 計測はベストエフォート。再送で無料枠を消費しない。
  }
}

// API が成功したときだけ呼ぶ。編集・取り消しを新規作成に含めない。
export function trackSuccessfulMutation(path: string, method = "GET"): void {
  const verb = method.toUpperCase();
  if (verb === "POST") {
    if (path === "/v1/posts" || /^\/v1\/injury\/groups\/[^/]+\/posts$/.test(path)) trackEvent("post_created");
    else if (/^\/v1\/posts\/[^/]+\/likes$/.test(path)) trackEvent("post_liked");
    else if (path === "/v1/me/race-records") trackEvent("race_record_created");
  } else if (verb === "PATCH" && /^\/v1\/me\/race-records\/[^/]+$/.test(path)) {
    trackEvent("race_record_updated");
  }
}
