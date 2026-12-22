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

it("取得に失敗したら失敗が伝わり、取り置かずに再試行で取り直す（本体 #1433）", async () => {
  fetch.mockRejectedValueOnce(new Error("取得失敗"))
    .mockResolvedValueOnce({ coach_ids: [coach.id] });
  const featured = await import("./featured-coaches");

  await expect(featured.loadFeaturedCoachIDs()).rejects.toThrow("取得失敗");
  await expect(featured.loadFeaturedCoachIDs()).resolves.toEqual([coach.id]);
  expect(fetch.mock.calls).toEqual([[idsPath], [idsPath]]);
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
    .mockResolvedValueOnce({ ...coach, name: "先読み" })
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

it("一覧の応答に詳細が入っていれば、最初の表示は詳細を取りに行かず、次の表示で取り直す（点検 M2）", async () => {
  fetch.mockResolvedValueOnce({ coach_ids: [coach.id, "gone"], coaches: [coach] }).mockResolvedValue(coach);
  const featured = await import("./featured-coaches");

  const ids = await featured.loadFeaturedCoachIDs();
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls).toEqual([[idsPath]]);

  fetch.mockReset();
  fetch.mockImplementation(async (path: string) => {
    if (path === "/v1/coaches/gone") throw new (await import("./api")).ApiRequestError(404, "not found");
    return coach;
  });
  await expect(featured.loadFeaturedCoachDetails(ids)).resolves.toEqual([coach]);
  expect(fetch.mock.calls.map(([path]) => path)).toEqual([detailPath, "/v1/coaches/gone"]);
});
