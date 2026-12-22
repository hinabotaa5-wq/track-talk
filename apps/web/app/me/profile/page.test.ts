/** @vitest-environment jsdom */
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import { rememberPostOnboardingNext, takePostOnboardingNext } from "@/lib/post-onboarding-next";
import { appEvents } from "@/lib/practice-events";
import type { CoachEvent } from "@/lib/types";
import { currentJstYear } from "@/lib/validators";
import ProfilePage from "./page";

const analytics = vi.hoisted(() => ({ track: vi.fn(), save: vi.fn() }));
const replace = vi.hoisted(() => vi.fn());
vi.mock("@/lib/analytics", () => ({ trackEvent: analytics.track }));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: analytics.save }));

const { state } = vi.hoisted(() => ({
  state: {
    session: { user: { id: "user" } } as { user: { id: string } } | null,
    token: "token" as string | null,
    profile: {} as {
      event?: string | null;
      events?: CoachEvent[] | null;
      is_admin?: boolean;
      birth_year_known?: boolean;
    } | null,
    loading: false,
  },
}));

vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace }),
}));

vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ ...state, refreshProfile: vi.fn() }),
}));

async function renderPage() {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root;
  await act(async () => {
    root = createRoot(div);
    root.render(createElement(ProfilePage));
  });
  return {
    div,
    async unmount() {
      await act(async () => {
        root.unmount();
      });
      div.remove();
    },
  };
}

function eventChips(div: HTMLDivElement) {
  return Array.from(div.querySelectorAll<HTMLButtonElement>("fieldset button[aria-pressed]"));
}

function eventChip(div: HTMLDivElement, label: string) {
  const chip = eventChips(div).find((button) => button.textContent === label);
  if (!chip) throw new Error(`Missing event chip: ${label}`);
  return chip;
}

