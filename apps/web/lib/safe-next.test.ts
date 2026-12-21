import { describe, expect, it } from "vitest";
import { gateLoginPath, loginPathFrom, nextCookiePath, safeNextPath } from "./safe-next";

describe("safeNextPath", () => {
  it("keeps same-site paths", () => {
    expect(safeNextPath("/me")).toBe("/me");
    expect(safeNextPath("/competitions?prefecture=13&month=4")).toBe("/competitions?prefecture=13&month=4");
  });

  it("rejects external or malformed targets", () => {
    expect(safeNextPath("https://evil.example")).toBe("/");
    expect(safeNextPath("//evil.example")).toBe("/");
    expect(safeNextPath("/\\evil.example")).toBe("/");
    expect(safeNextPath("javascript:alert(1)")).toBe("/");
    expect(safeNextPath("")).toBe("/");
    expect(safeNextPath(null)).toBe("/");
  });

  it("rejects control characters that the URL parser strips", () => {
    expect(safeNextPath("/\t/evil.example")).toBe("/");
    expect(safeNextPath("/\n/evil.example")).toBe("/");
    expect(safeNextPath("/\r/evil.example")).toBe("/");
    expect(nextCookiePath("%2F%09%2Fevil.example")).toBe("/");
  });

  it("does not loop back to the login page", () => {
    expect(safeNextPath("/login")).toBe("/");
    expect(safeNextPath("/login?next=/me")).toBe("/");
    expect(safeNextPath("/./login")).toBe("/");
  });

  it("returns only a same-origin path after URL parsing", () => {
    expect(safeNextPath("/me#records")).toBe("/me#records");
    expect(safeNextPath("/%2F%2Fevil.example")).toBe("/%2F%2Fevil.example");
    expect(safeNextPath("/../me")).toBe("/me");
  });

  it("reads a same-site return path from a cookie", () => {
    expect(nextCookiePath("%2Fme%2Fdelete")).toBe("/me/delete");
    expect(nextCookiePath("/me/delete")).toBe("/me/delete");
    expect(nextCookiePath("https%3A%2F%2Fevil.example")).toBe("/");
    expect(nextCookiePath(null)).toBe("/");
  });
});

describe("loginPathFrom", () => {
  it("returns to the current page after login", () => {
    const path = loginPathFrom({ pathname: "/posts/abc", search: "?tab=comments" });
    expect(path).toBe("/login?next=%2Fposts%2Fabc%3Ftab%3Dcomments");
    expect(safeNextPath(new URLSearchParams(path.split("?")[1]).get("next"))).toBe("/posts/abc?tab=comments");
  });
});

describe("gateLoginPath", () => {
  it("keeps the page the gate was guarding", () => {
    expect(gateLoginPath({ pathname: "/coaching/new", search: "?coach=1" })).toBe(
      "/login?next=%2Fcoaching%2Fnew%3Fcoach%3D1",
    );
    expect(gateLoginPath({ pathname: "/me/profile", search: "?onboarding=1" })).toBe(
      "/login?next=%2Fme%2Fprofile%3Fonboarding%3D1",
    );
  });

  it("keeps the destination behind the consent gate", () => {
    expect(gateLoginPath({ pathname: "/consent", search: "?next=%2Fcoaching%2Fnew" })).toBe(
      "/login?next=%2Fcoaching%2Fnew",
    );
    expect(gateLoginPath({ pathname: "/consent", search: "?next=https%3A%2F%2Fevil.example" })).toBe("/login");
    expect(gateLoginPath({ pathname: "/consent", search: "" })).toBe("/login");
  });

  it("does not return to the password reset screen after login", () => {
    expect(gateLoginPath({ pathname: "/reset-password/update", search: "?code=abc" })).toBe("/login");
  });
});
