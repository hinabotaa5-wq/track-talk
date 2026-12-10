import { describe, expect, it } from "vitest";
import screens from "./startup-screens.json";
import { startupImages } from "./startup-images";

describe("startupImages", () => {
  it("provides light and dark startup images for every screen size and orientation", () => {
    expect(startupImages).toHaveLength(screens.length * 4);

    for (const [width, height, ratio] of screens) {
      for (const orientation of ["portrait", "landscape"] as const) {
        const matchingImages = startupImages.filter(({ media }) =>
          media.includes(`(device-width: ${width}px)`) &&
          media.includes(`(device-height: ${height}px)`) &&
          media.includes(`(-webkit-device-pixel-ratio: ${ratio})`) &&
          media.includes(`(orientation: ${orientation})`),
        );
        const pixelWidth = (orientation === "landscape" ? height : width) * ratio;
        const pixelHeight = (orientation === "landscape" ? width : height) * ratio;

        expect(matchingImages).toHaveLength(2);
        expect(matchingImages).toEqual([
          {
            url: `/startup/${pixelWidth}x${pixelHeight}.png`,
            media: expect.stringContaining("(prefers-color-scheme: light)"),
          },
          {
            url: `/startup/${pixelWidth}x${pixelHeight}-dark.png`,
            media: expect.stringContaining("(prefers-color-scheme: dark)"),
          },
        ]);
      }
    }
  });
});
