// 検索エンジンに渡す URL の基準。本番では NEXT_PUBLIC_SITE_URL に公開ドメインを入れる。
export const siteUrl = (process.env.NEXT_PUBLIC_SITE_URL ?? "http://localhost:3000").replace(/\/+$/, "");

export const siteName = "TrackTalk";
export const siteDescription =
  "トラックトーク（TrackTalk）は、陸上競技のフォーム診断サービス。走りの動画を送ると、コーチが動画添削でフォームの良い点・直す点・おすすめのドリルを48時間以内に返します。練習や大会の相談ができる匿名コミュニティもあります。"; // i18n-data

// 本文を検索結果の説明文として使える長さにそろえる。
export function snippet(text: string | undefined, max = 120) {
  const flat = (text ?? "").replace(/\s+/g, " ").trim();
  return flat.length > max ? `${flat.slice(0, max - 1)}…` : flat;
}
