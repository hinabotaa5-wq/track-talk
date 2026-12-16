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
//   - purchaseEligibilityMessages の値・ticketRuleError の名前付き message・errDetail の Message
//     （購入資格の理由。英語化残件レーンB）
//   - ラベル連結ヘルパー（coachTextError / coachPublicTextError / responseTextError）の
//     呼び出し側ラベル×上限の組み合わせ（同上）
//   - validate.go 以外の検証ヘルパー（validationHelpers）の戻り値リテラルと、
//     その中の const msg / schemeErr（同上）
//   - textLimit の空・長すぎメッセージ引数（同上）
//   - 定数渡し：Error / requireCurrentCoach / ticketRuleError の message に渡す定数の値（同上）
//   - msg / message への代入リテラル（MapDBError・購入資格フォールバック。同上）
//   - 題名連結（「」+ 題名 +「」…）と %s 書式は、辞書のテンプレート形で引く（templateFormats）。
// 書式（%d を含む文）は、呼び出し側で決まる数値をすべて具体化した文を辞書に置く。
// 新しい書式が増えたら dynamicExpansions に具体形を足すこと（足さないとこのテストが落ちる）。
// %s を含む書式は templateFormats にテンプレート形を登録し、lib/api.ts の
// apiMessagePatterns でも同じテンプレートを引けるようにすること（登録が無いとこのテストが落ちる）。
// 数値だけが変わる書式は unexpandableFormats に理由と一緒に置き、テンプレート形で辞書に置く。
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

// %s（題名・金額文字列）が入る書式 → 辞書のテンプレート形。
// lib/api.ts の apiMessagePatterns が同じテンプレートを引く。
const templateFormats: Record<string, string> = {
  "「%s」は%d文字以内で入力してください": "「{title}」は{max}文字以内で入力してください",
  "今月の上限（%s円）を超えます。今月はあと%s円です。チケット購入と指名・添削のお支払いを合算します":
    "今月の上限（{limit}円）を超えます。今月はあと{left}円です。チケット購入と指名・添削のお支払いを合算します",
};

// 題名連結の生成文 → 辞書のテンプレート形（lib/api.ts の apiMessagePatterns と対）。
const concatTemplates = [
  "「{title}」を入力してください",
  "「{title}」は{max}文字以内で入力してください",
  "「{title}」はすべての回答に入っている項目なので、追加項目にはできません",
];

