/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { ConfirmProvider } from "@/components/confirm-dialog";
import Page from "./page";

const mocks = vi.hoisted(() => {
  const auth: {
    session: { access_token: string; user: { id: string } } | null;
    profile: { is_admin: boolean } | null;
    profileLoading: boolean;
    token: string | null;
    loading: boolean;
    ensureProfile: () => void;
  } = {
    session: { access_token: "admin-token", user: { id: "admin-1" } },
    profile: { is_admin: true },
    profileLoading: false,
    token: "admin-token",
    loading: false,
    ensureProfile: () => {},
  };
  return { api: vi.fn(), replace: vi.fn(), upload: vi.fn(), auth };
});
vi.mock("@/lib/features", async (original) => ({ ...await original<typeof import("@/lib/features")>(), coachingEnabled: true }));
vi.mock("next/link", () => ({ default: ({ href, children, className }: { href: string; children: ReactNode; className?: string }) => <a href={href} className={className}>{children}</a> }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: mocks.replace }) }));
vi.mock("@/components/auth-provider", () => ({
  useAuth: () => mocks.auth,
}));
vi.mock("@/lib/api", async (original) => ({ ...await original<typeof import("@/lib/api")>(), apiFetch: (...args: unknown[]) => mocks.api(...args) }));
// 本体 #1456：写真フォームのアップロードだけ差し替える（署名・Cloudinary への送信はここでは確かめない）。
vi.mock("@/components/coach-photo", async (original) => ({ ...await original<typeof import("@/components/coach-photo")>(), uploadImageFile: (...args: unknown[]) => mocks.upload(...args) }));

function emptyList(key: string) {
  return { [key]: [], meta: { page: 1, per_page: 20, total: 0 } };
}

function calledPaths() {
  return mocks.api.mock.calls.map((call) => String(call[0]));
}

// 本体 #1545：試用期間の一覧は初期状態で閉じている。中身を確かめるテストは見出しのボタンで開いてから見る。
function probationToggle() {
  return container.querySelector<HTMLButtonElement>('[data-testid="probation-toggle"]')!;
}
async function toggleProbation() {
  await act(async () => {
    probationToggle().dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
}

let container: HTMLDivElement;
let root: Root;
beforeEach(() => {
  window.sessionStorage.clear();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  mocks.api.mockReset();
  mocks.replace.mockReset();
  mocks.upload.mockReset();
  mocks.auth.session = { access_token: "admin-token", user: { id: "admin-1" } };
  mocks.auth.profile = { is_admin: true };
  mocks.auth.profileLoading = false;
  mocks.auth.token = "admin-token";
  mocks.auth.loading = false;
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries")),
  );
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});
afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it("初期表示では通報を読み、未選択の問い合わせは取得しない", async () => {
  await act(async () => {
    root.render(<Page />);
  });
  await act(async () => {});
  expect(calledPaths()).toContainEqual(expect.stringContaining("/v1/admin/reports"));
  expect(calledPaths().filter((p) => p.includes("/v1/admin/inquiries"))).toHaveLength(0);
});

it("読み込み中も管理者判定後も提供中の8項目だけを並べ、各タブに切り替えられる（#2441）", async () => {
  const labels = ["なんでも書いてね", "お問い合わせ", "コーチ", "パーソナル", "送金", "利用状況", "お知らせ"];
  mocks.auth.loading = true;
  mocks.auth.profile = null;
  const page = () => <ConfirmProvider><Page /></ConfirmProvider>;
  await act(async () => root.render(page()));
  const frames = container.querySelectorAll('[aria-busy="true"] > [aria-hidden="true"] > div');
  expect(Array.from(frames, (frame) => frame.textContent)).toEqual(["通報", ...labels]);

  mocks.auth.loading = false;
  mocks.auth.profile = { is_admin: true };
  // タブの切り替えは各一覧の応答を待たずにできる。
  mocks.api.mockImplementation(() => new Promise(() => {}));
  await act(async () => root.render(page()));
  const tabs = Array.from(container.querySelectorAll<HTMLButtonElement>('[role="tablist"] [role="tab"]'));
  expect(tabs.map((tab) => tab.textContent)).toEqual(["通報（未対応）", ...labels]);
  for (const tab of [...tabs.slice(1), tabs[0]]) {
    await act(async () => tab.click());
    expect(tabs.filter((button) => button.getAttribute("aria-selected") === "true")).toEqual([tab]);
  }
});

it("コーチタブでは評価の平均・件数・停止表示と「順番に戻す」が出ない", async () => {
  const approved = {
    profile_id: "coach-1", status: "approved", name: "テストコーチ",
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 8, rating_average: 2.1, rating_paused: true, country_code: "JP",
  };
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [approved] : [], meta: { page: 1, per_page: 50, total: 1 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) =>
    b.textContent === "コーチ",
  )!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) =>
    b.textContent?.includes("承認済み"),
  )!;
  await act(async () => {
    approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  expect(container.textContent).toContain("テストコーチ");
  expect(container.textContent).not.toContain("★8");
  expect(container.textContent).not.toContain("評価:");
  expect(container.textContent).not.toContain("順番に戻す");
  expect(container.textContent).not.toContain("依頼が回っていません");
});

it("なんでも書いてねはタブを開いて本文を取得するまで未読のまま", async () => {
  let resolveList!: (value: unknown) => void;
  const pending = new Promise((resolve) => { resolveList = resolve; });
  let unread = 1;
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/admin/counts") return { feedback_unseen: unread };
    if (path.includes("source=feedback")) return pending;
    return emptyList("reports");
  });
  await act(async () => root.render(<Page />));
  await act(async () => tabButton("なんでも書いてね").click());
  expect(calledPaths().filter((p) => p.includes("source=feedback"))).toHaveLength(1);
  expect(tabBadge("なんでも書いてね")?.textContent).toBe("1");
  await act(async () => {
    unread = 0;
    resolveList({
      inquiries: [{ id: "1", category: "other", user_id: "user-1", subject: "件名", body: "感想の本文", created_at: "2026-12-01T00:00:00Z" }],
      meta: { page: 1, per_page: 20, total: 1 },
    });
  });
  expect(container.textContent).toContain("感想の本文");
  expect(tabBadge("なんでも書いてね")).toBeNull();
});

