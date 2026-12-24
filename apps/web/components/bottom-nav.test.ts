import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it, vi } from "vitest";

const flags = vi.hoisted(() => ({ injuryEnabled: false }));
vi.mock("@/lib/features", () => ({ get injuryEnabled() { return flags.injuryEnabled; } }));
import { activeMainTab, headerBackFallback, isCoachChildPage, hasBackOnlyHeader, hidesHeader, mainTabs, mainTabHref, showsBackButton, showsHeaderAccountActions } from "./bottom-nav";

describe("mainTabHref", () => {
  it("詳細や利用履歴でも所属タブを維持する", () => {
    for (const path of ["/coach", "/coach/apply", "/coach/about", "/coaching/new", "/coaching/personal/contract", "/me/coaching/tickets", "/guardian/token", "/coaches/id", "/player"]) expect(activeMainTab(path), path).toBe("coaching");
    expect(activeMainTab("/prefectures/tokyo")).toBe("competitions");
    expect(activeMainTab("/me/sense")).toBe("memo");
    expect(activeMainTab("/injury/hamstring-strain")).toBe("injury");
  });
  it("紹介の説明ページ（/referral）はコーチタブに所属する（#1028）", () => {
    expect(activeMainTab("/referral")).toBe("coaching");
  });
  it("URLだけで所属を判断できない詳細や対象外のパスは、従来どおり所属なし（#1028）", () => {
    for (const path of ["/posts/post-1", "/referral/x", "/referrals", "/login", "/me/profile", "/admin"]) expect(activeMainTab(path), path).toBe("");
  });
  it("下のメニューは コーチ→メモ→大会 の順（ケガは閉鎖中）", () => {
    expect(mainTabs.map((tab) => tab.label)).toEqual(["コーチ", "メモ", "大会"]);
    expect(mainTabs.map((tab) => tab.id)).toEqual(["coaching", "memo", "competitions"]);
  });

  it("ケガフラグが有効なら4件に戻る", async () => {
    flags.injuryEnabled = true;
    vi.resetModules();
    const enabled = await import("./bottom-nav");
    expect(enabled.mainTabs.map((tab) => tab.id)).toEqual(["coaching", "memo", "competitions", "injury"]);
    flags.injuryEnabled = false;
  });

  it("ログインしていなくても、マイページ以外のタブはそのまま開ける", () => {
    expect(mainTabHref("home", false)).toBe("/");
    expect(mainTabHref("memo", false)).toBe("/memo");
    expect(mainTabHref("competitions", false)).toBe("/competitions");
    expect(mainTabHref("coaching", false)).toBe("/coaching");
    expect(mainTabHref("injury", false)).toBe("/");
  });

  it("マイページは、ログインしていなければログイン画面に向ける", () => {
    expect(mainTabHref("memo", true)).toBe("/memo");
    expect(activeMainTab("/memo")).toBe("memo");
    expect(mainTabHref("me", false)).toBe("/login");
    expect(mainTabHref("me", true)).toBe("/me");
  });
});

describe("hasBackOnlyHeader", () => {
  it("マイページから開いたログイン画面以外のログイン系の画面は、戻るボタンだけのヘッダーにする", () => {
    expect(hasBackOnlyHeader("/login", "")).toBe(false);
    expect(hasBackOnlyHeader("/login", "?next=/upload")).toBe(true);
    expect(hasBackOnlyHeader("/register")).toBe(true);
    expect(hasBackOnlyHeader("/register/sent")).toBe(true);
    expect(hasBackOnlyHeader("/reset-password")).toBe(true);
    expect(hasBackOnlyHeader("/reset-password/update")).toBe(true);
  });

  it("マイページの中の画面は、どれも戻るボタンだけのヘッダーにする。マイページ本体は対象外", () => {
    expect(hasBackOnlyHeader("/me")).toBe(false);
    for (const path of ["/me/profile", "/me/language", "/me/push", "/me/sense", "/me/coaching/requests"]) {
      expect(hasBackOnlyHeader(path)).toBe(true);
      expect(showsBackButton(path)).toBe(true);
    }
  });

  it("ケガのグループの画面は戻るボタンだけ。ケガタブの一覧とデータは対象外", () => {
    expect(hasBackOnlyHeader("/injury/hamstring-strain")).toBe(true);
    expect(hasBackOnlyHeader("/injury")).toBe(false);
    expect(hasBackOnlyHeader("/injury/data")).toBe(false);
    expect(showsBackButton("/injury/hamstring-strain")).toBe(true);
    expect(showsBackButton("/injury/hamstring-strain/stage")).toBe(true);
    expect(showsBackButton("/injury/data")).toBe(false);
  });
});

