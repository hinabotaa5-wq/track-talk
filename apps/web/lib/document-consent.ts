import { usLegalVersions } from "./us-legal";

// Keep these in sync with document_consent.go; bump the changed document on revision.
// Revisions are notified by announcement and continued use counts as consent
// (#1864); only users with no initial consent record see the consent screen.
// guidelines-2026-12-16・privacy-2026-12-16: 英語化残件修正（ガイドラインに
// US 同意対象外の明記、プライバシーのコーチ向け英語通知との優先関係の解消）。
// ガイドラインは全文英訳があるが US 同意対象には含めない法務判断：無料
// コミュニティは未提供で、米国ユーザーの禁止行為・直接取引は米国向け利用
// 規約第9条で完結するため。英語文面は参考訳として読める形にし、正式版は
// 日本語版（日本居住者の同意対象）のままにする。
// privacy-2026-12-16b: 本体 #1913（翻訳開示を言語の異なるコーチとのやりとり全体に
// 広げ、日本コーチ×英語ユーザーの向きもカバーする）。同日の privacy-2026-12-16 が
// 公開済みのため枝番にする。
// terms-2026-12-16b・guidelines-2026-12-16b・privacy-2026-12-16c: 本体 #1909
// （チケット制度の完全廃止。規約のチケット条項・報酬700円・併用不可・未成年・退会の
// 記述を削除し項番号を繰り上げ、ガイドラインとプライバシーのチケット言及も削除）。
// 同日の版が公開済みのため枝番にする。最終更新日はいずれも2026年12月16日のまま。
// privacy-2026-12-17: /coaching のUTM記録例外（本体 #1927・PR #1929）を
// プライバシー文面（第2条・第7条「外部送信について」）に反映。最終更新日は
// 2026年12月17日。
// terms-2026-12-17b・privacy-2026-12-17b: 本体 #1954（健康情報・翻訳の開示を
// 実態に合わせて書き直し。健康情報が含まれることがあること、最小化は完全では
// ないこと、翻訳のためAnthropicへ送られることがあることを明記）。同日の版が
// 公開済みのため枝番にする。最終更新日は2026年12月17日のまま。
// terms-2026-12-18: 穴調査 11-4（第6条に回答が医療上の診断・治療・リハビリの指示ではない旨、
// 第7条にコーチが医療判断をしない義務を追加）。12/15 決定どおり通知＋継続利用で、再同意ゲートは出さない。
// terms-2026-12-20: 本体 #2103（第16条の賠償上限・第6条の助言実施の自己責任・
// 附則の経過措置）。効力発生日は 2027-01-18（日本時間）で、周知開始（掲載と
// ベル通知の遅い方）は 2027-01-04 までに行うことが条件。間に合わない場合は
// デプロイ・通知の前に効力発生日を後ろへ移すこと。ガイドライン・プライバシーは
// 本文を変えていないため版を上げない。
// terms-2026-12-20b: 本体 #2088（紹介した方も紹介された方も20%OFF）。同日版 terms-2026-12-20（#2103）と区別するため枝番にする。最終更新日は2026年12月20日。
// terms-2026-12-21: 本体 #2122（第4条に海外コーチは18歳以上のみを追記し、実装と規約を一致させる）。
// 効力発生日は 2027-01-18（日本時間）で、周知開始（掲載とベル通知の遅い方）は
// 2027-01-04 までに行うことが条件。間に合わない場合はデプロイ・通知の前に
// 効力発生日を後ろへ移すこと。最終更新日は2026年12月21日。
// terms-2026-12-21b: 本体 #2135（規約第2条の米国ON前文面を現行の対象地域表現に
// 合わせる実態是正。特商法表示も同文面に揃える）。同日版 terms-2026-12-21
// （#2122）と区別するため枝番にする。最終更新日は2026年12月21日のまま。
// 米国版は本文無変更のため据え置く。ベル送信はせず、効力はデプロイ時から。
// terms-2026-12-21c: 本体 #2137（第3条に登録年齢は日本13歳以上・米国18歳以上、
// 第5条にコーチ登録は国内外18歳以上を明記）。実態合わせと新規条件の明記のため
// 効力はデプロイ時から、ベル送信はしない（運営者決定2026-12-21）。最終更新日は2026年12月21日。
// terms-2026-12-21d: 本体 #2142（紹介クーポンはコーチの回答返却時点で有効化し、
// 回答期限48時間の経過待ちを廃止）。利用者に有利な変更のため効力はデプロイ時から、
// ベル送信はしない（運営者決定2026-12-21）。最終更新日は2026年12月21日。
// terms-2026-12-23: 本体 #2285（プレミアムを動画単位に変更。テーマ／グループと
// まとめを廃止し、動画ごとに記入欄と回答欄を持つ。変更前の依頼は購入時の形のまま）。
// 最終更新日は2026年12月23日。
// terms-2026-12-23b・guidelines-2026-12-23・privacy-2026-12-23: 本体 #2316（2026-12-23 法務点検の確定範囲）。
// 同日版 terms-2026-12-23 と区別するため規約は枝番。最終更新日は3文書とも2026年12月23日。
// 周知はお知らせ＋継続利用で、再同意ゲートとベル送信はしない（API の document_consent.go と同じ）。
// terms-2026-12-23c: #2337 第7条に書面交付・相談窓口と報復禁止を追記。規約ページ掲載のみで、掲載日から14日後に効力発生。
export const documentConsentVersions = {
  terms: "terms-2026-12-23c",
  guidelines: "guidelines-2026-12-23",
  privacy: "privacy-2026-12-24",
} as const;

