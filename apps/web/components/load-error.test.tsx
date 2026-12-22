/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { en } from "@/lib/i18n-en";
import { ListTruncationNote, LoadError } from "./load-error";

async function render(node: React.ReactNode) {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => root.render(node));
  return {
    container,
    async teardown() {
      await act(async () => root.unmount());
      container.remove();
      vi.unstubAllGlobals();
    },
  };
}

it("読み込み失敗はエラーと再試行ボタンを出し、押すと取り直しを呼ぶ", async () => {
  const onRetry = vi.fn();
  const view = await render(<LoadError message="読み込みに失敗しました" onRetry={onRetry} />);
  try {
    expect(view.container.querySelector('[role="alert"]')?.textContent).toBe("読み込みに失敗しました");
    const button = view.container.querySelector("button");
    expect(button?.textContent).toBe("もう一度読み込む");
    await act(async () => button?.click());
    expect(onRetry).toHaveBeenCalledTimes(1);
  } finally {
    await view.teardown();
  }
});

it("打ち切り注記は全件数が表示件数を超えるときだけ出す", async () => {
  const view = await render(
    <div>
      <ListTruncationNote shown={50} total={73} />
      <ListTruncationNote shown={50} total={50} />
      <ListTruncationNote shown={200} />
    </div>,
  );
  try {
    expect(view.container.textContent).toContain("最新50件を表示しています（全73件）");
    expect(view.container.textContent).toContain("最新200件を表示しています");
    expect(view.container.querySelectorAll("p")).toHaveLength(2);
  } finally {
    await view.teardown();
  }
});

it("新しい文言には英訳がある", () => {
  for (const key of [
    "もう一度読み込む",
    "最新{count}件を表示しています（全{total}件）",
    "最新{count}件を表示しています",
    "返信先: {email}",
    "返信先: 登録なし",
    "送信しました。返信は {email} へ送ります。",
    "返信は {email} へ送ります。送信前に確認してください。",
  ]) {
    expect(en[key]).toBeTruthy();
  }
});
