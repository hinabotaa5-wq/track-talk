/** @vitest-environment jsdom */
import { createElement } from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";
import DeleteAccountPage from "./page";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";

const { state, signInWithPassword, apiFetch, signOut, getSession, replace } = vi.hoisted(() => ({
  state: {
    session: {
      user: { email: "runner@example.com", app_metadata: { provider: "email" } },
    } as {
      user: { email?: string; app_metadata?: { provider?: string } };
    } | null,
    token: "old-token" as string | null,
    loading: false,
  },
  signInWithPassword: vi.fn(),
  apiFetch: vi.fn(),
  signOut: vi.fn(),
  getSession: vi.fn(),
  replace: vi.fn(),
}));

vi.mock("next/navigation", () => ({
  useRouter: () => ({ replace, refresh: vi.fn() }),
}));

vi.mock("@/components/auth-provider", () => ({
  useAuth: () => state,
}));

vi.mock("@/lib/api", () => ({
  apiFetch: (...args: unknown[]) => apiFetch(...args),
  ApiRequestError: class ApiRequestError extends Error {
    fields?: Record<string, string>;
  },
}));

vi.mock("@/lib/supabase", () => ({
  createClient: () => ({
    auth: { signInWithPassword, signOut, getSession },
  }),
}));

function setInput(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

async function renderPage() {
  const div = document.createElement("div");
  document.body.appendChild(div);
  let root: Root;
  await act(async () => {
    root = createRoot(div);
    root.render(createElement(DeleteAccountPage));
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

describe("DeleteAccountPage", () => {
  beforeEach(() => {
    state.session = {
      user: { email: "runner@example.com", app_metadata: { provider: "email" } },
    };
    state.token = "old-token";
    state.loading = false;
    signInWithPassword.mockReset();
    apiFetch.mockReset();
    signOut.mockReset();
    signOut.mockResolvedValue({ error: null });
    getSession.mockReset();
    getSession.mockResolvedValue({ data: { session: null } });
    replace.mockReset();
    document.cookie = "tracktalk-next=; Path=/; Max-Age=0";
  });

  it("deletes with the current token without asking for a password", async () => {
    apiFetch.mockResolvedValue({ auth_deleted: true });
    const view = await renderPage();
    expect(view.div.querySelector('input[type="password"]')).toBeNull();
    expect(view.div.textContent).not.toContain("再ログイン");
    const phrase = view.div.querySelector("input");
    if (!(phrase instanceof HTMLInputElement)) throw new Error("phrase missing");
    await act(async () => {
      setInput(phrase, "退会する");
    });
    const form = view.div.querySelector("form");
    if (!form) throw new Error("form missing");
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(signInWithPassword).not.toHaveBeenCalled();
    expect(apiFetch).toHaveBeenCalledWith("/v1/me", expect.objectContaining({ token: "old-token" }));
    expect(signOut).toHaveBeenCalledWith({ scope: "local" });
    expect(getSession).toHaveBeenCalled();
    expect(replace).toHaveBeenCalledWith("/goodbye");
    await view.unmount();
  });

  it("支払い画面を開いたままの USD 注文があると、退会せずに理由を表示する（本体 #1989）", async () => {
    const { ApiRequestError } = await import("@/lib/api");
    const msg = "お支払い画面を開いたままのお申し込みがあります。お支払い画面の有効期限（最大約30分）が過ぎてから、もう一度お試しください";
    // このファイルでは ApiRequestError を message だけ受け取るモックにしている（上の vi.mock）。
    const MockError = ApiRequestError as unknown as new (message: string) => Error;
    apiFetch.mockRejectedValue(new MockError(msg));
    const view = await renderPage();
    const phrase = view.div.querySelector("input");
    if (!(phrase instanceof HTMLInputElement)) throw new Error("phrase missing");
    await act(async () => {
      setInput(phrase, "退会する");
    });
    const form = view.div.querySelector("form");
    if (!form) throw new Error("form missing");
    await act(async () => {
      form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
    });
    expect(view.div.textContent).toContain(msg);
    expect(signOut).not.toHaveBeenCalled();
    expect(replace).not.toHaveBeenCalledWith("/goodbye");
    await view.unmount();
  });

  it("shows the coaching notice in theme-aware body text (readable in light mode)", async () => {
    apiFetch.mockResolvedValueOnce({ application: { status: "approved" } });
    apiFetch.mockResolvedValue({ auth_deleted: true });
    const view = await renderPage();
    await act(async () => {});
    const notice = Array.from(view.div.querySelectorAll("p")).find((p) =>
      p.textContent?.includes("コーチだけをやめたいときは"),
    );
    if (!notice) throw new Error("coaching notice missing");
    // 明表示では text-pure-white（常時 #fff）が淡い背景に埋もれるため、
    // ページ本文と同じテーマ対応の文字色を使うこと。
    expect(notice.className).not.toContain("text-pure-white");
    expect(notice.className).toContain("text-slate-300");
    expect(view.div.textContent).toContain("提供記録の保存期間が終わるまでは保持する場合があり");
    const link = notice.querySelector('a[href="/coach/withdraw"]');
    if (!link) throw new Error("withdraw link missing");
    expect(link.className).toContain("text-blue-300");
    await view.unmount();
  });

  it("退会画面は退会の前提つきで案内し、無条件の旧文を残さない（#717 残件1）", async () => {
    apiFetch.mockResolvedValue({ auth_deleted: true });
    const view = await renderPage();
    await act(async () => {});
    const text = view.div.textContent ?? "";
    expect(view.div.querySelector('a[href="/me/privacy"]')?.textContent).toBe("プライバシーの請求");
    // (a) 進行中・未解決の対応がある間は退会できない。(b) 削除はその後。(c) 取引記録は保持。
    expect(text).toContain("終わっていないときは退会できません");
    expect(text).toContain("対応が終わったあとに退会すると、選手として受けた指導の文章は見返せなくなります");
    expect(text).toContain("取引、同意、対応に必要な通報の記録は、プライバシーポリシーに定める期間、退会後も保持します");
    expect(text).toContain("取引条件の明示（継続プランの契約ごとに示した取引条件の記録）と精算記録は、取引に関する記録として退会後も保管し、作成した年の翌年3月16日から数えて7年と、契約が終わった日から数えて7年のうち、遅い方を過ぎたら削除します。");
    expect(text).not.toContain("取引に関する記録として退会後も保管します。");
    const paragraphs = Array.from(view.div.querySelectorAll("p"), (p) => p.textContent ?? "");
    expect(paragraphs.find((p) => p.includes("23歳になる月の末日まで"))).toContain("従来の購入の都度の申告の記録");
    const purchaseNotice = paragraphs.find((p) => p.includes("新しい購入前チェックを含む購入の都度の申告の記録"));
    expect(purchaseNotice).toContain("生まれた年だけ登録した方");
    expect(purchaseNotice).toContain("最後の取引（取引がない場合は最後の宣言）から5年間");
    expect(text).not.toContain("年齢にかかわらず");
    expect(text).toContain("退会後は回答文を見られなくなります。");
    expect(text).toContain("コーチ名は表示されなくなります。");
    expect(text).not.toContain("オンラインコーチングの提供中は、あなたの指導の契約とやりとりも削除されます");
    await view.unmount();
  });

  it("退会画面の英語も前提つきで、旧文を残さない（#717 残件1）", async () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      apiFetch.mockResolvedValue({ auth_deleted: true });
      const view = await renderPage();
      await act(async () => {});
      const text = view.div.textContent ?? "";
      expect(text).toContain("You can close your account after any active coaching contracts and unresolved cases are settled.");
      expect(text).toContain("Once you close your account, you can no longer view coaching text you received as an athlete.");
      expect(text).toContain("After closing your account, you can no longer view the written response.");
      expect(text).toContain("The coach’s name will be hidden.");
      expect(text).toContain("Transaction and consent records, and reports needed for ongoing cases, are kept after account closure");
      expect(text).toContain("The statement of transaction terms (the terms shown for each ongoing coaching contract) and settlement records are kept as transaction records after account deletion, and are deleted once the later of the following periods has passed: seven years from March 16 of the year following their creation, and seven years from the day the contract ended.");
      expect(text).not.toContain("settlement records are kept as transaction records after account deletion.");
      const paragraphs = Array.from(view.div.querySelectorAll("p"), (p) => p.textContent ?? "");
      const purchaseNotice = paragraphs.find((p) => p.includes("guardian-consent records"));
      expect(purchaseNotice).toContain("legacy per-purchase declaration records");
      expect(purchaseNotice).toContain("for 5 years from the last transaction");
      expect(text).not.toContain("Regardless of age");
      expect(text).not.toContain("If you're providing online coaching");
      await view.unmount();
    } finally {
      setActiveLocale("ja");
    }
  });

  it("keeps the withdraw link style and wording unchanged", async () => {
    apiFetch.mockResolvedValueOnce({ application: { status: "approved" } });
    apiFetch.mockResolvedValue({ auth_deleted: true });
    const view = await renderPage();
    await act(async () => {});
    const notice = Array.from(view.div.querySelectorAll("p")).find((p) =>
      p.textContent?.includes("コーチだけをやめたいときは"),
    );
    if (!notice) throw new Error("coaching notice missing");
    // リンクは青文字＋下線のまま、文面は変えない（#468 の「やらないこと」の回帰網）。
    const link = notice.querySelector("a");
    expect(link?.getAttribute("href")).toBe("/coach/withdraw");
    expect(link?.className).toContain("text-blue-300");
    expect(link?.className).toContain("underline");
    expect(view.div.textContent).toContain("まだ送金していないコーチの報酬があるあいだは退会できません。");
    expect(view.div.querySelector('a[href="/coach/payouts"]')?.textContent).toBe("報酬・口座");
    expect(view.div.textContent).not.toContain("先にコーチをやめると");
    await view.unmount();
  });

  it("退会後のログアウト失敗は成功に見せず、再試行できる（M-9）", async () => {
    apiFetch.mockResolvedValue({ auth_deleted: true });
    signOut.mockResolvedValueOnce({ error: new Error("network") });
    const view = await renderPage();
    try {
      await act(async () => {});
      const phrase = view.div.querySelector("input") as HTMLInputElement;
      await act(async () => { setInput(phrase, "退会する"); });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      await act(async () => {});
      expect(replace).not.toHaveBeenCalledWith("/goodbye");
      expect(view.div.textContent).toContain("この端末からログアウトできませんでした");
      expect(view.div.textContent).toContain("通知の設定で有効にし直してください");
      const retry = Array.from(view.div.querySelectorAll("button")).find((b) => b.textContent?.includes("もう一度ログアウトする"));
      await act(async () => { retry!.click(); });
      await act(async () => {});
      expect(signOut).toHaveBeenLastCalledWith({ scope: "local" });
      expect(replace).toHaveBeenCalledWith("/goodbye");
    } finally {
      await view.unmount();
    }
  });

  it("セッションが残っていたらログアウト失敗として出す（M-9）", async () => {
    apiFetch.mockResolvedValue({ auth_deleted: true });
    getSession.mockResolvedValue({ data: { session: { access_token: "still" } } });
    const view = await renderPage();
    try {
      await act(async () => {});
      const phrase = view.div.querySelector("input") as HTMLInputElement;
      await act(async () => { setInput(phrase, "退会する"); });
      await act(async () => {
        view.div.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true }));
      });
      await act(async () => {});
      expect(replace).not.toHaveBeenCalledWith("/goodbye");
      expect(view.div.textContent).toContain("この端末からログアウトできませんでした");
    } finally {
      await view.unmount();
    }
  });

  it("コーチ状態の前段取得失敗を表示する", async () => {
    apiFetch.mockRejectedValue(new Error("network"));
    const view = await renderPage();
    try {
      await act(async () => {});
      expect(view.div.textContent).toContain("コーチの登録状態を読み込めませんでした");
      expect(view.div.textContent).toContain("もう一度読み込む");
    } finally {
      await view.unmount();
    }
  });

  it.each(["withdrawn", "ended", "suspended"])("shows the payout link for a %s coach", async (status) => {
    apiFetch.mockResolvedValue({ application: { status } });
    const view = await renderPage();
    try {
      expect(view.div.querySelector('a[href="/coach/payouts"]')?.textContent).toBe("報酬・口座");
      expect(view.div.textContent).toContain("報酬の状態は報酬・口座の画面で確認できます。");
      expect(view.div.textContent).not.toContain("先にコーチをやめると");
    } finally {
      await view.unmount();
    }
  });
});
