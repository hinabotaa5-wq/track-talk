// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { documentConsentMetadata, documentConsentVersions, signupDocumentConsentVersions, currentDocumentConsent, rememberDocumentConsent, takeDocumentConsent } from "./document-consent";
import { ProfileGate } from "@/components/profile-gate";
import ConsentPage from "@/app/consent/page";

const { state, apiFetch, replace, refreshProfile } = vi.hoisted(() => ({
  state: {
    session: { user: { id: "runner", user_metadata: {} as Record<string, unknown> } },
    profile: { overseas_consent: true, documents_consent: false, event: "100m" },
    loading: false, token: "token",
  },
  apiFetch: vi.fn(), replace: vi.fn(), refreshProfile: vi.fn(),
}));
vi.mock("next/navigation", () => ({ usePathname: () => "/coaches", useRouter: () => ({replace}), useSearchParams: () => new URLSearchParams("next=/coaches") }));
vi.mock("@/components/auth-provider", () => ({ useAuth: () => ({...state,refreshProfile}) }));
vi.mock("@/lib/api", () => ({ apiFetch, ApiRequestError: class extends Error {} }));
let root: Root;
let div: HTMLDivElement;
beforeEach(() => {
  sessionStorage.clear();vi.clearAllMocks();
  state.session.user.user_metadata = {};
  state.profile = { overseas_consent: true, documents_consent: false, event: "100m" };
  apiFetch.mockImplementation(async (path: string) => { if(path.endsWith("/documents")) state.profile={...state.profile,documents_consent:true}; });
  refreshProfile.mockResolvedValue(undefined);
  div=document.createElement("div");document.body.append(div);root=createRoot(div);
});
afterEach(async()=>{await act(async()=>root.unmount());div.remove();});

it("metadata and one-use tab markers carry the displayed versions and reject expired or malformed data", () => {
  expect(currentDocumentConsent(signupDocumentConsentVersions(documentConsentMetadata()))).toBe(true);
  expect(signupDocumentConsentVersions({})).toBeNull();
  rememberDocumentConsent(1000);
  expect(takeDocumentConsent(2000)).toEqual(documentConsentVersions);
  expect(takeDocumentConsent(2000)).toBeNull();
  rememberDocumentConsent(0);expect(takeDocumentConsent(3600001)).toBeNull();
  sessionStorage.setItem("tracktalk-document-consent","broken");expect(takeDocumentConsent()).toBeNull();
  expect(currentDocumentConsent({...documentConsentVersions,terms:"terms-old"})).toBe(false);
});

it("B1: existing overseas consent alone still requires the consent screen",async()=>{
  await act(async()=>root.render(<ProfileGate />));
  expect(replace).toHaveBeenCalledWith("/consent?next=%2Fcoaches");
  expect(apiFetch).not.toHaveBeenCalled();
});

it.each(["metadata","tab"])("B2: current %s versions are recorded on first read without a consent redirect",async(source)=>{
  if(source==="metadata")state.session.user.user_metadata=documentConsentMetadata();else rememberDocumentConsent();
  await act(async()=>root.render(<ProfileGate />));
  expect(apiFetch).toHaveBeenCalledWith("/v1/me/consents/documents",expect.objectContaining({method:"POST",body:JSON.stringify({versions:documentConsentVersions,language:"en"})}));
  expect(refreshProfile).toHaveBeenCalled();
  await act(async()=>root.render(<ProfileGate />));
  expect(replace).not.toHaveBeenCalled();
});

it("B2: old metadata is never automatically recorded",async()=>{
  state.session.user.user_metadata={document_consent_versions:{ terms: "terms-2026-12-04", guidelines: "guidelines-2026-11-25", privacy: "privacy-2026-11-27" }};
  await act(async()=>root.render(<ProfileGate />));
  expect(apiFetch).not.toHaveBeenCalled();expect(replace).toHaveBeenCalledWith("/consent?next=%2Fcoaches");
});

it("B3: both current consents allow use without recording or redirecting",async()=>{
  state.profile.documents_consent=true;
  await act(async()=>root.render(<ProfileGate />));
  expect(replace).not.toHaveBeenCalled();expect(apiFetch).not.toHaveBeenCalled();
});

it("B1: reconsent records the updated documents and leaves current overseas consent in place",async()=>{
  await act(async()=>root.render(<ConsentPage />));
  expect(replace).not.toHaveBeenCalled();
  // 規約などと国外提供は別のチェック（#2316 1H-04）。両方入れる。
  const checks=Array.from(div.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
  expect(checks).toHaveLength(2);
  for(const check of checks)await act(async()=>check.click());
  const button=Array.from(div.querySelectorAll("button")).find(b=>b.textContent?.includes("同意して続ける"));
  if(!button)throw new Error("consent button missing");
  await act(async()=>button.click());
  expect(apiFetch).not.toHaveBeenCalledWith("/v1/me/consents/overseas",expect.objectContaining({method:"POST"}));
  expect(apiFetch).toHaveBeenCalledWith("/v1/me/consents/documents",expect.objectContaining({method:"POST"}));
  await act(async()=>root.render(<ConsentPage />));
  expect(replace).toHaveBeenCalledWith("/coaches");
});

it("keeps withdrawal available without posting consent", async () => {
  await act(async () => root.render(<ConsentPage />));
  const button = [...div.querySelectorAll("button")].find((item) => item.textContent === "同意して続ける");
  expect(button?.disabled).toBe(true);
  expect(div.querySelector('a[href="/me/delete"]')?.textContent).toBe("退会の手続き");
  expect(div.querySelector('a[href="/me/privacy"]')?.textContent).toBe("プライバシーの請求");
  expect(div.textContent).toContain("同意しない場合、本サービスを利用できません");
  expect(apiFetch.mock.calls.filter(([path, options]) => path.startsWith("/v1/me/consents/") && options?.method === "POST")).toEqual([]);
});
