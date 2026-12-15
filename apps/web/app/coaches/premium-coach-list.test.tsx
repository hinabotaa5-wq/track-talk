/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import type { PublicCoach } from "@/lib/types";
import { PremiumCoachList } from "./premium-coach-list";

// プレミアムタブの一覧カードの「本人確認済み」バッジ（本体 #1155）。確認済みのコーチにだけ出す。
// #1199 で小さなピルに変え、表示フラグが "1" になるまで全員分出さない。
// 本人確認表示のフラグ（本体 #1199）は環境変数の生の値で持ち、本物の flagEnabled で読む（未設定＝undefined）。
const flags = { identityEnv: undefined as string | undefined };
vi.mock("@/lib/features", async (original) => {
  const real = await original<typeof import("@/lib/features")>();
  return { ...real, get identityVerifiedDisplayEnabled() { return real.flagEnabled(flags.identityEnv); } };
});
const apiFetch = vi.fn();
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => apiFetch(...args) }));
vi.mock("next/link", () => ({ default: ({ href, children, ...props }: { href: string; children: ReactNode }) => <a href={href} {...props}>{children}</a> }));
vi.mock("@/components/coach-photo", () => ({ CoachAvatar: ({ name }: { name: string }) => <span>{name}の顔写真</span> }));

const coach: PublicCoach = {
  id: "coach-1", name: "テストコーチ", photo_url: "", tier: "coach", events: ["100m"],
  best_record: "", achievements: "", years: 1, sns_urls: [], hitokoto: "", rating_count: 0, rating_average: 0,
  on_duty: true, country_code: "JP", service_types: ["video_review"], plans: [], premium_price_yen: 20000,
};

let root: Root;
let container: HTMLDivElement;
beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  container = document.createElement("div"); document.body.appendChild(container); root = createRoot(container);
  apiFetch.mockReset();
  flags.identityEnv = undefined;
});
afterEach(async () => { await act(async () => root.unmount()); container.remove(); setActiveLocale("ja"); });

const premiumCoaches = [
  { ...coach, identity_verifier: "stripe" as const },
  { ...coach, id: "coach-2", identity_verifier: "wise" as const, on_duty: false },
  { ...coach, id: "coach-3", identity_verifier: null },
  { ...coach, id: "coach-4" },
];

it.each([["未設定", undefined], ["\"0\"", "0"]] as const)("フラグ%s：誰にも「本人確認済み」を出さない", async (_, env) => {
  flags.identityEnv = env;
  apiFetch.mockResolvedValue({ coaches: premiumCoaches });
  await act(async () => root.render(<PremiumCoachList />));
  expect(container.querySelectorAll('[data-testid="premium-coach-list"] > li')).toHaveLength(4);
  expect(container.querySelector('[data-testid="coach-identity-verified-badge"]')).toBeNull();
  expect(container.innerHTML).not.toContain("本人確認済み");
});

it("フラグ \"1\"：確認済み（stripe・wise）のコーチにだけ、受付状態の下・価格の上に「本人確認済み」を小さなピルで出す", async () => {
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ coaches: premiumCoaches });
  await act(async () => root.render(<PremiumCoachList />));
  const cards = [...container.querySelectorAll('[data-testid="premium-coach-list"] > li')];
  expect(cards.map((card) => card.querySelector('[data-testid="coach-identity-verified-badge"]')?.textContent ?? null))
    .toEqual(["本人確認済み", "本人確認済み", null, null]);
  const badge = cards[1].querySelector('[data-testid="coach-identity-verified-badge"]');
  expect(badge?.previousElementSibling?.textContent).toBe("受付停止中");
  expect(badge?.nextElementSibling?.textContent).toContain("20,000");
  expect((badge?.getAttribute("class") ?? "").split(/\s+/)).toEqual(expect.arrayContaining(["mx-auto", "w-fit", "rounded-full", "border", "border-emerald-400/40", "bg-emerald-500/10", "text-emerald-300"]));
});

it("英語表示：フラグ \"1\" ではバッジを英語で出し、未設定では出さない", async () => {
  installEnglish(en);
  setActiveLocale("en");
  flags.identityEnv = "1";
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, identity_verifier: "wise" }] });
  await act(async () => root.render(<PremiumCoachList />));
  expect(container.querySelector('[data-testid="coach-identity-verified-badge"]')?.textContent).toBe("Identity verified");
  await act(async () => root.unmount());
  root = createRoot(container);
  flags.identityEnv = undefined;
  await act(async () => root.render(<PremiumCoachList />));
  expect(container.innerHTML).not.toContain("Identity verified");
});

// 本体 #1404：プレミアム一覧でも読みの中心を国旗を除いた名前の中心に合わせる（構造とクラスで主張し、実測は PR の T5）。
const classList1404 = (el: Element | null | undefined) => (el?.getAttribute("class") ?? "").split(/\s+/).filter(Boolean);

it("#1404 T1・T2：読みのあるカードは名前を国旗の列＋名前の列に分けて塊ごと中央に置く。国旗に testid は付けない。読みの無いカードは従来どおり", async () => {
  apiFetch.mockResolvedValue({ coaches: [{ ...coach, id: "coach-g", name: "Glenn Smith", name_kana: "グレン・スミス", country_code: "US" }, coach] });
  await act(async () => root.render(<PremiumCoachList />));
  const [glenn, plain] = [...container.querySelectorAll('[data-testid="premium-coach-list"] > li')];
  const kana = glenn.querySelector('[data-testid="coach-kana"]');
  const wrapper = kana?.parentElement;
  expect(wrapper?.getAttribute("data-testid")).toBe("coach-name-kana");
  expect(classList1404(wrapper)).toEqual(expect.arrayContaining(["grid", "w-fit", "max-w-full", "grid-cols-[auto_minmax(0,1fr)]", "gap-y-1", "mx-auto"]));
  const name = wrapper?.firstElementChild;
  expect(name?.textContent).toBe("🇺🇸 Glenn Smith");
  expect(classList1404(name)).toEqual(["font-bold", "text-white", "col-span-2", "grid", "grid-cols-subgrid", "items-baseline"]);
  expect(name?.querySelector('[data-testid="coach-flag"]')).toBeNull();
  expect(classList1404(name?.firstElementChild)).toEqual(["col-start-1", "whitespace-pre"]);
  expect(classList1404(name?.querySelector('[data-testid="coach-name-text"]'))).toEqual(expect.arrayContaining(["col-start-2", "justify-self-center"]));
  expect(classList1404(kana)).toEqual(["col-start-2", "flex", "justify-center", "whitespace-nowrap", "text-xs", "text-slate-300", "[contain:inline-size]"]);
  expect(plain.querySelector('[data-testid="coach-name-kana"]')).toBeNull();
  const plainName = plain.querySelector("a > div > p");
  expect(plainName?.getAttribute("class")).toBe("font-bold text-white");
  expect(plainName?.innerHTML).toBe('<span aria-hidden="true">🇯🇵 </span>テストコーチ');
});
