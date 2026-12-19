// USD 決済 E2E（e2e-stripe.yml の checkout-usd ジョブ）専用：Stripe テストモードで起きたイベントを、このジョブの API の Webhook 受信口へ届ける。
// CI の API は外から届かないので、Stripe の Events API を数秒ごとに読み、Stripe と同じ形式の署名（Stripe-Signature）を付けて POST する。
// 中身は Stripe が作ったイベントそのもので、署名だけをこのジョブの Webhook 用の鍵（使い捨て）で付け直す（Stripe CLI の stripe listen と同じ考え方）。
//
// 送るもの（本体 #2075 で返金・異議を追加）：
//   - Checkout の完了・失敗・期限切れのうち、ドルの注文（metadata.kind = commerce_us）のもの。
//   - 支払い・返金・異議（charge.*・refund.*・charge.dispute.*）のうち、上で送った Checkout の支払い（payment_intent）のもの。
//     同じ Stripe アカウントで並行して走るほかの実行の支払いは送らない。
// 1回の読み取りの中では Checkout のイベントを先に送る。異議の記録は charge.succeeded（不正判定）から注文を引くので、
// payment_intent をまだ知らない charge.* は捨てずに次の周回でもう一度見る。
//
// 環境変数：STRIPE_SECRET_KEY（テストモードの鍵。Events の読み取りが要る）・STRIPE_WEBHOOK_SECRET・WEBHOOK_URL・STRIPE_API_VERSION（任意）・STRIPE_API_BASE（任意）。
// 本番の鍵では動かない（sk_test_・rk_test_ 以外は最初に止まる）。
import { createHmac } from "node:crypto";

const key = process.env.STRIPE_SECRET_KEY ?? "";
const secret = process.env.STRIPE_WEBHOOK_SECRET ?? "";
const target = process.env.WEBHOOK_URL ?? "http://127.0.0.1:8080/webhooks/stripe";
const apiVersion = process.env.STRIPE_API_VERSION ?? "";
// 手元で偽の Stripe に向けて試すときだけ変える。
const apiBase = process.env.STRIPE_API_BASE || "https://api.stripe.com";

if (!/^(sk|rk)_test_/.test(key)) {
  console.error("forward-webhooks: テストモードの鍵（sk_test_ か rk_test_）だけで動きます");
  process.exit(1);
}
if (!secret) {
  console.error("forward-webhooks: STRIPE_WEBHOOK_SECRET がありません");
  process.exit(1);
}

const checkoutTypes = [
  "checkout.session.completed",
  "checkout.session.async_payment_succeeded",
  "checkout.session.async_payment_failed",
  "checkout.session.expired",
];
const moneyTypes = [
  "charge.succeeded",
  "charge.refunded",
  "refund.created",
  "refund.updated",
  "refund.failed",
  "charge.dispute.created",
  "charge.dispute.updated",
  "charge.dispute.closed",
];
const types = [...checkoutTypes, ...moneyTypes];
// 起動より少し前からのイベントを見る（時計のずれの分）。それより古いイベントは、ほかの実行のものなので見ない。
const since = Math.floor(Date.now() / 1000) - 60;
// 支払いを知らないままの charge.* を待つ時間。これを過ぎたら、ほかの実行の支払いとして見なくなる。
const unknownIntentWait = 15 * 60;
const seen = new Set();
const attempts = new Map();
// このジョブで送ったドルの Checkout の支払い（payment_intent）。
const intents = new Set();

async function listEvents() {
  const all = [];
  let startingAfter = "";
  // 新しい順に返るので、古い方へページをたどる（多くても数ページ）。
  for (let page = 0; page < 10; page++) {
    const params = new URLSearchParams({ limit: "100", "created[gte]": String(since) });
    for (const type of types) params.append("types[]", type);
    if (startingAfter) params.set("starting_after", startingAfter);
    const headers = { authorization: `Bearer ${key}` };
    if (apiVersion) headers["stripe-version"] = apiVersion;
    const res = await fetch(`${apiBase}/v1/events?${params}`, { headers });
    const body = await res.json();
    if (!res.ok) {
      const message = body?.error?.message ?? res.statusText;
      // 鍵に Events の読み取りの権限がないときは、待っても届かないので止める。
      if (res.status === 401 || res.status === 403) {
        console.error(`forward-webhooks: Events API を読めません（${res.status}）。テストモードの鍵に Events の読み取りの権限が要ります: ${message}`);
        process.exit(1);
      }
      throw new Error(`events ${res.status}: ${message}`);
    }
    all.push(...body.data);
    if (!body.has_more || body.data.length === 0) break;
    startingAfter = body.data[body.data.length - 1].id;
  }
  // 古い順に届ける（完了と期限切れ、支払いと異議の順序をできるだけ Stripe と同じにする）。
  return all.reverse();
}

function signature(payload) {
  const timestamp = Math.floor(Date.now() / 1000);
  const v1 = createHmac("sha256", secret).update(`${timestamp}.${payload}`).digest("hex");
  return `t=${timestamp},v1=${v1}`;
}

async function forward(event) {
  const payload = JSON.stringify(event);
  const res = await fetch(target, {
    method: "POST",
    headers: { "content-type": "application/json", "stripe-signature": signature(payload) },
    body: payload,
  });
  const text = await res.text();
  const order = event.data?.object?.metadata?.order_id ?? "-";
  console.log(`forward-webhooks: ${event.type} ${event.id} order=${order} -> ${res.status} ${text.slice(0, 200)}`);
  return res.ok;
}

// 受け取れなかったものは、Stripe の再送と同じく次の周回でもう一度送る（5回で諦める）。
async function send(event) {
  const tries = (attempts.get(event.id) ?? 0) + 1;
  attempts.set(event.id, tries);
  if ((await forward(event)) || tries >= 5) seen.add(event.id);
}

for (;;) {
  try {
    const events = (await listEvents()).filter((event) => !seen.has(event.id));
    for (const event of events) {
      if (!checkoutTypes.includes(event.type)) continue;
      const session = event.data?.object;
      if (event.livemode !== false || session?.metadata?.kind !== "commerce_us") {
        seen.add(event.id);
        continue;
      }
      if (session.payment_intent) intents.add(session.payment_intent);
      await send(event);
    }
    const now = Math.floor(Date.now() / 1000);
    for (const event of events) {
      if (!moneyTypes.includes(event.type)) continue;
      const intent = event.data?.object?.payment_intent;
      if (event.livemode !== false || !intent) {
        seen.add(event.id);
        continue;
      }
      if (!intents.has(intent)) {
        if (now - event.created > unknownIntentWait) seen.add(event.id);
        continue;
      }
      await send(event);
    }
  } catch (err) {
    console.error(`forward-webhooks: ${err instanceof Error ? err.message : err}`);
  }
  await new Promise((resolve) => setTimeout(resolve, 2_000));
}
