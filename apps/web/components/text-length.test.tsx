/** @vitest-environment jsdom */
import { act, useState, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { AnswerLengthCounter, CharCounter, useTruncationNotice } from "./text-length";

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

// 本体 #2287：選手側カウンタは接近で警告色、満杯で赤。切れた旨は文字数付きで出す。
it("CharCounter shows count, warning color near the limit, and the truncation notice", async () => {
  const view = await render(<CharCounter value={"あ".repeat(100)} max={300} />);
  try {
    expect(view.host.textContent).toContain("100/300文字");
    expect(view.host.querySelector("p")?.className).toContain("text-slate-300");
    await view.rerender(<CharCounter value={"あ".repeat(270)} max={300} />);
    expect(view.host.querySelector("p")?.className).toContain("text-amber-300");
    await view.rerender(<CharCounter value={"あ".repeat(300)} max={300} cut={25} />);
    expect(view.host.querySelector("p")?.className).toContain("text-red-400");
    expect(view.host.querySelector('[role="status"]')?.textContent).toBe(
      "上限300文字を超えたため、貼り付けた文章のうち25文字は入力されませんでした",
    );
    // 上限未満まで消したら切れた旨は出ない。
    await view.rerender(<CharCounter value={"あ".repeat(299)} max={300} cut={25} />);
    expect(view.host.querySelector('[role="status"]')).toBeNull();
  } finally {
    await view.unmount();
  }
});

// 本体 #2287：貼り付け超過を検知し、上限未満まで消すと通知が消える。
it("useTruncationNotice reports pasted overflow and clears below the limit", async () => {
  function Harness() {
    const [value, setValue] = useState("あ".repeat(290));
    const truncation = useTruncationNotice(300);
    return (
      <div>
        <textarea
          aria-label="note"
          value={value}
          maxLength={300}
          onPaste={truncation.onPaste}
          onChange={(e) => {
            setValue(e.target.value);
            truncation.notifyChange(e.target.value);
          }}
        />
        <CharCounter value={value} max={300} cut={truncation.cut} />
      </div>
    );
  }
  const view = await render(<Harness />);
  try {
    const area = view.host.querySelector("textarea")!;
    area.focus();
    area.setSelectionRange(290, 290);
    const paste = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(paste, "clipboardData", { value: { getData: () => "い".repeat(30) } });
    await act(async () => area.dispatchEvent(paste));
    // ブラウザが maxLength で切った後の値を再現する。
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(area, "あ".repeat(290) + "い".repeat(10));
      area.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(view.host.textContent).toContain("20文字は入力されませんでした");
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(area, "あ".repeat(100));
      area.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(view.host.textContent).not.toContain("入力されませんでした");
  } finally {
    await view.unmount();
  }
});

// 本体 #2287：コーチ回答カウンタの単位は本文の言語判定で決める。
it("AnswerLengthCounter follows the body language, not the display language", async () => {
  installEnglish(en);
  setActiveLocale("en");
  try {
    // 英語表示でも日本語本文は文字数で出す（「4 words」のまま下限クリアにならない）。
    const jp = await render(
      <AnswerLengthCounter value={"あ".repeat(120)} maxChars={2000} japanese minCount={120} min={200} minRemaining={80} />,
    );
    expect(jp.host.textContent).toContain("80 more characters to reach the minimum (120/200 characters)");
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
      "You are 5 characters over the limit. Please remove at least 5 characters.",
    );
    await over.unmount();
  } finally {
    setActiveLocale("ja");
  }
});