// 本体 #932 B5: コーチタブの各行に今の国（コードと国旗）を出し、運営が国を設定できる。
it("コーチタブで国を表示し、「国を設定」で API を呼んで行の表示を更新する", async () => {
  const coach = (id: string, name: string) => ({
    profile_id: id, status: "approved", name: name,
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
  });
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path === "/v1/admin/coaching/coaches/coach-1/country" && init?.method === "POST") {
      const code = (JSON.parse(init.body ?? "{}") as { country_code: string }).country_code.trim().toUpperCase();
      return Promise.resolve({ application: { ...coach("coach-1", "国を変えるコーチ"), country_code: code } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [coach("coach-1", "国を変えるコーチ"), coach("coach-2", "そのままのコーチ")] : [], meta: { page: 1, per_page: 50, total: 2 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  // 他のタブ（初期の通報タブ）には国の欄を出さない。
  expect(container.querySelector('[aria-label="国コード"]')).toBeNull();
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => {
    approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});

  const rows = () => Array.from(container.querySelectorAll("li")).filter((li) => li.querySelector('[data-testid="coach-country"]'));
  expect(rows().map((li) => li.querySelector('[data-testid="coach-country"]')?.textContent)).toEqual(["国: JP 🇯🇵", "国: JP 🇯🇵"]);
  const input = rows()[0].querySelector<HTMLInputElement>('[aria-label="国コード"]')!;
  expect(input.value).toBe("JP");

  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "US");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const submit = Array.from(rows()[0].querySelectorAll("button")).find((b) => b.textContent === "国を設定")!;
  await act(async () => {
    submit.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});

  const call = mocks.api.mock.calls.find((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/country");
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ country_code: "US" });
  expect(rows().map((li) => li.querySelector('[data-testid="coach-country"]')?.textContent)).toEqual(["国: US 🇺🇸", "国: JP 🇯🇵"]);
  expect(container.textContent).toContain("国を設定しました");
});

// 本体 #1888: コーチタブの各行に今のカタカナ読みを出し、運営が読みを設定・解除できる（コーチ本人の画面には欄がない）。
it("コーチタブでカタカナ読みを表示し、「読みを設定」で API を呼んで行の表示を更新し、空で解除できる", async () => {
  const coach = (id: string, name: string, nameKana: string) => ({
    profile_id: id, status: "approved", name: name, name_kana: nameKana,
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
  });
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path === "/v1/admin/coaching/coaches/coach-1/name-kana" && init?.method === "POST") {
      const kana = (JSON.parse(init.body ?? "{}") as { name_kana: string }).name_kana.trim();
      return Promise.resolve({ application: { ...coach("coach-1", "Nigel Green", kana) } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [coach("coach-1", "Nigel Green", ""), coach("coach-2", "Glenn Smith", "グレン・スミス")] : [], meta: { page: 1, per_page: 50, total: 2 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(container.querySelector('[aria-label="カタカナ読み"]')).toBeNull();
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => {
    approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});

  const rows = () => Array.from(container.querySelectorAll("li")).filter((li) => li.querySelector('[data-testid="coach-name-kana"]'));
  expect(rows().map((li) => li.querySelector('[data-testid="coach-name-kana"]')?.textContent)).toEqual(["カタカナ読み: 未設定", "カタカナ読み: グレン・スミス"]);

  const setKana = async (value: string) => {
    const input = rows()[0].querySelector<HTMLInputElement>('[aria-label="カタカナ読み"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    const submit = Array.from(rows()[0].querySelectorAll("button")).find((b) => b.textContent === "読みを設定")!;
    await act(async () => {
      submit.dispatchEvent(new MouseEvent("click", { bubbles: true }));
    });
    await act(async () => {});
    await act(async () => {});
  };

  await setKana("ナイジェル・グリーン");
  const call = mocks.api.mock.calls.find((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/name-kana");
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ name_kana: "ナイジェル・グリーン" });
  expect(rows().map((li) => li.querySelector('[data-testid="coach-name-kana"]')?.textContent)).toEqual(["カタカナ読み: ナイジェル・グリーン", "カタカナ読み: グレン・スミス"]);
  expect(container.textContent).toContain("カタカナ読みを設定しました");

  await setKana("");
  expect(rows().map((li) => li.querySelector('[data-testid="coach-name-kana"]')?.textContent)).toEqual(["カタカナ読み: 未設定", "カタカナ読み: グレン・スミス"]);
});

// 本体 #1067 W6: 試用期間の返答は 良い点→改善点→キュー→おすすめのドリル→成功の目安→次に撮る動画→コーチなら明日から何をするか→補足 の順で出る。
it("W6: 試用期間の返答に改善点・おすすめのドリル・コーチなら明日から何をするかが順に出る", async () => {
  const response = (id: string, extra: Record<string, unknown>) => ({
    request_id: id, coach_id: "coach-1", coach_name: "審査コーチ", nth: 1, tier: "coach", event: "100m",
    good_point: "腕振りが良い", fix_points: ["接地を直す"], drill: "もも上げ", clarification: null,
    created_at: "2026-11-27T00:00:00Z", hidden_at: null, hitokoto: null, cue: null, success_criteria: null, next_video: null, ...extra,
  });
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coaching/probation")
        ? {
            responses: [
              response("r-new", { hitokoto: "明日から壁押しを毎日やる", clarification: "補足です" }),
              response("r-v2", { hitokoto: "結論", cue: "地面を押す", success_criteria: "膝がそろう", next_video: "真横から" }),
              response("r-none", {}),
            ],
          }
        : path.startsWith("/v1/admin/coach-applications")
          ? { applications: [], meta: { page: 1, per_page: 50, total: 0 } }
          : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  await toggleProbation();
  const items = [...container.querySelectorAll("li")].filter((li) => li.textContent?.includes("審査コーチ"));
  expect(items).toHaveLength(3);
  const lines = (li: Element) => [...li.querySelectorAll("p.whitespace-pre-wrap")].map((p) => p.textContent);
  expect(lines(items[0])).toEqual(["良い点: 腕振りが良い", "改善点: 接地を直す", "おすすめのドリル: もも上げ", "コーチなら明日から何をするか: 明日から壁押しを毎日やる", "補足: 補足です"]);
  expect(lines(items[1])).toEqual(["良い点: 腕振りが良い", "改善点: 接地を直す", "キュー: 地面を押す", "おすすめのドリル: もも上げ", "成功の目安: 膝がそろう", "次に撮る動画: 真横から", "コーチなら明日から何をするか: 結論"]);
  expect(lines(items[2])).toEqual(["良い点: 腕振りが良い", "改善点: 接地を直す", "おすすめのドリル: もも上げ"]);
  expect(container.textContent).not.toContain("直す点");
});

// 本体 #1086 W10：試用期間の返答に、追加項目（タイトル＋本文）が固定項目の後に出る。
it("W10: 試用期間の返答に追加項目のタイトルと本文が出る", async () => {
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coaching/probation")
        ? {
            responses: [{
              request_id: "r1", coach_id: "coach-1", coach_name: "審査コーチ", nth: 1, tier: "coach", event: "100m",
              good_point: "腕振りが良い", fix_points: ["接地を直す"], drill: "もも上げ", clarification: null,
              created_at: "2026-11-27T00:00:00Z", hidden_at: null, hitokoto: "明日から壁押し", cue: null, success_criteria: null, next_video: null,
              offer_items: [{ title: "スタート局面の詳しい分析", body: "低く出られています" }],
            }],
          }
        : path.startsWith("/v1/admin/coach-applications")
          ? { applications: [], meta: { page: 1, per_page: 50, total: 0 } }
          : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  await toggleProbation();
  const item = [...container.querySelectorAll("li")].find((li) => li.textContent?.includes("審査コーチ"))!;
  const lines = [...item.querySelectorAll("p.whitespace-pre-wrap")].map((p) => p.textContent);
  expect(lines).toEqual(["良い点: 腕振りが良い", "改善点: 接地を直す", "おすすめのドリル: もも上げ", "コーチなら明日から何をするか: 明日から壁押し", "スタート局面の詳しい分析: 低く出られています"]);
});

// 本体 #1191: コーチタブの各行に記録の表示モードを出し、運営が切り替えられる。
it("コーチタブで記録の表示モードを切り替え、「表示を設定」で API を呼んで行の表示を更新する", async () => {
  const coach = (id: string, name: string) => ({
    profile_id: id, status: "approved", name: name,
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "10秒00", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
    best_record_display: "best_record",
  });
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path === "/v1/admin/coaching/coaches/coach-1/best-record-display" && init?.method === "POST") {
      const mode = (JSON.parse(init.body ?? "{}") as { best_record_display: string }).best_record_display;
      return Promise.resolve({ application: { ...coach("coach-1", "表示を変えるコーチ"), best_record_display: mode } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [coach("coach-1", "表示を変えるコーチ"), coach("coach-2", "そのままのコーチ")] : [], meta: { page: 1, per_page: 50, total: 2 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => {
    approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});

  const rows = () => Array.from(container.querySelectorAll("li")).filter((li) => li.querySelector('[data-testid="coach-best-record-display"]'));
  const modes = () => rows().map((li) => li.querySelector('[data-testid="coach-best-record-display"]')?.textContent);
  expect(modes()).toEqual(["記録の表示: 記録を表示", "記録の表示: 記録を表示"]);
  const radios = Array.from(rows()[0].querySelectorAll<HTMLInputElement>('input[type="radio"][name^="best-record-display-"]'));
  expect(radios).toHaveLength(2);
  expect(radios[0].checked).toBe(true);
  await act(async () => { radios[1].click(); });
  const submit = Array.from(rows()[0].querySelectorAll("button")).find((b) => b.textContent === "表示を設定")!;
  await act(async () => {
    submit.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const call = mocks.api.mock.calls.find((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/best-record-display");
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ best_record_display: "active_coach" });
  expect(modes()).toEqual(["記録の表示: 『現役コーチ』と表示", "記録の表示: 記録を表示"]);
  expect(container.textContent).toContain("記録の表示を設定しました");
});

// 本体 #1193: コーチタブの各行に特集の現在値を出し、運営が切り替えられる。
it("コーチタブで特集を設定すると管理エンドポイントを呼んで行の表示を更新する", async () => {
  const coach = (id: string, name: string) => ({
    profile_id: id, status: "approved", name: name,
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "10秒00", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
    best_record_display: "best_record",
    is_featured: false, featured_order: null,
  });
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path === "/v1/admin/coaching/coaches/coach-1/featured" && init?.method === "POST") {
      const body = JSON.parse(init.body ?? "{}") as { is_featured: boolean; featured_order?: number };
      return Promise.resolve({ application: { ...coach("coach-1", "特集にするコーチ"), is_featured: body.is_featured, featured_order: body.is_featured ? body.featured_order ?? null : null } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [coach("coach-1", "特集にするコーチ"), coach("coach-2", "そのままのコーチ")] : [], meta: { page: 1, per_page: 50, total: 2 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => {
    approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});

  const rows = () => Array.from(container.querySelectorAll("li")).filter((li) => li.querySelector('[data-testid="coach-featured"]'));
  const states = () => rows().map((li) => li.querySelector('[data-testid="coach-featured"]')?.textContent);
  expect(states()).toEqual(["特集: しない", "特集: しない"]);
  const form = rows()[0].querySelector('[data-testid="coach-featured"]')!.closest("form")!;
  const checkbox = form.querySelector<HTMLInputElement>('input[type="checkbox"]')!;
  await act(async () => { checkbox.click(); });
  const orderInput = form.querySelector<HTMLInputElement>('input[aria-label="特集の並び順"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(orderInput, "2");
    orderInput.dispatchEvent(new Event("input", { bubbles: true }));
  });
  const submit = Array.from(form.querySelectorAll("button")).find((b) => b.textContent === "特集を設定")!;
  await act(async () => {
    submit.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const call = mocks.api.mock.calls.find((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/featured");
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ is_featured: true, featured_order: 2 });
  expect(states()).toEqual(["特集: する（2番目）", "特集: しない"]);
  expect(container.textContent).toContain("特集を設定しました");

  // 穴調査 8-5：最後の1人を外すときは、特集モードが切れて全員が並ぶことを確認画面で知らせる。やめれば送らない。
  const form2 = rows()[0].querySelector('[data-testid="coach-featured"]')!.closest("form")!;
  await act(async () => { form2.querySelector<HTMLInputElement>('input[type="checkbox"]')!.click(); });
  const featuredCalls = () => mocks.api.mock.calls.filter((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/featured").length;
  const before = featuredCalls();
  const submit2 = () => Array.from(form2.querySelectorAll("button")).find((b) => b.textContent === "特集を設定")!;
  await act(async () => { submit2().dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  let dialog = container.querySelector('[role="alertdialog"]')!;
  expect(dialog.textContent).toContain("特集モードが切れ、承認済みのコーチ全員が公開面に並びます");
  await act(async () => { [...dialog.querySelectorAll("button")].find((b) => b.textContent === "やめる")!.click(); });
  await act(async () => {});
  expect(featuredCalls()).toBe(before);
  await act(async () => { submit2().dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  dialog = container.querySelector('[role="alertdialog"]')!;
  await act(async () => { [...dialog.querySelectorAll("button")].find((b) => b.textContent === "特集から外す")!.click(); });
  await act(async () => {});
  expect(featuredCalls()).toBe(before + 1);
  expect(states()).toEqual(["特集: しない", "特集: しない"]);
});

// 本体 #1413 T13・#1576 T3: コーチタブの各行に証拠リンクの現在値だけを出し、運営が設定・解除できる。
// 証拠画像の UI は無く、保存では proof_image_public_id: null を送って既存値を解除する。応答の application で行を更新する。
it("コーチタブの証拠設定で、現在値を表示し、URL を保存・解除できる（画像 UI なし）", async () => {
  const proofURL = "https://worldathletics.org/athletes/japan/example-14728195";
  const proofImage = "https://res.cloudinary.com/demo/image/upload/c_limit,w_1600/track-talk/proof-1";
  const coach = {
    profile_id: "coach-1", status: "approved", name: "証拠のあるコーチ",
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "10秒00", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
    best_record_display: "best_record", is_featured: true, featured_order: 1,
    proof_url: proofURL, proof_image_public_id: "track-talk/proof-1", proof_image_url: proofImage,
  };
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path === "/v1/admin/coaching/coaches/coach-1/proof" && init?.method === "POST") {
      const body = JSON.parse(init.body ?? "{}") as { proof_url: string; proof_image_public_id: string | null };
      return Promise.resolve({ application: { ...coach, proof_url: body.proof_url, proof_image_url: body.proof_image_public_id ? proofImage : "" } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? [coach] : [], meta: { page: 1, per_page: 50, total: 1 } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => { coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => { approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});

  const form = () => container.querySelector<HTMLFormElement>('[data-testid="coach-proof-form"]')!;
  const state = () => form().querySelector('[data-testid="coach-proof"]')?.textContent;
  expect(state()).toBe(`証拠リンク: ${proofURL}`);
  expect(form().querySelector<HTMLInputElement>('input[aria-label="証拠リンク"]')?.value).toBe(proofURL);
  expect(form().querySelector("img")).toBeNull();
  expect(form().querySelector('input[type="file"]')).toBeNull();
  expect(form().textContent).not.toContain("証拠画像");
  const submit = () => Array.from(form().querySelectorAll("button")).find((b) => b.textContent === "証拠を保存")!;

  // 現在の値のまま保存すると、URL と proof_image_public_id: null（既存の証拠画像の解除）を送る。
  await act(async () => { submit().dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  let call = mocks.api.mock.calls.filter((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/proof").at(-1);
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ proof_url: proofURL, proof_image_public_id: null });
  expect(state()).toBe(`証拠リンク: ${proofURL}`);
  expect(container.textContent).toContain("証拠を設定しました");

  // リンクを空にして保存すると解除になり、行の表示も更新される。
  const input = form().querySelector<HTMLInputElement>('input[aria-label="証拠リンク"]')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, "");
    input.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => { submit().dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  call = mocks.api.mock.calls.filter((c) => c[0] === "/v1/admin/coaching/coaches/coach-1/proof").at(-1);
  expect(JSON.parse(String((call?.[1] as { body: string }).body))).toEqual({ proof_url: "", proof_image_public_id: null });
  expect(state()).toBe("証拠リンク: 未設定");
});

// 本体 #1278 T1: 管理トップの見た目を表の共通デザインにそろえる。
it("全タブにタイルのアイコンが入り、コーチタブの導線は行リンク形・実行ボタンは下線なしの Button", async () => {
  const pending = {
    profile_id: "coach-9", status: "pending", name: "審査中のコーチ",
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: false, daily_cap: 5,
    photo_url: "https://example.com/p.jpg", pledged: true, payouts_ready: false,
    stripe_linked: false, payouts_enabled: false,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
  };
  const probation = {
    request_id: "req-1", coach_name: "審査中のコーチ", nth: 1, tier: "coach", event: "100m",
    created_at: "2026-11-01T00:00:00Z", hidden_at: null, good_point: "良い", fix_points: ["直す"], drill: "ドリル",
  };
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=pending") ? [pending] : [], meta: { page: 1, per_page: 50, total: 1 } }
        : path.startsWith("/v1/admin/coaching/probation") ? { responses: [probation] }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const tabs = Array.from(container.querySelectorAll('[role="tab"]'));
  expect(tabs.length).toBeGreaterThan(0);
  for (const tab of tabs) {
    const tile = tab.querySelector(".tile.tile-blue");
    expect(tile).not.toBeNull();
    expect(tile!.getAttribute("aria-hidden")).toBe("true");
    expect(tile!.querySelector("svg")).not.toBeNull();
  }
  const coachTab = tabs.find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  expect(container.textContent).toContain("審査中のコーチ");
  await toggleProbation();
  for (const href of ["/admin/coaching/prices", "/admin/coaching/invites"]) {
    const link = Array.from(container.querySelectorAll(`a[href="${href}"]`)).find((a) => a.querySelector("svg"))!;
    expect(link).toBeDefined();
    expect(link.className).toContain("rounded-xl");
    expect(link.className).toContain("bg-white/10");
    expect(link.className).not.toContain("underline");
  }
  const buttons = Array.from(container.querySelectorAll("button")).filter((b) => b.getAttribute("role") !== "tab");
  for (const label of ["承認する", "見送る", "写真を外す", "国を設定", "表示を設定", "特集を設定", "非表示にする"]) {
    expect(buttons.find((b) => b.textContent === label)?.className).toContain("rounded-full");
  }
  expect(buttons.filter((b) => b.className.split(/\s+/).includes("underline"))).toEqual([]);
  expect(buttons.find((b) => b.textContent === "承認する")!.className).toContain("bg-blue-600");
  expect(buttons.find((b) => b.textContent === "見送る")!.className).toContain("bg-red-600");
  // フォーム送信ボタンの type は submit のまま。
  expect(buttons.find((b) => b.textContent === "国を設定")!.getAttribute("type")).toBe("submit");
});

// 本体 #1288：試用期間の返答にプレミアム（スタンダードの欄が null）が入っても落ちず、
// グループごとの記入とまとめが出る。スタンダードの返答と混在しても両方出る。
it("W-premium: 試用期間のプレミアム返答はグループごとの記入とまとめが出る", async () => {
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coaching/probation")
        ? {
            responses: [
              {
                request_id: "r-premium", coach_id: "coach-1", coach_name: "審査コーチ", nth: 2, tier: "coach", event: "100m", plan: "premium",
                good_point: null, fix_points: null, drill: null, clarification: null,
                created_at: "2026-11-28T00:00:00Z", hidden_at: null, hitokoto: null, cue: null, success_criteria: null, next_video: null,
                summary: "全体のまとめです",
                sections: [
                  { group_position: 1, title: "レース全体", body: "接地が前に流れています" },
                  { group_position: 2, title: "スタート", body: "一歩目が大きい" },
                ],
              },
              {
                request_id: "r-standard", coach_id: "coach-1", coach_name: "審査コーチ", nth: 1, tier: "coach", event: "100m", plan: "standard",
                good_point: "腕振りが良い", fix_points: ["接地を直す"], drill: "もも上げ", clarification: null,
                created_at: "2026-11-27T00:00:00Z", hidden_at: null, hitokoto: null, cue: null, success_criteria: null, next_video: null,
              },
            ],
          }
        : path.startsWith("/v1/admin/coach-applications")
          ? { applications: [], meta: { page: 1, per_page: 50, total: 0 } }
          : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  await toggleProbation();
  const items = [...container.querySelectorAll("li")].filter((li) => li.textContent?.includes("審査コーチ"));
  expect(items).toHaveLength(2);
  expect(items[0].textContent).toContain("レース全体: 接地が前に流れています");
  expect(items[0].textContent).toContain("スタート: 一歩目が大きい");
  expect(items[0].textContent).toContain("まとめ: 全体のまとめです");
  expect(items[0].textContent).not.toContain("良い点:");
  expect(items[1].textContent).toContain("良い点: 腕振りが良い");
  expect(items[1].textContent).toContain("改善点: 接地を直す");
});

// 本体 #1545 T4・T5・T7：試用期間の一覧は「最初の10本」表記で件数を見出しに出し、初期状態は閉じている。
async function openCoachTabWithProbation(responses: unknown[] | "fail") {
  mocks.api.mockImplementation((path: string) =>
    path.startsWith("/v1/admin/coaching/probation")
      ? (responses === "fail" ? Promise.reject(new Error("boom")) : Promise.resolve({ responses }))
      : Promise.resolve(
          path.startsWith("/v1/admin/coach-applications")
            ? { applications: [], meta: { page: 1, per_page: 50, total: 0 } }
            : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
        ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
}
const probationRow = (id: string, nth: number) => ({
  request_id: id, coach_id: "coach-1", coach_name: "審査コーチ", nth, tier: "coach", event: "100m",
  good_point: `良い点の本文${id}`, fix_points: ["接地を直す"], drill: "もも上げ", clarification: null,
  created_at: "2026-11-27T00:00:00Z", hidden_at: null, hitokoto: null, cue: null, success_criteria: null, next_video: null,
});

it("T4・T5: 試用期間の見出しは「最初の10本」と件数を出し、初期は閉じて見出しの操作で開閉する", async () => {
  await openCoachTabWithProbation([probationRow("r1", 1), probationRow("r2", 2), probationRow("r3", 3)]);
  const toggle = probationToggle();
  // T4：見出しは10本表記で件数つき。20本の表記は残らない。
  expect(toggle.closest("h2")).not.toBeNull();
  expect(toggle.textContent).toBe("試用期間の返答（各コーチの最初の10本）· 3件");
  expect(container.textContent).not.toContain("最初の20本");
  expect(toggle.getAttribute("type")).toBe("button");
  // T5：初期状態は閉じていて、返答本文も非表示ボタンも出ない。
  const panel = document.getElementById(toggle.getAttribute("aria-controls")!)!;
  expect(panel).not.toBeNull();
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(panel.hidden).toBe(true);
  expect(container.textContent).not.toContain("良い点の本文r1");
  expect([...container.querySelectorAll("button")].some((b) => b.textContent === "非表示にする")).toBe(false);
  // 開くと本文が見える。
  await toggleProbation();
  expect(toggle.getAttribute("aria-expanded")).toBe("true");
  expect(panel.hidden).toBe(false);
  expect(panel.textContent).toContain("良い点: 良い点の本文r1");
  expect(panel.textContent).toContain("良い点: 良い点の本文r3");
  expect(panel.querySelectorAll("li")).toHaveLength(3);
  // もう一度操作すると閉じる。
  await toggleProbation();
  expect(toggle.getAttribute("aria-expanded")).toBe("false");
  expect(panel.hidden).toBe(true);
  expect(container.textContent).not.toContain("良い点の本文r1");
});

it("T7: 試用期間の返答が0件なら見出しに0件と出て、開くと「まだありません」が出る", async () => {
  await openCoachTabWithProbation([]);
  expect(probationToggle().textContent).toBe("試用期間の返答（各コーチの最初の10本）· 0件");
  await toggleProbation();
  const panel = document.getElementById(probationToggle().getAttribute("aria-controls")!)!;
  expect(panel.textContent).toContain("まだありません");
  expect(panel.querySelectorAll("li")).toHaveLength(0);
});

it("試用期間の取得に失敗したら、閉じたままでもメッセージが見える", async () => {
  await openCoachTabWithProbation("fail");
  const section = probationToggle().closest("section")!;
  expect(probationToggle().getAttribute("aria-expanded")).toBe("false");
  const message = [...section.querySelectorAll("p")].find((p) => p.textContent === "取得に失敗しました");
  expect(message).toBeDefined();
  expect(message!.closest("[hidden]")).toBeNull();
});

// 本体 #1456 W1〜W5：コーチ行の写真フォーム（最大4枚）。運営が追加・削除・並びの保存をし、応答の application で行を更新する。
const galleryURL = (id: string) => `https://res.cloudinary.com/demo/image/upload/c_limit,w_1600/${id}`;
function galleryCoach(profileID: string, ids: string[]) {
  return {
    profile_id: profileID, status: "approved", name: `写真のコーチ${profileID}`,
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "10秒00", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: true, daily_cap: 5,
    photo_url: "", pledged: true, payouts_ready: true,
    stripe_linked: true, payouts_enabled: true,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
    best_record_display: "best_record", is_featured: true, featured_order: 1,
    proof_url: null, proof_image_public_id: null, proof_image_url: "",
    profile_photo_public_ids: ids, profile_photo_urls: ids.map(galleryURL),
  };
}

async function openApprovedCoaches(coaches: ReturnType<typeof galleryCoach>[], onPhotos?: (path: string, body: { photo_public_ids: string[] }) => Promise<unknown>) {
  mocks.api.mockImplementation((path: string, init?: { method?: string; body?: string }) => {
    if (path.endsWith("/photos") && init?.method === "POST") {
      const body = JSON.parse(init.body ?? "{}") as { photo_public_ids: string[] };
      if (onPhotos) return onPhotos(path, body);
      const id = path.split("/").at(-2)!;
      const c = coaches.find((x) => x.profile_id === id)!;
      return Promise.resolve({ application: { ...c, profile_photo_public_ids: body.photo_public_ids, profile_photo_urls: body.photo_public_ids.map(galleryURL) } });
    }
    if (path.endsWith("/proof") && init?.method === "POST") {
      const body = JSON.parse(init.body ?? "{}") as { proof_url: string };
      const id = path.split("/").at(-2)!;
      const c = coaches.find((x) => x.profile_id === id)!;
      return Promise.resolve({ application: { ...c, proof_url: body.proof_url, proof_image_url: "" } });
    }
    return Promise.resolve(
      path.startsWith("/v1/admin/coach-applications")
        ? { applications: path.includes("status=approved") ? coaches : [], meta: { page: 1, per_page: 50, total: coaches.length } }
        : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    );
  });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => { coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  const approvedFilter = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認済み"))!;
  await act(async () => { approvedFilter.dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
}

const galleryForms = () => Array.from(container.querySelectorAll<HTMLFormElement>('[data-testid="coach-gallery-admin-form"]'));
const galleryState = (form: HTMLFormElement) => form.querySelector('[data-testid="coach-gallery-admin"]')?.textContent;
const galleryButton = (form: HTMLFormElement, label: string) => Array.from(form.querySelectorAll("button")).filter((b) => b.textContent === label);
const photoCalls = (id: string) => mocks.api.mock.calls.filter((c) => c[0] === `/v1/admin/coaching/coaches/${id}/photos`);
const sentIDs = (call: unknown[] | undefined) => (JSON.parse(String((call?.[1] as { body: string }).body)) as { photo_public_ids: string[] }).photo_public_ids;

it("W1: コーチ行に写真フォームが出て、現在の写真をサムネイルと枚数で表示する。写真が無いコーチは「写真なし」", async () => {
  await openApprovedCoaches([galleryCoach("coach-1", ["track-talk/p1", "track-talk/p2"]), galleryCoach("coach-2", [])]);
  const [withPhotos, without] = galleryForms();
  // 証拠フォームの直後に置く。
  expect(withPhotos.previousElementSibling?.getAttribute("data-testid")).toBe("coach-proof-form");
  expect(galleryState(withPhotos)).toBe("写真: 2枚");
  expect(Array.from(withPhotos.querySelectorAll("img")).map((img) => img.getAttribute("src"))).toEqual([galleryURL("track-talk/p1"), galleryURL("track-talk/p2")]);
  expect(galleryButton(withPhotos, "削除")).toHaveLength(2);
  expect(galleryState(without)).toBe("写真: 写真なし");
  expect(without.querySelectorAll("img")).toHaveLength(0);
  expect(without.querySelector('input[type="file"]')?.getAttribute("accept")).toBe("image/jpeg,image/png,image/webp,image/heic,image/heif");
});

// 証拠リンク未設定・写真なしのコーチは、証拠欄と写真欄のキーがどちらも空文字になり、
// 一覧の再描画を繰り返すと証拠欄だけが増殖していた（本番で20個）。再描画後も各欄は1個だけにする。
it("証拠リンク未設定・写真なしでも、状態切替と再描画を繰り返して証拠欄が増えない", async () => {
  await openApprovedCoaches([galleryCoach("coach-2", [])]);
  const proofForms = () => container.querySelectorAll('[data-testid="coach-proof-form"]');
  expect(proofForms()).toHaveLength(1);
  expect(galleryForms()).toHaveLength(1);

  const statusButton = (label: string) =>
    Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes(label))!;
  for (let i = 0; i < 5; i++) {
    const save = Array.from(container.querySelectorAll("button")).find((b) => b.textContent === "証拠を保存")!;
    await act(async () => { save.click(); });
    await act(async () => {});
    expect(proofForms()).toHaveLength(1);
    await act(async () => { statusButton("審査中").click(); });
    await act(async () => {});
    await act(async () => { statusButton("承認済み").click(); });
    await act(async () => {});
    expect(proofForms()).toHaveLength(1);
    expect(galleryForms()).toHaveLength(1);
  }
});

it("W2: ファイルを選ぶと上げ、保存で ids を送り、「写真を設定しました」と出て行が応答の値で更新される", async () => {
  await openApprovedCoaches([galleryCoach("coach-1", ["track-talk/p1"])]);
  mocks.upload.mockResolvedValue("track-talk/new-1");
  let form = galleryForms()[0];
  const input = form.querySelector<HTMLInputElement>('input[type="file"]')!;
  const file = new File(["x"], "photo.jpg", { type: "image/jpeg" });
  Object.defineProperty(input, "files", { value: [file], configurable: true });
  await act(async () => { input.dispatchEvent(new Event("change", { bubbles: true })); });
  await act(async () => {});
  expect(mocks.upload).toHaveBeenCalledWith(file, "admin-token");
  // 未保存の追加分はファイル由来のプレビューを出さず、案内文で示す。
  expect(form.textContent).toContain("新しい写真を選びました（保存で反映）");
  expect(form.querySelectorAll("img")).toHaveLength(1);
  expect(photoCalls("coach-1")).toHaveLength(0);

  await act(async () => { galleryButton(form, "写真を保存")[0].dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  const call = photoCalls("coach-1").at(-1);
  expect(call?.[1]).toMatchObject({ method: "POST", token: "admin-token" });
  expect(sentIDs(call)).toEqual(["track-talk/p1", "track-talk/new-1"]);
  expect(container.textContent).toContain("写真を設定しました");
  form = galleryForms()[0];
  expect(galleryState(form)).toBe("写真: 2枚");
  expect(Array.from(form.querySelectorAll("img")).map((img) => img.getAttribute("src"))).toEqual([galleryURL("track-talk/p1"), galleryURL("track-talk/new-1")]);
});

it("W3: 削除ボタンでローカルから外して保存すると、送る ids からその写真が消える", async () => {
  await openApprovedCoaches([galleryCoach("coach-1", ["track-talk/p1", "track-talk/p2", "track-talk/p3"])]);
  let form = galleryForms()[0];
  await act(async () => { galleryButton(form, "削除")[1].click(); });
  // 保存するまでサーバーには送らない。
  expect(photoCalls("coach-1")).toHaveLength(0);
  await act(async () => { galleryButton(form, "写真を保存")[0].dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  expect(sentIDs(photoCalls("coach-1").at(-1))).toEqual(["track-talk/p1", "track-talk/p3"]);
  form = galleryForms()[0];
  expect(galleryState(form)).toBe("写真: 2枚");
});

it("W4: 4枚ある状態では追加欄を出さず、上限の注記を出す", async () => {
  await openApprovedCoaches([galleryCoach("coach-1", ["track-talk/p1", "track-talk/p2", "track-talk/p3", "track-talk/p4"])]);
  const form = galleryForms()[0];
  expect(form.querySelector('input[type="file"]')).toBeNull();
  expect(form.textContent).toContain("写真は4枚まで登録できます。追加するには、先にどれかを削除してください。");
  // 1枚外すと追加欄が戻る。
  await act(async () => { galleryButton(form, "削除")[0].click(); });
  expect(form.querySelector('input[type="file"]')).not.toBeNull();
});

it("W5: 保存がフィールドエラーで失敗すると、エラーを表示し、行の値は変えない", async () => {
  const { ApiRequestError } = await import("@/lib/api");
  await openApprovedCoaches([galleryCoach("coach-1", ["track-talk/p1", "track-talk/p2"])], () =>
    Promise.reject(new ApiRequestError(422, { error: { code: "validation_error", message: "入力内容を確認してください", fields: { photo_public_ids: "同じ写真が重なっています" } } })),
  );
  const form = galleryForms()[0];
  await act(async () => { galleryButton(form, "削除")[0].click(); });
  await act(async () => { galleryButton(form, "写真を保存")[0].dispatchEvent(new MouseEvent("click", { bubbles: true })); });
  await act(async () => {});
  expect(container.textContent).toContain("同じ写真が重なっています");
  expect(container.textContent).not.toContain("写真を設定しました");
  expect(galleryState(galleryForms()[0])).toBe("写真: 2枚");
});

it("直開き相当: プロフィール取得中は管理者判定をせず、届いたら管理画面が出る", async () => {
  // 直開き・再読み込みの直後は、セッションがあってもプロフィール取得が終わっていない
  // (初回の401や一時的な失敗からの取り直し待ち)。この間に「非管理者」と誤判定して
  // /coaching へ送らないことを固定する。
  mocks.auth.profile = null;
  mocks.auth.profileLoading = true;
  await act(async () => {
    root.render(<Page />);
  });
  await act(async () => {});
  expect(mocks.replace).not.toHaveBeenCalled();
  // プロフィールが届いたら、やはり戻されずに管理画面の読み込みが始まる。
  mocks.auth.profile = { is_admin: true };
  mocks.auth.profileLoading = false;
  await act(async () => {
    root.render(<Page />);
  });
  await act(async () => {});
  expect(mocks.replace).not.toHaveBeenCalled();
  expect(calledPaths()).toContainEqual(expect.stringContaining("/v1/admin/reports"));
});

it("プロフィール取得が終わった非管理者は /coaching へ送られる", async () => {
  mocks.auth.profile = { is_admin: false };
  mocks.auth.profileLoading = false;
  await act(async () => {
    root.render(<Page />);
  });
  await act(async () => {});
  expect(mocks.replace).toHaveBeenCalledWith("/coaching");
});

it("未ログインは /login へ送られる", async () => {
  mocks.auth.session = null;
  mocks.auth.profile = null;
  mocks.auth.token = null;
  await act(async () => {
    root.render(<Page />);
  });
  await act(async () => {});
  expect(mocks.replace).toHaveBeenCalledWith("/login");
});

// T7（本体 #1546）：コーチタブに「添削デモの招待コード」を出さず、デモコードの API も呼ばない。試用期間の欄はそのまま出る。
it("T7: コーチタブに添削デモの招待コードを出さない", async () => {
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/coaching/probation")
        ? { responses: [] }
        : path.startsWith("/v1/admin/coach-applications")
          ? { applications: [], meta: { page: 1, per_page: 50, total: 0 } }
          : path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  const coachTab = Array.from(container.querySelectorAll('[role="tab"]')).find((b) => b.textContent === "コーチ")!;
  await act(async () => {
    coachTab.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  expect(container.textContent).toContain("試用期間の返答");
  expect(container.textContent).not.toContain("添削デモの招待コード");
  expect(mocks.api.mock.calls.some(([path]) => String(path).includes("demo-codes"))).toBe(false);
});

// 本体 #1555 T2〜T4：通報タブの全対象種別で「対応を終える」を出す。
function reportRow(over: Record<string, unknown>) {
  return {
    id: "r1", target_type: "post", target_id: "t1", reason: "spam", detail: "",
    status: "open", created_at: "2026-12-10T00:00:00Z", reporter_id: "reporter-1",
    by_guardian: false, coaching_contract_id: "00000000-0000-0000-0000-000000000000",
    post_id: "p1", target_title: "", target_body: "", target_hidden: false, injury_part: "",
    ...over,
  };
}

async function showReports(reports: Record<string, unknown>[]) {
  mocks.api.mockImplementation((path: string) =>
    Promise.resolve(
      path.startsWith("/v1/admin/reports?") || path === "/v1/admin/reports"
        ? { reports, meta: { page: 1, per_page: 20, total: reports.length } }
        : path.startsWith("/v1/admin/reports")
          ? { report: {} }
          : emptyList("inquiries"),
    ),
  );
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
}

function rows() {
  return Array.from(container.querySelectorAll("li"));
}
function rowButton(row: Element, label: string) {
  return Array.from(row.querySelectorAll("button")).find((b) => b.textContent === label);
}
async function clickAndConfirm(button: HTMLButtonElement, confirmLabel: string) {
  await act(async () => {
    button.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  const dialog = container.querySelector('[role="alertdialog"]')!;
  const confirmButton = Array.from(dialog.querySelectorAll("button")).find((b) => b.textContent === confirmLabel)!;
  await act(async () => {
    confirmButton.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
}

it("T2: 対象削除済みの通報でも「対応を終える」が出て、終えると見出しが確認済みになる", async () => {
  await showReports([
    reportRow({ id: "r-post", target_type: "post" }),
    reportRow({ id: "r-review", target_type: "review_response" }),
  ]);
  const [postRow, reviewRow] = rows();
  for (const row of [postRow, reviewRow]) {
    expect(row.textContent).toContain("対象は削除されています");
    expect(row.textContent).toContain("未対応");
    expect(rowButton(row, "対応を終える")).toBeDefined();
  }
  await clickAndConfirm(rowButton(postRow, "対応を終える")!, "対応を終える");
  expect(mocks.api).toHaveBeenCalledWith("/v1/admin/reports/r-post/close", expect.objectContaining({ method: "POST" }));
  expect(postRow.textContent).toContain("確認済み");
  expect(postRow.textContent).not.toContain("未対応");
  expect(rowButton(postRow, "対応を終える")).toBeUndefined();
  // もう一方は未対応のまま残る。
  expect(rowButton(reviewRow, "対応を終える")).toBeDefined();
});

it("T3: 非表示にしても「対応を終える」が残り、非表示済みでも出る", async () => {
  await showReports([
    reportRow({ id: "r-review", target_type: "review_response", target_body: "返答の本文" }),
    reportRow({ id: "r-hidden", target_type: "review_response", target_body: "隠れた返答", target_hidden: true }),
  ]);
  const [row, hiddenRow] = rows();
  expect(rowButton(row, "非表示にする")).toBeDefined();
  expect(rowButton(row, "対応を終える")).toBeDefined();
  expect(rowButton(hiddenRow, "対応を終える")).toBeDefined();
  await clickAndConfirm(rowButton(row, "非表示にする")!, "非表示にする");
  expect(row.textContent).toContain("非表示済み");
  expect(row.textContent).toContain("未対応");
  expect(rowButton(row, "対応を終える")).toBeDefined();
});

it("対応を終えたら「非表示にする」は出ない（本体 #1812）", async () => {
  await showReports([
    reportRow({ id: "r-review", target_type: "review_response", target_body: "返答の本文" }),
  ]);
  const [row] = rows();
  await clickAndConfirm(rowButton(row, "対応を終える")!, "対応を終える");
  expect(row.textContent).toContain("確認済み");
  expect(rowButton(row, "対応を終える")).toBeUndefined();
  expect(rowButton(row, "非表示にする")).toBeUndefined();
});

it("T4: 追加相談・やりとりの通報にも「対応を終える」が出て、終えると見出しが確認済みになる", async () => {
  await showReports([
    reportRow({ id: "r-consult", target_type: "coaching_consultation", target_id: "c1" }),
    reportRow({ id: "r-msg", target_type: "coaching_message", coaching_contract_id: "contract-1" }),
    reportRow({ id: "r-gone", target_type: "coaching_message" }),
  ]);
  const [consultRow, msgRow, goneRow] = rows();
  expect(consultRow.textContent).toContain("記録を残して追加相談を開く");
  expect(rowButton(consultRow, "対応を終える")).toBeDefined();
  expect(msgRow.textContent).toContain("やりとりを開く");
  expect(rowButton(msgRow, "対応を終える")).toBeDefined();
  expect(goneRow.textContent).toContain("やりとりは消えています");
  expect(rowButton(goneRow, "対応を終える")).toBeDefined();
  await clickAndConfirm(rowButton(msgRow, "対応を終える")!, "対応を終える");
  expect(mocks.api).toHaveBeenCalledWith("/v1/admin/reports/r-msg/close", expect.objectContaining({ method: "POST" }));
  expect(msgRow.textContent).toContain("確認済み");
  expect(rowButton(msgRow, "対応を終える")).toBeUndefined();
  expect(msgRow.textContent).toContain("やりとりを開く");
});

// ---- 本体 #2384：タブの未対応数の赤バッジ ----

function tabButton(label: string) {
  return Array.from(container.querySelectorAll<HTMLButtonElement>('[role="tab"]')).find((b) => b.textContent?.startsWith(label))!;
}
function tabBadge(label: string) {
  return tabButton(label).querySelector('[data-testid="count-badge"]');
}

function mockCounts(counts: unknown, reports: Record<string, unknown>[] = []) {
  mocks.api.mockImplementation((path: string) => {
    if (path === "/v1/admin/coaching/contracts") return Promise.resolve({ contracts: [], blocked_accounts: [] });
    if (path === "/v1/admin/counts") {
      return typeof counts === "function" ? (counts as () => Promise<unknown>)() : counts instanceof Error ? Promise.reject(counts) : Promise.resolve(counts);
    }
    if (path.startsWith("/v1/admin/reports?") || path === "/v1/admin/reports") {
      return Promise.resolve({ reports, open_total: 99, meta: { page: 1, per_page: 20, total: 50 } });
    }
    if (path.startsWith("/v1/admin/reports")) return Promise.resolve({ report: {} });
    return Promise.resolve({ inquiries: [], meta: { page: 1, per_page: 20, total: 40 } });
  });
}

it("初期表示で件数を1回読み、未対応・未読のある表示対象のタブだけに赤バッジを出す（全件数の (n) は出さない）", async () => {
  mockCounts({ reports_open: 2, feedback_unseen: 12, contact_unseen: 3, requests_unresponded: 1 });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(calledPaths().filter((p) => p === "/v1/admin/counts")).toHaveLength(1);
  expect(tabBadge("通報")?.textContent).toBe("2");
  expect(tabBadge("なんでも書いてね")?.textContent).toBe("12");
  expect(tabBadge("お問い合わせ")?.textContent).toBe("3");
  // API が商品リクエストの未返信数を返しても、タブもバッジも出さない（#2441）。
  expect(container.querySelector('[role="tablist"]')?.textContent).not.toContain("商品リクエスト");
  expect(tabButton("通報").getAttribute("aria-label")).toBe("通報（未対応）（未対応2件）");
  expect(tabButton("なんでも書いてね").getAttribute("aria-label")).toBe("なんでも書いてね（未読12件）");
  expect(tabButton("お問い合わせ").getAttribute("aria-label")).toBe("お問い合わせ（未読3件）");
  // 一覧の全件数（meta.total）や open_total は表示しない。
  const tablist = container.querySelector('[role="tablist"]')!;
  expect(tablist.textContent).not.toMatch(/\(\d+\)/);
  expect(tablist.textContent).not.toContain("40");
  expect(tablist.textContent).not.toContain("99");
  // 件数の概念が無いタブには付けない。
  expect(tablist.querySelectorAll('[data-testid="count-badge"]')).toHaveLength(3);
});

it("問い合わせの一覧取得に成功したタブだけ未読バッジが消える", async () => {
  const counts = { reports_open: 2, coach_applications_pending: 3, feedback_unseen: 1, contact_unseen: 1 };
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/admin/counts") return { ...counts };
    if (path.includes("source=feedback")) counts.feedback_unseen = 0;
    if (path.includes("source=contact")) counts.contact_unseen = 0;
    return emptyList(path.includes("reports") ? "reports" : "inquiries");
  });
  await act(async () => root.render(<Page />));
  for (const label of ["なんでも書いてね", "お問い合わせ"]) {
    expect(tabBadge(label)?.textContent).toBe("1");
    await act(async () => tabButton(label).click());
    expect(container.textContent).toContain("まだありません");
    expect(tabBadge(label)).toBeNull();
    expect(tabBadge("通報")?.textContent).toBe("2");
    expect(tabBadge("コーチ")?.textContent).toBe("3");
  }
  expect(calledPaths().filter((p) => p === "/v1/admin/counts")).toHaveLength(3);
});

it("一覧の取得失敗時は未読バッジを残す", async () => {
  mocks.api.mockImplementation(async (path: string) => {
    if (path === "/v1/admin/counts") return { contact_unseen: 1 };
    if (path.includes("source=contact")) throw new Error("failed");
    return emptyList("reports");
  });
  await act(async () => root.render(<Page />));
  await act(async () => tabButton("お問い合わせ").click());
  expect(container.textContent).toContain("取得に失敗しました");
  expect(tabBadge("お問い合わせ")?.textContent).toBe("1");
  expect(calledPaths().filter((p) => p === "/v1/admin/counts")).toHaveLength(1);
});

it("通報の対応を終えると未対応数を読み直し、0件になったバッジは消える", async () => {
  let open = 1;
  mockCounts(() => Promise.resolve({ reports_open: open, feedback_unseen: 0, contact_unseen: 0, requests_unresponded: 0 }), [
    reportRow({ id: "r-post", target_type: "post" }),
  ]);
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(tabBadge("通報")?.textContent).toBe("1");
  open = 0;
  const [row] = rows();
  await clickAndConfirm(rowButton(row, "対応を終える")!, "対応を終える");
  await act(async () => {});
  expect(calledPaths().filter((p) => p === "/v1/admin/counts")).toHaveLength(2);
  expect(tabBadge("通報")).toBeNull();
  expect(tabBadge("お問い合わせ")).toBeNull();
  expect(tabButton("お問い合わせ").hasAttribute("aria-label")).toBe(false);
  expect(tabButton("通報").hasAttribute("aria-label")).toBe(false);
});

it("未対応数の取得に失敗しても、バッジなしで管理画面を出す", async () => {
  mockCounts(new Error("network"), [reportRow({ id: "r-post", target_type: "post" })]);
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(container.querySelectorAll('[role="tab"]').length).toBeGreaterThan(4);
  expect(container.querySelector('[data-testid="count-badge"]')).toBeNull();
  expect(rows()).toHaveLength(1);
  expect(container.textContent).not.toContain("取得に失敗しました");
});

// ---- 本体 #2385：コーチタブの要対応（審査待ちの応募＋承認待ちの価格申請）の赤バッジ ----

it("コーチタブに審査待ち応募と承認待ち価格申請の合計を赤バッジで出し、0件なら出さない", async () => {
  mockCounts({ reports_open: 0, feedback_unseen: 0, contact_unseen: 0, requests_unresponded: 0, coach_applications_pending: 2, coach_prices_pending: 3 });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(tabBadge("コーチ")?.textContent).toBe("5");
  expect(tabButton("コーチ").getAttribute("aria-label")).toBe("コーチ（未対応5件）");
  expect(container.querySelectorAll('[role="tablist"] [data-testid="count-badge"]')).toHaveLength(1);
});

it("コーチタブの赤バッジは要対応0件・キーなし・不正値では出さない", async () => {
  mockCounts({ reports_open: 0, feedback_unseen: 0, contact_unseen: 0, requests_unresponded: 0, coach_applications_pending: 0, coach_prices_pending: "x" });
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(tabBadge("コーチ")).toBeNull();
  expect(tabButton("コーチ").hasAttribute("aria-label")).toBe(false);
});

it("コーチの応募を承認すると要対応数を読み直し、0件になったバッジは消える", async () => {
  let pending = 1;
  const applicant = {
    profile_id: "coach-p", status: "pending", name: "審査待ちコーチ",
    service_types: ["video_review"], tier: "coach", events: ["100m"],
    best_record: "", achievements: "", years: 3, sns_urls: [], hitokoto: "",
    applied_at: "2026-11-01T00:00:00Z", reviewed_at: null, on_duty: false, daily_cap: 5,
    photo_url: "https://example.com/p.jpg", pledged: true, payouts_ready: false,
    stripe_linked: false, payouts_enabled: false,
    rating_count: 0, rating_average: 0, rating_paused: false, country_code: "JP",
  };
  mocks.api.mockImplementation((path: string, init?: { method?: string }) => {
    if (path === "/v1/admin/counts") {
      return Promise.resolve({ reports_open: 0, feedback_unseen: 0, contact_unseen: 0, requests_unresponded: 0, coach_applications_pending: pending, coach_prices_pending: 0 });
    }
    if (path === "/v1/admin/coach-applications/coach-p/approve" && init?.method === "POST") {
      pending = 0;
      return Promise.resolve({});
    }
    if (path.startsWith("/v1/admin/coach-applications")) {
      return Promise.resolve({ applications: pending ? [applicant] : [], meta: { page: 1, per_page: 50, total: pending } });
    }
    return Promise.resolve(path.startsWith("/v1/admin/reports") ? emptyList("reports") : emptyList("inquiries"));
  });
  const confirmSpy = vi.spyOn(window, "confirm").mockReturnValue(true);
  await act(async () => {
    root.render(<ConfirmProvider><Page /></ConfirmProvider>);
  });
  await act(async () => {});
  expect(tabBadge("コーチ")?.textContent).toBe("1");
  await act(async () => {
    tabButton("コーチ").dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  const approve = Array.from(container.querySelectorAll("button")).find((b) => b.textContent?.includes("承認する"))!;
  await act(async () => {
    approve.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  });
  await act(async () => {});
  expect(calledPaths().filter((p) => p === "/v1/admin/counts")).toHaveLength(2);
  expect(tabBadge("コーチ")).toBeNull();
  confirmSpy.mockRestore();
});

it("未完了のプライバシー請求をパーソナルタブと管理リンクに表示する", async () => {
  mockCounts({ privacy_pending: 3 });
  await act(async () => root.render(<ConfirmProvider><Page /></ConfirmProvider>));
  expect(tabBadge("パーソナル")?.textContent).toBe("3");
  expect(tabButton("パーソナル").getAttribute("aria-label")).toBe("パーソナル（未対応3件）");
  await act(async () => tabButton("パーソナル").click());
  expect(container.querySelector('a[href="/admin/privacy"] [data-testid="count-badge"]')?.textContent).toBe("3");
});
