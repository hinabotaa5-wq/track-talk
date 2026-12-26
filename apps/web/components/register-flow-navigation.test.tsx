/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { BottomNav } from "./bottom-nav";
import { RegisterFlowLinks, registerFlowStartupScript } from "./register-flow";

const push = vi.hoisted(() => vi.fn());
vi.mock("next/navigation", () => ({
  usePathname: () => location.pathname,
  useRouter: () => ({ push }),
}));
vi.mock("./auth-provider", () => ({ useAuth: () => ({ session: null }) }));
vi.mock("./locale-provider", () => ({ useLocale: () => "ja" }));
vi.mock("./leave-guard", () => ({ useGuardedLinkClick: () => vi.fn() }));
vi.mock("./main-tab-link", () => ({ MainTabLink: () => null }));

it("規約リンクの onClick を維持し、同じパスで登録クエリが消えたらタブを戻す", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const box = document.body.appendChild(document.createElement("div"));
  const root = createRoot(box);
  const clicked = vi.fn();
  const render = () => act(async () => root.render(<>
    <RegisterFlowLinks /><BottomNav /><a href="/terms" onClick={clicked}>terms</a>
  </>));
  try {
    history.replaceState(null, "", "/privacy?from=register");
    await render();
    expect(box.querySelector("nav")).toBeNull();
    await act(async () => box.querySelector("a")!.click());
    expect(clicked).toHaveBeenCalledTimes(1);
    expect(push).toHaveBeenCalledExactlyOnceWith("/terms?from=register");
    history.replaceState(null, "", "/privacy");
    await act(async () => window.dispatchEvent(new PopStateEvent("popstate")));
    await render();
    expect(box.querySelector("nav")).toBeTruthy();
  } finally {
    await act(async () => root.unmount());
    box.remove();
    history.replaceState(null, "", "/");
    delete document.documentElement.dataset.registerFlow;
    vi.unstubAllGlobals();
  }
});

it("同じパスでクエリだけ変わる遷移でもタブ表示が切り替わる", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const box = document.body.appendChild(document.createElement("div"));
  const root = createRoot(box);
  try {
    history.replaceState(null, "", "/privacy");
    await act(async () => root.render(<BottomNav />));
    expect(box.querySelector("nav")).toBeTruthy();
    expect(document.documentElement.dataset.registerFlow).toBeUndefined();
    // pushState 経由で from=register が付く（popstate は出ない）。
    await act(async () => history.pushState(null, "", "/privacy?from=register"));
    expect(box.querySelector("nav")).toBeNull();
    expect(document.documentElement.dataset.registerFlow).toBe("1");
    // replaceState 経由で外れる。
    await act(async () => history.replaceState(null, "", "/privacy"));
    expect(box.querySelector("nav")).toBeTruthy();
    expect(document.documentElement.dataset.registerFlow).toBeUndefined();
  } finally {
    await act(async () => root.unmount());
    box.remove();
    history.replaceState(null, "", "/");
    delete document.documentElement.dataset.registerFlow;
    vi.unstubAllGlobals();
  }
});

it("起動スクリプトは登録フローの規約類・ログインでのみ印を付ける", () => {
  try {
    for (const url of ["/terms?from=register", "/privacy?from=register", "/legal/us-terms?from=register", "/login?from=register"]) {
      delete document.documentElement.dataset.registerFlow;
      history.replaceState(null, "", url);
      eval(registerFlowStartupScript);
      expect(document.documentElement.dataset.registerFlow).toBe("1");
    }
    for (const url of ["/terms", "/coaching?from=register", "/contact?from=register", "/register"]) {
      delete document.documentElement.dataset.registerFlow;
      history.replaceState(null, "", url);
      eval(registerFlowStartupScript);
      expect(document.documentElement.dataset.registerFlow).toBeUndefined();
    }
  } finally {
    history.replaceState(null, "", "/");
    delete document.documentElement.dataset.registerFlow;
  }
});

it("history の更新を知らせるイベントは呼び出しの後で出す（挿入エフェクト中に描き直しを予約しない）", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const box = document.body.appendChild(document.createElement("div"));
  const root = createRoot(box);
  const seen = vi.fn();
  try {
    history.replaceState(null, "", "/privacy");
    await act(async () => root.render(<BottomNav />));
    window.addEventListener("tt:location-changed", seen);
    history.pushState(null, "", "/privacy?from=register");
    expect(seen).not.toHaveBeenCalled();
    await act(async () => {});
    expect(seen).toHaveBeenCalledTimes(1);
    expect(box.querySelector("nav")).toBeNull();
  } finally {
    window.removeEventListener("tt:location-changed", seen);
    await act(async () => root.unmount());
    box.remove();
    history.replaceState(null, "", "/");
    delete document.documentElement.dataset.registerFlow;
    vi.unstubAllGlobals();
  }
});
