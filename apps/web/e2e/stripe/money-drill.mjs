// 返金・部分返金・チャージバック演習の USD E2E（本体 #2075）：支払いのあとを確かめる。
// e2e-stripe.yml の checkout-usd ジョブで、stripe-usd-payment.spec.ts（注文 A）と stripe-usd-money.spec.ts（B・C・D1・D2）のあとに走る。
// 本物の Stripe（テストモード）・このジョブの使い捨ての API と DB だけを使う。本番には何も触れない。メールの設定はこのジョブにない。
//
//   R1 全額返金（回答期限切れ）：A の単位の時計を49時間進める → tick → Stripe の返金 $50.00、単位・取引記録が refunded。2回目の tick で増えない。
//   R2 全額返金（請求先の州の不一致）：B は Webhook の時点で依頼を作らず返金待ちになる（製品の流れのまま）→ tick → Stripe の返金 $50.00。
//   P  部分返金（作った状態）：C のグループ1だけ時計を進める → tick → Stripe の返金はグループ1の配分額で総額より小さい（partially_refunded）。
//      続けてまとめも進める → tick → 返金の合計が総額と一致し refunded。
//      米国の注文は全単位が同時に提出・回答されるので、単位ごとに期限を過ぎる状態は今の画面・処理からは起きない。ここでは時計を単位ごとに進めて作る。
//   CB1 チャージバック（凍結と証拠提出）：D1 の異議が注文に結び付き、証拠（異議・不正判定）が記録される。期限を過ぎても返金されない（凍結）。
//      運営の API（管理者・二段階認証済み）で同意の証拠を記録して提出し、Webhook で under_review になる。
//   CB2 チャージバック（決着）：D2 の異議に Stripe のテスト用の勝ちの証拠を出し、Webhook で won として記録される。
//
// 時刻のずらしは commerce_units.submitted_at だけ。出力（ログ・ジョブの要約）には金額と状態だけを出し、ID・住所・鍵は出さない。
// 環境変数：STRIPE_SECRET_KEY（テストモード）・DATABASE_URL・COACHING_TICK_SECRET・SUPABASE_JWT_SECRET・API_BASE（任意）・STRIPE_API_VERSION（任意）。
import { createHash, createHmac } from "node:crypto";
import { execFileSync } from "node:child_process";
import { appendFileSync } from "node:fs";

const key = process.env.STRIPE_SECRET_KEY ?? "";
const db = process.env.DATABASE_URL ?? "";
const tickSecret = process.env.COACHING_TICK_SECRET ?? "";
const jwtSecret = process.env.SUPABASE_JWT_SECRET ?? "";
const api = process.env.API_BASE ?? "http://127.0.0.1:8080";
const apiVersion = process.env.STRIPE_API_VERSION ?? "";

if (!/^(sk|rk)_test_/.test(key)) {
  console.error("money-drill: テストモードの鍵（sk_test_ か rk_test_）だけで動きます");
  process.exit(1);
}
if (!db || !tickSecret || !jwtSecret) {
  console.error("money-drill: DATABASE_URL・COACHING_TICK_SECRET・SUPABASE_JWT_SECRET が要ります");
  process.exit(1);
}

const coaches = {
  A: "33333333-3333-4333-8333-333333333333",
  B: "44444444-4444-4444-8444-444444444444",
  C: "55555555-5555-4555-8555-555555555555",
  D1: "66666666-6666-4666-8666-666666666666",
  D2: "77777777-7777-4777-8777-777777777777",
};
const requester = "11111111-1111-4111-8111-111111111111";
const admin = "99999999-9999-4999-8999-999999999999";

const results = [];
let failed = false;

function check(scenario, name, ok, detail = "") {
  results.push({ scenario, name, ok, detail });
  console.log(`money-drill: [${ok ? "OK" : "NG"}] ${scenario} ${name}${detail ? `（${detail}）` : ""}`);
  if (!ok) failed = true;
}

