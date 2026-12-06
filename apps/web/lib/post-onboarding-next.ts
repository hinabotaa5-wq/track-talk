import { mustCompleteProfile } from "./profile-gate";
import { safeNextPath } from "./safe-next";

const storageKey = "post-onboarding-next:v1";
const ttlMs = 24 * 60 * 60 * 1000;
const incompleteProfile = { nickname: null, birth_year_known: false };

function validPath(raw: unknown) {
  if (typeof raw !== "string") return null;
  const path = safeNextPath(raw);
  if (path === "/" || path === "/coaching" || path.startsWith("//")) return null;
  const [pathname] = path.split(/[?#]/, 1);
  return mustCompleteProfile(pathname, incompleteProfile) ? path : null;
}

export function rememberPostOnboardingNext(raw: string | null | undefined) {
  try {
    const path = validPath(raw);
    if (!path) return;
    // 確認メールを同じブラウザの別タブで開いても引き継ぐ。
    window.localStorage.setItem(storageKey, JSON.stringify({ path, expiresAt: Date.now() + ttlMs }));
  } catch {
    // 保存できなくてもオンボーディングは続ける。
  }
}

export function takePostOnboardingNext() {
  try {
    const storage = window.localStorage;
    let raw: string | null;
    try {
      raw = storage.getItem(storageKey);
    } finally {
      storage.removeItem(storageKey);
    }
    if (!raw) return null;
    const saved = JSON.parse(raw);
    if (!Number.isFinite(saved?.expiresAt) || saved.expiresAt <= Date.now()) return null;
    return validPath(saved.path);
  } catch {
    return null;
  }
}
