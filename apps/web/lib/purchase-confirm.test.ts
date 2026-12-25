import { describe, expect, it } from "vitest";
import { reviewConfirmRows } from "./purchase-confirm";
import { installEnglish, setActiveLocale } from "./i18n";
import { en } from "./i18n-en";

describe("purchase-confirm", () => {
  it("カード決済の確認文が運営者決定の短縮文と一致する", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({
      method: "card",
      priceYen: 500,
      hasVideo: true,
      question: "相談",
      eventLabel: "100m",
      videoFileName: "run.mp4",
      videoFileSizeBytes: 1,
      coachName: "テストコーチ",
    });
    const cancelRefundRow = rows.find((r) => r.label === "キャンセル・返金");
    expect(cancelRefundRow).toBeDefined();
    expect(cancelRefundRow?.value).toBe(
      "次の画面でカードの代金を仮押さえし、回答が返った時に確定します。着手前はキャンセルでき、その場合は代金はかかりません。着手後はキャンセルできません。期限までに返らない場合やコーチが返却した場合は、代金はかかりません（確定済みの場合は返金します）。回答返却後の返金は利用規約に定める場合に限ります。",
    );
    for (const old of [
      "確保（仮押さえ）",
      "決済が確定していない場合は仮押さえを取り消し（請求は確定しません）",
      "確定している場合は返金します",
      "確保を取り消すので",
    ]) {
      expect(cancelRefundRow?.value).not.toContain(old);
    }
    expect(cancelRefundRow?.value).toContain("回答返却後の返金は利用規約に定める場合に限ります");
  });

  it("カード確認文の英語訳のキーが1件だけで、日本語文のままでも英語にフォールバックしない", () => {
    expect(Object.keys(en).filter((k) => k.startsWith("次の画面でカードの代金を"))).toEqual([
      "次の画面でカードの代金を仮押さえし、回答が返った時に確定します。着手前はキャンセルでき、その場合は代金はかかりません。着手後はキャンセルできません。期限までに返らない場合やコーチが返却した場合は、代金はかかりません（確定済みの場合は返金します）。回答返却後の返金は利用規約に定める場合に限ります。",
    ]);
  });

  it("英語のカード払いの確認文が運営者決定の短縮文の訳と一致する", () => {
    installEnglish(en);
    setActiveLocale("en");
    const cardRows = reviewConfirmRows({
      method: "card",
      priceYen: 500,
      hasVideo: true,
      question: "相談",
      eventLabel: "100m",
      videoFileName: "run.mp4",
      videoFileSizeBytes: 1,
      coachName: "Test Coach",
    });
    const cardCancelRow = cardRows.find((r) => r.label === "Cancellation and refunds");
    expect(cardCancelRow).toBeDefined();
    expect(cardCancelRow?.value).toBe(
      "Your card is authorized on the next screen and charged when the review is returned. You can cancel before the coach starts, in which case you won't be charged. You can't cancel once the coach starts. If the review isn't returned by the deadline or the coach returns it, you won't be charged (if the payment has already been finalized, you will be refunded). After the review is returned, refunds follow the Terms.",
    );
    expect(cardCancelRow?.value).not.toContain("the authorization is voided if the payment is not yet finalized");
    setActiveLocale("ja");
  });

  // 本体 #1031：クーポンを使うときは、価格・クーポン（−¥2,000、#1453）・お支払い額の内訳を見せる。
  it("クーポン適用の確認は、価格・クーポン・お支払い額の内訳を出す", () => {
    setActiveLocale("ja");
    const base = { hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1 };
    const rows = reviewConfirmRows({ ...base, method: "card", priceYen: 3000, couponYen: 2000 });
    const value = (label: string) => rows.find((r) => r.label === label)?.value;
    expect(value("価格")).toBe("3,000円（税込）");
    expect(value("クーポン")).toBe("−2,000円（クーポン1枚）");
    expect(value("お支払い額")).toBe("1,000円（税込）");
    expect(value("総額")).toBeUndefined();
    expect(value("お支払い方法")).toBeDefined();
    expect(value("クーポンの戻り")).toContain("クーポンが戻ります");
    // ¥2,000 の申込みなら ¥1,500（プレミアム相当の価格でも同じ計算）。
    const premium = reviewConfirmRows({ ...base, method: "card", priceYen: 2000, couponYen: 500 });
    expect(premium.find((r) => r.label === "お支払い額")?.value).toBe("1,500円（税込）");
    // 価格が ¥500 なら支払いは0円で、支払い方法・カードの行は出さない。
    const free = reviewConfirmRows({ ...base, method: "card", priceYen: 500, couponYen: 500 });
    expect(free.find((r) => r.label === "お支払い額")?.value).toBe("0円（税込）");
    expect(free.find((r) => r.label === "お支払い方法")).toBeUndefined();
    expect(free.find((r) => r.label === "キャンセル・クーポンの戻り")).toBeDefined();
    // クーポンなしは従来どおり総額。
    const plain = reviewConfirmRows({ ...base, method: "card", priceYen: 1000 });
    expect(plain.find((r) => r.label === "総額")?.value).toBe("1,000円（税込）");
    expect(plain.find((r) => r.label === "クーポン")).toBeUndefined();
  });

  // 本体 #1085 T4：英語表示では金額だけをドル（¥160=$1）にする。各金額は円から独立に換算し、差額から逆算しない。
  // そのため ¥1,000 − ¥500 ＝ ¥500 は $6.25 − $3.13 ＝ $3.13 と1セント合わない表示になるが、仕様として許容する。
  // ただしクーポンの額面は #1435 後半（運営者決定 2026-12-08）で換算の対象外になり、英語でも ¥500 で出す。
  it("英語表示のクーポン適用は、価格・お支払い額をドルで出し、クーポン割引額も同じドル換算で出す（1セント差は仕様）", () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      const base = { hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1 };
      const rows = reviewConfirmRows({ ...base, method: "card", priceYen: 3000, couponYen: 2000 });
      const value = (ja: string) => rows.find((r) => r.label === en[ja])?.value;
      expect(value("価格")).toBe(en["{v0}（税込）"].replace("{v0}", "$18.75"));
      expect(value("クーポン")).toBe(en["−{v0}（クーポン1枚）"].replace("{v0}", "$12.50"));
      expect(value("クーポン")).toContain("$12.50");
      expect(value("お支払い額")).toBe(en["{v0}（税込）"].replace("{v0}", "$6.25"));
      const plain = reviewConfirmRows({ ...base, method: "card", priceYen: 1000 });
      expect(plain.find((r) => r.label === en["総額"])?.value).toBe(en["{v0}（税込）"].replace("{v0}", "$6.25"));
      const amounts = [...rows, ...plain].map((r) => r.value).filter((v) => v.includes("$"));
      expect(amounts.every((v) => !v.includes("円"))).toBe(true);
    } finally {
      setActiveLocale("ja");
    }
  });
});

