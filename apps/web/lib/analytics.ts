import { capturePosthog } from "./posthog";

// Umami に送る前に、ページの URL から秘密と検索語を外す。
// ページタイトル（投稿タイトルなど利用者が書いた文が入る）は送らない。管理画面（/admin）とケガ画面（/injury）は
// 送信そのものを止める（穴調査 7-1。開示している送信項目に合わせる）。
// 保護者のページ(/guardian/{token})のトークンは、知っていれば保護者として同意やメッセージができてしまう。
// Umami の data-before-send は関数の名前で受け取るので、window に置く。インラインの script で読み込ませる。
export const umamiBeforeSendName = "umamiBeforeSend";

// コーチング画面には解析・トラッカーを置かない（US-09）。
// Umami の自動計測も、送信直前にここで止める。
// 例外は /coaching のページビューだけ：広告のUTM（source/medium/campaign）だけを
// 最小payloadで記録し、フォーム内容・個人情報・他のクエリは送らない（#1927）。
export function isEnglishCoachingLanding(pathname: string): boolean {
  return /^\/en(?:\/coaching)?\/?$/i.test(pathname.split(/[?#]/)[0]);
}

export function isCoachingPath(pathname: string): boolean {
  if (isEnglishCoachingLanding(pathname)) return true;
  // 英語版(/en/coaching)も同じコーチング画面として除外する。
  const path = pathname.split(/[?#]/)[0].replace(/^\/en(?=\/|$)/, "");
  return ["/coaching", "/coaches", "/coach", "/admin/coaching", "/reviews"].some(
    (prefix) => path === prefix || path.startsWith(`${prefix}/`),
  );
}

// 権限のある画面（管理画面 /admin・コーチ画面 /coach 配下）には第三者の計測スクリプト（Umami）を読み込まない（#2189）。
// 送信を止めるだけでなく、スクリプト自体を載せない（乗っ取られた計測スクリプトにセッションを読ませないため）。
// 英語版（/en/coach）も同じ扱い。/coaching・/coaches は一般画面なので対象外。
export function isPrivilegedPath(pathname: string): boolean {
  const path = pathname
    .split(/[?#]/)[0]
    .replace(/%2f/gi, "/")
    .toLowerCase()
    .replace(/\/{2,}/g, "/")
    .replace(/^\/en(?=\/|$)/, "");
  return ["/admin", "/coach"].some((prefix) => path === prefix || path.startsWith(`${prefix}/`));
}

// 参照元（直前の画面）がコーチング系・停止対象のときは参照元を送らない。経路は大文字小文字・連続スラッシュ・%2F をそろえて判定する（本体 #2069）。
export const umamiBeforeSendScript = `window.${umamiBeforeSendName}=function(type,payload){
  var hide=function(v){return typeof v==="string"?v.split(/[?#]/)[0].replace(/\\/guardian\\/(?!paid(?:[/?#]|$))[^/?#]+/g,"/guardian/:token"):v;};
  var norm=function(v){return v.replace(/^https?:\\/\\/[^/]+/,"").split(/[?#]/)[0].replace(/%2f/gi,"/").toLowerCase().replace(/\\/{2,}/g,"/").replace(/^\\/en\\/?$/,"/coaching").replace(/^\\/en(?=\\/|$)/,"");};
  var coaching=function(v){if(typeof v!=="string")return false;var p=norm(v);return ["/coaching","/coaches","/coach","/admin/coaching","/reviews"].some(function(x){return p===x||p.indexOf(x+"/")===0;});};
  var utm=function(payload){
    if(typeof payload.name==="string")return false;
    if(typeof payload.url!=="string")return false;
    var rest=payload.url.replace(/^https?:\\/\\/[^/]+/,"");
    var hash=rest.indexOf("#");if(hash>=0)rest=rest.slice(0,hash);
    var q=rest.indexOf("?");var path=q>=0?rest.slice(0,q):rest;
    if(path!=="/coaching"&&path!=="/coaching/")return false;
    if(q<0)return false;
    var keys=["utm_source","utm_medium","utm_campaign"];var found={};
    var pairs=rest.slice(q+1).split("&");
    for(var i=0;i<pairs.length;i++){
      var eq=pairs[i].indexOf("=");if(eq<0)continue;
      var key=pairs[i].slice(0,eq);
      if(keys.indexOf(key)<0||key in found)continue;
      var value;try{value=decodeURIComponent(pairs[i].slice(eq+1));}catch(e){found[key]=null;continue;}
      found[key]=/^[A-Za-z0-9._~-]{1,100}$/.test(value)?value:null;
    }
    var parts=[];
    for(var j=0;j<keys.length;j++){if(found[keys[j]])parts.push(keys[j]+"="+found[keys[j]]);}
    if(parts.length===0)return false;
    return {website:payload.website,hostname:payload.hostname,url:"/coaching?"+parts.join("&")};
  };
  var blocked=function(v){if(typeof v!=="string")return false;var p=norm(v);return ["/admin","/injury","/consent","/player"].some(function(x){return p===x||p.indexOf(x+"/")===0;});};
  if(payload&&blocked(payload.url))return false;
  if(payload&&coaching(payload.url))return utm(payload);
  if(payload&&typeof payload.name==="string"&&payload.name.startsWith("push_")){
    return {website:payload.website,hostname:payload.hostname,url:hide(payload.url),name:payload.name};
  }
  if(payload){payload.url=hide(payload.url);if(coaching(payload.referrer)||blocked(payload.referrer))delete payload.referrer;else payload.referrer=hide(payload.referrer);delete payload.title;}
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
  | "push_permission_denied"
  // 紹介カードの「インスタ共有用」（本体 #2541）。共有シートへ渡せた／ダウンロードに落とした。
  | "story_image_shared"
  | "story_image_downloaded";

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
