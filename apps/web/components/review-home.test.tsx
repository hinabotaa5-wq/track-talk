/** @vitest-environment jsdom */
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { apiFetch } from "@/lib/api";
import { ReviewHome } from "./review-home";

vi.mock("@/lib/api", () => ({ apiFetch: vi.fn() }));
vi.mock("@/components/auth-provider", () => ({
  // 古い API がプロフィールに種目を返す構成でも、フィルタ未選択では使わない。
  useAuth: () => ({ profile: { event: "200m" }, session: null }),
}));

it("種目別ランキングは種目フィルタが指定されたときだけ出る", async () => {
  const fetch = vi.mocked(apiFetch);
  fetch.mockImplementation(async (path) => {
    if (path.startsWith("/v1/products/ranking?")) {
      const event = new URLSearchParams(path.split("?")[1]).get("event");
      return {
        event,
        event_label: event,
        min_reviews: 3,
        products: [{ id: "p1", brand: "Track", name: "Sprint", avg_rating: 4, review_count: 3 }],
      };
    }
    return { products: [], meta: { page: 1, per_page: 20, total: 0 } };
  });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);

  try {
    await act(async () => root.render(<ReviewHome kind="shoe" q="" page={1} filters={{}} />));
    expect(fetch.mock.calls.some(([path]) => path.startsWith("/v1/products/ranking?"))).toBe(false);
    expect(container.querySelector("h2")?.textContent).not.toContain("ランキング");

    await act(async () => root.render(<ReviewHome kind="shoe" q="" page={1} filters={{ event: "100m" }} />));
    expect(fetch).toHaveBeenCalledWith("/v1/products/ranking?kind=shoe&event=100m");
    expect(container.textContent).toMatch(/100mの人の.*ランキング/);

    await act(async () => root.render(<ReviewHome kind="shoe" q="" page={1} filters={{}} />));
    expect(container.textContent).not.toContain("ランキング");
  } finally {
    await act(async () => root.unmount());
    container.remove();
  }
});
