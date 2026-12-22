import { describe, expect, it, vi } from "vitest";
import { revokeOtherSessions } from "./revoke-other-sessions";

vi.spyOn(console, "warn").mockImplementation(() => {});

type Client = Parameters<typeof revokeOtherSessions>[0];

function fakeClient(signOut: (options: { scope: string }) => Promise<{ error: unknown }>): Client {
  return { auth: { signOut } } as unknown as Client;
}

describe("revokeOtherSessions（防御監査 AUT-FULL-09）", () => {
  it("scope: others で signOut を1回呼ぶ", async () => {
    const signOut = vi.fn(async (options: { scope: string }) => { void options; return { error: null }; });
    await expect(revokeOtherSessions(fakeClient(signOut))).resolves.toBe(true);
    expect(signOut).toHaveBeenCalledTimes(1);
    expect(signOut).toHaveBeenCalledWith({ scope: "others" });
  });

  it("signOut がエラーを返したら false を返す（M-3）", async () => {
    const signOut = vi.fn(async (options: { scope: string }) => { void options; return { error: new Error("boom") }; });
    await expect(revokeOtherSessions(fakeClient(signOut))).resolves.toBe(false);
  });

  it("signOut が例外を投げても false を返す（M-3）", async () => {
    const signOut = vi.fn(async (options: { scope: string }) => {
      void options;
      throw new Error("boom");
    });
    await expect(revokeOtherSessions(fakeClient(signOut))).resolves.toBe(false);
  });
});
