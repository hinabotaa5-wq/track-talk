// USD 決済 E2E（e2e-stripe.yml の checkout-usd ジョブ）専用：Stripe テストモードで起きたイベントを、このジョブの API の Webhook 受信口へ届ける。
// CI の API は外から届かないので、Stripe の Events API を数秒ごとに読み、Checkout の完了・失敗・期限切れのうち
// ドルの注文（metadata.kind = commerce_us）のものを、Stripe と同じ形式の署名（Stripe-Signature）を付けて POST する。
// 中身は Stripe が作ったイベントそのもので、署名だけをこのジョブの Webhook 用の鍵（使い捨て）で付け直す（Stripe CLI の stripe listen と同じ考え方）。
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

const types = [
  "checkout.session.completed",
  "checkout.session.async_payment_succeeded",
  "checkout.session.async_payment_failed",
  "checkout.session.expired",
];
// 起動より少し前からのイベントを見る（時計のずれの分）。それより古いイベントは、ほかの実行のものなので見ない。
const since = Math.floor(Date.now() / 1000) - 60;
const seen = new Set();
const attempts = new Map();

async function listEvents() {
  const params = new URLSearchParams({ limit: "100", "created[gte]": String(since) });
  for (const type of types) params.append("types[]", type);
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
  // 古い順に届ける（完了と期限切れの順序をできるだけ Stripe と同じにする）。
  return [...body.data].reverse();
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

for (;;) {
  try {
    for (const event of await listEvents()) {
      if (seen.has(event.id)) continue;
      if (event.livemode !== false || event.data?.object?.metadata?.kind !== "commerce_us") {
        seen.add(event.id);
        continue;
      }
      // 受け取れなかったものは、Stripe の再送と同じく次の周回でもう一度送る（同じ Stripe アカウントで並行して走るほかの実行の注文は、5回で諦める）。
      const tries = (attempts.get(event.id) ?? 0) + 1;
      attempts.set(event.id, tries);
      if ((await forward(event)) || tries >= 5) seen.add(event.id);
    }
  } catch (err) {
    console.error(`forward-webhooks: ${err instanceof Error ? err.message : err}`);
  }
  await new Promise((resolve) => setTimeout(resolve, 2_000));
}
