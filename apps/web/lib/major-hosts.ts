import { rememberImport, type ImportInfo } from "./import-freshness";
import { apiFetch } from "./api";
import type { MajorHost } from "./types";

let cachedHosts: MajorHost[] | null = null;
let hostsRequest: Promise<MajorHost[]> | null = null;
// 消したあとに、消す前に始めた読み込みが古い一覧を書き戻さないよう、消すたびに進める。
let generation = 0;

export function peekMajorHosts() {
  return cachedHosts;
}

export function clearMajorHosts() {
  generation++;
  cachedHosts = null;
  hostsRequest = null;
}

export function loadMajorHosts() {
  if (cachedHosts) return Promise.resolve(cachedHosts);
  if (!hostsRequest) {
    const startedAt = generation;
    const request: Promise<MajorHost[]> = apiFetch<ImportInfo & { hosts: MajorHost[] }>("/v1/major-hosts")
      .then((data) => {
        const hosts = data.hosts ?? [];
        rememberImport(hosts, data);
        if (startedAt === generation) cachedHosts = hosts;
        return hosts;
      })
      .catch((err) => {
        if (hostsRequest === request) hostsRequest = null;
        throw err;
      });
    hostsRequest = request;
  }
  return hostsRequest;
}

// 開催都市の写真1枚と、その作者・ライセンス・出典（#1553）。
export type HostPhotoCredit = {
  url: string;
  author: string;
  title: string;
  license: string;
  licenseUrl: string;
  sourceUrl: string;
};

function field(value: string | null | undefined) {
  return typeof value === "string" ? value.trim() : "";
}

// displayableHostPhoto は、表示してよい写真だけを返す（fail closed）。
// ライセンス名か出典が空の行（移行直後の既存行・旧 API の応答など）は、写真ごと出さない。
// 作者が空なのはパブリックドメイン等であり得るので、それだけでは隠さない。
export function displayableHostPhoto(host: MajorHost): HostPhotoCredit | null {
  const url = field(host.image_url);
  const license = field(host.image_license);
  const sourceUrl = field(host.image_source_url);
  if (!url || !license || !sourceUrl.startsWith("https://")) return null;
  const licenseUrl = field(host.image_license_url);
  return {
    url,
    author: field(host.image_author),
    title: field(host.image_title),
    license,
    licenseUrl: licenseUrl.startsWith("https://") ? licenseUrl : "",
    sourceUrl,
  };
}

// 先読みは、表示する写真だけにする。
export function displayableHostPhotoUrls(hosts: MajorHost[]) {
  return hosts.map((host) => displayableHostPhoto(host)?.url ?? "").filter((url) => url !== "");
}
