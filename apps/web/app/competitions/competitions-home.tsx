"use client";
import { ImportFreshness } from "@/components/import-freshness";
import { L } from "@/lib/i18n";

import { Suspense, use, useEffect, useState, type ReactNode } from "react";
import Link from "next/link";
import { ChevronRight, Globe, MessageCircle } from "lucide-react";
import { motion, MotionConfig } from "motion/react";
import { ViewSwitch } from "@/components/view-switch";
import { useSearchParams } from "next/navigation";
import { EmptyState, ErrorState } from "@/components/empty-state";
import { NowRunning } from "@/components/meet-now-running";
import { CompetitionLoadingFrame } from "@/components/loading-frame";
import { loadCompetitions, readCompetitions } from "@/lib/competition-list";
import { competitionDates, competitionDestination, competitionLocation, competitionName, domesticCompetitionDates, domesticMajorName, domesticMajorVenue } from "@/lib/competition-display";
import { loadDomesticMajors, majorCountry, peekDomesticMajors, undecidedDomesticMeets, type DomesticMeet } from "@/lib/domestic-majors";
import { fetchTodayMeetThreads, meetThreadForCompetition, meetThreadForMajor } from "@/lib/meet-threads";
import { fetchMeetResources, type MeetResources } from "@/lib/meet-resources";
import { INTERNATIONAL } from "@/lib/prefectures";
import { isOngoing, isOver, seasonSchedule, type MonthGroup, type Scheduled } from "@/lib/season-schedule";
import { todayInTokyo } from "@/lib/format";
import { useNow } from "@/lib/use-now";
import type { Competition, DomesticMajor, MeetThread } from "@/lib/types";

type View = "domestic" | "international";

const views: { id: View; label: string }[] = [
  { id: "domestic", get label() { return L("国内主要大会"); } },
  { id: "international", get label() { return L("国際大会"); } },
];

// 県別の大会一覧は #549 で廃止した。世界陸上・オリンピックは、いちばん上から入れるようにする。
const entries = [
  { href: "/competitions/major-hosts", get label() { return L("世界陸上・オリンピック"); }, icon: Globe },
];

export function CompetitionsHome({ initialMajors }: { initialMajors: Promise<DomesticMajor[] | null> }) {
  const sp = useSearchParams();
  const view: View = sp.get("view") === "international" ? "international" : "domestic";
  // 一度開いた一覧は消さずに隠しておき、行き来しても読み込み直さない。
  const [opened, setOpened] = useState<Set<View>>(() => new Set([view]));
  // 開催中の大会の実況スレッド。ホームの「今日開催中」と同じ API なので、開催中の判定もホームとそろう。
  // 取れなければ空のままで、どの大会もふだんどおり公式サイトへ飛ぶ。
  const [meets, setMeets] = useState<MeetThread[]>([]);
  const [resources, setResources] = useState<MeetResources[]>([]);

  useEffect(() => {
    let active = true;
    fetchMeetResources().then((next) => { if (active) setResources(next); });
    fetchTodayMeetThreads().then((next) => {
      if (active) setMeets(next);
    });
    return () => {
      active = false;
    };
  }, []);

  // router.replace だとサーバーまで取りに行って「読み込み中」が挟まるので、URL だけ書き換えてその場で切り替える。
  function select(next: View) {
    if (next === view) return;
    setOpened((prev) => (prev.has(next) ? prev : new Set(prev).add(next)));
    window.history.replaceState(null, "", next === "domestic" ? "/competitions" : "/competitions?view=international");
  }

  return (
    <div className="space-y-5">
      {/* 国内主要大会の一覧が主役。世界陸上・オリンピックは、いちばん上から入れるようにする。 */}
      <nav aria-label={L("ほかの大会")} className="grid gap-2 md:max-w-sm">
        {entries.map((entry) => {
          const Icon = entry.icon;
          return (
            <Link
              key={entry.href}
              href={entry.href}
              className="app-card flex h-12 items-center justify-center gap-2 px-2 text-sm font-semibold text-slate-100 transition-colors hover:text-white active:scale-[0.98]"
            >
              <span className="tile tile-purple" aria-hidden>
                <Icon className="size-4" />
              </span>
              <span className="truncate">{entry.label}</span>
              <ChevronRight className="size-4 shrink-0 text-slate-400" aria-hidden />
            </Link>
          );
        })}
      </nav>
      <MotionConfig reducedMotion="user">
        <ViewSwitch label={L("表示する大会")} layoutId="competition-view-pill" views={views} current={view} onSelect={select} />
        {views.map((item) =>
          opened.has(item.id) || item.id === view ? (
            <motion.div
              key={item.id}
              hidden={item.id !== view}
              initial={{ opacity: 0, y: 8 }}
              animate={item.id === view ? { opacity: 1, y: 0 } : { opacity: 0, y: 8 }}
              transition={{ duration: 0.22, ease: "easeOut" }}
            >
              {item.id === "domestic" ? (
                <Suspense fallback={<CompetitionLoadingFrame />}>
                  <DomesticSchedule initial={initialMajors} meets={meets} resources={resources} />
                </Suspense>
              ) : (
                <InternationalSchedule meets={meets} resources={resources} />
              )}
            </motion.div>
          ) : null,
        )}
      </MotionConfig>
    </div>
  );
}

