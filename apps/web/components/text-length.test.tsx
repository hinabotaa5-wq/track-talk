/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { Textarea } from "./ui/textarea";
import { validateLength } from "@/lib/validate-length";
import { AnswerLengthCounter, CharCounter } from "./text-length";

(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

async function render(node: ReactNode) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => root.render(node));
  return {
    host,
    rerender: async (next: ReactNode) => act(async () => root.render(next)),
    unmount: async () => {
      await act(async () => root.unmount());
      host.remove();
    },
  };
}

// 本体 #2287・#2586：選手側カウンタは接近と満杯で警告色、赤は超過だけ。超過分は文字数付きで出す。
it("CharCounter shows count, warning color near the limit, and the overflow notice", async () => {
  const view = await render(<CharCounter value={"あ".repeat(100)} max={300} />);
  try {
    expect(view.host.textContent).toContain("100/300文字");
    expect(view.host.querySelector("p")?.className).toContain("text-slate-300");
    await view.rerender(<CharCounter value={"あ".repeat(270)} max={300} />);
    expect(view.host.querySelector("p")?.className).toContain("text-amber-300");
    await view.rerender(<CharCounter value={"あ".repeat(300)} max={300} />);
    expect(view.host.querySelector("p")?.className).toContain("text-amber-300");
    expect(view.host.querySelector("p")?.className).not.toContain("text-red-400");
    await view.rerender(<CharCounter value={"あ".repeat(325)} max={300} />);
    expect(view.host.querySelector("p")?.className).toContain("text-red-400");
    expect(view.host.querySelector('[role="status"]')?.textContent).toBe(
      "300文字以内で入力してください（25文字オーバー）",
    );
    // 上限未満まで消したら超過表示は出ない。
    await view.rerender(<CharCounter value={"あ".repeat(299)} max={300} />);
    expect(view.host.querySelector('[role="status"]')).toBeNull();
  } finally {
    await view.unmount();
  }
});

it("AnswerLengthCounter follows the body language, not the display language", async () => {
  installEnglish(en);
  setActiveLocale("en");
  try {
    // 英語表示でも日本語本文は文字数で出す（「4 words」のまま下限クリアにならない）。
    const jp = await render(
      <AnswerLengthCounter value={"あ".repeat(120)} maxChars={2000} japanese minCount={120} min={200} minRemaining={80} />,
    );
    expect(jp.host.textContent).toContain("80 more characters to reach the minimum (120/200 characters)");
    // 下限ヒントは警告色にせず、右側のカウンタと同じ通常色にする。
    expect(jp.host.querySelector("span")?.className).toContain("text-slate-300");
    expect(jp.host.querySelector("span")?.className).not.toContain("text-amber-300");
    expect(jp.host.textContent).toContain("120/2000 characters");
    expect(jp.host.textContent).not.toContain("words");
    await jp.unmount();

    // 英語本文は単語数。上限に近づいたら文字数を併記する。
    const english = "word ".repeat(320).trim(); // 1599文字・320 words
    const enView = await render(
      <AnswerLengthCounter value={english} maxChars={2000} japanese={false} minCount={320} min={100} minRemaining={0} />,
    );
    expect(enView.host.textContent).toContain("Minimum met (320/100 words)");
    expect(enView.host.textContent).toContain("320 words");
    expect(enView.host.textContent).not.toContain("characters");
    await enView.rerender(
      <AnswerLengthCounter value={"word ".repeat(380).trim()} maxChars={2000} japanese={false} minCount={380} min={100} minRemaining={0} />,
    );
    expect(enView.host.textContent).toContain("(1899/2000 characters)");
    await enView.unmount();

    // 超過時は超過量と減らすべき量をその場に出す。
    const over = await render(<AnswerLengthCounter value={"あ".repeat(1005)} maxChars={1000} japanese />);
    expect(over.host.querySelector('[role="status"]')?.textContent).toBe(
      "Enter up to 1000 characters (5 over)",
    );
    await over.unmount();
  } finally {
    setActiveLocale("ja");
  }
});

it("keeps pasted text, focuses the first overflow and allows a corrected submission", async () => {
  let submissions = 0;
  const view = await render(
    <form onSubmitCapture={validateLength} onSubmit={e => { e.preventDefault(); submissions++; }}>
      <Textarea charLimit={1000} />
      <button>送信</button>
    </form>,
  );
  try {
    const field = view.host.querySelector("textarea")!;
    for (const count of [1925, 1001, 1000]) {
      const text = "  " + "😀".repeat(count) + "\n";
      await act(async () => {
        field.value = text;
        field.dispatchEvent(new Event("input", { bubbles: true }));
        view.host.querySelector("button")!.click();
      });
      expect(field.value).toBe(text);
      expect(view.host.textContent).toContain(count + "/1000文字");
      if (count > 1000) {
        expect(view.host.textContent).toContain((count - 1000) + "文字オーバー");
        expect(document.activeElement).toBe(field);
        expect(submissions).toBe(0);
      } else {
        expect(view.host.querySelector('[role="status"]')).toBeNull();
        expect(submissions).toBe(1);
      }
    }
  } finally {
    await view.unmount();
  }
});

// 本体 #2586：AnswerLengthCounter も上限ちょうどは黄色で、赤は超過だけ。
it("AnswerLengthCounter is amber at the limit and red only over it", async () => {
  const view = await render(
    <AnswerLengthCounter value={"あ".repeat(2000)} maxChars={2000} japanese minCount={2000} min={200} minRemaining={0} />,
  );
  try {
    expect(view.host.innerHTML).toContain("text-amber-300");
    expect(view.host.innerHTML).not.toContain("text-red-400");
    await view.rerender(
      <AnswerLengthCounter value={"あ".repeat(2001)} maxChars={2000} japanese minCount={2001} min={200} minRemaining={0} />,
    );
    expect(view.host.innerHTML).toContain("text-red-400");
  } finally {
    await view.unmount();
  }
});
