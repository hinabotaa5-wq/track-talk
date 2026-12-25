import { describe, expect, it } from "vitest";
import {
  formatRaceAxisMark,
  formatRaceMark,
  formatRaceWind,
  parseRaceMark,
  parseRaceWind,
  toggleRaceWindSign,
  raceChartBox,
  raceChartPoints,
  raceChartDomain,
  sortRaceRecords,
  raceEventHasWind,
  raceMarkInput,
  raceMarkKind,
  raceRecordEvents,
  sortRaceEvents,
  type RaceRecord,
} from "./race-records";

function record(raced_on: string, mark: number, extra: Partial<RaceRecord> = {}): RaceRecord {
  return { id: `${raced_on}-${mark}`, raced_on, event: "100m", event_label: "100m", mark, wind: null, wind_aided: false, is_pb: false, memo: "", meet_name: "", created_at: "", ...extra };
}

describe("race records", () => {
  it("knows each event's unit and wind", () => {
    expect(raceMarkKind("100m")).toBe("time");
    expect(raceMarkKind("4x400")).toBe("time");
    expect(raceMarkKind("long-jump")).toBe("distance");
    expect(raceMarkKind("decathlon")).toBe("points");
    expect(raceEventHasWind("200m")).toBe(true);
    expect(raceEventHasWind("400m")).toBe(false);
    expect(raceRecordEvents.map((item) => item.value as string)).not.toContain("other");
  });

  it("reads marks as they are written", () => {
    expect(parseRaceMark("10.85", "time")).toBe(1085);
    expect(parseRaceMark("１０．８５", "time")).toBe(1085);
    expect(parseRaceMark("1:58.32", "time")).toBe(11832);
    expect(parseRaceMark("15:02.1", "time")).toBe(90210);
    expect(parseRaceMark("49.5秒", "time")).toBe(4950);
    expect(parseRaceMark("1:5.32", "time")).toBeNull();
    expect(parseRaceMark("1:60.00", "time")).toBeNull();
    expect(parseRaceMark("abc", "time")).toBeNull();
    expect(parseRaceMark("0", "time")).toBeNull();
    expect(parseRaceMark("7.05", "distance")).toBe(705);
    expect(parseRaceMark("7.5m", "distance")).toBe(750);
    expect(parseRaceMark("60", "distance")).toBe(6000);
    expect(parseRaceMark("7.055", "distance")).toBeNull();
    expect(parseRaceMark("5,800", "points")).toBe(5800);
    expect(parseRaceMark("58.5", "points")).toBeNull();
  });

  it("reads hour:minute:second times for long races", () => {
    expect(parseRaceMark("1:25:30", "time")).toBe(513000);
    expect(parseRaceMark("1:25:30.5", "time")).toBe(513050);
    expect(parseRaceMark("２：０５：０９", "time")).toBe(750900);
    expect(parseRaceMark("1:5:30", "time")).toBeNull();
    expect(parseRaceMark("1:60:00", "time")).toBeNull();
    expect(parseRaceMark("1:25:3", "time")).toBeNull();
    expect(parseRaceMark("1:2:3:4", "time")).toBeNull();
    expect(formatRaceMark(513000, "time")).toBe("1:25:30.00");
    expect(formatRaceMark(360000, "time")).toBe("1:00:00.00");
    expect(formatRaceMark(359999, "time")).toBe("59:59.99");
    expect(parseRaceMark(raceMarkInput(513050, "time"), "time")).toBe(513050);    // グラフの目盛りは10分以上で 1/100 秒を省く（左の余白に収める）。
    expect(formatRaceAxisMark(513050, "time")).toBe("1:25:30");
    expect(formatRaceAxisMark(90205, "time")).toBe("15:02");
    expect(formatRaceAxisMark(11832, "time")).toBe("1:58.32");
    expect(formatRaceAxisMark(705, "distance")).toBe("7.05m");
  });

  it("reads a decimal comma from keyboards that use one", () => {
    expect(parseRaceMark("7,05", "distance")).toBe(705);
    expect(parseRaceMark("7，05", "distance")).toBe(705);
    expect(parseRaceMark("11,20", "time")).toBe(1120);
    expect(parseRaceMark("1:58,32", "time")).toBe(11832);
    expect(parseRaceMark("7,055", "distance")).toBeNull();
    expect(parseRaceMark("7,0,5", "distance")).toBeNull();
    expect(parseRaceMark("7.0,5", "distance")).toBeNull();
    expect(parseRaceWind("1,8")).toBe(18);
    expect(parseRaceWind("-0,5")).toBe(-5);
    // 点数の「,」は今までどおり桁区切り。
    expect(parseRaceMark("5,800", "points")).toBe(5800);
  });

  it("shows marks the way athletes read them", () => {
    expect(formatRaceMark(1085, "time")).toBe("10.85");
    expect(formatRaceMark(11832, "time")).toBe("1:58.32");
    expect(formatRaceMark(90205, "time")).toBe("15:02.05");
    expect(formatRaceMark(705, "distance")).toBe("7.05m");
    expect(formatRaceMark(5800, "points")).toBe("5,800点");
    expect(raceMarkInput(705, "distance")).toBe("7.05");
    expect(raceMarkInput(5800, "points")).toBe("5800");
    expect(parseRaceMark(raceMarkInput(11832, "time"), "time")).toBe(11832);
  });

  it("reads and shows wind in tenths", () => {
    expect(parseRaceWind("+1.8")).toBe(18);
    expect(parseRaceWind("－0.5")).toBe(-5);
    expect(parseRaceWind("2")).toBe(20);
    expect(parseRaceWind("")).toBeUndefined();
    expect(parseRaceWind("10.0")).toBeNull();
    expect(formatRaceWind(18)).toBe("+1.8");
    expect(formatRaceWind(-5)).toBe("-0.5");
    expect(formatRaceWind(0)).toBe("±0.0");
  });

  it("flips the wind sign for number-only keyboards", () => {
    expect(toggleRaceWindSign("1.8")).toBe("-1.8");
    expect(toggleRaceWindSign("-1.8")).toBe("+1.8");
    expect(toggleRaceWindSign("+1.8")).toBe("-1.8");
    expect(toggleRaceWindSign("－0.5")).toBe("+0.5");
    expect(toggleRaceWindSign("")).toBe("-");
    expect(parseRaceWind(toggleRaceWindSign(toggleRaceWindSign("2.0")))).toBe(20);
  });

  it("orders events like the practice list", () => {
    const sorted = sortRaceEvents([
      { event: "shot-put", event_label: "砲丸投", kind: "distance", wind: false, count: 1 },
      { event: "100m", event_label: "100m", kind: "time", wind: true, count: 2 },
    ]);
    expect(sorted.map((item) => item.event)).toEqual(["100m", "shot-put"]);
  });

  it("puts better marks higher, with time events upside down", () => {
    const box = raceChartBox;
    const bottom = box.height - box.bottom;
    const track = raceChartPoints([record("2026-05-01", 1120), record("2026-06-01", 1080), record("2026-07-01", 1100)], "time");
    expect(track[0].x).toBe(box.left);
    expect(track[2].x).toBe(box.width - box.right);
    // 速い(小さい)ほど上。
    expect(track[1].y).toBeGreaterThan(box.top);
    expect(track[0].y).toBeLessThan(bottom);
    expect(track[2].y).toBeCloseTo((box.top + bottom) / 2);

    const field = raceChartPoints([record("2026-05-01", 650), record("2026-06-01", 705)], "distance");
    expect(field[1].y).toBeGreaterThan(box.top);
    expect(field[0].y).toBeLessThan(bottom);
  });

  it("centres a single record", () => {
    const box = raceChartBox;
    const [only] = raceChartPoints([record("2026-05-01", 1100)], "time");
    expect(only.x).toBe(box.left + (box.width - box.left - box.right) / 2);
    expect(only.y).toBe(box.top + (box.height - box.top - box.bottom) / 2);
    expect(raceChartPoints([], "time")).toEqual([]);
  });
});

