import { beforeEach, expect, it, vi } from "vitest";
import { apiFetch } from "./api";

vi.mock("./api", async (original) => ({
  ...await original<typeof import("./api")>(),
  apiFetch: vi.fn(),
}));

const fetch = vi.mocked(apiFetch);
const idsPath = "/v1/coaching/featured-coaches";
const detailPath = "/v1/coaches/featured";
const coach = { id: "featured" };

beforeEach(() => {
  vi.resetModules();
  fetch.mockReset();
});

it("先読み中の詳細を最初の表示で再利用し、次の表示で取り直す", async () => {
  fetch.mockResolvedValueOnce({ coach_ids: [coach.id] }).mockResolvedValue(coach);
  const featured = await import("./featured-coaches");

  featured.preloadFeaturedCoachDetails();
  const ids = await featured.loadFeaturedCoachIDs();
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath], [detailPath]]);

  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath], [detailPath], [detailPath]]);
});

it("特集 ID の先読みが失敗しても、表示時に取り直す", async () => {
  fetch.mockRejectedValueOnce(new Error("先読み失敗"))
    .mockResolvedValueOnce({ coach_ids: [coach.id] })
    .mockResolvedValueOnce(coach);
  const featured = await import("./featured-coaches");

  featured.preloadFeaturedCoachDetails();
  const ids = await featured.loadFeaturedCoachIDs();
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath], [idsPath], [detailPath]]);
});

it("コーチ詳細の先読みが失敗しても、表示時に取り直す", async () => {
  fetch.mockResolvedValueOnce({ coach_ids: [coach.id] })
    .mockRejectedValueOnce(new Error("先読み失敗"))
    .mockResolvedValueOnce(coach);
  const featured = await import("./featured-coaches");

  featured.preloadFeaturedCoachDetails();
  const ids = await featured.loadFeaturedCoachIDs();
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath], [detailPath], [detailPath]]);
});

it("ログアウト失敗で破棄した先読み結果を再利用しない", async () => {
  fetch.mockResolvedValueOnce({ coach_ids: [coach.id] })
    .mockResolvedValueOnce({ ...coach, nickname: "先読み" })
    .mockResolvedValueOnce({ coach_ids: [coach.id] })
    .mockResolvedValueOnce(coach);
  const featured = await import("./featured-coaches");

  const discard = featured.preloadFeaturedCoachDetails();
  await vi.waitFor(() => expect(fetch).toHaveBeenCalledTimes(2));
  discard();

  const ids = await featured.loadFeaturedCoachIDs();
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath], [detailPath], [idsPath], [detailPath]]);
});
