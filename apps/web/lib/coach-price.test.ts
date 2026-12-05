import { describe, expect, it } from "vitest";
import { displayYenPerUsd } from "./format";
import { convertPriceToYen, currencyForCountry, parseForeignAmountInput, parsePriceInput, parseYenInput, yenPerUnit } from "./coach-price";

// 本体 #1109 T1：価格入力のパース。小数は整数でない値として弾かれることを固定する
// （現行実装は数字だけの文字列以外を NaN にしており、呼び出し側が「整数で入力してください」で止める）。
describe("parseYenInput", () => {
  it("整数はそのまま数値になる", () => {
    expect(parseYenInput("1500")).toBe(1500);
    expect(parseYenInput("500")).toBe(500);
  });

  it("小数は NaN になる（1500.0 の文字列形を含む）", () => {
    expect(parseYenInput("1500.5")).toBeNaN();
    expect(parseYenInput("1500.0")).toBeNaN();
    expect(parseYenInput("1500.5円")).toBeNaN();
  });

  it("カンマ区切り・円記号・空白・全角数字は従来どおり読み替える", () => {
    expect(parseYenInput("1,500")).toBe(1500);
    expect(parseYenInput("1500円")).toBe(1500);
    expect(parseYenInput(" 1500 ")).toBe(1500);
    expect(parseYenInput("１５００")).toBe(1500);
  });

  it("500円未満は数値として返り、止めるのは呼び出し側の下限チェック", () => {
    expect(parseYenInput("499")).toBe(499);
  });

  it("空欄は null、読めない値は NaN", () => {
    expect(parseYenInput("")).toBeNull();
    expect(parseYenInput("abc")).toBeNaN();
  });
});

// 本体 #1251：外貨入力の換算ヘルパー（テスト項目1〜5）。
describe("convertPriceToYen", () => {
  it("換算表：USD 20→3200、GBP 40→8400、CAD 50→5750（補足2）、AUD 50→5250、JPY 3200→3200（項目1）", () => {
    expect(convertPriceToYen(20, "USD")).toBe(3200);
    expect(convertPriceToYen(40, "GBP")).toBe(8400);
    expect(convertPriceToYen(50, "CAD")).toBe(5750);
    expect(convertPriceToYen(50, "AUD")).toBe(5250);
    expect(convertPriceToYen(3200, "JPY")).toBe(3200);
  });

  it("1円単位の四捨五入と下限の境界（項目2）", () => {
    expect(convertPriceToYen(3.13, "USD")).toBe(501);
    expect(convertPriceToYen(3.12, "USD")).toBe(499);
    expect(convertPriceToYen(2.38, "GBP")).toBe(500);
    expect(convertPriceToYen(2.37, "GBP")).toBe(498);
    // 0.1 × 105 = 10.5 のような .5 ちょうども浮動小数の誤差なく切り上がる。
    expect(convertPriceToYen(0.1, "AUD")).toBe(11);
  });

  it("USD のレートは表示換算の displayYenPerUsd と同一（二重管理しない、項目3）", () => {
    expect(yenPerUnit.USD).toBe(displayYenPerUsd);
    expect(yenPerUnit).toEqual({ JPY: 1, USD: 160, GBP: 210, CAD: 115, AUD: 105 });
  });
});

describe("parseForeignAmountInput", () => {
  it("整数・小数2桁まで・全角・カンマを外貨額として読む（項目4）", () => {
    expect(parseForeignAmountInput("20")).toBe(20);
    expect(parseForeignAmountInput("20.5")).toBe(20.5);
    expect(parseForeignAmountInput("20.50")).toBe(20.5);
    expect(parseForeignAmountInput("２０.５")).toBe(20.5);
    expect(parseForeignAmountInput("1,000")).toBe(1000);
  });

  it("空欄は null、読めない値・負数・0・小数3桁は不正（項目4）", () => {
    expect(parseForeignAmountInput("")).toBeNull();
    expect(parseForeignAmountInput("abc")).toBeNaN();
    expect(parseForeignAmountInput("-5")).toBeNaN();
    expect(parseForeignAmountInput("0")).toBeNaN();
    expect(parseForeignAmountInput("20.505")).toBeNaN();
  });

  it("parsePriceInput は JPY なら整数のみ、外貨なら小数2桁まで", () => {
    expect(parsePriceInput("3200.5", "JPY")).toBeNaN();
    expect(parsePriceInput("3200", "JPY")).toBe(3200);
    expect(parsePriceInput("20.5", "USD")).toBe(20.5);
  });
});

describe("currencyForCountry", () => {
  it("US／GB／CA／AU は各通貨、JP・その他・空文字は JPY（項目5）", () => {
    expect(currencyForCountry("US")).toBe("USD");
    expect(currencyForCountry("GB")).toBe("GBP");
    expect(currencyForCountry("CA")).toBe("CAD");
    expect(currencyForCountry("AU")).toBe("AUD");
    expect(currencyForCountry("JP")).toBe("JPY");
    expect(currencyForCountry("FR")).toBe("JPY");
    expect(currencyForCountry("")).toBe("JPY");
  });
});
