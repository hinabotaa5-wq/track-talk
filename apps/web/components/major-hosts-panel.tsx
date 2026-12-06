"use client";
import { L, localizeJaDate } from "@/lib/i18n";

import { PageLoading } from "@/components/page-loading";

import { useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { ChevronLeft } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useLeaveGuard } from "@/components/leave-guard";
import { EmptyState, ErrorState } from "@/components/empty-state";
import { cityPhotoSrc, preloadCityPhotos } from "@/lib/city-photo";
import { loadMajorHosts, peekMajorHosts } from "@/lib/major-hosts";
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
        preloadCityPhotos(next.map((host) => host.image_url), "high");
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
        const rows = [
          { label: L("日程"), value: scheduleRange(localizeJaDate(host.schedule_label)) },
          host.venue ? { label: L("会場"), value: host.venue } : null,
          host.country ? { label: L("開催国"), value: host.country } : null,
        ].filter((row) => row !== null);
        return (
          <article key={`${host.kind}-${host.year}`} className="space-y-6">
            <HostPhoto url={host.image_url} alt={cityName(host)} />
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
  if (name.endsWith("市") && name.length > 1) return name.slice(0, -1); // i18n-data
  return name;
}

function scheduleRange(label: string) {
  const rest = label.replace(/^\d{4}年/, "");
  if (rest.includes("日")) return rest; // i18n-data
  if (/^\d{1,2}月$/.test(rest)) return L("{rest}（日にち未定）", { rest });
  return L("日程未定");
}

function HostPhoto({ url, alt }: { url: string; alt: string }) {
  const preferred = cityPhotoSrc(url);
  const [src, setSrc] = useState(preferred);
  const [failed, setFailed] = useState(false);
  const visible = src !== "" && !failed;
  return (
    <div className="relative aspect-[4/3] overflow-hidden rounded-xl bg-black/25">
      {visible ? (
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
          <p className="absolute inset-x-0 bottom-0 bg-gradient-to-t from-black/55 to-transparent px-4 pb-2 pt-8 text-xs text-pure-white">{L("写真: Wikimedia Commons")}</p>
        </>
      ) : null}
    </div>
  );
}

function kindLabel(kind: MajorHost["kind"]) {
  return kind === "olympics" ? L("オリンピック") : L("世界陸上");
}