// validate.go 以外で、戻り値がそのまま利用者向けエラーになる検証ヘルパー。
// 新しいヘルパーを足したらここにも足すこと（足さないと戻り値の漏れを検出できない）。
const validationHelpers = [
  "coachPriceError",
  "coachProofURLError",
  "parseBirthMonth",
  "InstagramFromURL",
  "InstagramShortcode",
  "XPostFromURL",
  "YouTubeIDFromURL",
  "productURLError",
  "linkURL",
  "normalizePrefectures",
  "normalizeLinks",
  "normalizePhotoIDs",
  "infoRequestError",
  "normalizeCoachSnsEntries",
  "coachSnsSchemeError",
  "normalizeCoachHitokoto",
  "parseBirthYear",
  "practiceClosed",
  "coachOfferItemsError",
  "resolved",
  "coachingMonthlyBlock",
  "validatePremiumSections",
];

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
    if (templateFormats[format]) {
      add(templateFormats[format], file);
      return;
    }
    if (format.includes("%s")) {
      // 未登録の %s 書式は、テンプレート登録漏れとして落とす。
      if (japanese.test(format)) add(`（テンプレートが未登録の書式）${format}`, file);
      return;
    }
    if (unexpandableFormats.has(format)) return;
    const expanded = dynamicExpansions[format];
    if (expanded) {
      for (const text of expanded) add(text, file);
    } else if (japanese.test(format)) {
      add(`（具体形が未登録の書式）${format}`, file);
    }
  };
  const sources = goFiles(apiRoot).map((file) => ({
    rel: path.relative(apiRoot, file),
    // バッククォートの文字列（SQL・プロンプトなど）は対象外にする。
    source: fs.readFileSync(file, "utf8").replace(/`[^`]*`/g, "``"),
  }));
  // 定数渡し用：文字列定数（const x = "文" / var ブロック内の x = "文"）を名前で引けるようにする。
  const constants = new Map<string, string>();
  for (const { source } of sources) {
    for (const m of source.matchAll(/(?:^|\n)\s*(?:const\s+)?([A-Za-z_]\w*)\s*(?:string\s*)?=\s*"((?:[^"\\]|\\.)*)"/g)) {
      if (japanese.test(m[2]) && !constants.has(m[1])) constants.set(m[1], unescapeGo(m[2]));
    }
  }
  const addConstant = (name: string, file: string) => {
    const value = constants.get(name);
    if (value) add(value, file);
  };
  // 関数本体の切り出し（検証ヘルパーの戻り値用）。波括弧の深さで終端を決める。
  const functionBody = (source: string, name: string): string | null => {
    const decl = new RegExp(`func\\s+(?:\\([^)]*\\)\\s*)?${name}\\s*\\(`).exec(source);
    if (!decl) return null;
    const open = source.indexOf("{", decl.index);
    if (open < 0) return null;
    let depth = 0;
    for (let i = open; i < source.length; i++) {
      if (source[i] === "{") depth++;
      else if (source[i] === "}" && --depth === 0) return source.slice(open, i + 1);
    }
    return null;
  };
  for (const { rel, source } of sources) {
    for (const m of source.matchAll(/(?<![A-Za-z])Error\(w,[\s\S]*?,\s*"((?:[^"\\]|\\.)*)"\s*\)/g)) add(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/(?<![A-Za-z])Error\(w,[^;]*?fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(m[1]), rel);
    // 定数渡し：Error(w, ..., 定数) / requireCurrentCoach(w, r, ..., 定数)。
    for (const m of source.matchAll(/(?<![A-Za-z])Error\(w,[^)]*,\s*([A-Za-z_]\w*)\s*\)/g)) addConstant(m[1], rel);
    for (const m of source.matchAll(/requireCurrentCoach\(w,\s*r,\s*[^,]+,\s*([A-Za-z_]\w*)\s*\)/g)) addConstant(m[1], rel);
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
    // ticketRuleError の名前付き message（リテラル・定数）と errDetail の Message。
    for (const m of source.matchAll(/message:\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    for (const m of source.matchAll(/message:\s*([A-Za-z_]\w*)\s*[,}]/g)) addConstant(m[1], rel);
    for (const m of source.matchAll(/Message:\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    // 購入資格メッセージのマップ値。
    const eligibility = /purchaseEligibilityMessages\s*=\s*map\[string\]string\{([\s\S]*?)\n\}/.exec(source);
    if (eligibility) {
      for (const v of eligibility[1].matchAll(/:\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(v[1]), rel);
    }
    // ラベル連結ヘルパーの組み合わせ（呼び出し側のラベルと上限から生成文を作る）。
    for (const m of source.matchAll(/(?:coachTextError|coachPublicTextError)\("((?:[^"\\]|\\.)*)",\s*[^,]+,\s*(\d+)\)/g)) {
      add(`${unescapeGo(m[1])}を入力してください`, rel);
      add(`${unescapeGo(m[1])}は${m[2]}文字以内で入力してください`, rel);
    }
    for (const m of source.matchAll(/responseTextError\("((?:[^"\\]|\\.)*)",/g)) {
      add(`${unescapeGo(m[1])}を入力してください`, rel);
      add(`${unescapeGo(m[1])}は300文字以内で入力してください`, rel);
    }
    // textLimit の空・長すぎメッセージ引数。
    for (const m of source.matchAll(/textLimit\([^,]+,\s*\d+,\s*"((?:[^"\\]|\\.)*)",\s*"((?:[^"\\]|\\.)*)"/g)) {
      add(unescapeGo(m[1]), rel);
      add(unescapeGo(m[2]), rel);
    }
    // msg / message への代入リテラル（そのまま Error に渡るもの。対象ファイルに限る）。
    if (rel.endsWith("httpx/respond.go") || rel.endsWith("httpx/purchase_eligibility.go")) {
      for (const m of source.matchAll(/\b(?:msg|message)\s*:?=\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
    }
    // 題名連結の生成文はテンプレート形で辞書にあることを確かめる。
    if (source.includes('"「" +')) {
      for (const template of concatTemplates) add(template, rel);
    }
    // validate.go の検証ヘルパーが返す文（R-09）。
    if (rel.endsWith("httpx/validate.go")) {
      for (const m of source.matchAll(/return\s+"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
      for (const m of source.matchAll(/assetPublicID\(v,\s*"((?:[^"\\]|\\.)*)"\)/g)) add(unescapeGo(m[1]), rel);
    }
    // validate.go 以外の検証ヘルパーの戻り値（リテラル・const msg/schemeErr・書式）。
    for (const name of validationHelpers) {
      const body = functionBody(source, name);
      if (!body) continue;
      for (const m of body.matchAll(/return\s+(?:[^"\n]*?,\s*)?"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
      for (const m of body.matchAll(/const\s+\w+\s*=\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
      for (const m of body.matchAll(/fmt\.Sprintf\("((?:[^"\\]|\\.)*)"/g)) addFormat(unescapeGo(m[1]), rel);
    }
    // メニューの日数検証は planMenu.normalize の中にある。
    if (rel.endsWith("httpx/coaching_message.go")) {
      const body = functionBody(source, "normalize");
      if (body) {
        for (const m of body.matchAll(/return\s+"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), rel);
      }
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

// 画面が L(値) で引く API のラベル（英語化残件）。リテラルでないため
// i18n-coverage.test.ts では拾えず、辞書に無いと英語表示で日本語が残る
// （国際大会カードの link_label「世界陸連のカレンダー」「大会ページ」が実例）。
// ラベルの出所は、形で分かる箇所だけに限る：
//   - 種目・ケガの選択肢リスト（{"code", "ラベル"} の並びと legacyEventLabels）
//   - 大会リンクの link_label（pageURL の戻り値・LinkLabel:・label = の代入）
function extractApiLabels(): Map<string, string> {
  const labels = new Map<string, string>();
  const add = (text: string, file: string) => {
    if (japanese.test(text) && !labels.has(text)) labels.set(text, file);
  };
  const labelListFiles = ["httpx/events.go", "httpx/injury.go", "httpx/injury_join.go"];
  for (const rel of labelListFiles) {
    const source = fs.readFileSync(path.join(apiRoot, rel), "utf8");
    // {"100m", "100m"} / {"sprint", "短距離"} の形のラベル側だけを拾う。
    for (const m of source.matchAll(/\{\s*"[a-z0-9][a-z0-9-]*",\s*"((?:[^"\\]|\\.)*)"\s*\}/g)) {
      add(unescapeGo(m[1]), rel);
    }
    for (const m of source.matchAll(/"[a-z0-9][a-z0-9-]*":\s*"((?:[^"\\]|\\.)*)"/g)) {
      add(unescapeGo(m[1]), rel);
    }
  }
  const international = "competitions/international.go";
  const source = fs.readFileSync(path.join(apiRoot, international), "utf8");
  for (const m of source.matchAll(/LinkLabel:\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), international);
  for (const m of source.matchAll(/\blabel = "((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), international);
  // pageURL の戻り値（URL, "ラベル"）。URL 側が変数・定数の形も拾う。
  const pageURL = /func \(e waEvent\) pageURL\(\)[\s\S]*?\n\}/.exec(source)?.[0] ?? "";
  for (const m of pageURL.matchAll(/return [^,\n]+,\s*"((?:[^"\\]|\\.)*)"/g)) add(unescapeGo(m[1]), international);
  // 国内大会の要項リンクは Web 側（competition-display.ts）が固定で引く。
  add("要項", "competition-display.ts");
  return labels;
}

describe("API のラベルの英語", () => {
  it("L(値) で引く API のラベルに、すべて英語がある", () => {
    const labels = extractApiLabels();
    expect(labels.size).toBeGreaterThan(0);
    const missing = [...labels]
      .filter(([text]) => en[text] === undefined)
      .map(([text, file]) => `${file} ${text}`);
    expect(missing).toEqual([]);
  });
});
