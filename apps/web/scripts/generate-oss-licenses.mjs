// OSS ライセンス表記ページ（/legal/oss）の一覧データを作る（本体 #2317）。
// 実行：apps/web をカレントディレクトリにして `node scripts/generate-oss-licenses.mjs`。
// 入力パスはこのスクリプトの位置から解決するので、どこから実行しても同じ結果になる。
// Node 標準ライブラリのみ。ネットワークにはつながない。
//
// - Web：apps/web/package-lock.json の packages のうち dev でないもの（本番依存）。
//   license フィールドが無いパッケージがあればエラーで止める（黙って落とさない）。
// - API：apps/api/go.mod の require 全モジュール（直接・間接）。ライセンスは go.mod から
//   分からないので下の対応表で引く。対応表に無いモジュールはエラーで止める
//   （未確認のライセンスを表記へ載せないため。依存を足したら確認してから表に追加する）。
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const repoRoot = path.resolve(webRoot, "..", "..");

export const defaultPaths = {
  packageLock: path.join(webRoot, "package-lock.json"),
  goMod: path.join(repoRoot, "apps", "api", "go.mod"),
  output: path.join(webRoot, "lib", "oss-licenses.generated.ts"),
};

// Go モジュールのライセンス対応表（2026-12-23 確認済み、本体 #2317）。
export const goModuleLicenses = {
  "github.com/MicahParks/keyfunc/v3": "Apache-2.0",
  "github.com/MicahParks/jwkset": "Apache-2.0",
  "github.com/anthropics/anthropic-sdk-go/v2": "Apache-2.0",
  "github.com/go-logr/logr": "Apache-2.0",
  "github.com/go-logr/stdr": "Apache-2.0",
  "github.com/pb33f/ordered-map/v2": "Apache-2.0",
  "github.com/standard-webhooks/standard-webhooks/libraries": "Apache-2.0",
  "go.opentelemetry.io/auto/sdk": "Apache-2.0",
  "go.opentelemetry.io/otel": "Apache-2.0",
  "go.opentelemetry.io/otel/log": "Apache-2.0",
  "go.opentelemetry.io/otel/metric": "Apache-2.0",
  "go.opentelemetry.io/otel/trace": "Apache-2.0",
  "go.yaml.in/yaml/v4": "Apache-2.0",
  "github.com/SherClockHolmes/webpush-go": "MIT",
  "github.com/go-chi/chi/v5": "MIT",
  "github.com/go-chi/cors": "MIT",
  "github.com/golang-jwt/jwt/v5": "MIT",
  "github.com/golang-migrate/migrate/v4": "MIT",
  "github.com/jackc/pgx/v5": "MIT",
  "github.com/jackc/pgpassfile": "MIT",
  "github.com/jackc/pgservicefile": "MIT",
  "github.com/jackc/puddle/v2": "MIT",
  "github.com/joho/godotenv": "MIT",
  "github.com/buger/jsonparser": "MIT",
  "github.com/cespare/xxhash/v2": "MIT",
  "github.com/invopop/jsonschema": "MIT",
  "github.com/lib/pq": "MIT",
  "github.com/tidwall/gjson": "MIT",
  "github.com/tidwall/match": "MIT",
  "github.com/tidwall/pretty": "MIT",
  "github.com/tidwall/sjson": "MIT",
  "github.com/google/uuid": "BSD-3-Clause",
  "github.com/bahlo/generic-list-go": "BSD-3-Clause",
  "golang.org/x/crypto": "BSD-3-Clause",
  "golang.org/x/net": "BSD-3-Clause",
  "golang.org/x/text": "BSD-3-Clause",
  "golang.org/x/sync": "BSD-3-Clause",
  "golang.org/x/time": "BSD-3-Clause",
};

function byName(a, b) {
  if (a.name !== b.name) return a.name < b.name ? -1 : 1;
  if (a.version !== b.version) return a.version < b.version ? -1 : 1;
  return 0;
}

// package-lock.json（lockfileVersion 2/3）の本番依存。
export function webEntriesFromLock(lock) {
  if (!lock || typeof lock.packages !== "object") throw new Error("package-lock.json に packages がありません");
  const seen = new Map();
  const missing = [];
  for (const [key, info] of Object.entries(lock.packages)) {
    if (key === "" || info.dev) continue;
    const marker = "node_modules/";
    const at = key.lastIndexOf(marker);
    const name = at >= 0 ? key.slice(at + marker.length) : key;
    if (info.link) continue;
    const license = typeof info.license === "string" ? info.license.trim() : "";
    if (!license) {
      missing.push(key);
      continue;
    }
    const version = String(info.version ?? "");
    const id = `${name}\u0000${version}\u0000${license}`;
    if (!seen.has(id)) seen.set(id, { name, version, license });
  }
  if (missing.length) throw new Error(`license フィールドが無い本番依存があります: ${missing.join(", ")}`);
  return [...seen.values()].sort(byName);
}

// go.mod の require（ブロック形式・1行形式の両方）。
export function goModules(goMod) {
  const out = [];
  let inBlock = false;
  for (const raw of goMod.split("\n")) {
    const line = raw.replace(/\/\/.*$/, "").trim();
    if (!line) continue;
    if (inBlock) {
      if (line === ")") {
        inBlock = false;
        continue;
      }
      const [name, version] = line.split(/\s+/);
      out.push({ name, version });
      continue;
    }
    if (/^require\s*\($/.test(line)) {
      inBlock = true;
      continue;
    }
    const single = /^require\s+(\S+)\s+(\S+)$/.exec(line);
    if (single) out.push({ name: single[1], version: single[2] });
  }
  return out;
}

export function apiEntriesFromGoMod(goMod, table = goModuleLicenses) {
  const missing = [];
  const entries = goModules(goMod).map(({ name, version }) => {
    const license = Object.hasOwn(table, name) ? table[name] : undefined;
    if (!license) missing.push(name);
    return { name, version, license };
  });
  if (missing.length) throw new Error(`ライセンス対応表に無い Go モジュールがあります（確認してから goModuleLicenses に追加する）: ${missing.join(", ")}`);
  return entries.sort(byName);
}

export function renderModule(web, api) {
  const row = (e) => `  { name: ${JSON.stringify(e.name)}, version: ${JSON.stringify(e.version)}, license: ${JSON.stringify(e.license)} },`;
  return [
    "// 自動生成。手で編集しない。再生成は apps/web で node scripts/generate-oss-licenses.mjs",
    "// 入力：apps/web/package-lock.json（本番依存）と apps/api/go.mod（本体 #2317）。",
    "",
    "export type OssLicenseEntry = { name: string; version: string; license: string };",
    "",
    "export const webOssLicenses: readonly OssLicenseEntry[] = [",
    ...web.map(row),
    "];",
    "",
    "export const apiOssLicenses: readonly OssLicenseEntry[] = [",
    ...api.map(row),
    "];",
    "",
  ].join("\n");
}

export function generate(paths = defaultPaths) {
  const lock = JSON.parse(fs.readFileSync(paths.packageLock, "utf8"));
  const goMod = fs.readFileSync(paths.goMod, "utf8");
  return renderModule(webEntriesFromLock(lock), apiEntriesFromGoMod(goMod));
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    const text = generate();
    fs.writeFileSync(defaultPaths.output, text);
    console.log(`wrote ${path.relative(process.cwd(), defaultPaths.output)}`);
  } catch (error) {
    console.error(error instanceof Error ? error.message : error);
    process.exit(1);
  }
}
