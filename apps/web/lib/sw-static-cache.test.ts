import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import { beforeEach, expect, it, vi } from "vitest";

// public/sw.js の静的アセットのキャッシュ（本体 #1165）。push・バッジの検証は push-worker.test.ts と sw-badge.test.ts。
const origin = "https://track-talk.netlify.app";

type Handler = (event: Record<string, unknown>) => void;
let handlers: Record<string, Handler>;
let stores: Map<string, Map<string, Response>>;
let network: ReturnType<typeof vi.fn>;
let claim: ReturnType<typeof vi.fn>;

function load() {
  handlers = {};
  stores = new Map([["tracktalk-push", new Map()], ["tracktalk-static-v0", new Map()], ["other-app-cache", new Map()]]);
  network = vi.fn(async (request: { url: string }) => {
    const response = new Response(`body:${request.url}`, { status: 200 });
    Object.defineProperty(response, "type", { value: "basic" });
    return response;
  });
  claim = vi.fn(async () => {});
  const caches = {
    keys: async () => [...stores.keys()],
    delete: async (name: string) => stores.delete(name),
    open: async (name: string) => {
      if (!stores.has(name)) stores.set(name, new Map());
      const store = stores.get(name)!;
      return {
        match: async (request: { url: string }) => store.get(request.url)?.clone(),
        put: async (request: { url: string }, response: Response) => { store.set(request.url, response); },
      };
    },
  };
  runInNewContext(readFileSync(new URL("../public/sw.js", import.meta.url), "utf8"), {
    self: {
      location: { origin },
      navigator: {},
      clients: { claim },
      addEventListener: (event: string, handler: Handler) => { handlers[event] = handler; },
      skipWaiting: () => {},
    },
    caches,
    fetch: network,
    URL,
    Response,
  });
}

function request(path: string, init: { method?: string; mode?: string; headers?: Record<string, string>; absolute?: boolean } = {}) {
  const url = init.absolute ? path : `${origin}${path}`;
  const headers = new Headers(init.headers ?? {});
  return { url, method: init.method ?? "GET", mode: init.mode ?? "no-cors", headers };
}

// fetch イベントを送り、respondWith されたら応答を返す。されなければ undefined（ブラウザがそのままネットワークへ）。
async function dispatch(req: ReturnType<typeof request>) {
  let responded: Promise<Response> | undefined;
  const pending: Promise<unknown>[] = [];
  handlers.fetch({
    request: req,
    respondWith: (value: Promise<Response>) => { responded = value; },
    waitUntil: (work: Promise<unknown>) => { pending.push(work); },
  });
  const response = await responded;
  await Promise.all(pending);
  return response;
}

beforeEach(() => load());

it("/_next/static/ の同じオリジンの GET は cache-first（2回目はネットワークに行かない）", async () => {
  const first = await dispatch(request("/_next/static/chunks/abc.js"));
  expect(await first?.text()).toBe(`body:${origin}/_next/static/chunks/abc.js`);
  expect(network).toHaveBeenCalledTimes(1);
  const second = await dispatch(request("/_next/static/chunks/abc.js"));
  expect(await second?.text()).toBe(`body:${origin}/_next/static/chunks/abc.js`);
  expect(network).toHaveBeenCalledTimes(1);
  expect(stores.get("tracktalk-static-v1")?.has(`${origin}/_next/static/chunks/abc.js`)).toBe(true);
});

it("フォント・アイコン・起動画像もキャッシュする", async () => {
  for (const path of ["/_next/static/media/font.woff2", "/icons/icon-192.png", "/startup/iphone.png"]) {
    expect(await dispatch(request(path))).toBeDefined();
  }
  expect(stores.get("tracktalk-static-v1")?.size).toBe(3);
});

it("画面の移動（HTML）・API・GET 以外・他オリジン・その他のパスはキャッシュを通さない", async () => {
  const skipped = [
    request("/_next/static/chunks/abc.js", { mode: "navigate" }),
    request("/coaching", { mode: "navigate" }),
    request("/coaching"),
    request("/api/anything"),
    request("/sw.js?v=4"),
    request("/manifest.webmanifest"),
    request("/icon"),
    request("/_next/static/chunks/abc.js", { method: "POST" }),
    request("/_next/static/chunks/abc.js", { headers: { range: "bytes=0-10" } }),
    request("https://api.example.com/_next/static/chunks/abc.js", { absolute: true }),
    request("https://res.cloudinary.com/icons/x.png", { absolute: true }),
  ];
  for (const req of skipped) expect(await dispatch(req)).toBeUndefined();
  expect(network).not.toHaveBeenCalled();
  expect(stores.has("tracktalk-static-v1")).toBe(false);
});

it("失敗した応答はキャッシュに入れない", async () => {
  network.mockImplementationOnce(async () => new Response("no", { status: 404 }));
  const response = await dispatch(request("/_next/static/chunks/missing.js"));
  expect(response?.status).toBe(404);
  expect(stores.get("tracktalk-static-v1")?.size ?? 0).toBe(0);
});

it("activate で古い版の静的キャッシュだけを消し、通知の紐付けと他のキャッシュは残す", async () => {
  await dispatch(request("/_next/static/chunks/abc.js"));
  let work: Promise<unknown> | undefined;
  handlers.activate({ waitUntil: (pending: Promise<unknown>) => { work = pending; } });
  await work;
  expect([...stores.keys()].sort()).toEqual(["other-app-cache", "tracktalk-push", "tracktalk-static-v1"]);
  expect(claim).toHaveBeenCalledTimes(1);
});