// SQL に埋め込む値は、DB から読んだ ID か固定値だけ。形を確かめてから使う。
function lit(value) {
  if (!/^[0-9A-Za-z_:.-]+$/.test(value)) throw new Error("money-drill: 想定外の値");
  return `'${value}'`;
}

function sql(query) {
  return execFileSync("psql", [db, "-v", "ON_ERROR_STOP=1", "-Atc", query], { encoding: "utf8" }).trim();
}

function rows(query) {
  const out = sql(query);
  return out ? out.split("\n").map((line) => line.split("|")) : [];
}

async function waitFor(label, fn, timeoutMs = 180_000) {
  const end = Date.now() + timeoutMs;
  for (;;) {
    const value = await fn();
    if (value) return value;
    if (Date.now() > end) throw new Error(`money-drill: 待ちきれませんでした：${label}`);
    await new Promise((resolve) => setTimeout(resolve, 3_000));
  }
}

async function stripe(path, { method = "GET", form } = {}) {
  const headers = { authorization: `Bearer ${key}` };
  if (apiVersion) headers["stripe-version"] = apiVersion;
  let body;
  if (form) {
    headers["content-type"] = "application/x-www-form-urlencoded";
    body = new URLSearchParams(form).toString();
  }
  const res = await fetch(`https://api.stripe.com${path}`, { method, headers, body });
  const json = await res.json();
  if (!res.ok) {
    const message = json?.error?.message ?? res.statusText;
    if (res.status === 401 || res.status === 403) {
      throw new Error(`money-drill: Stripe の ${path.split("?")[0].split("/")[2]} を扱う権限が鍵にありません（${res.status}）。テストモードの鍵に Refunds・Disputes の読み書きと Charges の読み取りを足してください: ${message}`);
    }
    throw new Error(`money-drill: Stripe ${res.status}: ${message}`);
  }
  return json;
}

async function refundsOf(intent) {
  const list = await stripe(`/v1/refunds?payment_intent=${encodeURIComponent(intent)}&limit=100`);
  return list.data.filter((r) => r.status !== "failed" && r.status !== "canceled");
}

async function tick(label) {
  const res = await fetch(`${api}/internal/coaching/tick`, { method: "POST", headers: { "x-coaching-tick-secret": tickSecret } });
  const body = await res.json().catch(() => ({}));
  // 遷移した単位の数と、失敗した段の名前だけを出す。
  console.log(`money-drill: tick（${label}）-> ${res.status} units=${body?.commerce_units_transitioned ?? "?"} failed=${JSON.stringify(body?.failed_stages ?? [])}`);
  return res.status;
}

// 管理者のトークン（二段階認証済み＝aal2）。このジョブの使い捨ての鍵で署名する（auth-stub.mjs と同じ形）。
function adminToken() {
  const header = Buffer.from(JSON.stringify({ alg: "HS256", typ: "JWT" })).toString("base64url");
  const now = Math.floor(Date.now() / 1000);
  const payload = Buffer.from(JSON.stringify({
    sub: admin, aud: "authenticated", role: "authenticated", aal: "aal2", exp: now + 3600, iat: now, auth_time: now,
  })).toString("base64url");
  const sig = createHmac("sha256", jwtSecret).update(`${header}.${payload}`).digest("base64url");
  return `${header}.${payload}.${sig}`;
}