describe("ProfilePage", () => {
  afterEach(() => {
    vi.restoreAllMocks();
    localStorage.clear();
  });

  beforeEach(() => {
    state.session = { user: { id: "user" } };
    state.token = "token";
    state.profile = {};
    state.loading = false;
    analytics.track.mockReset();
    analytics.save.mockReset().mockResolvedValue(undefined);
    replace.mockClear();
  });

  it("T1: 登録直後は種目だけを決める画面で、名前の入力欄がない", async () => {
    const view = await renderPage();
    expect(view.div.querySelector("h1")?.textContent).toBe("種目を決めよう");
    expect(view.div.querySelector("input")).toBeNull();
    expect(view.div.textContent).toContain("使い始めるのに必要です。種目はあとから変えられます。");
    await view.unmount();
  });

  describe("?onboarding 付きで開いたとき（UX-1）", () => {
    afterEach(() => window.history.replaceState(null, "", "/"));

    it("完成済みの人は、クエリを外した /me/profile に置き換える", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = { events: ["100m"], birth_year_known: true };
      const view = await renderPage();
      expect(replace).toHaveBeenCalledWith("/me/profile");
      await view.unmount();
    });

    it("未完成の人（初回の流れ）は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = {};
      const view = await renderPage();
      expect(replace).not.toHaveBeenCalled();
      await view.unmount();
    });

    it("クエリが無い完成済みの人は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile");
      state.profile = { events: ["100m"], birth_year_known: true };
      const view = await renderPage();
      expect(replace).not.toHaveBeenCalled();
      await view.unmount();
    });

    it("読み込み中は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = { events: ["100m"], birth_year_known: true };
      state.loading = true;
      const view = await renderPage();
      expect(replace).not.toHaveBeenCalledWith("/me/profile");
      await view.unmount();
    });
  });

  it.each(["saved", "save failed", "no destination", "storage unavailable"])("handles initial completion when %s", async (outcome) => {
    const next = "/coaching/new?coach=example&pay=ticket";
    if (outcome !== "no destination") rememberPostOnboardingNext(next);
    if (outcome === "save failed") analytics.save.mockRejectedValueOnce(new Error("offline"));
    if (outcome === "storage unavailable") {
      const fail = () => { throw new Error("storage unavailable"); };
      vi.spyOn(Storage.prototype, "getItem").mockImplementation(fail);
      vi.spyOn(Storage.prototype, "removeItem").mockImplementation(fail);
    }
    const view = await renderPage();
    try {
      await act(async () => { eventChip(view.div, "200m").click(); });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      expect(analytics.save).toHaveBeenCalledTimes(1);
      if (outcome === "save failed") {
        expect(analytics.track).not.toHaveBeenCalled();
        expect(replace).not.toHaveBeenCalled();
        expect(JSON.parse(localStorage.getItem("post-onboarding-next:v1")!)).toMatchObject({ path: next });
        await submit(view);
        expect(analytics.save).toHaveBeenCalledTimes(2);
        expect(replace).toHaveBeenCalledExactlyOnceWith(next);
        expect(takePostOnboardingNext()).toBeNull();
      } else {
        expect(analytics.track).toHaveBeenCalledExactlyOnceWith("onboarding_completed");
        expect(replace).toHaveBeenCalledExactlyOnceWith(outcome === "saved" ? next : "/coaching");
        expect(takePostOnboardingNext()).toBeNull();
      }
    } finally {
      await view.unmount();
    }
  });

  it("does not count an existing complete profile update as onboarding", async () => {
    const next = "/coaching/new?coach=example&pay=ticket";
    rememberPostOnboardingNext(next);
    state.profile = { event: "100m" };
    const view = await renderPage();
    try {
      await act(async () => { eventChip(view.div, "200m").click(); });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      expect(analytics.save).toHaveBeenCalledTimes(1);
      expect(analytics.track).not.toHaveBeenCalled();
      expect(replace).not.toHaveBeenCalled();
      expect(takePostOnboardingNext()).toBe(next);
    } finally {
      await view.unmount();
    }
  });

  it("renders all 23 chips in order, restores multiple choices and saves the toggled choices as an array", async () => {
    state.profile = { event: "400m", events: ["100m", "200m"] };
    const view = await renderPage();
    try {
      const chips = eventChips(view.div);
      expect(chips).toHaveLength(23);
      expect(chips.map((chip) => chip.textContent)).toEqual(appEvents.map((event) => event.label));
      expect(chips.filter((chip) => chip.getAttribute("aria-pressed") === "true").map((chip) => chip.textContent))
        .toEqual(["100m", "200m"]);

      await act(async () => { eventChip(view.div, "100m").click(); });
      await act(async () => { eventChip(view.div, "400m").click(); });
      expect(eventChip(view.div, "100m").getAttribute("aria-pressed")).toBe("false");
      expect(eventChip(view.div, "400m").getAttribute("aria-pressed")).toBe("true");

      await submit(view);
      expect(analytics.save).toHaveBeenCalledTimes(1);
      expect(JSON.parse(analytics.save.mock.calls[0][1].body)).toEqual({ events: ["200m", "400m"] });
    } finally {
      await view.unmount();
    }
  });

  it("restores a legacy single event and blocks submission when the last chip is deselected", async () => {
    state.profile = { event: "100m" };
    const view = await renderPage();
    try {
      expect(eventChip(view.div, "100m").getAttribute("aria-pressed")).toBe("true");
      await act(async () => { eventChip(view.div, "100m").click(); });
      await submit(view);
      expect(analytics.save).not.toHaveBeenCalled();
      expect(view.div.querySelector('fieldset [role="alert"]')?.textContent).toBe("種目を1つ以上選んでください");
    } finally {
      await view.unmount();
    }
  });

  it("shows the API field error below the event chips", async () => {
    state.profile = { events: ["100m"] };
    analytics.save.mockRejectedValueOnce(new ApiRequestError(422, {
      error: { code: "validation_error", message: "入力内容を確認してください", fields: { events: "種目を選んでください" } },
    }));
    const view = await renderPage();
    try {
      await submit(view);
      const alert = view.div.querySelector('fieldset [role="alert"]')!;
      expect(alert.textContent).toBe("種目を選んでください");
      expect(eventChips(view.div).at(-1)!.compareDocumentPosition(alert) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    } finally {
      await view.unmount();
    }
  });

  // 生まれた年（本体 #1045 の T1〜T4）。
  async function submit(view: { div: HTMLDivElement }) {
    await act(async () => {
      view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
  }
  const yearInput = (div: HTMLDivElement) => div.querySelector<HTMLSelectElement>("select[name='birth_year']");
  function chooseYear(select: HTMLSelectElement, value: string) {
    select.value = value;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  }

  // 並びは「種目→生まれた年（select）→保存」。名前の入力欄はない。
  it("年の情報がない人には、種目の下に生まれた年の選択欄を出す", async () => {
    state.profile = { birth_year_known: false };
    const view = await renderPage();
    try {
      expect(view.div.querySelector("input")).toBeNull();
      const event = view.div.querySelector("fieldset")!;
      const year = yearInput(view.div)!;
      const save = view.div.querySelector("button[type='submit']")!;
      expect(year).not.toBeNull();
      expect(year.closest("label")?.textContent).toContain("生まれた年");
      expect(view.div.querySelector("input[type='checkbox']")).toBeNull();
      const order = [event, year, save];
      for (let i = 1; i < order.length; i++) {
        expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      }
    } finally {
      await view.unmount();
    }
  });

  // W2：選択肢は空の「選択してください」と、日本時間の今年−13（13歳になる年）から 1900 までの降順。
  it("生まれた年の選択肢は、日本時間の今年−13から1900までの降順で、先頭が空の「選択してください」", async () => {
    state.profile = { event: "100m", birth_year_known: false };
    const view = await renderPage();
    try {
      const options = Array.from(yearInput(view.div)!.options);
      const thisYear = currentJstYear();
      expect(options[0].value).toBe("");
      expect(options[0].textContent).toBe("選択してください");
      const years = options.slice(1).map((o) => Number(o.value));
      expect(years.length).toBe(thisYear - 13 - 1900 + 1);
      expect(years[0]).toBe(thisYear - 13);
      expect(years[years.length - 1]).toBe(1900);
      for (let i = 1; i < years.length; i++) expect(years[i]).toBe(years[i - 1] - 1);
      expect(view.div.textContent).not.toContain("西暦で選択してください");
      expect(view.div.textContent).toContain("年齢層の把握と、未成年の方への案内に使います。登録後は変更できません。");
    } finally {
      await view.unmount();
    }
  });

  // W3：未選択では保存せず理由を出す。
  it("生まれた年を選ばずに保存すると、保存せず「生まれた年を選択してください」を出す", async () => {
    state.profile = { event: "100m", birth_year_known: false };
    const view = await renderPage();
    try {
      await submit(view);
      expect(analytics.save).not.toHaveBeenCalled();
      expect(view.div.querySelector('[role="alert"]')?.textContent).toBe("生まれた年を選択してください");
    } finally {
      await view.unmount();
    }
  });

  // W4
  it("T2: 選んだ生まれた年を数値で送り、種目済みで年だけがまだの既存の人は表示言語を上書きしない", async () => {
    state.profile = { event: "100m", birth_year_known: false };
    const view = await renderPage();
    try {
      expect(view.div.textContent).toContain("生まれた年を登録してください");
      await act(async () => {
        chooseYear(yearInput(view.div)!, "2008");
      });
      await submit(view);
      expect(analytics.save).toHaveBeenCalledTimes(1);
      const body = JSON.parse(analytics.save.mock.calls[0][1].body);
      expect(body.birth_year).toBe(2008);
      expect(body).not.toHaveProperty("locale");
      expect(Object.keys(body).sort()).toEqual(["birth_year", "events"]);
    } finally {
      await view.unmount();
    }
  });

  it("T1: 登録直後は、種目・生まれた年と表示言語をまとめて送る", async () => {
    state.profile = { birth_year_known: false };
    const view = await renderPage();
    try {
      await act(async () => {
        eventChip(view.div, "100m").click();
        chooseYear(yearInput(view.div)!, "2010");
      });
      await submit(view);
      expect(analytics.save).toHaveBeenCalledTimes(1);
      const body = JSON.parse(analytics.save.mock.calls[0][1].body);
      expect(body).toMatchObject({ events: ["100m"], birth_year: 2010 });
      expect(Object.keys(body).sort()).toEqual(["birth_year", "events", "locale"]);
      expect(body).not.toHaveProperty("event");
      expect(body).toHaveProperty("locale");
    } finally {
      await view.unmount();
    }
  });

  it("年を登録済み（旧方式の生年月を含む）の人には欄を出さず、年も送らない", async () => {
    state.profile = { event: "100m", birth_year_known: true };
    const view = await renderPage();
    try {
      expect(yearInput(view.div)).toBeNull();
      expect(view.div.textContent).not.toContain("生まれた年");
      await submit(view);
      expect(analytics.save).toHaveBeenCalledTimes(1);
      expect(JSON.parse(analytics.save.mock.calls[0][1].body)).not.toHaveProperty("birth_year");
    } finally {
      await view.unmount();
    }
  });

  it("編集中の選択は、トークン更新で profile が取り直されても上書きされない", async () => {
    state.profile = { events: ["100m"], birth_year_known: true };
    const div = document.createElement("div");
    document.body.appendChild(div);
    const root = createRoot(div);
    try {
      await act(async () => { root.render(createElement(ProfilePage)); });
      await act(async () => { eventChip(div, "200m").click(); });
      expect(eventChip(div, "200m").getAttribute("aria-pressed")).toBe("true");
      // トークン更新相当：中身は同じでも profile オブジェクトが新しくなる。
      state.profile = { events: ["100m"], birth_year_known: true };
      await act(async () => { root.render(createElement(ProfilePage)); });
      expect(eventChip(div, "100m").getAttribute("aria-pressed")).toBe("true");
      expect(eventChip(div, "200m").getAttribute("aria-pressed")).toBe("true");
      // サーバー側の値が変わって届いても、編集中は利用者の選択を残す。
      state.profile = { events: ["400m"], birth_year_known: true };
      await act(async () => { root.render(createElement(ProfilePage)); });
      expect(eventChip(div, "200m").getAttribute("aria-pressed")).toBe("true");
      expect(eventChip(div, "400m").getAttribute("aria-pressed")).toBe("false");
    } finally {
      await act(async () => { root.unmount(); });
      div.remove();
    }
  });
});
