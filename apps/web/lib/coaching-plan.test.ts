import { afterEach, describe, expect, it } from "vitest";
import { formatDateTime, formatYen } from "./format";
import { contractPeriodLabel, planDescriptionText, planDurationLabel, planIncludes, planSummary, planTitleText, sortTrialFirst } from "./coaching-plan";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

describe("planDurationLabel", () => {
  it("期間プランは2週間か1か月、単発は日数で出す", () => {
    expect(planDurationLabel("period", 14)).toBe("2週間");
    expect(planDurationLabel("period", 30)).toBe("1か月");
    expect(planDurationLabel("single", 7)).toBe("7日以内");
    expect(planDurationLabel("trial", 7)).toBe("7日以内");
  });
});

describe("planIncludes", () => {
  it("対面指導の地域・会場・回数・追加交通費を購入前に表示する", () => {
    const rows = planIncludes({ service_type: "in_person", venue_area: "東京都", venue_name: "国立競技場", session_count: 2, session_minutes: 60, travel_fee_yen: 1000, max_participants: 3, video_reviews: null, menu_updates: null, reply_formats: [], start_on_first_video: false });
    expect(rows).toEqual([
      { label: "サービス", value: "対面プラン" },
      { label: "地域", value: "東京都" },
      { label: "会場", value: "国立競技場" },
      { label: "対面指導", value: "2回・1回60分" },
      { label: "交通費", value: "1,000円（基本料金に加算）" },
      { label: "募集人数", value: "3人まで" },
    ]);
  });
  it("書いた項目だけを出す", () => {
    expect(planIncludes({ video_reviews: null, menu_updates: null, reply_formats: [], start_on_first_video: false })).toEqual([]);
    expect(planIncludes({ video_reviews: 4, menu_updates: "weekly", reply_formats: ["text", "video"], start_on_first_video: true })).toEqual([
      { label: "動画への返答", value: "4回まで" },
      { label: "練習メニュー", value: "毎週見直す" },
      { label: "返し方", value: "文章・解説の動画" },
      { label: "期間", value: "最初の動画を送った日から数える" },
    ]);
    expect(planIncludes({ video_reviews: 0, menu_updates: "none", reply_formats: [], start_on_first_video: false })[0].value).toBe(
      "回数を決めない（期間中いつでも）",
    );
  });
});

describe("contractPeriodLabel", () => {
  // 1か月のプランで、4/1 に始まり、終了日は待つ7日を足した 5/8。
  const waiting = {
    status: "active" as const,
    duration_days: 30,
    start_on_first_video: true,
    clock_started_at: null,
    starts_at: "2026-04-01T00:00:00Z",
    ends_at: "2026-05-08T00:00:00Z",
  };
  it("動画を待っているあいだは、いつまでに送ればよいかを出す", () => {
    const label = contractPeriodLabel(waiting, new Date("2026-04-03T00:00:00Z"));
    expect(label).toContain("最初の動画を送った日から30日");
    expect(label).toContain(formatDateTime("2026-04-08T00:00:00Z"));
  });
  it("届かずに待つ日数が過ぎたら、その時からの期間を出す", () => {
    expect(contractPeriodLabel(waiting, new Date("2026-04-10T00:00:00Z"))).not.toContain("最初の動画");
  });
  it("動画が届いたら、届いた時からの期間を出す", () => {
    const label = contractPeriodLabel(
      { ...waiting, clock_started_at: "2026-04-03T00:00:00Z", ends_at: "2026-05-03T00:00:00Z" },
      new Date("2026-04-10T00:00:00Z"),
    );
    expect(label).not.toContain("最初の動画");
    expect(label).toContain(formatDateTime("2026-04-03T00:00:00Z"));
  });
});

describe("sortTrialFirst", () => {
  it("お試しを先頭にして、ほかの順番は変えない", () => {
    const plans = [
      { id: "a", kind: "single" as const },
      { id: "b", kind: "trial" as const },
      { id: "c", kind: "period" as const },
    ];
    expect(sortTrialFirst(plans).map((p) => p.id)).toEqual(["b", "a", "c"]);
  });
});

describe("planSummary", () => {
  it("種類・期間・値段を1行にする", () => {
    expect(formatYen(300000)).toBe("300,000円");
    expect(planSummary({ kind: "period", duration_days: 30, price_yen: 8000 })).toBe("期間プラン · 1か月 · 8,000円");
  });
});

describe("プランの英語表示（D-5・英語化残件）", () => {
  afterEach(() => setActiveLocale("ja"));
  it("英語表示では日本語の題名を一般名にし、説明を出さない", () => {
    installEnglish(en);
    setActiveLocale("en");
    expect(planTitleText("1ヶ月プラン")).toBe("Ongoing plan");
    expect(planTitleText("Sprint plan")).toBe("Sprint plan");
    expect(planDescriptionText("毎週メニューを作ります")).toBeNull();
    expect(planDescriptionText("Weekly menus")).toBe("Weekly menus");
    setActiveLocale("ja");
    expect(planTitleText("1ヶ月プラン")).toBe("1ヶ月プラン");
    expect(planDescriptionText("毎週メニューを作ります")).toBe("毎週メニューを作ります");
  });
  it("選手向けの金額は英語表示でドル、コーチ向けは円", () => {
    installEnglish(en);
    setActiveLocale("en");
    const plan = { kind: "period" as const, duration_days: 30, price_yen: 16000 };
    expect(planSummary(plan, true)).toContain("$100.00");
    expect(planSummary(plan)).toContain("16,000");
    expect(planSummary(plan)).not.toContain("$");
  });
});
