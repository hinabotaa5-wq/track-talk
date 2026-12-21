/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import type { PublicCoach } from "@/lib/types";

// /coaches の一覧の価格の通貨（本体 #2199）。特集トップ（#2197）と同じ判定：
// 米国居住、または未ログイン・未申告の英語表示は API の米国見積もり（ドル・税別）。日本語表示・日本居住は円。表示だけ。
const apiFetch = vi.fn();
const auth = { token: null as string | null };
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({ token: auth.token, loading: false }) }));
vi.mock("next/link", () => ({ default: ({ href, children, ...props }: { href: string; children: ReactNode }) => <a href={href} {...props}>{children}</a> }));
vi.mock("@/components/coach-photo", () => ({ CoachAvatar: ({ name }: { name: string }) => <span>{name}の顔写真</span> }));

const { CoachList } = await import("./coach-list");
const { PremiumCoachList } = await import("./premium-coach-list");

// 申請通貨 USD のコーチ（Cameron 相当：$100／$300、円は月次レート換算の ¥16,000／¥48,000）。
const usdCoach: PublicCoach = {
  id: "coach-usd", name: "Cameron", photo_url: "", tier: "coach", events: ["100m"],
  best_record: "", achievements: "", years: 1, sns_urls: [], hitokoto: "", rating_count: 0, rating_average: 0,
  on_duty: true, country_code: "US", service_types: ["video_review"], plans: [], review_price_yen: 16000, premium_price_yen: 48000,
  prices: {
    standard: { JP: { currency: "JPY", amount_minor: 16000, available: true }, US: { currency: "USD", amount_minor: 10000, available: true } },
    premium: { JP: { currency: "JPY", amount_minor: 48000, available: true }, US: { currency: "USD", amount_minor: 30000, available: true } },
  },
};
// 申請通貨 JPY のコーチ。ドルは API の米国見積もり（月次レート・刻み丸め済み）そのもの。
const jpyCoach: PublicCoach = {
  ...usdCoach, id: "coach-jpy", name: "松尾", country_code: "JP", review_price_yen: 1500, premium_price_yen: 4500,
  prices: {
    standard: { JP: { currency: "JPY", amount_minor: 1500, available: true }, US: { currency: "USD", amount_minor: 1000, available: true, rate_month: "2026-12", rate_effective_at: "2026-12-01T00:00:00Z" } },
    premium: { JP: { currency: "JPY", amount_minor: 4500, available: true }, US: { currency: "USD", amount_minor: 2900, available: true, rate_month: "2026-12", rate_effective_at: "2026-12-01T00:00:00Z" } },
  },
};

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  auth.token = null;
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

const serve = (residence?: { country: string }) => {
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/me/residence") return residence;
    if (path === "/v1/coaches") return { coaches: [usdCoach, jpyCoach] };
    throw new Error(`unexpected ${path}`);
  });
};
const english = () => { installEnglish(en); setActiveLocale("en"); };
const prices = () => [...container.querySelectorAll("p.font-semibold.text-blue-300")].map((p) => p.textContent);

describe.each([
  { name: "スタンダード一覧", List: CoachList, usd: ["$100.00 + tax", "$10.00 + tax"], yen: ["¥16,000", "¥1,500"], yenJa: ["16,000円", "1,500円"] },
  { name: "プレミアム一覧", List: PremiumCoachList, usd: ["$300.00 + tax", "$29.00 + tax"], yen: ["¥48,000", "¥4,500"], yenJa: ["48,000円", "4,500円"] },
])("$name の価格の通貨", ({ List, usd, yen, yenJa }) => {
  const render = async () => {
    await act(async () => root.render(<List />));
    await act(async () => { await Promise.resolve(); });
  };

  it("未ログイン＋英語表示は米国見積もりのドル（税別）。USD 申請は申請額そのまま", async () => {
    english();
    serve();
    await render();
    expect(prices()).toEqual(usd);
    expect(container.textContent).toContain("2026-12 monthly exchange rates");
  });

  it("米国居住アカウントはドル（税別）", async () => {
    english();
    auth.token = "us-token";
    serve({ country: "US" });
    await render();
    expect(prices()).toEqual(usd);
  });

  it("米国居住アカウントは日本語表示でもドル（税別）", async () => {
    auth.token = "us-token";
    serve({ country: "US" });
    await render();
    expect(prices()).toEqual(usd.map((p) => p.replace(" + tax", "（税別）")));
  });

  it("日本居住アカウントは英語表示でも円", async () => {
    english();
    auth.token = "jp-token";
    serve({ country: "JP" });
    await render();
    expect(prices()).toEqual(yen);
    expect(container.textContent).not.toContain("$");
  });

  it("未ログイン＋日本語表示は従来どおり円", async () => {
    serve();
    await render();
    expect(prices()).toEqual(yenJa);
  });
});
