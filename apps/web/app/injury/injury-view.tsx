"use client";
import { L } from "@/lib/i18n";

import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import { Check, ChevronRight } from "lucide-react";
import { EmptyState, ErrorState } from "@/components/empty-state";
import { InjuryMeCards } from "@/components/injury-me-cards";
import { InjuryPartIcon } from "@/components/injury-body-figure";
import { InjuryBodyMap } from "@/components/injury-body-map";
import { useAuth } from "@/components/auth-provider";
import { apiFetch } from "@/lib/api";
import {
  defaultInjuryRegion,
  injuryGroupPath,
  injuryGroupsByRegion,
  type InjuryGroupSummary,
  type InjuryRegion,
} from "@/lib/injury";

// 「共有」タブ。ケガのグループの一覧。
export function InjuryView() {
  const { token, loading } = useAuth();
  const [groups, setGroups] = useState<InjuryGroupSummary[] | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    if (loading) return;
    const controller = new AbortController();
    apiFetch<{ groups: InjuryGroupSummary[] }>("/v1/injury/groups", { token, signal: controller.signal })
      .then((result) => {
        setGroups(result.groups ?? []);
        setFailed(false);
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      });
    return () => controller.abort();
  }, [token, loading]);

  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-200">{L("同じ怪我をしている人たちと気持ちを共有して復帰を目指そう！")}</p>
      <InjuryMeCards token={token} />

      {failed ? (
        <ErrorState message={L("グループの取得に失敗しました。時間をおいて、もう一度開いてください。")} />
      ) : groups === null ? (
        <div role="status" aria-busy="true" className="space-y-3">
          <p className="sr-only">{L("グループを読み込んでいます")}</p>
          <div className="mx-auto h-60 w-64 motion-safe:animate-pulse rounded-2xl glass bg-white/12" />
          {Array.from({ length: 3 }, (_, i) => (
            <div key={i} className="h-16 motion-safe:animate-pulse rounded-2xl glass bg-white/12" />
          ))}
        </div>
      ) : groups.length === 0 ? (
        <EmptyState title={L("グループがありません")} body={L("しばらくしてからもう一度開いてください。")} />
      ) : (
        <InjuryGroupPicker groups={groups} />
      )}
    </div>
  );
}

// 体のイラストでまとまりを選び、その中のケガのグループを並べる。
export function InjuryGroupPicker({ groups }: { groups: InjuryGroupSummary[] }) {
  const [picked, setPicked] = useState<InjuryRegion | null>(null);
  const results = useRef<HTMLDivElement>(null);
  const regions = injuryGroupsByRegion(groups);
  const selected = picked ?? defaultInjuryRegion(groups);
  const members = Object.fromEntries(regions.map((region) => [region.value, region.members])) as Record<InjuryRegion, number>;
  const current = regions.find((region) => region.value === selected) ?? regions[0];

  function selectRegion(region: InjuryRegion) {
    setPicked(region);
    // 選択後の一覧を描画してから、その先頭へ移る。同じ場所の再タップでも移動する。
    requestAnimationFrame(() => results.current?.scrollIntoView({
      behavior: window.matchMedia("(prefers-reduced-motion: reduce)").matches ? "instant" : "smooth",
      block: "start",
    }));
  }

  return (
    <section aria-label={L("体の場所からグループを選ぶ")} className="space-y-3">
      <p className="text-center text-sm text-slate-300">{L("痛いところをタップ")}</p>
      <InjuryBodyMap members={members} selected={selected} onSelect={selectRegion} />
      <div role="group" aria-label={L("体の場所")} className="flex flex-wrap justify-center gap-2">
        {regions.map((region) => (
          <button
            key={region.value}
            type="button"
            aria-pressed={region.value === selected}
            onClick={() => selectRegion(region.value)}
            className={`rounded-full border px-3 py-1 text-sm font-semibold transition active:scale-[0.97] ${
              region.value === selected ? "border-blue-400 bg-blue-400 text-slate-950" : "border-white/20 glass bg-white/10 text-slate-200 hover:bg-white/16"
            }`}
          >
            {region.label}
          </button>
        ))}
      </div>
      <div ref={results} className="scroll-mt-24">
        {current.groups.length === 0 ? (
          <p className="py-4 text-center text-sm text-slate-300">{L("この場所のグループはまだありません。")}</p>
        ) : (
          <ul className="space-y-2" aria-label={L("{label}のグループ", { label: current.label })}>
            {current.groups.map((group) => (
              <li key={group.body_part}>
                <Link
                  href={injuryGroupPath(group.body_part)}
                  className={`flex items-center gap-3 rounded-card py-2 pl-2 pr-4 transition-colors ${
                    group.me ? "border border-blue-400 bg-blue-950/50 hover:bg-blue-950/70 active:bg-blue-500/30" : "app-card hover:bg-white/16 active:bg-slate-500/15"
                  }`}
                >
                  <InjuryPartIcon part={group.body_part} className="h-16 w-9 shrink-0" />
                  <span className="min-w-0 flex-1 text-base font-bold">{L(group.body_part_label)}</span>
                  <span className="flex shrink-0 flex-col items-end gap-1 text-right">
                    <span className="block text-sm text-slate-200">{L("{members}人", { members: group.members })}</span>
                    {group.me ? (
                      <span className="inline-flex items-center justify-center gap-1 whitespace-nowrap rounded-full border border-blue-300/40 bg-blue-500/15 px-3 py-1.5 text-xs font-semibold text-blue-100">
                        <Check className="size-3.5 shrink-0" aria-hidden />
                        {L("参加中 · {stage_label}", { stage_label: L(group.me.stage_label) })}
                      </span>
                    ) : (
                      <span className="inline-flex items-center justify-center gap-0.5 whitespace-nowrap rounded-full bg-blue-600 px-3.5 py-2 text-sm font-semibold text-pure-white shadow-xs">
                        {L("グループに入る")}
                        <ChevronRight className="size-4 shrink-0" aria-hidden />
                      </span>
                    )}
                  </span>
                </Link>
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