describe("hidesHeader", () => {
  it("はじめの種目の画面と、新しいパスワードの画面ではヘッダーを出さない", () => {
    expect(hidesHeader("/me/profile", "?onboarding=1")).toBe(true);
    expect(hidesHeader("/reset-password/update")).toBe(true);
    expect(hidesHeader("/reset-password/update", "?code=x")).toBe(true);
    expect(hidesHeader("/me/profile", "", true)).toBe(true);
  });

  it("マイページから開いた種目の変更や、ほかの画面では出す", () => {
    expect(hidesHeader("/me/profile")).toBe(false);
    expect(hidesHeader("/reset-password")).toBe(false);
    expect(hidesHeader("/")).toBe(false);
  });
});


describe("showsHeaderAccountActions", () => {
  it("通知・マイページ・管理アイコンを通常ページで表示し、戻る画面や投稿画面では隠す", () => {
    expect(showsHeaderAccountActions("/")).toBe(true);
    expect(showsHeaderAccountActions("/me")).toBe(true);
    expect(showsHeaderAccountActions("/me/push")).toBe(true);
    expect(showsHeaderAccountActions("/upload")).toBe(false);
    expect(showsHeaderAccountActions("/posts/new")).toBe(false);
  });
});

it("コーチやプランなどの詳細は共通ヘッダーに戻るを表示する", () => {
  expect(showsBackButton("/admin")).toBe(true);
  expect(hasBackOnlyHeader("/admin")).toBe(true);
  expect(headerBackFallback("/admin")).toBe("/me");
  for (const path of ["/coaches", "/coaches/coach-1", "/coach", "/coach/apply", "/coach/about", "/coach/requests/request-1", "/coaching/new", "/coaching/requests/request-1", "/coaching/personal/contract-1", "/coaching/personal/plans/plan-1", "/competitions/major-domestic", "/prefectures/tokyo", "/practice", "/admin/coaching/contract-1"]) {
    expect(showsBackButton(path), path).toBe(true);
    expect(hasBackOnlyHeader(path), path).toBe(true);
  }
  for (const path of ["/", "/coaching", "/competitions", "/memo", "/injury"]) expect(showsBackButton(path), path).toBe(false);
  expect(headerBackFallback("/coaches/coach-1")).toBe("/coaching");
  expect(headerBackFallback("/coaching/personal/plans/plan-1")).toBe("/coaching");
  expect(headerBackFallback("/coach/requests/request-1")).toBe("/coach");
  for (const path of ["/coach/offers", "/coach/reviewing", "/coach/requests", "/coach/consultations", "/coach/contracts", "/coach/plans", "/coach/commerce", "/coach/payouts", "/coach/profile"]) {
    expect(headerBackFallback(path), path).toBe("/coach");
    expect(isCoachChildPage(path), path).toBe(true);
  }
  // 特例と /coach 本体は変えない。
  expect(headerBackFallback("/coach")).toBe("/coaching");
  expect(headerBackFallback("/coach/apply")).toBe("/coaching");
  expect(headerBackFallback("/coach/about")).toBe("/coach/apply");
  for (const path of ["/coach", "/coach/apply", "/coach/about", "/coach/payout-guide"]) expect(isCoachChildPage(path), path).toBe(false);
});

it("ホーム画面追加の説明ページ（/me/install）は、未ログインならコーチタブへ、ログイン済みならマイページへ戻る", () => {
  expect(headerBackFallback("/me/install", false)).toBe("/coaching");
  expect(headerBackFallback("/me/install", true)).toBe("/me");
  expect(headerBackFallback("/me/install")).toBe("/me");
  expect(headerBackFallback("/me/profile", false)).toBe("/me");
});

it("紹介ページ（/referral）は戻るだけのヘッダーで、履歴がないときはコーチタブへ戻る", () => {
  expect(showsBackButton("/referral")).toBe(true);
  expect(hasBackOnlyHeader("/referral")).toBe(true);
  expect(showsHeaderAccountActions("/referral")).toBe(false);
  expect(headerBackFallback("/referral")).toBe("/coaching");
  for (const path of ["/", "/coaching", "/competitions", "/memo", "/injury"]) expect(showsBackButton(path), path).toBe(false);
});

it("選手ページ（/player）は戻るだけのヘッダーで、履歴がないときはコーチタブへ戻る", () => {
  expect(showsBackButton("/player")).toBe(true);
  expect(hasBackOnlyHeader("/player")).toBe(true);
  expect(showsHeaderAccountActions("/player")).toBe(false);
  expect(headerBackFallback("/player")).toBe("/coaching");
  expect(headerBackFallback("/coach")).toBe("/coaching");
  expect(activeMainTab("/player")).toBe("coaching");
  for (const path of ["/", "/coaching", "/competitions", "/memo", "/injury"]) expect(showsBackButton(path), path).toBe(false);
});

