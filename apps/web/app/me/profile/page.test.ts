/** @vitest-environment jsdom */
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ApiRequestError } from "@/lib/api";
import { rememberPostOnboardingNext, takePostOnboardingNext } from "@/lib/post-onboarding-next";
import { appEvents } from "@/lib/practice-events";
import type { CoachEvent } from "@/lib/types";
import { reservedNicknameMessage } from "@/lib/reserved-nickname";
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
    profile: { nickname: "ランナー" } as {
      nickname: string | null;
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

function setInput(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new Event("change", { bubbles: true }));
}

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
    state.profile = { nickname: "ランナー" };
    state.loading = false;
    analytics.track.mockReset();
    analytics.save.mockReset().mockResolvedValue(undefined);
    replace.mockClear();
  });

  it("has no public-name choice (#1205) and warns at eleven characters", async () => {
    const view = await renderPage();
    expect(view.div.textContent).not.toContain("投稿にニックネームを公開する");
    expect(view.div.querySelector("input[type='checkbox']")).toBeNull();
    expect(view.div.textContent).not.toContain("投稿詳細で");
    const input = view.div.querySelector("input[placeholder='ニックネーム']");
    if (!(input instanceof HTMLInputElement)) throw new Error("input missing");
    await act(async () => {
      setInput(input, "あ".repeat(10));
    });
    expect(view.div.textContent).not.toContain("10文字以内で入力してください");
    await act(async () => {
      setInput(input, "あ".repeat(11));
    });
    expect(view.div.textContent).toContain("10文字以内で入力してください");
    await view.unmount();
  });

  describe("?onboarding 付きで開いたとき（UX-1）", () => {
    afterEach(() => window.history.replaceState(null, "", "/"));

    it("完成済みの人は、クエリを外した /me/profile に置き換える", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = { nickname: "ランナー", events: ["100m"], birth_year_known: true };
      const view = await renderPage();
      expect(replace).toHaveBeenCalledWith("/me/profile");
      await view.unmount();
    });

    it("未完成の人（初回の流れ）は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = { nickname: "ランナー" };
      const view = await renderPage();
      expect(replace).not.toHaveBeenCalled();
      await view.unmount();
    });

    it("クエリが無い完成済みの人は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile");
      state.profile = { nickname: "ランナー", events: ["100m"], birth_year_known: true };
      const view = await renderPage();
      expect(replace).not.toHaveBeenCalled();
      await view.unmount();
    });

    it("読み込み中は置き換えない", async () => {
      window.history.replaceState(null, "", "/me/profile?onboarding=1");
      state.profile = { nickname: "ランナー", events: ["100m"], birth_year_known: true };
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

  it.each([
    { current: null, nickname: "ａｄｍｉｎ", admin: false, blocked: true },
    { current: "ランナー", nickname: "公式戦運営", admin: false, blocked: true },
    { current: "ランナー", nickname: "公式戦がんばる", admin: false, blocked: false },
    { current: "運営", nickname: "運営", admin: false, blocked: false },
    { current: "ランナー", nickname: "運営", admin: true, blocked: false },
  ])("validates a nickname from $current to $nickname (admin=$admin)", async ({ current, nickname, admin, blocked }) => {
    state.profile = { nickname: current, event: "100m", is_admin: admin };
    const view = await renderPage();
    try {
      await act(async () => {
        setInput(view.div.querySelector("input[placeholder='ニックネーム']")!, nickname);
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      if (blocked) {
        expect(analytics.save).not.toHaveBeenCalled();
        expect(view.div.querySelector('[role="alert"]')?.textContent).toBe(reservedNicknameMessage);
      } else {
        expect(analytics.save).toHaveBeenCalledTimes(1);
      }
    } finally {
      await view.unmount();
    }
  });

  it("shows the API's reserved nickname error when the displayed role is stale", async () => {
    state.profile = { nickname: "ランナー", event: "100m", is_admin: true };
    analytics.save.mockRejectedValue(new ApiRequestError(422, {
      error: { code: "nickname_reserved", message: reservedNicknameMessage },
    }));
    const view = await renderPage();
    try {
      await act(async () => {
        setInput(view.div.querySelector("input[placeholder='ニックネーム']")!, "運営");
      });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      expect(view.div.querySelector('[role="alert"]')?.textContent).toBe(reservedNicknameMessage);
    } finally {
      await view.unmount();
    }
  });

  it("does not count an existing complete profile update as onboarding", async () => {
    const next = "/coaching/new?coach=example&pay=ticket";
    rememberPostOnboardingNext(next);
    state.profile = { nickname: "ランナー", event: "100m" };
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
    state.profile = { nickname: "ランナー", event: "400m", events: ["100m", "200m"] };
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
      expect(JSON.parse(analytics.save.mock.calls[0][1].body)).toEqual({ nickname: "ランナー", events: ["200m", "400m"] });
    } finally {
      await view.unmount();
    }
  });

  it("restores a legacy single event and blocks submission when the last chip is deselected", async () => {
    state.profile = { nickname: "ランナー", event: "100m" };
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
    state.profile = { nickname: "ランナー", events: ["100m"] };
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

  // 本体 #1205 W1：公開チェックは無くなり、並びは「ニックネーム→種目→生まれた年（select）→保存」。
  it("年の情報がない人には、種目の下に生まれた年の選択欄を出し、ニックネームの公開チェックは出さない", async () => {
    state.profile = { nickname: null, birth_year_known: false };
    const view = await renderPage();
    try {
      const nickname = view.div.querySelector("input[placeholder='ニックネーム']")!;
      const event = view.div.querySelector("fieldset")!;
      const year = yearInput(view.div)!;
      const save = view.div.querySelector("button[type='submit']")!;
      expect(year).not.toBeNull();
      expect(year.closest("label")?.textContent).toContain("生まれた年");
      expect(view.div.querySelector("input[type='checkbox']")).toBeNull();
      expect(view.div.textContent).not.toContain("投稿にニックネームを公開する");
      const order = [nickname, event, year, save];
      for (let i = 1; i < order.length; i++) {
        expect(order[i - 1].compareDocumentPosition(order[i]) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
      }
    } finally {
      await view.unmount();
    }
  });

  // W2：選択肢は空の「選択してください」と、日本時間の今年から 1900 までの降順。
  it("生まれた年の選択肢は、日本時間の今年から1900までの降順で、先頭が空の「選択してください」", async () => {
    state.profile = { nickname: "ランナー", event: "100m", birth_year_known: false };
    const view = await renderPage();
    try {
      const options = Array.from(yearInput(view.div)!.options);
      const thisYear = currentJstYear();
      expect(options[0].value).toBe("");
      expect(options[0].textContent).toBe("選択してください");
      const years = options.slice(1).map((o) => Number(o.value));
      expect(years.length).toBe(thisYear - 1900 + 1);
      expect(years[0]).toBe(thisYear);
      expect(years[years.length - 1]).toBe(1900);
      for (let i = 1; i < years.length; i++) expect(years[i]).toBe(years[i - 1] - 1);
      expect(view.div.textContent).toContain("西暦で選択してください。");
    } finally {
      await view.unmount();
    }
  });

  // W3：未選択では保存せず理由を出す。
  it("生まれた年を選ばずに保存すると、保存せず「生まれた年を選択してください」を出す", async () => {
    state.profile = { nickname: "ランナー", event: "100m", birth_year_known: false };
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
  it("選んだ生まれた年を数値で送り、年だけがまだの既存の人は表示言語を上書きしない", async () => {
    state.profile = { nickname: "ランナー", event: "100m", birth_year_known: false };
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
      expect(body).not.toHaveProperty("nickname_public");
    } finally {
      await view.unmount();
    }
  });

  it("登録直後は、ニックネーム・種目・生まれた年と表示言語をまとめて送る", async () => {
    state.profile = { nickname: null, birth_year_known: false };
    const view = await renderPage();
    try {
      await act(async () => {
        setInput(view.div.querySelector("input[placeholder='ニックネーム']")!, "はしる");
        eventChip(view.div, "100m").click();
        chooseYear(yearInput(view.div)!, "2010");
      });
      await submit(view);
      expect(analytics.save).toHaveBeenCalledTimes(1);
      const body = JSON.parse(analytics.save.mock.calls[0][1].body);
      expect(body).toMatchObject({ nickname: "はしる", events: ["100m"], birth_year: 2010 });
      expect(body).not.toHaveProperty("event");
      expect(body).toHaveProperty("locale");
    } finally {
      await view.unmount();
    }
  });

  it("年を登録済み（旧方式の生年月を含む）の人には欄を出さず、年も送らない", async () => {
    state.profile = { nickname: "ランナー", event: "100m", birth_year_known: true };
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
});