function DomesticSchedule({ initial, meets, resources }: { initial: Promise<DomesticMajor[] | null>; meets: MeetThread[]; resources: MeetResources[] }) {
  const country = majorCountry();
  const serverMajors = country === "jp" ? use(initial) : null;
  const [majors, setMajors] = useState<DomesticMajor[] | null>(() => peekDomesticMajors(country) ?? serverMajors);
  const [error, setError] = useState("");

  useEffect(() => {
    let active = true;
    loadDomesticMajors(country)
      .then((next) => {
        if (!active) return;
        setMajors(next);
        setError("");
      })
      .catch(() => {
        if (active) setError(L("国内主要大会を取得できませんでした。"));
      });
    return () => {
      active = false;
    };
  }, [country]);

  if (error) return <ErrorState message={error} />;
  if (!majors) return <CompetitionLoadingFrame />;
  return (
    <Schedule
      items={majors}
      itemKey={(major) => `${major.slug}:${major.year}`}
      renderCard={(major, today) => country === "us" ? <DomesticCard major={major} today={today} /> : <DomesticCard major={major} today={today} thread={meetThreadForMajor(meets, major)} timetableURL={resources.find((r) => r.major_slug === major.slug && r.major_year === major.year)?.timetable_url} />}
      undecided={undecidedDomesticMeets(majors, country)}
      emptyBody={L("今シーズンの国内主要大会はまだ発表されていません。")}
    />
  );
}

function InternationalSchedule({ meets, resources }: { meets: MeetThread[]; resources: MeetResources[] }) {
  const cached = readCompetitions(INTERNATIONAL, 0);
  const [entry, setEntry] = useState(cached);

  useEffect(() => {
    let active = true;
    loadCompetitions(INTERNATIONAL, 0).then((next) => {
      if (active) setEntry(next);
    });
    return () => {
      active = false;
    };
  }, []);

  if (!entry) return <CompetitionLoadingFrame />;
  if (entry.error) return <ErrorState message={entry.error} />;
  return (
    <Schedule
      items={entry.items}
      itemKey={(c) => c.id}
      renderCard={(c, today) => <InternationalCard competition={c} today={today} thread={meetThreadForCompetition(meets, c)} timetableURL={resources.find((r) => r.competition_id === c.id)?.timetable_url} />}
      emptyBody={L("今シーズンの国際大会はまだ取り込まれていません。")}
    />
  );
}

function Schedule<T extends Scheduled>({
  items,
  itemKey,
  renderCard,
  undecided = [],
  emptyBody,
}: {
  items: T[];
  itemKey: (item: T) => string;
  renderCard: (item: T, today: string) => ReactNode;
  undecided?: DomesticMeet[];
  emptyBody: string;
}) {
  // ページは CDN にキャッシュされるので、「今日」は表示のあとに決める。それまでは日付に依存しない形
  // （すべて開催予定、バッジなし）で出し、キャッシュされた前日の振り分けを見せない。
  const now = useNow();
  const today = now === null ? "0000-01-01" : todayInTokyo(new Date(now));
  const { upcoming, ended } = seasonSchedule(items, today);
  if (items.length === 0 && undecided.length === 0) {
    return <><ImportFreshness rows={items} /><EmptyState title={L("大会がありません")} body={emptyBody} /></>;
  }

  const months = (groups: MonthGroup<T>[]) =>
    groups.map((group) => (
      <section key={group.key} className="space-y-3">
        <h3 className="text-base font-semibold text-slate-200">{group.label}</h3>
        <div className="grid gap-3 md:grid-cols-2">
          {group.items.map((item) => (
            <div key={itemKey(item)}>{renderCard(item, today)}</div>
          ))}
        </div>
      </section>
    ));

  return (
    <div className="space-y-8">
      <ImportFreshness rows={items} />
      <section className="space-y-4">
        <h2 className="text-xl font-semibold text-slate-100">{L("開催予定")}</h2>
        {upcoming.length === 0 && undecided.length === 0 ? (
          <p className="text-sm text-slate-200">{L("今シーズンの開催予定の大会はありません。")}</p>
        ) : null}
        {months(upcoming)}
        {undecided.length > 0 ? (
          <section className="space-y-3">
            <h3 className="text-base font-semibold text-slate-200">{L("日程未定")}</h3>
            <div className="grid gap-3 md:grid-cols-2">
              {undecided.map((meet) => (
                <div key={meet.slug} className={`${cardBase} opacity-70`}>
                  <p className="text-xs text-slate-200">{L("日程未定")}</p>
                  <h4 className="text-lg font-semibold text-slate-100">{meet.label}</h4>
                </div>
              ))}
            </div>
          </section>
        ) : null}
      </section>
      {ended.length > 0 ? (
        <section className="space-y-4">
          <h2 className="text-xl font-semibold text-slate-100">{L("終了済み")}</h2>
          {months(ended)}
        </section>
      ) : null}
    </div>
  );
}

