import { expect, it, vi } from "vitest";
vi.mock("./page-view", () => ({ ReferralGuideView: () => null }));
import { metadata } from "./page";
import { en as enDictionary } from "@/lib/i18n-en";

const description =
  "購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。クーポンに最低利用額・割引上限はありません。有効期限は、有効化されてから6か月です。";
const oldDescription =
  "購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。クーポンはスタンダードの申込みで使えます。有効期限は、プレゼントされてから6か月です。";

// #1062：ページ説明のクーポン文言からプラン名を外す（クーポンはスタンダード・プレミアム両方可）。
it("T1：metadata の description はプラン名なしで、title と他の文は従来どおり", () => {
  expect(metadata.title).toBe("友達もあなたも20%OFF");
  expect(metadata.description).toBe(description);
  expect(metadata.description).not.toContain("スタンダードの申込みで使えます");
});

it("T2：英訳辞書は新キーだけを持ち、旧キーは残っていない", () => {
  expect(enDictionary[description]).toBe(
    "When you make a purchase, you get a referral code. When a friend uses it on their first purchase, they get 20% OFF and you get one 20% OFF coupon for each friend. There is no minimum purchase or discount cap. The coupon is valid for 6 months after activation.",
  );
  expect(enDictionary[oldDescription]).toBeUndefined();
  expect(enDictionary["購入すると、紹介コードが発行されます。友達が初回購入でそのコードを使うと友達は20%OFF、あなたには友達1人ごとに20%OFFクーポン1枚がプレゼントされます。クーポンは申込みで使えます。有効期限は、プレゼントされてから6か月です。"]).toBeUndefined();
});