describe("浮遊するガラスの下部タブ（本体 #2411）", () => {
  const source = readFileSync(path.resolve(process.cwd(), "components/bottom-nav.tsx"), "utf8");
  it("スペーサーの高さ式は従来どおり（合計の占有高さ 3.5rem＋セーフエリアを変えない）", () => {
    expect(source).toContain('<div className="h-[calc(3.5rem+env(safe-area-inset-bottom))] md:hidden [body[data-comment-typing]_&]:hidden" aria-hidden />');
  });
  it("nav は左右余白・下余白0.5rem＋セーフエリア・rounded-full・.glass の浮遊ピル", () => {
    const nav = /<nav\s+className="([^"]+)"/.exec(source)?.[1] ?? "";
    for (const token of ["glass", "fixed", "inset-x-3", "bottom-[calc(0.5rem+env(safe-area-inset-bottom))]", "z-30", "mx-auto", "max-w-md", "rounded-full", "border", "border-white/25", "bg-surface/70", "md:hidden", "[body[data-comment-typing]_&]:hidden"]) {
      expect(nav.split(/\s+/), token).toContain(token);
    }
    expect(nav).not.toContain("inset-x-0");
    // #1506 の paddingTop/paddingBottom 式は外し、下余白の式がセーフエリアを担う。
    expect(source).not.toContain("paddingTop:");
    expect(source).not.toContain("paddingBottom:");
  });
  it("ul とリンクは h-12 で、リンクの min-h-11（タップ領域44px以上）は残す", () => {
    expect(source).toMatch(/<ul className=\{`relative -my-px grid h-12 /);
    expect(source).toContain('mainTabs.length === 3 ? "grid-cols-3" : "grid-cols-4"');
    expect(source).toContain("flex h-12 min-h-11 flex-col items-center justify-center gap-0.5");
    expect(source).not.toContain("h-14");
    expect(source).toContain('<li key={tab.id} className="relative z-10">');
    // アイコンと文字がピル（高さ40px）の内側に収まる大きさ。
    expect(source).toContain('<Icon className="size-[18px]"');
    expect(source).toContain('<span className="leading-none">{mainTabLabel(tab.id, locale)}</span>');
  });
  it("ピルは aria-hidden・pointer-events-none で、transform だけの弾む遷移と motion-reduce:transition-none を持つ", () => {
    const pill = /<li\s+aria-hidden\s+data-bottom-nav-pill=""\s+className="([^"]+)"/.exec(source)?.[1] ?? "";
    expect(pill).not.toBe("");
    for (const token of ["pointer-events-none", "absolute", "top-1", "bottom-1", "left-1", "rounded-full", "transition-[transform,opacity]", "duration-[600ms]", "ease-[cubic-bezier(0.3,1.45,0.36,1)]", "motion-reduce:transition-none"]) {
      expect(pill.split(/\s+/), token).toContain(token);
    }
    expect(pill).not.toMatch(/transition-(all|\[left|\[width)/);
  });
  it("ピルの幅と移動量は3件でも4件でも同じ式で割り切れる", async () => {
    const { bottomNavPillStyle } = await import("./bottom-nav");
    expect(bottomNavPillStyle(0, 3)).toEqual({ width: "calc(100% / 3 - 0.5rem)", transform: "translateX(calc(0 * (100% + 0.5rem)))", opacity: 1 });
    expect(bottomNavPillStyle(2, 3).transform).toBe("translateX(calc(2 * (100% + 0.5rem)))");
    expect(bottomNavPillStyle(3, 4)).toEqual({ width: "calc(100% / 4 - 0.5rem)", transform: "translateX(calc(3 * (100% + 0.5rem)))", opacity: 1 });
    // 数値で確かめる: ul 幅 W、ピル幅 W/n−8px、left 4px。i 番目のピルの中心が i 番目のタブの中心に一致する。
    for (const n of [3, 4]) {
      const W = 366, rem = 16, pillW = W / n - 0.5 * rem;
      for (let i = 0; i < n; i++) {
        const center = 0.25 * rem + i * (pillW + 0.5 * rem) + pillW / 2;
        expect(center).toBeCloseTo((W / n) * (i + 0.5), 6);
      }
    }
  });
  it("所属タブが無い画面（mainTabs に無い）ではピルを出さない", async () => {
    const { bottomNavPillStyle } = await import("./bottom-nav");
    expect(bottomNavPillStyle(-1, 3).opacity).toBe(0);
    expect(source).toContain("const activeIndex = mainTabs.findIndex((tab) => tab.id === current);");
    expect(source).toContain("style={bottomNavPillStyle(activeIndex, mainTabs.length)}");
  });
});