describe("reviewConfirmRows の申込内容の行（本体 #845）", () => {
  const base = { method: "card" as const, priceYen: 500, coachName: "テストコーチ" };
  const q = "  最初の行\n二行目  ";

  it("カード払い：種目・相談内容・動画が内容の直後に入り、相談内容だけ multiline", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, hasVideo: true, question: q, eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 13107200 });
    expect(rows.map((r) => r.label)).toEqual(["内容", "種目", "相談内容", "動画", "回答期限", "価格", "総額", "お支払い方法", "キャンセル・返金"]);
    expect(rows[1].value).toBe("100m");
    expect(rows[2].value).toBe("最初の行\n二行目");
    expect(rows[3].value).toBe("run.mp4（12.5 MB）");
    expect(rows.filter((r) => r.multiline).map((r) => r.label)).toEqual(["相談内容"]);
    expect(rows.filter((r) => "multiline" in r).length).toBe(1);
  });

  it("動画なし：悩みのみ表記で動画行は なし", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, hasVideo: false, question: "相談", eventLabel: "100m", videoFileName: null, videoFileSizeBytes: null });
    expect(rows[0].value).toContain("悩みのみ");
    expect(rows.find((r) => r.label === "動画")?.value).toBe("なし");
  });

  it.each([[500, "500 B"], [2048, "2 KB"], [1048576, "1.0 MB"], [1, "1 B"]])("サイズ整形 %i → %s", (size, text) => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "a.mp4", videoFileSizeBytes: size });
    expect(rows.find((r) => r.label === "動画")?.value).toBe(`a.mp4（${text}）`);
  });

  it("PayPay でも同じ先頭4行", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ method: "paypay", priceYen: 500, hasVideo: false, question: "相談", eventLabel: "100m", videoFileName: null, videoFileSizeBytes: null });
    expect(rows.slice(0, 5).map((r) => r.label)).toEqual(["内容", "種目", "相談内容", "動画", "回答期限"]);
  });

  it("英語：ラベルと動画の値だけ訳され、相談内容は原文のまま", () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      const withVideo = reviewConfirmRows({ ...base, hasVideo: true, question: "後半に失速します", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 13107200 });
      expect(withVideo.slice(1, 4).map((r) => r.label)).toEqual(["Event", "Your question", "Video"]);
      expect(withVideo[2].value).toBe("後半に失速します");
      expect(withVideo[3].value).toBe("run.mp4 (12.5 MB)");
      const without = reviewConfirmRows({ ...base, hasVideo: false, question: "x", eventLabel: "100m", videoFileName: null, videoFileSizeBytes: null });
      expect(without[3].value).toBe("None");
    } finally {
      setActiveLocale("ja");
    }
  });

  // 本体 #1093 W3: 英語表示では「意識していること」のラベル・補助文・入力例が英語になる。
  it("「意識していること」は英語表示で英語のラベルになる（本体 #1093）", () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      const rows = reviewConfirmRows({
        method: "card",
        priceYen: 1000,
        hasVideo: true,
        question: "相談",
        eventLabel: "100m",
        videoFileName: "run.mp4",
        videoFileSizeBytes: 1,
        athleteInfo: { focus_note: "push the ground" },
      });
      expect(rows.find((r) => r.value === "push the ground")?.label).toBe("What you're focusing on");
      expect(en["いま意識して取り組んでいること"]).toBe("What you're consciously working on right now");
      expect(en["例：接地で地面を押すこと"]).toBe("e.g. pushing the ground at foot contact");
    } finally {
      setActiveLocale("ja");
    }
  });

  // 本体 #1013 補足 B4: 選手情報は入力がある項目だけ、相談内容の直後に行を足す。
  it("選手情報は入力がある項目だけ相談内容の直後に行を出す", () => {
    setActiveLocale("ja");
    const input = {
      method: "card" as const,
      priceYen: 1000,
      hasVideo: true,
      question: "相談",
      eventLabel: "100m",
      videoFileName: "run.mp4",
      videoFileSizeBytes: 1,
    };
    const labelsOf = (rows: ReturnType<typeof reviewConfirmRows>) => rows.map((r) => r.label);
    const none = labelsOf(reviewConfirmRows(input));
    for (const label of ["意識していること", "自己ベスト", "PB（自己ベスト）", "目標タイム", "風速", "その時の体のコンディション"]) expect(none).not.toContain(label);
    expect(labelsOf(reviewConfirmRows({ ...input, athleteInfo: { pb: " ", goal_time: "" } }))).toEqual(none);
    const rows = reviewConfirmRows({ ...input, athleteInfo: { focus_note: "接地で地面を押すこと", pb: "11秒20", goal_time: "10秒台", wind_speed: "+1.2" } });
    const labels = labelsOf(rows);
    const at = labels.indexOf("相談内容");
    // 本体 #1201 T3：並びは「自己ベスト → 風速 → 目標タイム → 意識していること」。意識していることは複数行で出す。
    expect(labels.slice(at, at + 5)).toEqual(["相談内容", "自己ベスト", "風速", "目標タイム", "意識していること"]);
    expect(rows.slice(at + 1, at + 5).map((r) => r.value)).toEqual(["11秒20", "+1.2", "10秒台", "接地で地面を押すこと"]);
    expect(rows.slice(at + 1, at + 5).map((r) => Boolean(r.multiline))).toEqual([false, false, false, true]);
    // 本体 #1201：コンディションは入力をやめた。型の外の値が紛れ込んでも確認行には出さない。
    const legacy = labelsOf(reviewConfirmRows({ ...input, athleteInfo: { pb: "11秒20", body_condition: "脚が張っていた" } as never }));
    expect(legacy).not.toContain("その時の体のコンディション");
    const partial = labelsOf(reviewConfirmRows({ ...input, athleteInfo: { wind_speed: "+1.2" } }));
    expect(partial.slice(at, at + 2)).toEqual(["相談内容", "風速"]);
    expect(partial).toHaveLength(none.length + 1);
  });
});


