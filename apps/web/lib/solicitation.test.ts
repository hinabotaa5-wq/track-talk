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
  // 本体 #1291：英語の通常文の "line"（陸上の基本語彙）は警告しない。
  "Wall push drill: hands on a wall, drive one knee up and hold 2 seconds. Fixes sitting back. 3 sets of 5 each leg, focus on a straight line from head to heel.",
  "Keep a straight line from head to heel.",
  "Start behind the line.",
  "Cross the finish line tall.",
  "Line up behind the blocks.",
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
  "インスタのメッセージ機能で相談してね",
  // 本体 #1291：アプリの LINE を指す文脈の英語は引き続き警告する。
  "Message me on LINE.",
  "Add me on LINE and let's talk there.",
  "Message me on line after this.",
];

// 本体 #1160：言い換え（助詞の違い・間に短い語を挟む形・SNS での相談）でも私的な誘導として警告する。
// API の contact_test.go の TestLooksLikePrivateSolicitation と同じ例（W16〜W21）。
const coachPrivateRephrased = [
  "インスタまで連絡ください",
  "Instagramにてご連絡ください",
  "インスタでお話ししましょう",
  "インスタで気軽にメッセージください",
  "ツイッターでつながりましょう",
  "インスタ見てフォローして、そこで相談受けます",
];

// 本体 #1160：見えない文字（Cf・Me・異体字セレクタ）を挟んでも Go と同じく警告する。
// API の contact_test.go の TestLooksLikePrivateSolicitation と同じ例（N1〜N9）。
const invisibleWarned = [
  "L\u{AD}INE交換しましょう",
  "D\u{AD}Mください",
  "連\u{AD}絡先を教えて",
  "直\u{2061}接連絡して",
  "L\u{202E}INE交換",
  "インスタ\u{AD}で連絡ください",
  "D\u{200B}Mください",
  "LINE\u{FE0F}交換しましょう",
  "D\u{20E3}Mください",
];

// 本体 #1160：公開アカウントへのフォローのお願いや、別の文での公開コメント欄の案内は警告しない（A10・A11）。
const coachReferralAllowedMore = [
  "インスタでフォローをお願いします",
  "Instagramで練習動画を公開しています。質問はコメント欄で受け付けています",
];

it("コーチ回答：公開先への案内は警告しない（既存の全面警告では引っかかる）", () => {
  for (const s of [...coachReferralAllowed, ...coachReferralAllowedMore]) {
    expect(looksLikePrivateSolicitation(s), s).toBe(false);
    expect(looksLikeContact(s), s).toBe(false);
  }
  for (const s of ["個人レッスンもやっています", "Instagramで練習動画を公開しています", "個別指導も受け付けています"]) {
    expect(looksLikeSolicitation(s), s).toBe(true);
  }
});

it("コーチ回答：私的な誘導は引き続き警告する（連絡先そのものではないので送信は止めない）", () => {
  for (const s of [...coachPrivateWarned, ...coachPrivateRephrased]) {
    expect(looksLikePrivateSolicitation(s), s).toBe(true);
    expect(looksLikeContact(s), s).toBe(false);
  }
});

it("見えない文字を挟んでも、コーチ回答・全面警告の両方で警告する（Go の normalizeForContact と同じ正規化）", () => {
  for (const s of invisibleWarned) {
    expect(looksLikePrivateSolicitation(s), s).toBe(true);
    expect(looksLikeSolicitation(s), s).toBe(true);
    expect(looksLikeContact(s), s).toBe(false);
  }
});

it("コーチ回答：連絡先そのものは従来どおり looksLikeContact で送信不可", () => {
  for (const s of ["https://instagram.com/coach", "coach.jp", "coach@example.com", "090-1234-5678", "@coach_tt", "ID: coach123", "インスタ: coach_tt"]) {
    expect(looksLikeContact(s), s).toBe(true);
  }
});