async function adminPost(path, body) {
  const res = await fetch(`${api}${path}`, {
    method: "POST",
    headers: { authorization: `Bearer ${adminToken()}`, "content-type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const json = await res.json().catch(() => ({}));
  return { status: res.status, json };
}

const usd = (cents) => `$${(Number(cents) / 100).toFixed(2)}`;

function order(coach) {
  const [row] = rows(`SELECT o.order_id, COALESCE(r.payment_id, ''), c.total_cents FROM commerce_orders o
    JOIN commerce_us_checkouts c USING (order_id) LEFT JOIN order_records r USING (order_id)
    WHERE o.coach_id = ${lit(coach)} AND o.user_id = ${lit(requester)} AND o.paid_at IS NOT NULL ORDER BY o.created_at DESC LIMIT 1`);
  return row ? { id: row[0], intent: row[1], total: Number(row[2]) } : null;
}

function units(orderID) {
  return Object.fromEntries(rows(`SELECT unit_id, state FROM commerce_units WHERE order_id = ${lit(orderID)} ORDER BY unit_id`)
    .map(([unit, state]) => [unit.slice(orderID.length + 1), state]));
}

function recordStatus(orderID) {
  return sql(`SELECT status FROM order_records WHERE order_id = ${lit(orderID)}`);
}

function recordRefundCents(orderID) {
  return Number(sql(`SELECT COALESCE(sum(amount_minor), 0) FROM order_record_events WHERE order_id = ${lit(orderID)} AND kind = 'refund'`));
}

function shiftClock(orderID, unitSuffix) {
  sql(`UPDATE commerce_units SET submitted_at = submitted_at - interval '49 hours' WHERE unit_id = ${lit(`${orderID}:${unitSuffix}`)} AND submitted_at IS NOT NULL`);
}

function dispute(orderID) {
  const [row] = rows(`SELECT dispute_id, status, (evidence_submitted_at IS NOT NULL) FROM fraud_disputes WHERE order_id = ${lit(orderID)} ORDER BY created_at DESC LIMIT 1`);
  return row ? { id: row[0], status: row[1], submitted: row[2] === "t" } : null;
}

const sum = (list) => list.reduce((total, r) => total + r.amount, 0);

async function main() {
  // 0. 5件とも支払い済みとして記録され、支払い（payment_intent）が取引記録にあること。
  const orders = {};
  for (const [name, coach] of Object.entries(coaches)) {
    orders[name] = await waitFor(`注文 ${name} の支払い`, () => {
      const o = order(coach);
      return o && o.intent ? o : null;
    });
  }
  check("前提", "5件の注文が Webhook で支払い済みになった", true, Object.entries(orders).map(([n, o]) => `${n} ${usd(o.total)}`).join("・"));

  // 異議（D1・D2）は支払いの少しあとに Stripe が作る。注文に結び付いて記録されるまで待つ（凍結を確かめる前に要る）。
  for (const name of ["D1", "D2"]) {
    const found = await waitFor(`${name} の異議の記録`, () => dispute(orders[name].id), 300_000).catch(() => null);
    check(name === "D1" ? "CB1" : "CB2", "異議が注文に結び付いて記録された", !!found, found ? found.status : "記録なし");
  }

  // 1. tick の前の状態。
  const before = { A: units(orders.A.id), B: units(orders.B.id), C: units(orders.C.id) };
  check("R1", "A は回答待ち", before.A.single === "awaiting_answer", before.A.single);
  check("R2", "B は依頼を作らず返金待ち（請求先の州の不一致）",
    before.B.single === "refund_approved_awaiting_execution" && sql(`SELECT count(*) FROM review_requests WHERE id::text = ${lit(orders.B.id)}`) === "0",
    before.B.single);
  check("P", "C はグループ1とまとめの2単位が回答待ち",
    before.C["group:1"] === "awaiting_answer" && before.C.summary === "awaiting_answer" && Object.keys(before.C).length === 2,
    JSON.stringify(before.C));

  // 2. 時計を進める：A の単位、C のグループ1だけ、D1 の単位。
  shiftClock(orders.A.id, "single");
  shiftClock(orders.C.id, "group:1");
  shiftClock(orders.D1.id, "single");
  await tick("1回目");

  // R1
  const aRefunds = await refundsOf(orders.A.intent);
  check("R1", "Stripe の返金が1件・$50.00", aRefunds.length === 1 && sum(aRefunds) === orders.A.total,
    `${aRefunds.length}件 ${usd(sum(aRefunds))} ${aRefunds.map((r) => r.status).join(",")}`);
  check("R1", "単位が refunded・取引記録が refunded・返金の記録額が一致",
    units(orders.A.id).single === "refunded" && recordStatus(orders.A.id) === "refunded" && recordRefundCents(orders.A.id) === sum(aRefunds),
    `${units(orders.A.id).single}/${recordStatus(orders.A.id)}/${usd(recordRefundCents(orders.A.id))}`);
  // R2
  const bRefunds = await refundsOf(orders.B.intent);
  check("R2", "Stripe の返金が1件・$50.00", bRefunds.length === 1 && sum(bRefunds) === orders.B.total,
    `${bRefunds.length}件 ${usd(sum(bRefunds))}`);
  check("R2", "単位が refunded・取引記録が refunded",
    units(orders.B.id).single === "refunded" && recordStatus(orders.B.id) === "refunded",
    `${units(orders.B.id).single}/${recordStatus(orders.B.id)}`);
  // P（1段目）
  const cRefunds1 = await refundsOf(orders.C.intent);
  const cUnits1 = units(orders.C.id);
  check("P", "グループ1だけ返金：Stripe の返金1件・総額より小さい",
    cRefunds1.length === 1 && sum(cRefunds1) > 0 && sum(cRefunds1) < orders.C.total,
    `${cRefunds1.length}件 ${usd(sum(cRefunds1))} / 総額 ${usd(orders.C.total)}`);
  check("P", "グループ1が refunded・まとめは回答待ち・取引記録が partially_refunded・記録額が一致",
    cUnits1["group:1"] === "refunded" && cUnits1.summary === "awaiting_answer" && recordStatus(orders.C.id) === "partially_refunded" && recordRefundCents(orders.C.id) === sum(cRefunds1),
    `${cUnits1["group:1"]}/${cUnits1.summary}/${recordStatus(orders.C.id)}`);
  // CB1（凍結）
  const d1Refunds = await refundsOf(orders.D1.intent);
  check("CB1", "異議の間は期限を過ぎても返金しない（凍結）", d1Refunds.length === 0 && units(orders.D1.id).single !== "refunded",
    `返金 ${d1Refunds.length}件・単位 ${units(orders.D1.id).single}`);

  // 3. 2回目の tick で返金が増えない（冪等）。
  await tick("2回目");
  const again = { A: (await refundsOf(orders.A.intent)).length, B: (await refundsOf(orders.B.intent)).length, C: (await refundsOf(orders.C.intent)).length, D1: (await refundsOf(orders.D1.intent)).length };
  check("R1", "2回目の tick で返金が増えない", again.A === 1 && again.B === 1 && again.C === 1 && again.D1 === 0, JSON.stringify(again));

  // 4. P（2段目）：まとめも進める → 合計が総額と一致して refunded。
  shiftClock(orders.C.id, "summary");
  await tick("3回目");
  const cRefunds2 = await refundsOf(orders.C.intent);
  check("P", "まとめも返金：Stripe の返金2件・合計が総額と一致",
    cRefunds2.length === 2 && sum(cRefunds2) === orders.C.total, `${cRefunds2.length}件 ${usd(sum(cRefunds2))}（${cRefunds2.map((r) => usd(r.amount)).join("＋")}）`);
  check("P", "単位がすべて refunded・取引記録が refunded",
    Object.values(units(orders.C.id)).every((s) => s === "refunded") && recordStatus(orders.C.id) === "refunded" && recordRefundCents(orders.C.id) === orders.C.total,
    recordStatus(orders.C.id));

  // 5. CB1：証拠の記録と、運営の API での提出。
  const d1 = dispute(orders.D1.id);
  if (d1) {
    const kinds = rows(`SELECT DISTINCT kind FROM fraud_evidence_records WHERE order_id = ${lit(orders.D1.id)} ORDER BY kind`).map(([k]) => k);
    check("CB1", "証拠に異議と不正判定（3D セキュア・Radar）が記録された", kinds.includes("dispute") && kinds.includes("screening"), kinds.join(","));
    const held = sql(`SELECT count(*) FROM review_requests WHERE id::text = ${lit(orders.D1.id)} AND retention_hold_at IS NOT NULL`);
    check("CB1", "異議を受けた注文の動画に保全ホールドが立った", held === "1", held === "1" ? "あり" : "なし");
    // 運営者が同意の記録を証拠として登録する（参照と要約値だけ）。
    const [consent] = rows(`SELECT id, kind, version, to_char(consented_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM consent_logs
      WHERE user_id = ${lit(requester)} ORDER BY consented_at DESC, id DESC LIMIT 1`);
    if (consent) {
      const recorded = await adminPost("/v1/admin/coaching/fraud/evidence", {
        order_id: orders.D1.id, kind: "consent", reference_id: `consent_logs:${consent[0]}`,
        digest: createHash("sha256").update(consent.join("\u0000")).digest("hex"), occurred_at: consent[3],
      });
      check("CB1", "運営の API で同意の証拠を記録できた", recorded.status === 200, `${recorded.status} ${recorded.json?.code ?? ""}`);
    } else {
      check("CB1", "運営の API で同意の証拠を記録できた", false, "同意の記録が見つからない");
    }
    const submitted = await adminPost(`/v1/admin/coaching/fraud/disputes/${encodeURIComponent(d1.id)}/evidence`);
    check("CB1", "運営の API（テストモード限定）で証拠を Stripe に提出できた", submitted.status === 200, `${submitted.status} ${submitted.json?.code ?? submitted.json?.status ?? ""}`);
    const reviewed = await waitFor("D1 の under_review", () => {
      const d = dispute(orders.D1.id);
      return d && d.status === "under_review" ? d : null;
    }, 120_000).catch(() => dispute(orders.D1.id));
    check("CB1", "Webhook で under_review になり、提出済みが記録された", reviewed?.status === "under_review" && reviewed?.submitted, `${reviewed?.status}/${reviewed?.submitted}`);
  }

  // 6. CB2：Stripe のテスト用の勝ちの証拠で決着させる。
  const d2 = dispute(orders.D2.id);
  if (d2) {
    await stripe(`/v1/disputes/${encodeURIComponent(d2.id)}`, { method: "POST", form: { "evidence[uncategorized_text]": "winning_evidence", submit: "true" } });
    const won = await waitFor("D2 の won", () => {
      const d = dispute(orders.D2.id);
      return d && d.status === "won" ? d : null;
    }, 240_000).catch(() => dispute(orders.D2.id));
    check("CB2", "Webhook で won として記録された", won?.status === "won", won?.status ?? "記録なし");
    const d2Refunds = await refundsOf(orders.D2.intent);
    check("CB2", "決着の間にアプリが返金していない", d2Refunds.length === 0, `${d2Refunds.length}件`);
  }
}

try {
  await main();
} catch (err) {
  check("実行", "途中で止まった", false, err instanceof Error ? err.message : String(err));
}

// 要約に書く値は、日本語・英数字と一部の記号だけに絞る（API の応答の文字をそのまま Markdown に入れない）。
const safe = (text) => String(text).replace(/[^\p{L}\p{N} $.,:/+()（）・＋\-_{}"]/gu, "").slice(0, 200);
const summary = [
  "## Stripe テストモード：購入・返金・部分返金・チャージバック演習（本体 #2075）",
  "",
  "本番の実決済ではない。部分返金（P）は、単位ごとに時計を進めて作った状態で確かめている（今の画面・処理からは単位ごとの期限超過は起きない）。",
  "",
  "| シナリオ | 確認 | 結果 | 値 |",
  "| --- | --- | --- | --- |",
  ...results.map((r) => `| ${r.scenario} | ${r.name} | ${r.ok ? "OK" : "NG"} | ${safe(r.detail)} |`),
  "",
].join("\n");
if (process.env.GITHUB_STEP_SUMMARY) appendFileSync(process.env.GITHUB_STEP_SUMMARY, summary);
console.log(summary);
process.exit(failed ? 1 : 0);
