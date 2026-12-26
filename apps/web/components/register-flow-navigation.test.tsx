/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { BottomNav } from "./bottom-nav";
import { RegisterFlowLinks } from "./register-flow";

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
    vi.unstubAllGlobals();
  }
});
