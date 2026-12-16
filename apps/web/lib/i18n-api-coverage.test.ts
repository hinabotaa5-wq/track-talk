// API のエラー文の英語漏れの留め金（本体 #1435）。
// 画面の文言は i18n-coverage.test.ts が見るが、API が返すエラー文は Go のソースにしかないため、
// 英語の辞書（lib/i18n-en.ts）に無い文は英語の画面で一般的な英語の文に化けてしまう（lib/api.ts の localizedApiMessage）。
// ここでは API のソースからエラー文を抜き出し、辞書にあることを確かめる。
// 抜き出しの対象は、エラーとして返すことが形で分かる箇所だけに限る：
//   - Error(w, ..., "文") / Error(w, ..., fmt.Sprintf("書式", ...))
//   - FieldError(w, map[string]string{...}) の値
//   - fields[...] = "文" / fields[...] = fmt.Sprintf("書式", ...)
//   - requireCurrentCoach(w, r, ..., "文")
//   - writeAssetReadyError / uploadIssuedToMe に渡す名詞と、video_upload.go の後ろに付く文の組み合わせ
//   - ticketRuleError{"code", "文"} / ticketRuleError{"code", fmt.Sprintf("書式", ...)}（英語化 R-09）
//   - validate.go の検証ヘルパーの戻り値リテラル（同上）
//   - coach_price.go の希望価格の生成文（strings.Replace の具体形）
// 書式（%d を含む文）は、呼び出し側で決まる数値をすべて具体化した文を辞書に置く。
// 新しい書式が増えたら dynamicExpansions に具体形を足すこと（足さないとこのテストが落ちる）。
// %s を含む書式は、利用者が付けた題名など任意の文字列が入るため具体化できない（unexpandableFormats に理由と一緒に置く）。
// その文は英語では一般的な英語の文で表示される（既知の制限として本体 #1435 に記録）。
import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import { en } from "./i18n-en";

const apiRoot = path.resolve(__dirname, "../../api/internal");
const japanese = /[぀-ヿ㐀-鿿]/;

function goFiles(dir: string): string[] {
  const out: string[] = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) out.push(...goFiles(full));
    else if (entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) out.push(full);
  }
  return out;
}

