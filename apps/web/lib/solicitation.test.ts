import { expect, it } from "vitest";
import { looksLikeContact, looksLikePrivateSolicitation, looksLikeSolicitation } from "./solicitation";

// API の contact_test.go の warned / allowed と同じ例。
it("勧誘に使われやすい言葉を見つける（字形の違い・見えない文字もそろえる）", () => {
  for (const s of ["LINE で送ってください", "ｌｉｎｅ交換しましょう", "DMください", "インスタで動画を見せて", "ins​tagram で", "ライン交換しよ", "らいんで話そう", "Facebook で探して", "直接連絡してください", "個人レッスンもやっています", "外でやりとりしませんか", "連絡先を教えて"]) {
    expect(looksLikeSolicitation(s), s).toBe(true);
  }
});

it("陸上の用語や記録では警告しない", () => {
  for (const s of ["スタートラインに手をつく位置を、指1本ぶん前にしましょう", "ラインを意識して、真っすぐ走りましょう", "フィニッシュラインまで走り切る", "400m×10 (68 68 67 67 66)", "1500m 4:05 (61-66-67-71)"]) {
    expect(looksLikeSolicitation(s), s).toBe(false);
  }
});

// 本体 #1153：コーチの添削回答では、自分のレッスンや公開している SNS・ホームページへの案内は警告しない。
// API の contact_test.go の TestLooksLikePrivateSolicitation と同じ例。
const coachReferralAllowed = [
  "個人レッスンもやっています",
  "Instagramで練習動画を公開しています",
  "続きは私のレッスンでも見ます。プロフィールのリンクを見てください",
  "個別指導も受け付けています",
  "個別レッスンでも見られます",
  "インスタに練習メニューを載せています",
  "TikTok でドリルの動画を出しています",
  "Facebook とスレッズでも発信しています",
  "スタートラインに手をつく位置を、指1本ぶん前にしましょう",
];
const coachPrivateWarned = [
  "LINE交換しましょう",
  "DMください",
  "直接連絡してください",
  "連絡先を教えて",
  "外でやりとりしませんか",
  "ラインで話そう",
  "ｌｉｎｅ で送ってください",
  "インスタのDMで質問してください",
  "インスタで連絡ください",
  "Instagram からメッセージをください",
  "メアドを教えてください",
  "電話番号を送ります",
  "直接指導しますよ",
  "個別に連絡します",
  "ほかで会いましょう",
];

it("コーチ回答：公開先への案内は警告しない（既存の全面警告では引っかかる）", () => {
  for (const s of coachReferralAllowed) {
    expect(looksLikePrivateSolicitation(s), s).toBe(false);
    expect(looksLikeContact(s), s).toBe(false);
  }
  for (const s of ["個人レッスンもやっています", "Instagramで練習動画を公開しています", "個別指導も受け付けています"]) {
    expect(looksLikeSolicitation(s), s).toBe(true);
  }
});

it("コーチ回答：私的な誘導は引き続き警告する（連絡先そのものではないので送信は止めない）", () => {
  for (const s of coachPrivateWarned) {
    expect(looksLikePrivateSolicitation(s), s).toBe(true);
    expect(looksLikeContact(s), s).toBe(false);
  }
});

it("コーチ回答：連絡先そのものは従来どおり looksLikeContact で送信不可", () => {
  for (const s of ["https://instagram.com/coach", "coach.jp", "coach@example.com", "090-1234-5678", "@coach_tt", "ID: coach123", "インスタ: coach_tt"]) {
    expect(looksLikeContact(s), s).toBe(true);
  }
});
