/** @vitest-environment jsdom */
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { documentConsentVersions, rememberDocumentConsent } from "@/lib/document-consent";
import { overseasConsentVersion, rememberOverseasConsent } from "@/lib/overseas-consent";
import { takePostOnboardingNext } from "@/lib/post-onboarding-next";
import { ProfileGate } from "./profile-gate";

const { auth, replace, apiFetch, posted } = vi.hoisted(() => ({
  auth: {
    loading: false,
    token: "test-token",
    session: null as null | { user: { id: string; user_metadata: Record<string, unknown> } },
    profile: {
      event: "",
      events: [] as string[],
      birth_year_known: true,
      overseas_consent: true,
      documents_consent: true,
    },
    refreshProfile: vi.fn(),
  },
  replace: vi.fn(),
  apiFetch: vi.fn(),
  posted: { overseas: false, documents_consent: false },
}));

vi.mock("next/navigation", () => ({
  usePathname: () => window.location.pathname,
  useRouter: () => ({ replace }),
}));
vi.mock("./auth-provider", () => ({ useAuth: () => auth }));
vi.mock("@/lib/api", () => ({ apiFetch }));

function emptySession() {
  return { user: { id: "user-1", user_metadata: {} } };
}

function metadataSession(versions: Record<string, string> = { ...documentConsentVersions }) {
  return {
    user: {
      id: "user-1",
      user_metadata: {
        overseas_consent_version: overseasConsentVersion,
        document_consent_versions: versions,
        tt_signup_proof: "proof-value",
      },
    },
  };
}

function completeProfile(consents: { overseas_consent: boolean; documents_consent: boolean }) {
  return {
    event: "100m",
    events: ["100m"],
    birth_year_known: true,
    ...consents,
  };
}

beforeEach(() => {
  auth.loading = false;
  auth.token = "test-token";
  auth.session = emptySession();
  auth.profile = completeProfile({ overseas_consent: true, documents_consent: true });
  posted.overseas = false;
  posted.documents_consent = false;
  // 記録できた同意だけが、次の /v1/me で true になる。
  auth.refreshProfile = vi.fn(() => {
    auth.profile = {
      ...auth.profile,
      overseas_consent: auth.profile.overseas_consent || posted.overseas,
      documents_consent: auth.profile.documents_consent || posted.documents_consent,
    };
  });
  apiFetch.mockReset();
  apiFetch.mockImplementation(async (path: string) => {
    if (path === "/v1/me/consents/overseas") posted.overseas = true;
    if (path === "/v1/me/consents/documents") posted.documents_consent = true;
    return undefined;
  });
  sessionStorage.clear();
  history.replaceState(null, "", "/coaching");
});

afterEach(() => {
  vi.restoreAllMocks();
  replace.mockClear();
  history.replaceState(null, "", "/");
  localStorage.clear();
  sessionStorage.clear();
});

async function renderGate(cycles = 4) {
  const root = createRoot(document.createElement("div"));
  for (let i = 0; i < cycles; i++) {
    await act(async () => root.render(createElement(ProfileGate)));
    await act(async () => {
      await Promise.resolve();
    });
  }
  return root;
}

it.each([
  { consent: true, storageAvailable: true },
  { consent: false, storageAvailable: true },
  { consent: true, storageAvailable: false },
  { consent: false, storageAvailable: false },
])("redirects with consent=$consent and storageAvailable=$storageAvailable", async ({ consent, storageAvailable }) => {
  const next = "/coaching/new?coach=example&pay=ticket";
  history.replaceState(null, "", next);
  auth.profile = { event: "", events: [], birth_year_known: true, overseas_consent: consent, documents_consent: true };
  if (!storageAvailable) {
    const fail = () => { throw new Error("storage unavailable"); };
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(fail);
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(fail);
    vi.spyOn(Storage.prototype, "removeItem").mockImplementation(fail);
  }
  const root = await renderGate(1);
  try {
    expect(replace).toHaveBeenCalledExactlyOnceWith(
      consent ? "/me/profile?onboarding=1" : `/consent?next=${encodeURIComponent(next)}`,
    );
    expect(takePostOnboardingNext()).toBe(storageAvailable ? next : null);
  } finally {
    await act(async () => root.unmount());
  }
});

it("records both consents from account metadata when the confirmation mail was opened in another tab", async () => {
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = metadataSession();
  const root = await renderGate();
  try {
    const paths = apiFetch.mock.calls.map((call) => call[0]);
    expect(paths).toContain("/v1/me/consents/overseas");
    expect(paths).toContain("/v1/me/consents/documents");
    expect(replace).not.toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});

it("retries the record when the first attempt fails right after sign-in, and does not show the gate", async () => {
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = metadataSession();
  let failuresLeft = 2;
  apiFetch.mockImplementation(async (path: string) => {
    if (failuresLeft > 0) {
      failuresLeft--;
      throw new Error("session not active yet");
    }
    if (path === "/v1/me/consents/overseas") posted.overseas = true;
    if (path === "/v1/me/consents/documents") posted.documents_consent = true;
    return undefined;
  });
  const root = await renderGate(8);
  try {
    expect(posted.overseas).toBe(true);
    expect(posted.documents_consent).toBe(true);
    expect(replace).not.toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});

it("records both consents from the same tab's storage when there is no metadata", async () => {
  rememberOverseasConsent();
  rememberDocumentConsent();
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = emptySession();
  const root = await renderGate();
  try {
    const paths = apiFetch.mock.calls.map((call) => call[0]);
    expect(paths).toContain("/v1/me/consents/overseas");
    expect(paths).toContain("/v1/me/consents/documents");
    expect(replace).not.toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});

it("does not record documents for stale metadata versions and sends the user to the gate", async () => {
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = metadataSession({ terms: "terms-2000-01-01", guidelines: "guidelines-2000-01-01", privacy: "privacy-2000-01-01" });
  const root = await renderGate();
  try {
    const paths = apiFetch.mock.calls.map((call) => call[0]);
    expect(paths).not.toContain("/v1/me/consents/documents");
    expect(replace).toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});

it("sends the user to the gate when recording keeps failing", async () => {
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = metadataSession();
  apiFetch.mockImplementation(async () => {
    throw new Error("unavailable");
  });
  const root = await renderGate(10);
  try {
    expect(posted.overseas).toBe(false);
    expect(replace).toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});

it("does not consume attempts or repost when the profile reload stays stale after recording", async () => {
  auth.profile = completeProfile({ overseas_consent: false, documents_consent: false });
  auth.session = metadataSession();
  // 記録はできるが、読み直したプロフィールが古いまま返る。
  auth.refreshProfile = vi.fn();
  const root = await renderGate(8);
  try {
    const paths = apiFetch.mock.calls.map((call) => call[0]);
    expect(paths.filter((path) => path === "/v1/me/consents/overseas")).toHaveLength(1);
    expect(paths.filter((path) => path === "/v1/me/consents/documents")).toHaveLength(1);
    expect(replace).not.toHaveBeenCalledWith(expect.stringContaining("/consent"));
  } finally {
    await act(async () => root.unmount());
  }
});
