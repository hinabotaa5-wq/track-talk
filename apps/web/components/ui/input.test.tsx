/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { Input } from "./input";

(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

async function render(node: ReactNode) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => root.render(node));
  return {
    host,
    unmount: async () => {
      await act(async () => root.unmount());
      host.remove();
    },
  };
}

// 本体 #2551：メール欄の下に「0/254文字」を出さない。上限（data-char-limit・aria-invalid）は残す。
it("email input hides the char counter but keeps the 254 limit markers", async () => {
  const view = await render(<Input type="email" charLimit={254} value={"a".repeat(255)} onChange={() => {}} />);
  try {
    expect(view.host.textContent).not.toContain("/254");
    const input = view.host.querySelector("input")!;
    expect(input.dataset.charLimit).toBe("254");
    expect(input.getAttribute("aria-invalid")).toBe("true");
  } finally {
    await view.unmount();
  }
});

it("text input still shows the char counter", async () => {
  const view = await render(<Input charLimit={100} value="abc" onChange={() => {}} />);
  try {
    expect(view.host.textContent).toContain("3/100文字");
  } finally {
    await view.unmount();
  }
});