const cardBase = "app-card block h-full p-4";

function StateBadge({ item, today }: { item: Scheduled; today: string }) {
  if (isOver(item, today)) return <span className="ml-2 rounded-full bg-white/15 px-2 py-0.5 text-slate-100">{L("終了")}</span>;
  if (isOngoing(item, today)) return <span className="ml-2 rounded-full bg-blue-500/30 px-2 py-0.5 text-blue-100">{L("開催中")}</span>;
  return null;
}

// 大会の公式ページと実況スレッドの入口。
function ScheduleCard({
  href,
  linkLabel,
  timetableURL,
  over,
  thread,
  children,
}: {
  href: string;
  linkLabel: string;
  timetableURL?: string;
  over: boolean;
  thread?: MeetThread;
  children: ReactNode;
}) {
  return (
    <div className={`${cardBase} relative ${thread ? "border-amber-300/60" : ""} ${over ? "opacity-80" : ""}`}>
      {href ? (
        <a href={href} target="_blank" rel="noopener noreferrer" className="block transition-colors hover:text-blue-300">
          {children}
          {linkLabel ? <p className="text-sm text-blue-400">{linkLabel}</p> : null}
        </a>
      ) : <div>{children}</div>}
      {timetableURL ? <a href={timetableURL} target="_blank" rel="noopener noreferrer" className="mt-2 block w-fit text-sm text-blue-300 underline underline-offset-4">{L("タイムテーブル")}</a> : null}
      {thread ? (
        <Link href={thread.href} className="mt-2 flex items-center justify-between gap-2 rounded-row bg-amber-400/20 px-3 py-2 text-sm font-semibold text-amber-100 transition hover:bg-amber-400/30 active:scale-[0.98]">
          <span className="min-w-0">
            <span className="block">{L("実況スレッドへ")}</span>
            <NowRunning events={thread.now_running} className="block truncate text-xs font-semibold text-emerald-200" />
          </span>
          <span className="flex shrink-0 items-center gap-1 text-xs text-amber-100/80">
            <MessageCircle className="size-3.5" aria-hidden />
            {thread.comment_count}
            <ChevronRight className="size-4" aria-hidden />
          </span>
        </Link>
      ) : null}
    </div>
  );
}

function DomesticCard({ major, today, thread, timetableURL }: { major: DomesticMajor; today: string; thread?: MeetThread; timetableURL?: string }) {
  return (
    <ScheduleCard
      timetableURL={timetableURL}
      href={major.site_url}
      linkLabel={major.site_url ? L("公式サイト") : ""}
      over={isOver(major, today)}
      thread={thread}
    >
      <p className="text-xs text-slate-200">
        {domesticCompetitionDates(major)}
        <StateBadge item={major} today={today} />
      </p>
      <h4 className="text-lg font-semibold text-slate-100">{domesticMajorName(major)}</h4>
      {domesticMajorVenue(major) ? <p className="mt-1 text-sm text-slate-200">{domesticMajorVenue(major)}</p> : null}
    </ScheduleCard>
  );
}

function InternationalCard({ competition, today, thread, timetableURL }: { competition: Competition; today: string; thread?: MeetThread; timetableURL?: string }) {
  const link = competitionDestination(competition);
  return (
    <ScheduleCard timetableURL={timetableURL} href={link.href} linkLabel={link.label} over={isOver(competition, today)} thread={thread}>
      <p className="text-xs text-slate-200">
        {competitionDates(competition.starts_on, competition.ends_on)}
        <StateBadge item={competition} today={today} />
      </p>
      <h4 className="text-lg font-semibold text-slate-100">{competitionName(competition)}</h4>
      {competitionLocation(competition) ? <p className="mt-1 text-sm text-slate-200">{competitionLocation(competition)}</p> : null}
    </ScheduleCard>
  );
}
