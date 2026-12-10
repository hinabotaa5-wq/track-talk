import screens from "./startup-screens.json";

// 画像は scripts/generate-startup-assets.cjs でロゴの定義から生成する。
export const startupImages = screens.flatMap(([width, height, ratio]) =>
  (["portrait", "landscape"] as const).flatMap((orientation) => {
    const landscape = orientation === "landscape";
    const pixelWidth = (landscape ? height : width) * ratio;
    const pixelHeight = (landscape ? width : height) * ratio;
    const deviceMedia = `(device-width: ${width}px) and (device-height: ${height}px) and (-webkit-device-pixel-ratio: ${ratio}) and (orientation: ${orientation})`;
    return [
      {
        url: `/startup/${pixelWidth}x${pixelHeight}.png`,
        media: `${deviceMedia} and (prefers-color-scheme: light)`,
      },
      {
        url: `/startup/${pixelWidth}x${pixelHeight}-dark.png`,
        media: `${deviceMedia} and (prefers-color-scheme: dark)`,
      },
    ];
  }),
);
