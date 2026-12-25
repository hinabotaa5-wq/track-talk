import { describe, expect, it } from "vitest";
import { healthDetectionText, healthFieldLabel } from "./health-check";

describe("health-check (#1891)", () => {
  it("shows the field and detected terms", () => {
    expect(healthDetectionText({ field: "question", terms: ["痛み"] }))
      .toBe("医療情報は書かないでください。修正してください。（相談内容：「痛み」）");
  });
  it("labels current video fields", () => {
    expect(healthFieldLabel("videos.0.note")).toBe("動画1のこの動画について見てほしいこと");
    expect(healthFieldLabel("videos.1.wind_speed")).toBe("動画2の風速");
  });
  it("labels premium group and video fields", () => {
    expect(healthFieldLabel("groups.0.focus_note")).toBe("グループ1のグループの説明");
    expect(healthFieldLabel("groups.1.videos.2.subject_description"))
      .toBe("グループ2・動画3の動画の中でどの選手か");
  });
});
