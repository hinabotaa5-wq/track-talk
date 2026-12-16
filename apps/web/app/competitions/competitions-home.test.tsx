// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import { installEnglish, setActiveLocale } from "@/lib/i18n";
import { en } from "@/lib/i18n-en";
import { clearDomesticMajors } from "@/lib/domestic-majors";
import type { DomesticMajor } from "@/lib/types";
import { CompetitionsHome } from "./competitions-home";

const fetchMajors = vi.hoisted(() => vi.fn());
vi.mock("@/lib/api", () => ({ apiFetch: fetchMajors }));
vi.mock("next/navigation", () => ({ useSearchParams: () => new URLSearchParams() }));
vi.mock("@/lib/meet-resources", () => ({ fetchMeetResources: async () => [] }));
vi.mock("@/lib/meet-threads", () => ({ fetchTodayMeetThreads: async () => [], meetThreadForMajor: () => undefined }));
vi.mock("motion/react", () => ({ MotionConfig: ({ children }: {children: React.ReactNode}) => children, motion: { div: "div", span: "span" } }));

const jp: DomesticMajor = {
  country: "jp", slug: "tokyo-marathon", year: 2027, category: "distance", name: "東京マラソン",
  venue: "東京", starts_on: "2027-03-07", ends_on: "2027-03-07", site_url: "", schedule_label: "3月7日",
};

beforeAll(() => installEnglish(en));
afterEach(() => {
  setActiveLocale("ja");
  clearDomesticMajors();
  vi.unstubAllGlobals();
});

it.each(["en", "ja"] as const)("selects the %s schedule before the request resolves", async (locale) => {
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  setActiveLocale(locale);
  const node = document.createElement("div");
  const root = createRoot(node);
  const pending = Promise.withResolvers<{majors: DomesticMajor[]}>();
  fetchMajors.mockReturnValueOnce(pending.promise);
  const initial = Promise.resolve([jp]);
  try {
    await act(async () => root.render(<CompetitionsHome initialMajors={initial} />));
    const us = locale === "en";
    expect(fetchMajors).toHaveBeenLastCalledWith(`/v1/domestic-majors?country=${us ? "us" : "jp"}`);
    expect(node.textContent).toContain(us ? "Major US meets" : "国内主要大会");
    if (us) expect(node.textContent).not.toMatch(/東京|Tokyo Marathon/);
    else expect(node.textContent).toContain("東京マラソン");
    await act(async () => pending.resolve({ majors: us ? [{ ...jp, country: "us", slug: "us-boston-marathon", name: "Boston Marathon", venue: "Boston, MA" }] : [jp] }));
    expect(node.textContent).toContain(us ? "Boston, MA" : "東京マラソン");
    if (us) {
      expect(node.textContent).toContain("Boston Marathon");
      expect(node.textContent).toContain("USA Track & Field Outdoor Championships");
      expect(node.textContent).not.toMatch(/東京|Tokyo Marathon/);
    }
  } finally {
    await act(async () => root.unmount());
  }
});
