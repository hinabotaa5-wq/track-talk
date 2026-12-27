import { expect, it } from "vitest";
import { meetExternalURL } from "./meet-resources";

it("大会公式リンクはホストがあり認証情報のない HTTP・HTTPS のみ許可する", () => {
  for (const url of ["http://meet.jp/", "https://meet.jp/"]) {
    expect(meetExternalURL(url)).toBe(url);
  }
  for (const url of ["javascript:alert(1)", "data:text/html,test", "https://user@meet.jp/", "https://", "https:///path", "http://:80"]) {
    expect(meetExternalURL(url)).toBe("");
  }
});
