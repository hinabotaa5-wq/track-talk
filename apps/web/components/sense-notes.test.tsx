// @vitest-environment jsdom
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { SenseNoteItem } from "./sense-notes";

const api = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch: api, apiErrorText: (_: unknown, fallback: string) => fallback }));
vi.mock("./confirm-dialog", () => ({ useConfirm: () => async () => true, deleteConfirmOptions: vi.fn() }));

it("削除失敗はメモ内に表示し、再試行の成功でメモごと消す", async () => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("alert", vi.fn());
  const div = document.createElement("div");
  const root = createRoot(div);
  const note = { id: "1", body: "走りの感覚", event: null, event_label: null, day: "", created_at: "", updated_at: "" };
  function List() {
    const [notes, setNotes] = useState([note]);
    return notes.map((item) => <SenseNoteItem key={item.id} note={item} token="test"
      onDeleted={(id) => setNotes(notes.filter((n) => n.id !== id))} />);
  }
  try {
    api.mockRejectedValueOnce(new Error()).mockResolvedValueOnce({ stats: {} });
    await act(async () => root.render(<List />));
    const button = div.querySelector("button")!;
    await act(async () => button.click());
    expect(div.querySelector('[role="alert"]')?.textContent).toBe("削除できませんでした");
    expect(alert).not.toHaveBeenCalled();
    expect(div.textContent).toContain(note.body);
    await act(async () => button.click());
    expect(div.textContent).toBe("");
  } finally {
    await act(async () => root.unmount());
    vi.unstubAllGlobals();
  }
});
