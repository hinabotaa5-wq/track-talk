import type { ReviewAnnotationPhoto } from "@/lib/types";

// コーチ回答の下書き（本体 #2092）。保存先はこの端末の localStorage だけ（サーバーには送らない）。
// 保持期間は最後の入力から7日。注釈写真は未添付のまま48時間でサーバー側の日次掃除が消すため、
// 写真の参照は保存から48時間を過ぎたら復元時に落とす（本文は残す）。
// 送信が成功したら呼び出し側が clearCoachAnswerDraft で破棄する。
// ログアウト・退会では sign-out.ts の個人キー掃除（この接頭辞）が消す。

export const coachAnswerDraftPrefix = "coach-answer-draft:";
export const coachAnswerDraftTTLms = 7 * 24 * 60 * 60 * 1000;
export const coachAnswerDraftPhotoTTLms = 48 * 60 * 60 * 1000;

export type CoachAnswerDraftKind = "standard" | "premium";

export type StandardAnswerDraft = {
  good: string;
  fix1: string;
  drill: string;
  hitokoto: string;
  offerBodies: string[];
  photos: ReviewAnnotationPhoto[];
};

export type PremiumAnswerDraft = {
  sections: Record<number, string>;
  summary: string;
  photos: Record<number, ReviewAnnotationPhoto[]>;
};

type StoredDraft<T> = T & {
  v: 1;
  kind: CoachAnswerDraftKind;
  savedAt: number;
  photosSavedAt: number;
};

export function coachAnswerDraftKey(requestId: string, kind: CoachAnswerDraftKind): string {
  return `${coachAnswerDraftPrefix}${requestId}:${kind}`;
}

function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

function photoIds(kind: CoachAnswerDraftKind, draft: StandardAnswerDraft | PremiumAnswerDraft): string[] {
  const lists = kind === "standard"
    ? [(draft as StandardAnswerDraft).photos ?? []]
    : Object.values((draft as PremiumAnswerDraft).photos ?? {});
  return lists.flatMap((list) => (Array.isArray(list) ? list.map((photo) => photo?.id).filter((id): id is string => typeof id === "string") : [])).sort();
}

export function loadCoachAnswerDraft<T extends StandardAnswerDraft | PremiumAnswerDraft>(
  requestId: string,
  kind: CoachAnswerDraftKind,
  now = Date.now(),
): T | null {
  const store = storage();
  if (!store) return null;
  const key = coachAnswerDraftKey(requestId, kind);
  try {
    const raw = store.getItem(key);
    if (!raw) return null;
    const parsed = JSON.parse(raw) as StoredDraft<T>;
    if (parsed?.v !== 1 || parsed.kind !== kind || typeof parsed.savedAt !== "number" || now - parsed.savedAt > coachAnswerDraftTTLms) {
      store.removeItem(key);
      return null;
    }
    const { photosSavedAt, ...draft } = parsed;
    delete (draft as Partial<StoredDraft<T>>).v;
    delete (draft as Partial<StoredDraft<T>>).kind;
    delete (draft as Partial<StoredDraft<T>>).savedAt;
    // 未添付の注釈写真は48時間で消えるので、古い参照は復元しない（送信時の選び直しエラーを避ける）。
    if (typeof photosSavedAt !== "number" || now - photosSavedAt > coachAnswerDraftPhotoTTLms) {
      if (kind === "standard") (draft as unknown as StandardAnswerDraft).photos = [];
      else (draft as unknown as PremiumAnswerDraft).photos = {};
    }
    return draft as unknown as T;
  } catch {
    try {
      store.removeItem(key);
    } catch {
      // 消せなくても復元しない。
    }
    return null;
  }
}

export function saveCoachAnswerDraft<T extends StandardAnswerDraft | PremiumAnswerDraft>(
  requestId: string,
  kind: CoachAnswerDraftKind,
  draft: T,
  now = Date.now(),
): void {
  const store = storage();
  if (!store) return;
  const key = coachAnswerDraftKey(requestId, kind);
  try {
    // 写真が変わっていなければ、写真の保存時刻は最初の保存のままにする（48時間の掃除とずらさない）。
    let photosSavedAt = now;
    const raw = store.getItem(key);
    if (raw) {
      const prev = JSON.parse(raw) as StoredDraft<T>;
      if (prev?.v === 1 && prev.kind === kind && typeof prev.photosSavedAt === "number"
        && photoIds(kind, prev).join("\n") === photoIds(kind, draft).join("\n")) {
        photosSavedAt = prev.photosSavedAt;
      }
    }
    const stored: StoredDraft<T> = { ...draft, v: 1, kind, savedAt: now, photosSavedAt };
    store.setItem(key, JSON.stringify(stored));
  } catch {
    // 保存できない端末（容量・プライベートモード等）でも記入は続けられるようにする。
  }
}

export function clearCoachAnswerDraft(requestId: string, kind?: CoachAnswerDraftKind): void {
  const store = storage();
  if (!store) return;
  try {
    if (kind) store.removeItem(coachAnswerDraftKey(requestId, kind));
    else {
      store.removeItem(coachAnswerDraftKey(requestId, "standard"));
      store.removeItem(coachAnswerDraftKey(requestId, "premium"));
    }
  } catch {
    // 消せなくても送信・遷移は止めない。
  }
}
