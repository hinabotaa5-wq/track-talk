import { describe, expect, it } from "vitest";
import { renderToString } from "react-dom/server";
import { ContactView } from "./page-view";

describe("contact page vulnerability reporting", () => {
  it("shows the vulnerability reporting section with no-reward notice", () => {
    const html = renderToString(<ContactView />);
    expect(html).toContain("脆弱性の報告");
    expect(html).toContain("脆弱性報告");
    expect(html).toContain("報奨金はお支払いしていません");
    expect(html).not.toContain("訴追");
    expect(html).not.toContain("免責");
  });
});
