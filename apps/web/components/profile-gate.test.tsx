/** @vitest-environment jsdom */
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { takePostOnboardingNext } from "@/lib/post-onboarding-next";
import { ProfileGate } from "./profile-gate";

const { auth, replace } = vi.hoisted(() => ({
  auth: { loading: false, profile: { nickname: null, birth_year_known: false, overseas_consent: true, documents_consent: true } },
  replace: vi.fn(),
}));

vi.mock("next/navigation", () => ({
  usePathname: () => window.location.pathname,
  useRouter: () => ({ replace }),
}));
vi.mock("./auth-provider", () => ({ useAuth: () => auth }));

afterEach(() => {
  vi.restoreAllMocks();
  replace.mockClear();
  history.replaceState(null, "", "/");
  localStorage.clear();
});

it.each([
  { consent: true, storageAvailable: true },
  { consent: false, storageAvailable: true },
  { consent: true, storageAvailable: false },
  { consent: false, storageAvailable: false },
])("redirects with consent=$consent and storageAvailable=$storageAvailable", async ({ consent, storageAvailable }) => {
  const next = "/coaching/new?coach=example&pay=ticket";
  history.replaceState(null, "", next);
  auth.profile.overseas_consent = consent;
  if (!storageAvailable) {
    const fail = () => { throw new Error("storage unavailable"); };
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(fail);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(fail);
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(fail);
  }
  const root = createRoot(document.createElement("div"));
  try {
    await act(async () => root.render(createElement(ProfileGate)));
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      consent ? "/me/profile?onboarding=1" : `/consent?next=${encodeURIComponent(next)}`,
    );
    expect(takePostOnboardingNext()).toBe(storageAvailable ? next : null);
  } finally {
    await act(async () => root.unmount());
  }
});