it("100mの見本記録に合わせて縦軸を狭める", () => {
  const domain = raceChartDomain([1142, 1135, 1128, 1131, 1118, 1112, 1105, 1098, 1102, 1091]);
  expect(domain.low).toBeCloseTo(1075.7);
  expect(domain.high).toBeCloseTo(1157.3);
});

it("距離種目の縦軸を狭め、大きい記録を上に置く", () => {
  const records = [record("2026-05-01", 650, { event: "long-jump", event_label: "走幅跳" }), record("2026-06-01", 705, { event: "long-jump", event_label: "走幅跳" })];
  const domain = raceChartDomain(records.map((r) => r.mark));
  expect(domain.low).toBeCloseTo(633.5);
  expect(domain.high).toBeCloseTo(721.5);
  const points = raceChartPoints(records, "distance");
  expect(points[1].y).toBeLessThan(points[0].y);
});

it("点数種目の縦軸を狭める", () => {
  const domain = raceChartDomain([5600, 5800]);
  expect(domain.low).toBeCloseTo(5540);
  expect(domain.high).toBeCloseTo(5860);
});

it("記録がないときは既定の縦軸を使う", () => {
  expect(raceChartDomain([])).toEqual({ low: 90, high: 110 });
});

it("小さなタイム差をグラフいっぱいに拡大しない", () => {
  const records = [record("2026-05-01", 1100), record("2026-06-01", 1101)];
  const points = raceChartPoints(records, "time");
  expect(Math.abs(points[0].y - points[1].y)).toBeCloseTo(3.5, 1);
  const domain = raceChartDomain(records.map((r) => r.mark));
  expect(domain.high - domain.low).toBeCloseTo(44.02);
});
it("同日に逆順に入力しても予選から決勝へ別の位置で並ぶ", () => {
  const rows = [record("2026-05-01", 1080, { id: "final", round: "決勝" }), record("2026-05-01", 1100, { id: "heat", round: "予選" }), record("2026-05-01", 1090, { id: "semi", round: "準決勝" })];
  const points = raceChartPoints(rows, "time");
  expect(points.map((p) => p.record.id)).toEqual(["heat", "semi", "final"]);
  expect(points[0].x).toBeLessThan(points[1].x);
  expect(points[1].x).toBeLessThan(points[2].x);
  expect(sortRaceRecords(rows).map((r) => r.round)).toEqual(["予選", "準決勝", "決勝"]);
});
