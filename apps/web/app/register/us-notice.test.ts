/** @vitest-environment jsdom */
// 本体 #1991：登録画面で米国を選んだとき、購入スイッチが閉じている間だけ受付開始前の告知を出す。
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

const apiFetch = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }));
vi.mock("@/lib/supabase", () => ({ createClient: () => ({ auth: { signUp: vi.fn(), setSession: vi.fn() } }) }));
vi.mock("@/lib/api", async (original) => ({
  ...await original<typeof import("@/lib/api")>(),
  apiFetch,
}));

import RegisterPage from "./page";

const jaNotice = "米国居住の方のお申し込みは、まだ受け付けていません。登録は今でもできます。受付を始めたらお知らせします。WA・CT・NV・AK・CO の5州にお住まいの方はお申し込みいただけません。";
const enNotice = "Ordering for US residents has not opened yet. You can create an account now; we will let you know when ordering opens. Residents of WA, CT, NV, AK and CO cannot place orders.";

let root: Root;
let div: HTMLDivElement;

async function choose(country: string) {
  div = document.createElement("div");
  document.body.appendChild(div);
  await act(async () => {
    root = createRoot(div);
    root.render(createElement(RegisterPage));
  });
  await act(async () => {
    const select = div.querySelector("select")!;
    select.value = country;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await act(async () => {});
}

const notice = () => div.querySelector('[data-testid="us-ordering-not-open"]');

describe("登録画面の米国受付開始前の告知（#1991）", () => {
  beforeEach(() => {
    apiFetch.mockReset();
    setActiveLocale("ja");
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    div.remove();
    setActiveLocale("ja");
  });

  it("米国を選び、スイッチが閉じていれば告知を出す", async () => {
    apiFetch.mockResolvedValue({ us_purchase_open: false });
    await choose("US");
    expect(apiFetch).toHaveBeenCalledWith("/v1/public/us-status");
    expect(notice()?.textContent).toBe(jaNotice);
  });

  it("スイッチが開いていれば告知を出さない", async () => {
    apiFetch.mockResolvedValue({ us_purchase_open: true });
    await choose("US");
    expect(notice()).toBeNull();
  });

  it("取得に失敗したら告知を出す（安全側）", async () => {
    apiFetch.mockRejectedValue(new Error("network"));
    await choose("US");
    expect(notice()?.textContent).toBe(jaNotice);
  });

  it("日本を選んだら、スイッチが閉じていても告知を出さない", async () => {
    apiFetch.mockResolvedValue({ us_purchase_open: false });
    await choose("JP");
    expect(notice()).toBeNull();
  });

  it("英語の表示では英語の告知を出す", async () => {
    installEnglish(en);
    setActiveLocale("en");
    apiFetch.mockResolvedValue({ us_purchase_open: false });
    await choose("US");
    expect(notice()?.textContent).toBe(enNotice);
  });
});

// 本番点検 12/22：受付中でも、購入できない5州を選んだ時点でそのことを知らせる。
describe("登録画面の購入できない州の案内", () => {
  beforeEach(() => {
    apiFetch.mockReset();
    apiFetch.mockResolvedValue({ us_purchase_open: true });
    setActiveLocale("ja");
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    div.remove();
    setActiveLocale("ja");
  });
  const paused = () => div.querySelector('[data-testid="us-state-purchase-paused"]');
  async function chooseState(state: string) {
    await act(async () => {
      const select = div.querySelectorAll("select")[1]!;
      select.value = state;
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
  }

  it("WA を選ぶと、購入できないが登録はできると出す。ほかの州では出さない", async () => {
    await choose("US");
    await chooseState("WA");
    expect(paused()?.textContent).toBe("この州にお住まいの方は、現在お申し込み（購入）いただけません。登録はできます。");
    await chooseState("TN");
    expect(paused()).toBeNull();
  });
});
