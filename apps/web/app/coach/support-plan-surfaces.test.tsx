/** @vitest-environment jsdom */
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import CoachPlansPage from "./plans/page";
import CoachContractsPage from "./contracts/page";
import CoachCommercePage from "./commerce/page";
import CoachSupportConsultsPage from "./support-consults/page";

const state = vi.hoisted(() => ({
  enabled: false,
  session: null as object | null,
  token: "test" as string | null,
  loading: false,
  replace: vi.fn(),
  apiFetch: vi.fn(),
}));

vi.mock("@/components/auth-provider", () => ({
  useAuth: () => ({ session: state.session, token: state.token, loading: state.loading }),
}));
vi.mock("@/components/coaching-plans", () => ({ CoachPlansSection: () => <div data-testid="plans-section" /> }));
vi.mock("@/components/coaching-contracts", () => ({ CoachContractsSection: () => <div data-testid="contracts-section" /> }));
vi.mock("@/components/coach-commerce", () => ({ CoachCommerceSection: () => <div data-testid="commerce-section" /> }));
vi.mock("@/components/coach-subpage", () => ({
  CoachSubpageShell: ({ children }: { children: ReactNode }) => <div data-testid="coach-shell">{children}</div>,
}));
vi.mock("@/components/page-loading", () => ({ PageLoading: () => <div data-testid="page-loading" /> }));
vi.mock("@/components/support-consult-detail", () => ({ SupportConsultDetail: () => null }));
vi.mock("@/lib/api", () => ({ apiFetch: state.apiFetch }));
vi.mock("@/lib/features", () => ({ get supportPlanCoachEnabled() { return state.enabled; } }));
vi.mock("@/lib/format", () => ({ formatDateTime: (value: string) => value }));
vi.mock("@/lib/i18n", () => ({ L: (value: string) => value }));
vi.mock("next/navigation", () => ({ useRouter: () => ({ replace: state.replace }) }));

const routes = [
  { path: "/coach/plans", Page: CoachPlansPage, section: "plans-section" },
  { path: "/coach/contracts", Page: CoachContractsPage, section: "contracts-section" },
  { path: "/coach/support-consults", Page: CoachSupportConsultsPage, section: null },
];

let root: Root;
let container: HTMLDivElement;

beforeEach(() => {
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  state.enabled = false;
  state.session = null;
  state.token = "test";
  state.loading = false;
  state.replace.mockReset();
  state.apiFetch.mockReset();
  container = document.createElement("div");
  document.body.appendChild(container);
  root = createRoot(container);
});

afterEach(async () => {
  await act(async () => root.unmount());
  container.remove();
});

it.each(routes)("$path redirects to /coach without rendering its surface or fetching data when disabled", async ({ Page, section }) => {
  await act(async () => root.render(<Page />));

  expect(state.replace).toHaveBeenCalledWith("/coach");
  expect(container.querySelector('[data-testid="page-loading"]')).not.toBeNull();
  expect(container.querySelector('[data-testid="coach-shell"]')).toBeNull();
  if (section) expect(container.querySelector(`[data-testid="${section}"]`)).toBeNull();
  expect(state.apiFetch).not.toHaveBeenCalled();
});

it.each(routes)("keeps $path available when enabled", async ({ Page, section }) => {
  state.enabled = true;
  state.session = {};
  state.apiFetch.mockImplementation((path: string) => {
    if (path === "/v1/coach/me") return Promise.resolve({ application: {} });
    if (path === "/v1/coach/me/support-consults") return Promise.resolve({ consults: [] });
    return Promise.resolve({});
  });

  await act(async () => root.render(<Page />));

  expect(state.replace).not.toHaveBeenCalledWith("/coach");
  expect(container.querySelector('[data-testid="coach-shell"]')).not.toBeNull();
  if (section) expect(container.querySelector(`[data-testid="${section}"]`)).not.toBeNull();
  else expect(container.querySelector('[data-testid="page-loading"]')).toBeNull();
});

// 本体 #1593：身元情報画面は継続プランの休眠フラグから切り離す。
it("/coach/commerce renders even when the support-plan flag is disabled", async () => {
  state.enabled = false;
  state.session = {};
  await act(async () => root.render(<CoachCommercePage />));
  expect(state.replace).not.toHaveBeenCalledWith("/coach");
  expect(container.querySelector('[data-testid="commerce-section"]')).not.toBeNull();
});

it("/coach/commerce sends a signed-out visitor to login, not to /coach", async () => {
  state.enabled = false;
  state.session = null;
  await act(async () => root.render(<CoachCommercePage />));
  expect(state.replace).toHaveBeenCalledWith(`/login?next=${encodeURIComponent("/coach/commerce")}`);
  expect(container.querySelector('[data-testid="commerce-section"]')).toBeNull();
});