describe("reviewConfirmRows の「得られるもの」行（本体 #1086 W4、#1085 のドル表示との合成）", () => {
  const base = { method: "card" as const, priceYen: 1000, couponYen: 500, hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1 };
  const titles = ["良い点", "改善点", "おすすめのドリル", "コーチなら明日から何をするか", "スタート局面の詳しい分析"];

  it("offerTitles を渡したときだけ内容の直後に「、」で連結した行を出す", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, offerTitles: titles });
    const labels = rows.map((r) => r.label);
    expect(labels.indexOf("得られるもの")).toBe(labels.indexOf("内容") + 1);
    expect(rows.find((r) => r.label === "得られるもの")?.value).toBe(titles.join("、"));
    expect(reviewConfirmRows(base).some((r) => r.label === "得られるもの")).toBe(false);
    expect(reviewConfirmRows({ ...base, offerTitles: [] }).some((r) => r.label === "得られるもの")).toBe(false);
  });

  it("英語表示ではラベルだけ訳し、追加項目は原文のまま。同じ確認の金額はドルのまま（クーポン割引額もドル）", () => {
    installEnglish(en);
    setActiveLocale("en");
    try {
      const rows = reviewConfirmRows({ ...base, offerTitles: titles });
      expect(rows.find((r) => r.label === en["得られるもの"])?.value).toContain("スタート局面の詳しい分析");
      expect(rows.find((r) => r.label === en["クーポン"])?.value).toBe(en["−{v0}（クーポン1枚）"].replace("{v0}", "$3.13"));
      expect(rows.find((r) => r.label === en["お支払い額"])?.value).toBe(en["{v0}（税込）"].replace("{v0}", "$3.13"));
    } finally {
      setActiveLocale("ja");
    }
  });

  // 本体 #1175：スタンダードの「動画の中でどの選手か」は、渡したときは常に相談内容の直後・動画の前に1行出す（任意項目と違い値の有無で消さない）。
  it("動画の中でどの選手かは相談内容の直後に常に1行出し、選手情報より前", () => {
    setActiveLocale("ja");
    const input = { method: "card" as const, priceYen: 1000, hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1 };
    const rows = reviewConfirmRows({ ...input, subjectDescription: "  3レーン、青いユニフォーム ", athleteInfo: { pb: "11秒20" } });
    const labels = rows.map((r) => r.label);
    const at = labels.indexOf("相談内容");
    expect(labels.slice(at, at + 4)).toEqual(["相談内容", "動画の中でどの選手か", "自己ベスト", "動画"]);
    expect(rows[at + 1].value).toBe("3レーン、青いユニフォーム");
    // 渡さない（プレミアムのお支払い行の流用）ときは出さない。
    expect(reviewConfirmRows(input).map((r) => r.label)).not.toContain("動画の中でどの選手か");
  });
});

