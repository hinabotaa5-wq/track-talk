/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isPrivilegedPath } from "@/lib/analytics";
import { UmamiScript, umamiScriptId, umamiScriptSrc } from "./umami-script";

let pathname = "/";
vi.mock("next/navigation", () => ({ usePathname: () => pathname }));

let root: Root;
let container: HTMLDivElement;
const reload = vi.fn();

beforeEach(() => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  // 空き時間を待たずにすぐ読み込ませる。
  vi.stubGlobal("requestIdleCallback", (fn: () => void) => { fn(); return 1; });
  reload.mockClear();
  Object.defineProperty(window, "location", { configurable: true, value: { ...window.location, pathname: "/", reload } });
  container = document.createElement("div");
  document.body.append(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
  document.getElementById(umamiScriptId)?.remove();
  vi.unstubAllGlobals();
});

async function renderAt(path: string) {
  pathname = path;
  (window.location as { pathname: string }).pathname = path;
  await act(async () => root.render(<UmamiScript />));
}

describe("UmamiScript（#2189）", () => {
  it.each(["/", "/coaching", "/coaches/abc", "/competitions", "/me"])("一般画面（%s）では従来どおり計測スクリプトを読み込む", async (path) => {
    await renderAt(path);
    const script = document.getElementById(umamiScriptId) as HTMLScriptElement | null;
    expect(script?.src).toBe(umamiScriptSrc);
    expect(script?.dataset.beforeSend).toBe("umamiBeforeSend");
    expect(script?.dataset.domains).toBe("track-talk.netlify.app");
    expect(script?.dataset.websiteId).toBeTruthy();
  });

  it.each(["/en", "/en/", "/en/coaching", "/admin", "/admin/ops", "/coach", "/coach/requests/x", "/coach/about", "/en/coach/requests/x"])("計測対象外の画面（%s）では読み込まない", async (path) => {
    await renderAt(path);
    expect(document.getElementById(umamiScriptId)).toBeNull();
    expect(document.querySelector(`script[src="${umamiScriptSrc}"]`)).toBeNull();
    expect(reload).not.toHaveBeenCalled();
  });

  it("#2420：権限のある画面（/coach・/admin）の文書から画面内遷移で /login などの一般画面へ来ても、文書を読み直すまでは読み込まない（CSP 違反を出さない）", async () => {
    for (const start of ["/coach", "/admin"]) {
      await renderAt(start);
      await renderAt("/login");
      expect(document.getElementById(umamiScriptId)).toBeNull();
      expect(document.querySelector(`script[src="${umamiScriptSrc}"]`)).toBeNull();
      await renderAt("/coaching");
      expect(document.getElementById(umamiScriptId)).toBeNull();
      expect(reload).not.toHaveBeenCalled();
      await act(async () => root.unmount());
      root = createRoot(container);
    }
  });

  it("#2420：/login を直接開いた文書では従来どおり読み込む", async () => {
    await renderAt("/login");
    expect(document.getElementById(umamiScriptId)).not.toBeNull();
  });

  it("一般画面で読み込んだ後に画面内遷移で管理画面へ来たら、スクリプトを捨てるため文書ごと読み直す", async () => {
    await renderAt("/coaching");
    expect(document.getElementById(umamiScriptId)).not.toBeNull();
    await renderAt("/admin");
    expect(reload).toHaveBeenCalledTimes(1);
  });

  it("一般画面どうしの遷移では読み直さず、二重に読み込まない", async () => {
    await renderAt("/");
    await renderAt("/competitions");
    expect(document.querySelectorAll(`#${umamiScriptId}`)).toHaveLength(1);
    expect(reload).not.toHaveBeenCalled();
  });
});

describe("isPrivilegedPath", () => {
  it.each([
    ["/admin", true], ["/admin/coaching/payments", true], ["/coach", true], ["/coach/", true], ["/coach/profile?x=1", true],
    ["/en/coach/requests/x", true], ["/ADMIN", true], ["//admin", true], ["/%2Fcoach", true],
    ["/", false], ["/coaching", false], ["/coaches", false], ["/coaches/x", false], ["/coachx", false], ["/administrator", false], ["/me", false],
  ])("%s → %s", (path, expected) => {
    expect(isPrivilegedPath(path)).toBe(expected);
  });
});
