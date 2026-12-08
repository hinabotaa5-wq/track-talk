// 決済 E2E（#1423 項目1）用の Cloudinary Admin API の代わり。API が申込みのときに動画の情報を確かめる問い合わせにだけ答える。
// 動画そのものの送信（ブラウザ → api.cloudinary.com）は spec の中で差し替える。本物の Cloudinary には何も送らない。
import { createServer } from "node:http";

const server = createServer((req, res) => {
  const path = new URL(req.url ?? "/", "http://127.0.0.1").pathname;
  // GET /v1_1/<cloud>/resources/video/authenticated/<public_id>
  if (req.method === "GET" && /^\/v1_1\/[^/]+\/resources\/video\/authenticated\//.test(path)) {
    res.writeHead(200, { "content-type": "application/json" });
    res.end(JSON.stringify({ resource_type: "video", type: "authenticated", format: "mp4", bytes: 1024, duration: 5, derived: [] }));
    return;
  }
  // API の起動時のアップロード設定（upload_presets）の登録。受け付けたことにする。
  if (req.method === "POST" && /^\/v1_1\/[^/]+\/upload_presets$/.test(path)) {
    res.writeHead(200, { "content-type": "application/json" });
    res.end("{}");
    return;
  }
  res.writeHead(404, { "content-type": "application/json" });
  res.end(JSON.stringify({ error: { message: "not found" } }));
});

server.listen(54322, "127.0.0.1");