export type DocumentConsentVersions = Record<keyof typeof documentConsentVersions, string>;
const metadataKey = "document_consent_versions";
const storageKey = "tracktalk-document-consent";
const maxAgeMs = 60 * 60 * 1000;

function versionsFrom(value: unknown): DocumentConsentVersions | null {
  if (!value || typeof value !== "object") return null;
  const versions = value as Record<string, unknown>;
  return Object.keys(documentConsentVersions).every((key) => typeof versions[key] === "string" && versions[key] !== "")
    ? { terms: versions.terms as string, guidelines: versions.guidelines as string, privacy: versions.privacy as string }
    : null;
}

export function currentDocumentConsent(versions: DocumentConsentVersions | null) {
  return versions !== null && (Object.keys(documentConsentVersions) as (keyof DocumentConsentVersions)[])
    .every((key) => versions[key] === documentConsentVersions[key]);
}

export function documentConsentMetadata() {
  return { [metadataKey]: { ...documentConsentVersions } };
}

export function signupDocumentConsentVersions(metadata: Record<string, unknown> | null | undefined) {
  return versionsFrom(metadata?.[metadataKey]);
}

export function rememberDocumentConsent(now = Date.now()) {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify({ versions: documentConsentVersions, expires: now + maxAgeMs }));
  } catch { /* Without storage, show the consent screen. */ }
}

export function takeDocumentConsent(now = Date.now()): DocumentConsentVersions | null {
  try {
    const stored = sessionStorage.getItem(storageKey);
    sessionStorage.removeItem(storageKey);
    if (!stored) return null;
    const value = JSON.parse(stored);
    return typeof value.expires === "number" && value.expires > now ? versionsFrom(value.versions) : null;
  } catch { return null; }
}

// 米国居住者向けの US 規約・プライバシー・CHDPP の版（US配線 A03）。
// 登録画面で同意した版をアカウントのメタデータとタブ保存に残し、
// 初回ログイン時に /v1/me/consents/documents へ一緒に送って記録する。
export const usDocumentConsentVersions = {
  terms: usLegalVersions.terms,
  privacy: usLegalVersions.privacy,
  consumerHealthData: usLegalVersions.consumerHealthData,
} as const;

export type UsDocumentConsentVersions = Record<keyof typeof usDocumentConsentVersions, string>;
const usMetadataKey = "us_document_consent_versions";
const usStorageKey = "tracktalk-us-document-consent";

function usVersionsFrom(value: unknown): UsDocumentConsentVersions | null {
  if (!value || typeof value !== "object") return null;
  const versions = value as Record<string, unknown>;
  return Object.keys(usDocumentConsentVersions).every((key) => typeof versions[key] === "string" && versions[key] !== "")
    ? { terms: versions.terms as string, privacy: versions.privacy as string, consumerHealthData: versions.consumerHealthData as string }
    : null;
}

export function currentUsDocumentConsent(versions: UsDocumentConsentVersions | null) {
  return versions !== null && (Object.keys(usDocumentConsentVersions) as (keyof UsDocumentConsentVersions)[])
    .every((key) => versions[key] === usDocumentConsentVersions[key]);
}

export function usDocumentConsentMetadata() {
  return { [usMetadataKey]: { ...usDocumentConsentVersions } };
}

export function signupUsDocumentConsentVersions(metadata: Record<string, unknown> | null | undefined) {
  return usVersionsFrom(metadata?.[usMetadataKey]);
}

export function rememberUsDocumentConsent(now = Date.now()) {
  try {
    sessionStorage.setItem(usStorageKey, JSON.stringify({ versions: usDocumentConsentVersions, expires: now + maxAgeMs }));
  } catch { /* Without storage, show the consent screen. */ }
}

export function takeUsDocumentConsent(now = Date.now()): UsDocumentConsentVersions | null {
  try {
    const stored = sessionStorage.getItem(usStorageKey);
    sessionStorage.removeItem(usStorageKey);
    if (!stored) return null;
    const value = JSON.parse(stored);
    return typeof value.expires === "number" && value.expires > now ? usVersionsFrom(value.versions) : null;
  } catch { return null; }
}