function unescapeGo(text: string): string {
  return text.replace(/\\"/g, '"').replace(/\\\\/g, "\\");
}

// Sprintf の書式 → 辞書に置く具体形のすべて。
const dynamicExpansions: Record<string, string[]> = {
  "%d文字以内で記入してください": [
    "50文字以内で記入してください",
    "100文字以内で記入してください",
    "300文字以内で記入してください",
    "1000文字以内で記入してください",
  ],
  "理由の概要を%d字以内で書いてください（病名・診断などの詳細は書かないでください）": [
    "理由の概要を200字以内で書いてください（病名・診断などの詳細は書かないでください）",
  ],
  "動画は全部で%d本までです": ["動画は全部で5本までです"],
  // 不在日延長の累計上限（absenceMaxDays = 7）。
  "延長は累計%d日までです（運営の方針）": ["延長は累計7日までです（運営の方針）"],
  "テーマ名は%d文字以内で記入してください": ["テーマ名は30文字以内で記入してください"],
  "まとめは%d文字以内で入力してください": ["まとめは2000文字以内で入力してください"],
  "まとめは1日に%d回までです。明日またまとめられます": ["まとめは1日に3回までです。明日またまとめられます"],
  // 1ヶ月プランの支払期日（support_settlement.go。PayoutMonthlyAnchor=15・minPayoutYen=3000 の具体形、本体 #1501）。
  "前の月の末日までの仮払い・確定分を、翌月%d日（日本時間）にまとめて送金します（合計%d円未満は翌月へ繰越）": [
    "前の月の末日までの仮払い・確定分を、翌月15日（日本時間）にまとめて送金します（合計3000円未満は翌月へ繰越）",
  ],
  "感覚が%d個たまるとまとめられます。あと%d個です": [1, 2, 3, 4, 5, 6].map(
    (n) => `感覚が6個たまるとまとめられます。あと${n}個です`,
  ),
};

// 具体化できない書式（%d の値が上限なく変わるもの）。辞書には {days}/{yen} の
// テンプレート形で置き、localizedApiMessage のパターン置換で英語にする（R-10）。
const unexpandableFormats = new Set([
  "チケットの有効期限まであと%d日以内です", // 残り日数はチケットごとに変わる
  "失効後の返金を行いました。うち%d円は Stripe では返せないため、振込などで返してから完了を記録してください", // 金額は返金ごとに変わる
]);

// video_upload.go で名詞の後ろに付く文（writeAssetReadyError / uploadIssuedToMe）。
// 秒数は cloudinary.MaxCoachingSeconds = 60 の具体形。Go 側の文が変わったらここも合わせる。
const assetSuffixes = [
  "のアップロードはまだ設定されていません",
  "IDが不正です",
  "が見つかりません",
  "を選び直してください",
  "はサイズの上限を超えています",
  "は60秒以内にしてください",
  "を処理しています。少し待ってからもう一度送ってください",
  "の確認に失敗しました",
];

function extractMessages(): Map<string, string> {
  const messages = new Map<string, string>();
  const add = (text: string, file: string) => {
    if (japanese.test(text) && !messages.has(text)) messages.set(text, file);
  };
  const addFormat = (format: string, file: string) => {
    if (format.includes("%s")) return; // 任意の文字列が入るため具体化できない
    if (unexpandableFormats.has(format)) return;
    const expanded = dynamicExpansions[format];
    if (expanded) {
      for (const text of expanded) add(text, file);
    } else if (japanese.test(format)) {
      add(`（具体形が未登録の書式）${format}`, file);
    }
  };
  for (const file of goFiles(apiRoot)) {
    const rel = path.relative(apiRoot, file);
    // バッククォートの文字列（SQL・プロンプトなど）は対象外にする。
    const source = fs.readFileSync(file, "utf8").replace(/`[^`]*`/g, "``");
    for (const m of source.matchAll(/(?<![A-Za-z])Error\(w,[\s\S]*?,\s*"((?:[^"\\]|\\.)*)"\s*\)/g)) add(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/(?<![A-Za-z])Error\(w,[\s\S]*?fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/FieldError\(w,\s*map\[string\]string\{([\s\S]*?)\}\)/g)) {
      for (const v of m[1].matchAll(/:\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(v[1]), rel);
      for (const v of m[1].matchAll(/fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(v[1]), rel);
    }
    for (const m of source.matchAll(/fields\[[^\]]*\]\s*=\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/fields\[[^\]]*\]\s*=\s*fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/requireCurrentCoach\(w,\s*r,\s*[^,]+,\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    // 名詞＋後ろに付く文の組み合わせ（writeAssetReadyError / uploadIssuedToMe の呼び出し側から名詞を拾う）。
    const nouns = new Set<string>();
    for (const m of source.matchAll(/writeAssetReadyError\(w,\s*err,\s*"((?:[^"\\]|\\.)*)"/g)) nouns.add(unescapeGo(m[1]));
    for (const m of source.matchAll(/uploadIssuedToMe\(w,\s*r,([\s\S]*?)\)/g)) {
      const args = [...m[1].matchAll(/"((?:[^"\\]|\\.)*)"/g)].map((a) => unescapeGo(a[1]));
      const noun = args[args.length - 1];
      if (noun) nouns.add(noun);
    }
    for (const noun of nouns) {
      for (const suffix of assetSuffixes) add(noun + suffix, rel);
    }
    // ticketRuleError{"code", "文"} の文（R-09）。書式は fmt.Sprintf 経由も拾う。
    for (const m of source.matchAll(/ticketRuleError\{\s*"[^"]*",\s*fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/ticketRuleError\{\s*"[^"]*",\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    // validate.go の検証ヘルパーが返す文（R-09）。
    if (rel.endsWith("httpx/validate.go")) {
      for (const m of source.matchAll(/return\s+"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
      for (const m of source.matchAll(/assetPublicID\(v,\s*"((?:[^"\\]|\\.)*)"\)/g)) add(unescapeGo(m[1]), rel);
    }
    // 希望価格の生成文（coach_price.go の strings.Replace）の具体形。
    if (source.includes('strings.Replace(e, "価格は", "希望価格は", 1)')) {
      add("希望価格は500円以上で入力してください", rel);
    }
  }
  return messages;
}

describe("API のエラー文の英語", () => {
  it("API のソースにあるエラー文に、すべて英語がある", () => {
    const missing = [...extractMessages()]
      .filter(([text]) => en[text] === undefined)
      .map(([text, file]) => `${file} ${text}`);
    expect(missing).toEqual([]);
  });
});
