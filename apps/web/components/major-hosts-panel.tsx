"use client";
import { ImportFreshness } from "@/components/import-freshness";
import { currentLocale, englishLoaded, L, localizeJaDate } from "@/lib/i18n";
import { formatMonthHeading } from "@/lib/format";

import { PageLoading } from "@/components/page-loading";

import { useEffect, useState, type ReactNode } from "react";
import { useRouter } from "next/navigation";
import { ChevronLeft } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useLeaveGuard } from "@/components/leave-guard";
import { EmptyState, ErrorState } from "@/components/empty-state";
import { cityPhotoSrc, preloadCityPhotos } from "@/lib/city-photo";
import { majorHostCountry } from "@/lib/competition-display";
import { displayableHostPhoto, displayableHostPhotoUrls, loadMajorHosts, peekMajorHosts, type HostPhotoCredit } from "@/lib/major-hosts";
import type { MajorHost } from "@/lib/types";

export function MajorHostsPanel({ initialHosts = null }: { initialHosts?: MajorHost[] | null }) {
  const [hosts, setHosts] = useState<MajorHost[] | null>(() => peekMajorHosts() ?? initialHosts);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(() => (peekMajorHosts() ?? initialHosts) === null);

  useEffect(() => {
    let active = true;
    loadMajorHosts()
      .then((next) => {
        if (!active) return;
        preloadCityPhotos(displayableHostPhotoUrls(next), "high");
        setHosts(next);
        setError("");
      })
      .catch(() => {
        if (active) setError(L("開催地を取得できませんでした。"));
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, []);

  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-bold text-slate-100">{L("今後の世界陸上・オリンピック")}</h1>
      {hosts ? <ImportFreshness rows={hosts} /> : null}
      {loading ? <PageLoading label={L("読み込み中...")} /> : <MajorHostList hosts={hosts ?? []} error={error} />}
    </div>
  );
}

export function BackButton() {
  const router = useRouter();
  const { confirmLeave } = useLeaveGuard();
  function goBack() {
    const go = () => {
      if (window.history.length > 1) router.back();
      else router.push("/competitions");
    };
    if (!confirmLeave(go)) go();
  }
  return (
    <Button type="button" variant="secondary" className="h-11 w-full gap-1 md:w-fit" onClick={goBack}>
      <ChevronLeft className="size-5" aria-hidden />{L("戻る")}</Button>
  );
}

function MajorHostList({ hosts, error }: { hosts: MajorHost[]; error: string }) {
  if (error) return <ErrorState message={error} />;
  if (hosts.length === 0) {
    return <EmptyState title={L("今後の開催地はまだありません")} body={L("開催地が決まると、ここに表示されます。")} />;
  }
  return (
    <div className="space-y-10">
      {hosts.map((host) => {
        // 開催国は英語表示でも出す（#2099）。英語名が分からない国は行ごと出さない。
        const country = majorHostCountry(host.country);
        const rows = [
          { label: L("日程"), value: scheduleRange(host.schedule_label, host.year) },
          // 英語表示では日本語の会場を出さない（R-07）。
          host.venue && !(currentLocale() === "en" && /[぀-ヿ㐀-鿿]/.test(host.venue)) ? { label: L("会場"), value: host.venue } : null,
          country ? { label: L("開催国"), value: country } : null,
        ].filter((row) => row !== null);
        return (
          <article key={`${host.kind}-${host.year}`} className="space-y-6">
            <HostPhoto photo={displayableHostPhoto(host)} alt={cityName(host)} />
            <h2 className="text-3xl font-bold text-slate-100">{cityName(host)}</h2>
            <p className="text-sm text-slate-200">{L("{year}年・{v1}", { year: host.year, v1: kindLabel(host.kind) })}</p>
            <div>
              <h3 className="mb-2 text-xl font-semibold text-slate-100">{L("詳細")}</h3>
              <dl className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-4">
                {rows.map((row) => (
                  <div key={row.label}>
                    <dt className="text-sm text-slate-200">{row.label}</dt>
                    <dd className="mt-1 whitespace-pre-wrap text-slate-100">{row.value}</dd>
                  </div>
                ))}
                {host.page_url ? (
                  <div>
                    <dt className="text-sm text-slate-200">{L("関連ページ")}</dt>
                    <dd className="mt-1">
                      <a href={host.page_url} target="_blank" rel="noopener noreferrer" className="inline-block text-blue-400 transition active:scale-[0.98]">
                        Wikipedia
                      </a>
                    </dd>
                  </div>
                ) : null}
              </dl>
            </div>
          </article>
        );
      })}
    </div>
  );
}

function cityName(host: MajorHost) {
  const name = host.city || host.country;
  if (currentLocale() === "en" && /[぀-ヿ㐀-鿿]/.test(name)) {
    return host.kind === "olympics" ? `${host.year} Olympic Games` : `${host.year} World Athletics Championships`;
  }
  if (name.endsWith("市") && name.length > 1) return name.slice(0, -1); // i18n-data
  return name;
}

function scheduleRange(label: string, year: number) {
  const rest = label.replace(/^\d{4}年/, "");
  if (rest.includes("日")) return localizeJaDate(rest); // i18n-data
  // 月だけ決まっている開催地。先に localizeJaDate へ通すと "8/2027" になって
  // 月判定に落ち、英語で "Date TBD" になっていた（英語化残件）。
  const month = /^(\d{1,2})月$/.exec(rest);
  if (month) {
    const shown = currentLocale() === "en" && englishLoaded() ? formatMonthHeading(year, Number(month[1]), true) : rest;
    return L("{rest}（日にち未定）", { rest: shown });
  }
  return L("日程未定");
}

function HostPhoto({ photo, alt }: { photo: HostPhotoCredit | null; alt: string }) {
  return (
    <div className="relative aspect-[4/3] overflow-hidden rounded-xl bg-black/25">
      {/* 表示してよい写真が無ければ、背景だけ残して写真も表記も出さない（#1553）。 */}
      {photo ? <HostPhotoImage key={photo.url} photo={photo} alt={alt} /> : null}
    </div>
  );
}

function HostPhotoImage({ photo, alt }: { photo: HostPhotoCredit; alt: string }) {
  const url = photo.url;
  const [src, setSrc] = useState(() => cityPhotoSrc(url));
  const [failed, setFailed] = useState(false);
  if (src === "" || failed) return null;
  return (
    <>
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={src}
        alt={alt}
        decoding="async"
        fetchPriority="high"
        className="h-full w-full object-cover"
        onError={() => {
          if (src !== url && url !== "") {
            setSrc(url);
            return;
          }
          setFailed(true);
        }}
      />
      <PhotoCredit photo={photo} />
    </>
  );
}

const creditLink = "underline decoration-white/60 underline-offset-2 rounded-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-pure-white";

function ExternalLink({ href, children }: { href: string; children: ReactNode }) {
  if (!href) return <>{children}</>;
  return (
    <a href={href} target="_blank" rel="noopener noreferrer" className={creditLink}>
      {children}
    </a>
  );
}

// 写真ごとの表示：写真: {作者}「{タイトル}」/ {ライセンス}（Wikimedia Commons、表示用に切り抜き）。
// 作者（無ければタイトル、どちらも無ければ「Wikimedia Commons」）を出典へ、ライセンス名をライセンスへリンクする。
// 作者・タイトル・ライセンス名は取得値のまま（翻訳しない）、テキストとして差し込む。
function PhotoCredit({ photo }: { photo: HostPhotoCredit }) {
  const { author, title, license } = photo;
  const quotedTitle = title ? L("「{title}」", { title }) : "";
  const source = (children: ReactNode) => <ExternalLink href={photo.sourceUrl}>{children}</ExternalLink>;
  return (
    <p
      data-testid="host-photo-credit"
      className="absolute inset-x-0 bottom-0 break-words bg-gradient-to-t from-black/55 to-transparent px-4 pb-2 pt-8 text-xs text-pure-white [overflow-wrap:anywhere]"
    >
      {L("写真:")}{" "}
      {author ? source(author) : null}
      {author ? quotedTitle : title ? source(quotedTitle) : null}
      {author || title ? (title ? "/ " : " / ") : null}
      <ExternalLink href={photo.licenseUrl}>{license}</ExternalLink>
      {L("（")}
      {author || title ? "Wikimedia Commons" : source("Wikimedia Commons")}
      {L("、表示用に切り抜き）")}
    </p>
  );
}

function kindLabel(kind: MajorHost["kind"]) {
  return kind === "olympics" ? L("オリンピック") : L("世界陸上");
}
