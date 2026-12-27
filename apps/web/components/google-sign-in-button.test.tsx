/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { GoogleSignInButton } from "./google-sign-in-button";

const oauth = vi.hoisted(() => vi.fn());
vi.mock("@/lib/supabase", () => ({ createClient: () => ({ auth: { signInWithOAuth: oauth } }) }));

it("復元時だけロックを解除し、同意による無効化を保つ", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const remove = vi.spyOn(window, "removeEventListener");
  const container = document.createElement("div");
  const root = createRoot(container);
  const show = (persisted: boolean) => act(async () => {
    window.dispatchEvent(new PageTransitionEvent("pageshow", { persisted }));
  });
  try {
    oauth.mockResolvedValue({ error: null });
    await act(async () => root.render(<GoogleSignInButton />));
    const button = container.querySelector("button")!;
    await act(async () => { button.click(); button.click(); });
    expect(oauth).toHaveBeenCalledTimes(1);
    expect(button.disabled).toBe(true);
    await show(false);
    expect(button.disabled).toBe(true);
    await show(true);
    expect(button.disabled).toBe(false);
    await act(async () => button.click());
    expect(oauth).toHaveBeenCalledTimes(2);
    await act(async () => root.render(<GoogleSignInButton disabled />));
    await show(true);
    expect(button.disabled).toBe(true);
    await act(async () => root.render(<GoogleSignInButton />));
    oauth.mockResolvedValueOnce({ error: new Error() }).mockRejectedValueOnce(new Error());
    for (let i = 0; i < 2; i++) {
      await act(async () => button.click());
      expect(button.disabled).toBe(false);
      expect(container.querySelector("p")?.textContent).toBeTruthy();
    }
  } finally {
    await act(async () => root.unmount());
    expect(remove).toHaveBeenCalledWith("pageshow", expect.any(Function));
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  }
});
