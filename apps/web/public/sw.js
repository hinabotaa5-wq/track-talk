// TrackTalk の service worker。Web Push の表示とタップ、アプリアイコンのバッジ、静的アセットのキャッシュを扱う。
// 画面（HTML）と API はキャッシュしない（古い画面が残る方が困るため）。キャッシュするのは、内容が変わると
// URL も変わる JS・CSS・フォント（/_next/static/）と、アイコン・起動画像（/icons/・/startup/）だけ（本体 #1165）。

// 静的アセットのキャッシュ。中身の決め方を変えたときは版を上げる（activate で古い版を消す）。
const staticCacheName = "tracktalk-static-v1";
const staticCachePrefix = "tracktalk-static-";
const staticPathPrefixes = ["/_next/static/", "/icons/", "/startup/"];

self.addEventListener("install", () => {
  self.skipWaiting();
});

self.addEventListener("activate", (event) => {
  event.waitUntil((async () => {
    // 自分の版以外の静的アセットのキャッシュだけを消す。通知の紐付け（tracktalk-push）には触らない。
    try {
      const names = await caches.keys();
      await Promise.all(names
        .filter((name) => name.startsWith(staticCachePrefix) && name !== staticCacheName)
        .map((name) => caches.delete(name)));
    } catch {
      // 消せなくても有効化は止めない。
    }
    await self.clients.claim();
  })());
});

// キャッシュしてよい要求か。同じオリジンの GET で、上の静的アセットのパスだけ。画面の移動（HTML）は必ず外す。
function isStaticAssetRequest(request) {
  if (request.method !== "GET") return false;
  if (request.mode === "navigate") return false;
  if (request.headers && request.headers.get("range")) return false;
  let url;
  try {
    url = new URL(request.url);
  } catch {
    return false;
  }
  if (url.origin !== self.location.origin) return false;
  return staticPathPrefixes.some((prefix) => url.pathname.startsWith(prefix));
}

// 静的アセットは、キャッシュにあればそれを返し、無ければ取りに行って成功したものだけ入れる（cache-first）。
// それ以外の要求には respondWith しない（ブラウザがそのままネットワークへ送る）。
self.addEventListener("fetch", (event) => {
  const request = event.request;
  if (!isStaticAssetRequest(request)) return;
  event.respondWith((async () => {
    let cache;
    try {
      cache = await caches.open(staticCacheName);
      const cached = await cache.match(request);
      if (cached) return cached;
    } catch {
      cache = undefined;
    }
    const response = await fetch(request);
    if (cache && response && response.ok && response.type === "basic") {
      const copy = response.clone();
      event.waitUntil(cache.put(request, copy).catch(() => undefined));
    }
    return response;
  })());
});

self.addEventListener("push", (event) => {
  let data = {};
  try {
    data = event.data ? event.data.json() : {};
  } catch {
    data = {};
  }
  const locks = self.navigator.locks;
  if (!locks || typeof data?.subscription_id !== "string") return;
  event.waitUntil(locks.request("tracktalk-push", async () => {
    const cache = await caches.open("tracktalk-push");
    const entry = await cache.match("/.tracktalk-push-binding");
    const binding = await entry?.json();
    if (binding?.subscriptionId !== data.subscription_id) return;

    const title = typeof data.title === "string" && data.title ? data.title : "TrackTalk";
    const options = {
      body: typeof data.body === "string" ? data.body : "",
      icon: "/icon",
      badge: "/icon",
      tag: typeof data.tag === "string" && data.tag ? data.tag : undefined,
      data: { url: typeof data.url === "string" ? data.url : "/" },
    };
    // アイコンバッジは、推測で増やさず、送られてきた未読数だけを使う。
    // 欠落・不正のときは触らない（次に開いたとき画面側の正本で直る）。
    // 失敗で通知表示を止めないよう、通知とは別に構える。
    const badgeWork = applyAppBadge(data);
    try {
      await self.registration.showNotification(title, options);
    } finally {
      await badgeWork;
    }
  }));
});

// 送られてきた未読数をアプリアイコンのバッジに写す。検証と握りつぶしの方針は
// 画面側の lib/app-badge.ts と同じ（単体ファイルのため処理をここに持つ）。
// 安全な非負整数ならその値、0 ならクリア、それ以外は呼び出し自体をしない。
// 未対応の環境では何もしない。決して投げない。
async function applyAppBadge(data) {
  try {
    const count = data && data.unread_count;
    if (typeof count !== "number" || !Number.isSafeInteger(count) || count < 0) return;
    if (count === 0) {
      if (typeof self.navigator.clearAppBadge === "function") await self.navigator.clearAppBadge();
      return;
    }
    if (typeof self.navigator.setAppBadge === "function") await self.navigator.setAppBadge(count);
  } catch {
    // バッジが出せなくても通知の表示は変えない。
  }
}

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  // 通知に入っている URL は自分のサイトの中だけ開く。
  let target = new URL("/", self.location.origin);
  try {
    const url = new URL(event.notification.data && event.notification.data.url, self.location.origin);
    if (url.origin === self.location.origin) target = url;
  } catch {
    // そのままトップを開く
  }
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then(async (windows) => {
      for (const client of windows) {
        if (client.url === target.href && "focus" in client) return client.focus();
      }
      // アプリがすでに開いているときは、その画面を通知の行き先へ移す。
      // (開いている画面を前に出すだけだと、行き先に飛ばない)
      for (const client of windows) {
        if (!("focus" in client) || !("navigate" in client)) continue;
        try {
          const focused = await client.focus();
          const moved = await focused.navigate(target.href);
          if (moved) return moved;
        } catch {
          // 移せなければ新しく開く
        }
      }
      return self.clients.openWindow(target.href);
    }),
  );
});