describe("reviewConfirmRows の米国 P/C/T/A 表示（US配線 A07）", () => {
  const base = { method: "card" as const, priceYen: 8000, hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1 };

  it("usAmounts を渡すと価格・クーポン・税・総額をドルで出し、A=P-C+T が成り立つ", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({
      ...base,
      usAmounts: { priceCents: 5000, couponCents: 650, taxCents: 261, totalCents: 4611 },
    });
    const byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["価格"]).toContain("$50.00");
    expect(byLabel["クーポン"]).toContain("$6.50");
    expect(byLabel["税"]).toContain("$2.61");
    expect(byLabel["総額"]).toContain("$46.11");
    // 円の金額行は出さない。
    expect(rows.some((r) => r.value.includes("8,000"))).toBe(false);
  });

  // 本体 #2172：米国でも紹介コード割引は「紹介コード割引（20%OFF）」の行に出し、クーポンの行にしない。金額は同じ。
  it("米国×紹介コード割引は割引の行を紹介コード割引として出す（日英）", () => {
    const amounts = { priceCents: 5000, couponCents: 1000, taxCents: 320, totalCents: 4320 };
    setActiveLocale("ja");
    let rows = reviewConfirmRows({ ...base, discountKind: "referral", usAmounts: amounts });
    let byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["紹介コード割引（20%OFF）"]).toBe("−$10.00");
    expect(rows.some((r) => r.label === "クーポン")).toBe(false);
    expect(byLabel["総額"]).toBe("$43.20（表示額がそのまま請求額です）");
    // クーポンを使ったときはクーポンの行のまま。
    rows = reviewConfirmRows({ ...base, discountKind: "coupon", usAmounts: amounts });
    expect(rows.some((r) => r.label === "クーポン")).toBe(true);
    expect(rows.some((r) => r.label === "紹介コード割引（20%OFF）")).toBe(false);

    installEnglish(en);
    setActiveLocale("en");
    rows = reviewConfirmRows({ ...base, discountKind: "referral", usAmounts: amounts });
    byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["Referral code discount (20% OFF)"]).toBe("−$10.00");
    expect(rows.some((r) => r.label === "Coupon")).toBe(false);
    rows = reviewConfirmRows({ ...base, usAmounts: amounts });
    expect(rows.some((r) => r.label === "Coupon")).toBe(true);
    setActiveLocale("ja");
  });

  it("税・総額が未確定の間は確定したように見せず、住所入力後の計算と出す", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, usAmounts: { priceCents: 5000 } });
    const byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["価格"]).toContain("$50.00");
    // 割引がないときは割引の行を出さない（本番点検 12/22）。
    expect(byLabel["クーポン"]).toBeUndefined();
    expect(byLabel["税"]).toBe("住所入力後に計算");
    expect(byLabel["総額"]).toBe("住所入力後に計算");
  });

  it("米国確認は usConfirmRows の条件行（返金・回答期限・年齢・医療免責）を1回ずつ出す（A11）", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({
      ...base,
      usAmounts: { priceCents: 5000, couponCents: 650, taxCents: 261, totalCents: 4611 },
    });
    const labels = rows.map((r) => r.label);
    for (const label of ["価格", "クーポン", "税", "総額", "返金条件", "回答期限", "年齢要件", "医療免責"]) {
      expect(labels.filter((l) => l === label)).toHaveLength(1);
    }
    const byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["税"]).toBe("$2.61（価格に加算）");
    expect(byLabel["総額"]).toBe("$46.11（表示額がそのまま請求額です）");
    expect(byLabel["年齢要件"]).toContain("18歳以上");
    expect(byLabel["医療免責"]).toContain("医療上の診断ではありません");
    expect(labels).not.toContain("自動更新");
  });

  it("usAmounts を渡さない JP 確認は従来どおり円の総額を出す", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows(base);
    expect(rows.find((r) => r.label === "総額")?.value).toContain("8,000");
    expect(rows.some((r) => r.label === "税")).toBe(false);
  });

  it("#2138: 紹介コード割引は紹介コード割引（20%OFF）と表示し、クーポンの戻り条件を付けない", () => {
    setActiveLocale("ja");
    const rows = reviewConfirmRows({ ...base, couponYen: 1600, discountKind: "referral" });
    const byLabel = Object.fromEntries(rows.map((r) => [r.label, r.value]));
    expect(byLabel["紹介コード割引（20%OFF）"]).toContain("1,600");
    expect(byLabel["お支払い額"]).toContain("6,400");
    expect(rows.some((r) => r.label === "クーポン" || r.label.includes("クーポンの戻り"))).toBe(false);
  });
});

// 本番点検 12/22：割引がない米国購入で「クーポン −$0.00」の行を出さない。
it("米国購入で割引が0のときは割引の行を出さない", () => {
  setActiveLocale("ja");
  const rows = reviewConfirmRows({ method: "card", priceYen: 500, coachName: "テストコーチ", hasVideo: true, question: "相談", eventLabel: "100m", videoFileName: "run.mp4", videoFileSizeBytes: 1, usAmounts: { priceCents: 950, couponCents: 0, taxCents: 0, totalCents: 950 } });
  expect(rows.some((r) => r.label === "クーポン" || r.label === "紹介コード割引（20%OFF）")).toBe(false);
  expect(rows.find((r) => r.label === "税")?.value).toBe("$0.00（価格に加算）");
});
