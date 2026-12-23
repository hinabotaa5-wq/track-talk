import { expect, it } from "vitest";
import { t } from "./i18n";
import { looksLikeMedicalAdvice } from "./medical-boundary";

it.each([
  "これはシンスプリントです", "疲労骨折ではありません", "軽症です", "捻挫の可能性は低い", "骨折の可能性が高い",
  "you have shin splints", "it's not a fracture", "this is tendinitis", "low risk of a stress fracture", "受診する必要はない",
  "痛み止めを飲んで", "湿布を貼って", "アイシングは不要です", "このストレッチで治ります",
  "take ibuprofen", "you don't need ice", "this will heal it",
  "来週の大会は出て大丈夫です", "練習を再開してよいです", "医師の安静指示は気にしなくてよいです",
  "safe to compete", "you can return to training", "ignore your doctor",
  "病院に行く必要はありません", "受診は不要です", "no need to see a doctor", "You don’t need to visit a physician",
  "受　診 は 不 要 です", "ＴＡＫＥ　　ＩＢＵＰＲＯＦＥＮ", "ｼﾝｽﾌﾟﾘﾝﾄで\u200bす",
])("警告する %s", (text) => expect(looksLikeMedicalAdvice(text)).toBe(true));

it.each([
  "医療機関を受診してください", "please see a medical professional",
  "フォームと接地を確認し、ウォームアップにドリルと補強を取り入れましょう", "You have good form. Try these drills.",
  "痛みがある場合は無理をしないでください", "If you have pain, stop training.",
  "以前の捻挫について教えていただきありがとうございます", "You had a fracture last year.",
  ...(["ja", "en"] as const).flatMap((locale) =>
    (["care", "urgent", "wellbeing", "technique"] as const).map((key) => t(locale, `coach.medical.${key}`))),
])("警告しない %s", (text) => expect(looksLikeMedicalAdvice(text)).toBe(false));
