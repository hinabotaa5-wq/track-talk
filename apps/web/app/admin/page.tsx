"use client";

import { PageLoading } from "@/components/page-loading";

import { AdminStatsView } from "@/components/admin-stats";
import { AnnouncementsAdmin } from "@/components/announcements-admin";
import { CoachAvatar, uploadImageFile } from "@/components/coach-photo";
import { CoachSnsEntry } from "@/components/coach-sns-entry";
import { CoachingContractsAdmin } from "@/components/coaching-admin";
import { PayoutsAdmin } from "@/components/coach-payouts";
import { useAuth } from "@/components/auth-provider";
import { MeetSessionsAdmin } from "@/components/meet-sessions-admin";
import { ReportHideActions, hideTargets } from "@/components/report-hide-actions";
import { ViewSwitch } from "@/components/view-switch";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { apiFetch, ApiRequestError } from "@/lib/api";
import { useConfirm } from "@/components/confirm-dialog";
import { fetchAllPages } from "@/lib/paging";
import { formatDateTime, formatYen } from "@/lib/format";
import { coachEventLabels, coachStatusLabels, coachTierLabels } from "@/lib/coach-recruit";
import { countryFlagEmoji } from "@/lib/coach-display";
import { coachingEnabled } from "@/lib/features";
import { payoutAccountStatus, payoutAccountStatusLabels } from "@/lib/payout-account-status";
import { productKindLabels } from "@/lib/product";
import type {
  AdminCoachApplication,
  AdminInquiry,
  AdminReport,
  BestRecordDisplay,
  CoachProbationResponse,
  CoachStatus,
  DemoCode,
  Meta,
  Product,
} from "@/lib/types";
import { inquiryCategoryLabels } from "@/lib/validators";
import { L } from "@/lib/i18n";
import { Bell, Box, ChevronDown, ChevronRight, CreditCard, FileText, Flag, LayoutGrid, Mail, MessageCircle, PersonStanding, Trophy, UserRound, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useCallback, useEffect, useId, useRef, useState } from "react";

const reasonLabels: Record<AdminReport["reason"], string> = {
  spam: "スパム",
  harassment: "嫌がらせ",
  misinfo: "誤情報",
  other: "その他",
};

const statusLabels: Record<AdminReport["status"], string> = {
  open: "未対応",
  reviewed: "確認済み",
  actioned: "対応済み",
  dismissed: "却下",
};

const targetLabels: Record<AdminReport["target_type"], string> = {
  post: "投稿",
  comment: "コメント",
  injury_note: "ケガ部の一言",
  review_response: "添削の返答",
  coaching_message: "パーソナル指導のやりとり",
  coaching_consultation: "追加相談",
  practice_rating: "練習の評価のひとこと",
};

const perPage = 20;

type Tab = "reports" | "feedback" | "contact" | "requests" | "products" | "coaches" | "personal" | "payouts" | "meets" | "stats" | "announce";

function useAdminList<T>(path: string, key: "reports" | "inquiries", enabled: boolean, token: string | null) {
  // ページごとに持つ。トークンの更新で同じページを読み直しても、行が二重に足されない。
  const [pages, setPages] = useState<Record<number, T[]>>({});
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [error, setError] = useState("");
  const [loadedPage, setLoadedPage] = useState(0);

  useEffect(() => {
    if (!enabled || !token) return;
    let cancelled = false;
    apiFetch<Record<string, unknown> & { meta: Meta }>(`${path}${path.includes("?") ? "&" : "?"}page=${page}&per_page=${perPage}`, { token })
      .then((d) => {
        if (cancelled) return;
        const rows = (d[key] as T[] | undefined) ?? [];
        setPages((current) => (page === 1 ? { 1: rows } : { ...current, [page]: rows }));
        setTotal(d.meta.total);
        setError("");
        setLoadedPage(page);
      })
      .catch(() => {
        if (cancelled) return;
        setError("取得に失敗しました");
        setLoadedPage(page);
      });
    return () => {
      cancelled = true;
    };
  }, [path, key, enabled, token, page]);

  const loading = enabled && loadedPage < page;
  const items = Object.keys(pages)
    .map(Number)
    .sort((a, b) => a - b)
    .flatMap((n) => pages[n]);
  return { items, total, error, loading, more: items.length < total, loadMore: () => setPage((p) => p + 1) };
}

function ProductLinkEditor({
  product,
  onSave,
}: {
  product: Product;
  onSave: (next: { product_url: string; discontinued: boolean }) => void;
}) {
  const [url, setUrl] = useState(product.product_url);
  const [discontinued, setDiscontinued] = useState(product.discontinued);
  const dirty = url !== product.product_url || discontinued !== product.discontinued;
  return (
    <div className="flex flex-wrap items-center gap-2">
      <Input
        className="min-w-0 flex-1"
        value={url}
        maxLength={500}
        placeholder="公式ページURL（https）"
        aria-label="公式ページURL"
        onChange={(e) => setUrl(e.target.value)}
      />
      <label className="flex items-center gap-1 text-xs text-slate-200">
        <input type="checkbox" checked={discontinued} onChange={(e) => setDiscontinued(e.target.checked)} />
        旧モデル
      </label>
      <Button
        type="button"
        disabled={!dirty}
        onClick={() => onSave({ product_url: url.trim(), discontinued })}
        className="px-3 py-1.5 text-xs"
      >
        保存
      </Button>
    </div>
  );
}

function ProductsAdmin({ token }: { token: string | null }) {
  const [kind, setKind] = useState<"shoe" | "spike">("shoe");
  const [brand, setBrand] = useState("");
  const [name, setName] = useState("");
  const [imageUrl, setImageUrl] = useState("");
  const [productUrl, setProductUrl] = useState("");
  const [products, setProducts] = useState<Product[]>([]);
  const [message, setMessage] = useState("");
  const [pending, setPending] = useState(false);

  // 種類を素早く切り替えたとき、古い種類の応答が後から返って一覧を上書きしないよう、最新の読み込みだけ反映する。
  const loadSeq = useRef(0);
  const load = useCallback(async () => {
    const seq = ++loadSeq.current;
    try {
      const { items } = await fetchAllPages(async (page) => {
        const d = await apiFetch<{ products: Product[]; meta: Meta }>(`/v1/products?kind=${kind}&page=${page}&per_page=50`);
        return { items: d.products ?? [], total: d.meta.total };
      });
      if (seq === loadSeq.current) setProducts(items);
    } catch {
      if (seq === loadSeq.current) setMessage("取得に失敗しました");
    }
  }, [kind]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  async function add(e: React.FormEvent) {
    e.preventDefault();
    if (pending) return;
    setPending(true);
    setMessage("");
    try {
      await apiFetch("/v1/admin/products", {
        method: "POST",
        token,
        body: JSON.stringify({ kind, brand, name, image_url: imageUrl, product_url: productUrl }),
      });
      setBrand("");
      setName("");
      setImageUrl("");
      setProductUrl("");
      setMessage("登録しました");
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "登録できませんでした");
    } finally {
      setPending(false);
    }
  }

  async function save(p: Product, next: { product_url: string; discontinued: boolean }) {
    try {
      await apiFetch(`/v1/admin/products/${p.id}`, { method: "PATCH", token, body: JSON.stringify(next) });
      setMessage("更新しました");
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "更新できませんでした");
    }
  }

  async function hide(id: string) {
    if (!confirm("この商品を非表示にしますか？")) return;
    try {
      await apiFetch(`/v1/admin/products/${id}/hide`, { method: "POST", token });
      await load();
    } catch {
      setMessage("非表示にできませんでした");
    }
  }

  return (
    <div className="space-y-4">
      <form onSubmit={add} className="space-y-3 rounded-xl border border-white/20 glass bg-white/10 p-3">
        <ViewSwitch
          label="商品の種類"
          layoutId="admin-product-kind-pill"
          views={(["shoe", "spike"] as const).map((k) => ({ id: k, label: productKindLabels[k] }))}
          current={kind}
          onSelect={setKind}
        />
        <label className="block text-sm">
          ブランド
          <Input className="mt-1" value={brand} maxLength={60} onChange={(e) => setBrand(e.target.value)} required />
        </label>
        <label className="block text-sm">
          商品名
          <Input className="mt-1" value={name} maxLength={120} onChange={(e) => setName(e.target.value)} required />
        </label>
        <label className="block text-sm">
          画像URL（https、任意）
          <Input className="mt-1" value={imageUrl} maxLength={500} onChange={(e) => setImageUrl(e.target.value)} />
        </label>
        <label className="block text-sm">
          公式ページURL（https、任意）
          <Input className="mt-1" value={productUrl} maxLength={500} onChange={(e) => setProductUrl(e.target.value)} />
        </label>
        <Button type="submit" disabled={pending}>
          {pending ? "登録中..." : "商品を登録"}
        </Button>
        {message ? <p className="text-sm text-slate-200">{message}</p> : null}
      </form>
      <ul className="space-y-2">
        {products.map((p) => (
          <li key={p.id} className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
            <div className="flex items-center justify-between gap-3">
              <span>
                {p.brand} {p.name}
                {p.discontinued ? <span className="ml-2 text-xs text-amber-300">旧モデル</span> : null}
                <span className="ml-2 text-xs text-slate-300">レビュー{p.review_count}件</span>
              </span>
              <Button type="button" variant="danger" onClick={() => hide(p.id)} className="shrink-0 px-3 py-1.5 text-xs">
                非表示
              </Button>
            </div>
            <ProductLinkEditor product={p} onSave={(next) => save(p, next)} />
          </li>
        ))}
      </ul>
    </div>
  );
}

// フォーム添削のデモの招待コード。決済ができるまでは、コードを入れた人だけが依頼できる。
function DemoCodesAdmin({ token }: { token: string | null }) {
  const [codes, setCodes] = useState<DemoCode[]>([]);
  const [message, setMessage] = useState("");

  const load = useCallback(async () => {
    try {
      const d = await apiFetch<{ codes: DemoCode[] }>("/v1/admin/coaching/demo-codes", { token });
      setCodes(d.codes ?? []);
    } catch {
      setMessage("取得に失敗しました");
    }
  }, [token]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  async function create() {
    try {
      const created = await apiFetch<DemoCode>("/v1/admin/coaching/demo-codes", { method: "POST", token });
      setCodes((current) => [created, ...current]);
      setMessage("");
    } catch {
      setMessage("作れませんでした");
    }
  }

  return (
    <section className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-sm font-semibold">添削デモの招待コード</h2>
        <Button type="button" onClick={() => void create()} className="px-3 py-1.5 text-xs">
          コードを作る
        </Button>
      </div>
      <p className="text-xs text-slate-300">1つのコードは1人だけが使えます。相手に送り、「スタンダードを申し込む」の画面で入れてもらいます。</p>
      {message ? <p className="text-sm text-slate-200">{message}</p> : null}
      <ul className="space-y-1 text-sm">
        {codes.map((c) => (
          <li key={c.code} className="flex items-center justify-between gap-3">
            <span className="font-mono tracking-wider">{c.code}</span>
            <span className="text-xs text-slate-300">
              {c.used_at ? `使用済み · ${c.used_by_nickname ?? "名前なし"} · ${formatDateTime(c.used_at)}` : "未使用"}
            </span>
          </li>
        ))}
      </ul>
    </section>
  );
}

// 試用期間: 各コーチの最初の10本の返答を運営が読み、問題があれば隠す。
// 一覧は増えるほど長くなるので、初期状態は閉じて見出しに件数だけ出す（本体 #1545）。
function CoachProbationAdmin({ token }: { token: string | null }) {
  const [items, setItems] = useState<CoachProbationResponse[]>([]);
  const [message, setMessage] = useState("");
  const [open, setOpen] = useState(false);
  const panelID = useId();

  const load = useCallback(async () => {
    try {
      const d = await apiFetch<{ responses: CoachProbationResponse[] }>("/v1/admin/coaching/probation", { token });
      setItems(d.responses ?? []);
    } catch {
      setMessage("取得に失敗しました");
    }
  }, [token]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  async function hide(id: string) {
    if (!confirm("この返答を利用者から見えなくしますか？")) return;
    try {
      await apiFetch(`/v1/admin/coaching/responses/${id}/hide`, { method: "POST", token });
      setMessage("非表示にしました");
      await load();
    } catch {
      setMessage("非表示にできませんでした");
    }
  }

  return (
    <section className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3">
      <h2 className="text-sm font-semibold">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={panelID}
          onClick={() => setOpen((current) => !current)}
          className="flex w-full items-center justify-between gap-2 text-left"
          data-testid="probation-toggle"
        >
          <span>試用期間の返答（各コーチの最初の10本）· {items.length}件</span>
          <ChevronDown aria-hidden="true" className={`size-4 shrink-0 transition-transform ${open ? "rotate-180" : ""}`} />
        </button>
      </h2>
      {/* 取得失敗・非表示の結果は閉じていても見えるよう、開閉の外に置く。 */}
      {message ? <p className="text-sm text-slate-200">{message}</p> : null}
      {/* 閉じている間は中身を描画しない。開いた後の表示内容は従来のまま。 */}
      <div id={panelID} hidden={!open} className="space-y-2">
        {open ? (
          <>
            {items.length === 0 ? <p className="text-sm text-slate-300">まだありません</p> : null}
            <ul className="space-y-3">
              {items.map((r) => (
                <li key={r.request_id} className="space-y-1 border-t border-white/10 pt-2 text-sm">
                  <p className="text-xs text-slate-300">
                    {r.coach_nickname ?? "名前なし"} · {r.nth}本目 · {coachTierLabels[r.tier]} · {coachEventLabels[r.event]} ·{" "}
                    {formatDateTime(r.created_at)}
                    {r.hidden_at ? " · 非表示済み" : ""}
                  </p>
                  {r.plan === "premium" ? (
                    <>
                      {/* プレミアムの返答は、グループごとの記入とまとめで出す（本体 #1288）。スタンダードの欄は null。 */}
                      {(r.sections ?? []).map((sec) => (
                        <p key={sec.group_position} className="whitespace-pre-wrap">
                          {sec.title}: {sec.body}
                        </p>
                      ))}
                      {r.summary ? <p className="whitespace-pre-wrap">まとめ: {r.summary}</p> : null}
                    </>
                  ) : (
                    <>
                      <p className="whitespace-pre-wrap">良い点: {r.good_point}</p>
                      {(r.fix_points ?? []).map((f, i) => (
                        <p key={i} className="whitespace-pre-wrap">
                          改善点{(r.fix_points ?? []).length > 1 ? i + 1 : ""}: {f}
                        </p>
                      ))}
                      {/* 回答の型は本体 #1067 の4項目。キュー・成功の目安・次に撮る動画は 2026-11-25 の型（本体 #1013）の返答だけにあるので、値があるときだけ出す。 */}
                      {r.cue ? <p className="whitespace-pre-wrap">キュー: {r.cue}</p> : null}
                      <p className="whitespace-pre-wrap">おすすめのドリル: {r.drill}</p>
                      {r.success_criteria ? <p className="whitespace-pre-wrap">成功の目安: {r.success_criteria}</p> : null}
                      {r.next_video ? <p className="whitespace-pre-wrap">次に撮る動画: {r.next_video}</p> : null}
                      {/* 第4項目（hitokoto 列を流用）。審査で見えるように出す。無い返答は出さない。 */}
                      {r.hitokoto ? <p className="whitespace-pre-wrap">コーチなら明日から何をするか: {r.hitokoto}</p> : null}
                    </>
                  )}
                  {/* 追加項目（本体 #1086 補足 S8）。タイトル＋本文で出し、運営に見えない形にしない。 */}
                  {(r.offer_items ?? []).map((item, i) => (
                    <p key={`${i}-${item.title}`} className="whitespace-pre-wrap break-words" data-testid="probation-offer-item">{item.title}: {item.body}</p>
                  ))}
                  {r.clarification ? <p className="whitespace-pre-wrap">補足: {r.clarification}</p> : null}
                  {r.hidden_at ? null : (
                    <Button type="button" variant="danger" onClick={() => void hide(r.request_id)} className="px-3 py-1.5 text-xs">
                      非表示にする
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          </>
        ) : null}
      </div>
    </section>
  );
}

// コーチの応募の審査。審査中の応募を承認か見送りにし、承認済みのコーチを止めたり戻したりする。
function CoachesAdmin({ token }: { token: string | null }) {
  const confirmDialog = useConfirm();
  const [status, setStatus] = useState<CoachStatus>("pending");
  const [items, setItems] = useState<AdminCoachApplication[]>([]);
  const [total, setTotal] = useState(0);
  const [message, setMessage] = useState("");

  const load = useCallback(async () => {
    try {
      const all = await fetchAllPages(async (page) => {
        const d = await apiFetch<{ applications: AdminCoachApplication[]; meta: Meta }>(
          `/v1/admin/coach-applications?status=${status}&page=${page}&per_page=50`,
          { token },
        );
        return { items: d.applications ?? [], total: d.meta.total };
      });
      setItems(all.items);
      setTotal(all.total);
    } catch {
      setMessage("取得に失敗しました");
    }
  }, [status, token]);

  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void load();
  }, [load]);

  async function review(a: AdminCoachApplication, action: "approve" | "reject") {
    const label = action === "approve" ? "承認" : "見送り";
    if (!confirm(`この応募を${label}にしますか？`)) return;
    try {
      await apiFetch(`/v1/admin/coach-applications/${a.profile_id}/${action}`, { method: "POST", token });
      setMessage(`${label}にしました`);
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : `${label}にできませんでした`);
    }
  }

  async function removePhoto(a: AdminCoachApplication) {
    const confirmed = await confirmDialog({
      title: "本当に写真を外しますか？",
      body: "この操作は取り消せません。コーチ本人は写真を再登録できます。",
      confirmLabel: "写真を外す",
      cancelLabel: "キャンセル",
    });
    if (!confirmed) return;
    try {
      await apiFetch(`/v1/admin/coaching/coaches/${a.profile_id}/photo`, { method: "DELETE", token });
      setMessage("写真を外しました");
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "外せませんでした");
    }
  }

  async function setSuspended(a: AdminCoachApplication, action: "suspend" | "resume") {
    const question =
      action === "suspend"
        ? "このコーチを止めますか？添削・相談・パーソナル指導などコーチの操作がすぐにできなくなり、返事待ちの打診は断った扱いになります。止めているあいだは報酬を送金しません。"
        : "このコーチを承認済みに戻しますか？受付はコーチが自分で入れ直します。";
    if (!confirm(question)) return;
    const label = action === "suspend" ? "止めました" : "戻しました";
    try {
      await apiFetch(`/v1/admin/coaching/coaches/${a.profile_id}/${action}`, { method: "POST", token });
      setMessage(label);
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "できませんでした");
    }
  }

  async function endRegistration(a: AdminCoachApplication) {
    if (
      !confirm(
        "このコーチを承認済みに戻さないまま、登録を終えますか？本人確認が済んでいることを確かめてから実行してください。止めているあいだ保留していた報酬は、次の月次送金で最低額に届かなくても精算して送ります。終えたあとは戻せません。",
      )
    )
      return;
    try {
      await apiFetch(`/v1/admin/coaching/coaches/${a.profile_id}/end`, { method: "POST", token });
      setMessage("登録を終えました");
      await load();
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "できませんでした");
    }
  }

  // コーチの国を設定する（本体 #932）。国は運営だけが設定し、一覧の名前の前の国旗に使う。
  async function setCountry(a: AdminCoachApplication, code: string) {
    try {
      const d = await apiFetch<{ application: { country_code: string } }>(`/v1/admin/coaching/coaches/${a.profile_id}/country`, {
        method: "POST",
        token,
        body: JSON.stringify({ country_code: code }),
      });
      setItems((current) => current.map((x) => (x.profile_id === a.profile_id ? { ...x, country_code: d.application.country_code } : x)));
      setMessage("国を設定しました");
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "国を設定できませんでした");
    }
  }

  // コーチの記録ピルの表示モードを設定する（本体 #1191）。運営だけが設定する。
  async function setBestRecordDisplay(a: AdminCoachApplication, mode: BestRecordDisplay) {
    try {
      const d = await apiFetch<{ application: { best_record_display: BestRecordDisplay } }>(`/v1/admin/coaching/coaches/${a.profile_id}/best-record-display`, {
        method: "POST",
        token,
        body: JSON.stringify({ best_record_display: mode }),
      });
      setItems((current) => current.map((x) => (x.profile_id === a.profile_id ? { ...x, best_record_display: d.application.best_record_display } : x)));
      setMessage("記録の表示を設定しました");
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "記録の表示を設定できませんでした");
    }
  }

  // コーチの特集指定と並び順を設定する（本体 #1193）。運営だけが設定し、再デプロイなしで公開面に反映される。
  async function setFeatured(a: AdminCoachApplication, isFeatured: boolean, order: number | null) {
    try {
      const d = await apiFetch<{ application: { is_featured: boolean; featured_order: number | null } }>(`/v1/admin/coaching/coaches/${a.profile_id}/featured`, {
        method: "POST",
        token,
        body: JSON.stringify(isFeatured ? { is_featured: true, featured_order: order } : { is_featured: false }),
      });
      setItems((current) => current.map((x) => (x.profile_id === a.profile_id ? { ...x, is_featured: d.application.is_featured, featured_order: d.application.featured_order } : x)));
      setMessage("特集を設定しました");
    } catch (err) {
      setMessage(err instanceof Error ? err.message : "特集を設定できませんでした");
    }
  }

  // コーチの証拠リンク・証拠画像を設定・解除する（本体 #1413）。運営だけが設定し、特集ページの SNS 行と写真列の左端に出る。
  // 応答の application（coachProfileJSON）で一覧の行を更新する。2項目とも全置換（空・null で解除）。
  async function setProof(a: AdminCoachApplication, proofURL: string, imagePublicID: string | null): Promise<boolean> {
    try {
      const d = await apiFetch<{ application: { proof_url: string; proof_image_url: string } }>(`/v1/admin/coaching/coaches/${a.profile_id}/proof`, {
        method: "POST",
        token,
        body: JSON.stringify({ proof_url: proofURL, proof_image_public_id: imagePublicID }),
      });
      setItems((current) =>
        current.map((x) =>
          x.profile_id === a.profile_id
            ? { ...x, proof_url: d.application.proof_url, proof_image_url: d.application.proof_image_url, proof_image_public_id: d.application.proof_image_url ? imagePublicID : null }
            : x,
        ),
      );
      setMessage("証拠を設定しました");
      return true;
    } catch (err) {
      if (err instanceof ApiRequestError && err.fields) setMessage(Object.values(err.fields).join(" "));
      else setMessage(err instanceof Error ? err.message : "証拠を設定できませんでした");
      return false;
    }
  }

  // コーチの写真（最大4枚）を全置換する（本体 #1456）。コーチ本人も自分の画面で変更できる（所有の区別はない）。
  // 応答の application（coachProfileJSON）の ids・URL で一覧の行を更新する。失敗時は行の値を変えない。
  async function setPhotos(a: AdminCoachApplication, ids: string[]): Promise<boolean> {
    try {
      const d = await apiFetch<{ application: { profile_photo_public_ids?: string[]; profile_photo_urls?: string[] } }>(
        `/v1/admin/coaching/coaches/${a.profile_id}/photos`,
        { method: "POST", token, body: JSON.stringify({ photo_public_ids: ids }) },
      );
      setItems((current) =>
        current.map((x) =>
          x.profile_id === a.profile_id
            ? { ...x, profile_photo_public_ids: d.application.profile_photo_public_ids ?? [], profile_photo_urls: d.application.profile_photo_urls ?? [] }
            : x,
        ),
      );
      setMessage("写真を設定しました");
      return true;
    } catch (err) {
      if (err instanceof ApiRequestError && err.fields) setMessage(Object.values(err.fields).join(" "));
      else setMessage(err instanceof Error ? err.message : "写真を設定できませんでした");
      return false;
    }
  }

  return (
    <div className="space-y-3">
      <DemoCodesAdmin token={token} />
      <CoachProbationAdmin token={token} />
      <div className="flex flex-wrap gap-2">
        {(["pending", "approved", "suspended", "rejected", "withdrawn", "ended"] as const).map((s) => (
          <button
            key={s}
            type="button"
            onClick={() => setStatus(s)}
            className={`rounded-full border px-4 py-1.5 text-sm ${status === s ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"}`}
          >
            {coachStatusLabels[s]}
            {status === s ? ` (${total})` : ""}
          </button>
        ))}
      </div>
      {message ? <p className="text-sm text-slate-200">{message}</p> : null}
      {items.length === 0 ? <p className="text-sm text-slate-200">まだありません</p> : null}
      <ul className="space-y-3">
        {items.map((a) => (
          <li key={a.profile_id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3 text-sm">
            <div className="flex items-center gap-3">
              <CoachAvatar url={a.photo_url} name={a.nickname} size={48} />
              <p className="text-xs text-slate-200">
                {coachTierLabels[a.tier]} · {a.nickname ?? "名前なし"} · 応募 {formatDateTime(a.applied_at)}
              </p>
            </div>
            {a.photo_url ? (
              <Button type="button" variant="danger" onClick={() => void removePhoto(a)} className="px-3 py-1.5 text-xs">
                写真を外す
              </Button>
            ) : null}
            <p>担当種目: {a.events.map((g) => coachEventLabels[g]).join("、")}</p>
            <p className="whitespace-pre-wrap">記録: {a.best_record}</p>
            <p className="whitespace-pre-wrap">成績や指導経験: {a.achievements}</p>
            {(a.sns_urls ?? []).length ? (
              <p className="space-y-1">
                <span className="block">SNS・ホームページ:</span>
                <span className="flex flex-wrap items-center gap-1.5">
                  {a.sns_urls.map((entry) => <CoachSnsEntry key={entry} value={entry} />)}
                </span>
              </p>
            ) : null}
            {a.hitokoto ? (
              <p className="whitespace-pre-wrap">ひとこと: {a.hitokoto}</p>
            ) : null}
            {/* 応募フォームの希望価格（本体 #1052）。承認は「コーチの価格申請」で行う。 */}
            {a.desired_standard_price_yen != null || a.desired_premium_price_yen != null ? (
              <p>
                {L("希望価格: スタンダード {v0} ／ プレミアム {v1}", {
                  v0: a.desired_standard_price_yen != null ? formatYen(a.desired_standard_price_yen) : L("未入力"),
                  v1: a.desired_premium_price_yen != null ? formatYen(a.desired_premium_price_yen) : L("未入力"),
                })}
                {" "}<Link href="/admin/coaching/prices" className="text-blue-300 underline">{L("価格申請の一覧へ")}</Link>
              </p>
            ) : null}
            <CoachCountryForm key={a.country_code} application={a} onSubmit={(code) => setCountry(a, code)} />
            <CoachBestRecordDisplayForm key={a.best_record_display ?? "best_record"} application={a} onSubmit={(mode) => setBestRecordDisplay(a, mode)} />
            <CoachFeaturedForm key={`${a.is_featured ?? false}-${a.featured_order ?? ""}`} application={a} onSubmit={(isFeatured, order) => setFeatured(a, isFeatured, order)} />
            <CoachProofForm key={`${a.proof_url ?? ""}-${a.proof_image_public_id ?? ""}`} application={a} token={token} onSubmit={(url, image) => setProof(a, url, image)} />
            <CoachGalleryAdminForm key={(a.profile_photo_public_ids ?? []).join(",")} application={a} token={token} onSubmit={(ids) => setPhotos(a, ids)} />
            {a.status === "approved" ? (
              <p className="text-xs text-slate-200">
                受け取り口座: {payoutAccountStatusLabels[payoutAccountStatus(a)]}
              </p>
            ) : null}
            {a.status === "approved" ? (
              <Button type="button" variant="danger" onClick={() => void setSuspended(a, "suspend")} className="px-3 py-1.5 text-xs">
                コーチを止める
              </Button>
            ) : null}
            {a.status === "suspended" ? (
              <Button type="button" variant="secondary" onClick={() => void setSuspended(a, "resume")} className="px-3 py-1.5 text-xs">
                承認済みに戻す
              </Button>
            ) : null}
            {a.status === "suspended" ? (
              <Button type="button" variant="danger" onClick={() => void endRegistration(a)} className="px-3 py-1.5 text-xs">
                戻さずに登録を終える（最終精算）
              </Button>
            ) : null}
            {a.status === "pending" ? (
              <div className="flex gap-4 pt-1">
                {a.photo_url ? (
                  <Button type="button" onClick={() => void review(a, "approve")} className="px-3 py-1.5 text-xs">
                    承認する
                  </Button>
                ) : (
                  <span className="text-xs text-amber-300">顔写真がないため、承認できません</span>
                )}
                <Button type="button" variant="danger" onClick={() => void review(a, "reject")} className="px-3 py-1.5 text-xs">
                  見送る
                </Button>
              </div>
            ) : null}
          </li>
        ))}
      </ul>
    </div>
  );
}

// コーチの国の表示と設定欄（本体 #932）。「コーチ」タブの応募行だけに出す。
function CoachCountryForm({ application, onSubmit }: { application: AdminCoachApplication; onSubmit: (code: string) => Promise<void> }) {
  const [code, setCode] = useState(application.country_code ?? "");
  const [busy, setBusy] = useState(false);
  const flag = countryFlagEmoji(application.country_code);
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        void onSubmit(code).finally(() => setBusy(false));
      }}
    >
      <span data-testid="coach-country">
        国: {application.country_code}
        {flag ? ` ${flag}` : ""}
      </span>
      <input
        aria-label="国コード"
        value={code}
        maxLength={2}
        onChange={(e) => setCode(e.target.value)}
        className="w-14 rounded-md border border-white/25 bg-white/10 px-2 py-1 text-sm uppercase"
      />
      <Button type="submit" variant="secondary" disabled={busy} className="px-3 py-1.5 text-xs">
        国を設定
      </Button>
    </form>
  );
}

// コーチの記録ピルの表示モードの表示と設定欄（本体 #1191）。「コーチ」タブの応募行だけに出す。
function CoachBestRecordDisplayForm({ application, onSubmit }: { application: AdminCoachApplication; onSubmit: (mode: BestRecordDisplay) => Promise<void> }) {
  const [mode, setMode] = useState<BestRecordDisplay>(application.best_record_display ?? "best_record");
  const [busy, setBusy] = useState(false);
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        void onSubmit(mode).finally(() => setBusy(false));
      }}
    >
      <span data-testid="coach-best-record-display">
        記録の表示: {application.best_record_display === "active_coach" ? "『現役コーチ』と表示" : "記録を表示"}
      </span>
      <label className="flex items-center gap-1">
        <input type="radio" name={`best-record-display-${application.profile_id}`} checked={mode === "best_record"} onChange={() => setMode("best_record")} />
        記録を表示
      </label>
      <label className="flex items-center gap-1">
        <input type="radio" name={`best-record-display-${application.profile_id}`} checked={mode === "active_coach"} onChange={() => setMode("active_coach")} />
        『現役コーチ』と表示
      </label>
      <Button type="submit" variant="secondary" disabled={busy} className="px-3 py-1.5 text-xs">
        表示を設定
      </Button>
    </form>
  );
}

// コーチの特集指定と並び順の表示と設定欄（本体 #1193）。「コーチ」タブの応募行だけに出す。
function CoachFeaturedForm({ application, onSubmit }: { application: AdminCoachApplication; onSubmit: (isFeatured: boolean, order: number | null) => Promise<void> }) {
  const [featured, setFeatured] = useState(application.is_featured ?? false);
  const [order, setOrder] = useState(application.featured_order != null ? String(application.featured_order) : "");
  const [busy, setBusy] = useState(false);
  return (
    <form
      className="flex flex-wrap items-center gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        void onSubmit(featured, featured ? Number(order) : null).finally(() => setBusy(false));
      }}
    >
      <span data-testid="coach-featured">
        特集: {application.is_featured ? `する（${application.featured_order}番目）` : "しない"}
      </span>
      <label className="flex items-center gap-1">
        <input type="checkbox" checked={featured} onChange={(e) => setFeatured(e.target.checked)} />
        特集にする
      </label>
      <input
        aria-label="特集の並び順"
        value={order}
        inputMode="numeric"
        onChange={(e) => setOrder(e.target.value)}
        className="w-14 rounded-md border border-white/25 bg-white/10 px-2 py-1 text-sm"
      />
      <Button type="submit" variant="secondary" disabled={busy} className="px-3 py-1.5 text-xs">
        特集を設定
      </Button>
    </form>
  );
}

// コーチの証拠リンク・証拠画像の表示と設定欄（本体 #1413）。「コーチ」タブの応募行だけに出す。コーチ本人の画面には置かない。
// 証拠画像は既存の署名付きアップロード（POST /v1/uploads/image）を運営者のトークンで使い、保存時に public_id を送る。
function CoachProofForm({
  application,
  token,
  onSubmit,
}: {
  application: AdminCoachApplication;
  token: string | null;
  onSubmit: (proofURL: string, imagePublicID: string | null) => Promise<boolean>;
}) {
  const [url, setURL] = useState(application.proof_url ?? "");
  const [imageID, setImageID] = useState<string | null>(application.proof_image_public_id ?? null);
  const [preview, setPreview] = useState(application.proof_image_url ?? "");
  const [picked, setPicked] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  async function pick(file: File | null) {
    if (!file) return;
    setBusy(true);
    setError("");
    try {
      const id = await uploadImageFile(file, token);
      setImageID(id);
      // 選んだファイルをその場で表示に使わず（ファイル由来の値を DOM に入れない）、保存後に API の証拠画像 URL で表示する。
      setPreview("");
      setPicked(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : "画像を上げられませんでした");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      data-testid="coach-proof-form"
      className="space-y-2 rounded-lg border border-white/15 p-2"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        void onSubmit(url.trim(), imageID).finally(() => setBusy(false));
      }}
    >
      <p data-testid="coach-proof">
        証拠リンク: {application.proof_url ? application.proof_url : "未設定"} ／ 証拠画像: {application.proof_image_url ? "設定済み" : "未設定"}
      </p>
      <input
        aria-label="証拠リンク"
        value={url}
        placeholder="https://worldathletics.org/athletes/…"
        onChange={(e) => setURL(e.target.value)}
        className="w-full rounded-md border border-white/25 bg-white/10 px-2 py-1 text-sm"
      />
      <div className="flex flex-wrap items-center gap-2">
        {preview ? (
          // eslint-disable-next-line @next/next/no-img-element
          <img src={preview} alt="証拠画像" className="h-16 w-auto rounded-md border border-white/15 object-contain" />
        ) : (
          <span className="text-xs text-slate-300">{picked ? "新しい証拠画像を選びました（保存で反映）" : "証拠画像なし"}</span>
        )}
        <label className="inline-flex cursor-pointer rounded-full bg-white/15 px-3 py-1.5 text-xs font-semibold text-slate-100">
          {preview || picked ? "証拠画像を変える" : "証拠画像を選ぶ"}
          <input
            type="file"
            aria-label="証拠画像"
            accept="image/jpeg,image/png,image/webp,image/heic,image/heif"
            className="sr-only"
            disabled={busy}
            onChange={(e) => {
              void pick(e.target.files?.[0] ?? null);
              e.target.value = "";
            }}
          />
        </label>
        {preview || picked ? (
          <Button type="button" variant="secondary" disabled={busy} onClick={() => { setImageID(null); setPreview(""); setPicked(false); }} className="px-3 py-1.5 text-xs">
            証拠画像を外す
          </Button>
        ) : null}
      </div>
      {error ? <p className="text-xs text-red-400">{error}</p> : null}
      <Button type="submit" variant="secondary" disabled={busy} className="px-3 py-1.5 text-xs">
        証拠を保存
      </Button>
      <p className="text-xs text-slate-300">リンクを空にして保存すると解除します。特集ページの SNS 欄の先頭（公式記録）と写真列の左端に出ます。</p>
    </form>
  );
}

// コーチの写真（最大4枚）の表示と設定欄（本体 #1456）。特集ページの写真列で証拠画像の右に並ぶ。
// 編集はローカルの並びだけを変え、「写真を保存」で全置換を送る。新しい写真は既存の署名付きアップロードを
// 運営者のトークンで使い、ファイル由来の値を DOM に入れない（プレビューは保存後に API の URL で出す）。
function CoachGalleryAdminForm({
  application,
  token,
  onSubmit,
}: {
  application: AdminCoachApplication;
  token: string | null;
  onSubmit: (ids: string[]) => Promise<boolean>;
}) {
  const savedIDs = application.profile_photo_public_ids ?? [];
  const savedURLs = application.profile_photo_urls ?? [];
  const [ids, setIDs] = useState<string[]>(savedIDs);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const urlOf = (id: string) => {
    const i = savedIDs.indexOf(id);
    return i >= 0 ? savedURLs[i] ?? "" : "";
  };
  const full = ids.length >= 4;

  async function pick(file: File | null) {
    if (!file) return;
    setBusy(true);
    setError("");
    try {
      const id = await uploadImageFile(file, token);
      setIDs((current) => (current.includes(id) || current.length >= 4 ? current : [...current, id]));
    } catch (err) {
      setError(err instanceof Error ? err.message : "写真を上げられませんでした");
    } finally {
      setBusy(false);
    }
  }

  return (
    <form
      data-testid="coach-gallery-admin-form"
      className="space-y-2 rounded-lg border border-white/15 p-2"
      onSubmit={(e) => {
        e.preventDefault();
        setBusy(true);
        void onSubmit(ids).finally(() => setBusy(false));
      }}
    >
      <p data-testid="coach-gallery-admin">写真: {savedIDs.length > 0 ? `${savedIDs.length}枚` : "写真なし"}</p>
      {ids.length > 0 ? (
        <ul className="flex flex-wrap gap-2">
          {ids.map((id, i) => {
            const url = urlOf(id);
            return (
              <li key={id} data-testid="coach-gallery-admin-item" className="flex flex-col items-center gap-1">
                {url ? (
                  // eslint-disable-next-line @next/next/no-img-element
                  <img src={url} alt={`写真${i + 1}`} className="size-16 rounded-md border border-white/15 object-cover" />
                ) : (
                  <span className="flex size-16 items-center justify-center rounded-md border border-dashed border-white/25 p-1 text-center text-[10px] text-slate-300">
                    新しい写真を選びました（保存で反映）
                  </span>
                )}
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setIDs((current) => current.filter((x) => x !== id))}
                  className="px-2 py-1 text-xs"
                >
                  削除
                </Button>
              </li>
            );
          })}
        </ul>
      ) : null}
      {full ? (
        <p className="text-xs text-amber-300">写真は4枚まで登録できます。追加するには、先にどれかを削除してください。</p>
      ) : (
        <label className="inline-flex cursor-pointer rounded-full bg-white/15 px-3 py-1.5 text-xs font-semibold text-slate-100">
          写真を追加
          <input
            type="file"
            aria-label="写真を追加"
            accept="image/jpeg,image/png,image/webp,image/heic,image/heif"
            className="sr-only"
            disabled={busy}
            onChange={(e) => {
              void pick(e.target.files?.[0] ?? null);
              e.target.value = "";
            }}
          />
        </label>
      )}
      {error ? <p className="text-xs text-red-400">{error}</p> : null}
      <div>
        <Button type="submit" variant="secondary" disabled={busy} className="px-3 py-1.5 text-xs">
          写真を保存
        </Button>
      </div>
      <p className="text-xs text-slate-300">特集ページの写真列に、証拠画像の右へこの順番で並びます。コーチ本人も自分のプロフィール画面で変更できます。</p>
    </form>
  );
}

const noContract = "00000000-0000-0000-0000-000000000000";

// 管理サブページへの導線（本体 #1278 R4）。表の行リンク形にそろえる。
function AdminNavLink({ href, children }: { href: string; children: React.ReactNode }) {
  return (
    <Link
      href={href}
      className="flex items-center justify-between gap-2 rounded-xl border border-white/25 bg-white/10 px-4 py-3 text-sm font-semibold text-slate-100 transition hover:bg-white/15 active:scale-[0.98]"
    >
      <span className="min-w-0">{children}</span>
      <ChevronRight className="size-4 shrink-0 text-slate-300" aria-hidden />
    </Link>
  );
}

// やりとり欄の通報。中身は記録が残る画面で開き、確かめたら対応を終える。
// 対応を終えるまで、そのやりとりは保存期間（期間の終わりから1年）を過ぎても消えない。
function CoachingReportActions({ report, token }: { report: AdminReport; token: string | null }) {
  const [status, setStatus] = useState(report.status);
  const [error, setError] = useState("");

  async function close() {
    if (!confirm("この通報の対応を終えますか？保存期間を過ぎたやりとりは、このあと消えます。")) return;
    setError("");
    try {
      await apiFetch(`/v1/admin/reports/${report.id}/close`, { method: "POST", token });
      setStatus("reviewed");
    } catch (err) {
      setError(err instanceof Error ? err.message : "できませんでした");
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-3">
      {report.coaching_contract_id !== noContract ? (
        <Link href={`/admin/coaching/${report.coaching_contract_id}?report=${report.id}`} className="text-sm text-blue-300 underline">
          やりとりを開く
        </Link>
      ) : (
        <span className="text-sm text-slate-400">やりとりは消えています</span>
      )}
      {status === "open" ? (
        <Button type="button" variant="secondary" onClick={() => void close()} className="px-3 py-1.5 text-xs">
          対応を終える
        </Button>
      ) : null}
      {error ? <span className="text-sm text-red-400">{error}</span> : null}
    </div>
  );
}

export default function AdminPage() {
  const { session, profile, profileLoading, token, loading, ensureProfile } = useAuth();
  const router = useRouter();
  const [tab, setTab] = useState<Tab>("reports");
  // 初期表示では開いているタブだけ読み、隠れているタブは開いたときに読む。
  // 4件を並列に読むと初回の表示が遅くなるため。
  const [visited, setVisited] = useState<Record<string, boolean>>({ reports: true });
  useEffect(() => {
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setVisited((current) => (current[tab] ? current : { ...current, [tab]: true }));
  }, [tab]);
  const isAdmin = Boolean(profile?.is_admin);
  const reports = useAdminList<AdminReport>("/v1/admin/reports", "reports", isAdmin && Boolean(visited.reports), token);
  const feedback = useAdminList<AdminInquiry>("/v1/admin/inquiries?source=feedback", "inquiries", isAdmin && Boolean(visited.feedback), token);
  const contact = useAdminList<AdminInquiry>("/v1/admin/inquiries?source=contact", "inquiries", isAdmin && Boolean(visited.contact), token);
  const requests = useAdminList<AdminInquiry>("/v1/admin/inquiries?source=product_request", "inquiries", isAdmin && Boolean(visited.requests), token);

  // マイページと同じく、プロフィールが未取得のまま止まっていれば取り直す(#504)。
  const userId = session?.user?.id;
  useEffect(() => {
    if (userId) ensureProfile();
  }, [userId, ensureProfile]);

  useEffect(() => {
    // プロフィールの取得が終わるまでは管理者かどうかを判定しない。取得の途中
    // (初回の401や一時的な失敗からの取り直し待ち)で profile が無いことを非管理者と
    // 誤判定すると、直開き・再読み込みのときだけ /coaching へ戻されてしまう。
    if (loading || profileLoading) return;
    if (!session) router.replace("/login");
    else if (!profile?.is_admin) router.replace("/coaching");
  }, [loading, profileLoading, session, profile, router]);

  if (loading || !isAdmin) {
    return <PageLoading screen label="読み込み中..." />;
  }

  const lists = { reports, feedback, contact, requests };
  const custom = tab === "products" || tab === "coaches" || tab === "personal" || tab === "payouts" || tab === "meets" || tab === "stats" || tab === "announce";
  const list = custom ? contact : lists[tab];
  const tabs: { id: Tab; label: string; total: number; icon: LucideIcon }[] = [
    { id: "reports", label: "通報", total: visited.reports ? reports.total : -1, icon: Flag },
    { id: "feedback", label: "なんでも書いてね", total: visited.feedback ? feedback.total : -1, icon: MessageCircle },
    { id: "contact", label: "お問い合わせ", total: visited.contact ? contact.total : -1, icon: Mail },
    { id: "requests", label: "商品リクエスト", total: visited.requests ? requests.total : -1, icon: FileText },
    { id: "products", label: "商品", total: -1, icon: Box },
    { id: "coaches", label: "コーチ", total: -1, icon: UserRound },
    { id: "personal", label: "パーソナル", total: -1, icon: PersonStanding },
    // 送金の API はコーチングを提供するまで 404 なので、タブも出さない。
    ...(coachingEnabled ? ([{ id: "payouts", label: "送金", total: -1, icon: CreditCard }] as { id: Tab; label: string; total: number; icon: LucideIcon }[]) : []),
    { id: "meets", label: "タイムテーブル", total: -1, icon: Trophy },
    { id: "stats", label: "利用状況", total: -1, icon: LayoutGrid },
    { id: "announce", label: "お知らせ", total: -1, icon: Bell },
  ];

  return (
    <div className="mx-auto min-w-0 max-w-2xl space-y-4 [overflow-wrap:anywhere]">
      <h1 className="text-2xl font-bold">アプリ管理</h1>
      <div role="tablist" aria-label="管理項目" className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        {tabs.map((t) => (
          <button
            key={t.id}
            type="button"
            role="tab"
            aria-selected={tab === t.id}
            onClick={() => setTab(t.id)}
            className={`flex min-w-0 items-center gap-2 rounded-xl border px-3 py-2 text-sm font-medium transition active:scale-[0.98] ${
              tab === t.id ? "border-blue-400 bg-blue-500/30 text-pure-white" : "border-white/25 bg-white/10 text-slate-200"
            }`}
          >
            <span className="tile tile-blue shrink-0" aria-hidden>
              <t.icon className="size-4" aria-hidden />
            </span>
            <span className="min-w-0 text-left leading-tight">{t.label}{t.total >= 0 ? ` (${t.total})` : ""}</span>
          </button>
        ))}
      </div>
      {tab === "products" ? <ProductsAdmin token={token} /> : null}
      {tab === "coaches" ? <><div className="space-y-2"><AdminNavLink href="/admin/coaching/prices">{L("コーチの価格申請")}</AdminNavLink><AdminNavLink href="/admin/coaching/invites">{L("コーチ招待コード")}</AdminNavLink></div><CoachesAdmin token={token} /></> : null}
      {tab === "personal" ? <><CoachingContractsAdmin token={token} />
              <div className="space-y-2"><AdminNavLink href="/admin/coaching/reconciliation">コーチングの会計照合</AdminNavLink><AdminNavLink href="/admin/coaching/tickets">チケット購入・返金管理</AdminNavLink><AdminNavLink href="/admin/coaching/consultations">追加相談・返金管理</AdminNavLink><AdminNavLink href="/admin/coaching/identity">コーチの特商法の登録情報</AdminNavLink></div></> : null}
      {tab === "payouts" ? <><AdminNavLink href="/admin/coaching/payments">スタンダード・追加質問の返金管理</AdminNavLink><PayoutsAdmin token={token} /></> : null}
      {tab === "meets" ? <MeetSessionsAdmin token={token} /> : null}
      {tab === "stats" ? <AdminStatsView token={token} /> : null}
      {tab === "announce" ? <AnnouncementsAdmin token={token} /> : null}
      {custom ? null : list.error ? <p className="text-sm text-red-400">{list.error}</p> : null}
      {custom ? null : tab === "reports" ? (
        <ul className="space-y-3">
          {reports.items.map((r) => (
            <li key={r.id} className="space-y-2 rounded-xl border border-white/20 glass bg-white/10 p-3">
              <p className="text-xs text-slate-200">
                {targetLabels[r.target_type]} · {reasonLabels[r.reason]} · {statusLabels[r.status]} ·{" "}
                {formatDateTime(r.created_at)}
                {r.target_hidden ? " · 非表示済み" : ""}
              </p>
              {r.target_title ? <p className="font-medium">{r.target_title}</p> : null}
              {r.target_type === "coaching_message" || r.target_type === "coaching_consultation" ? (
                <p className="text-sm text-slate-300">中身は、開くと記録が残る画面で確認します。</p>
              ) : r.target_body ? (
                <p className="line-clamp-4 whitespace-pre-wrap text-sm text-slate-300">{r.target_body}</p>
              ) : r.target_title ? null : (
                <p className="text-sm text-slate-400">対象は削除されています</p>
              )}
              {r.detail ? <p className="whitespace-pre-wrap text-sm">通報内容: {r.detail}</p> : null}
              <p className="text-xs text-slate-300">
                通報者: {r.by_guardian ? `保護者（${r.reporter_nickname ?? "名前なし"}さんの）` : (r.reporter_nickname ?? "名前なし")}
              </p>
              {r.target_type === "coaching_consultation" ? <Link href={`/admin/coaching/consultations/${r.target_id}?report=${r.id}`} className="text-sm text-blue-300 underline">記録を残して追加相談を開く</Link> : r.target_type === "coaching_message" ? (
                <CoachingReportActions report={r} token={token} />
              ) : r.target_body || r.target_title ? (
                hideTargets[r.target_type] ? <ReportHideActions report={r} token={token} /> : null
              ) : null}
            </li>
          ))}
        </ul>
      ) : (
        <ul className="space-y-3">
          {lists[tab as "feedback" | "contact" | "requests"].items.map((i) => (
            <li key={i.id} className="space-y-1 rounded-xl border border-white/20 glass bg-white/10 p-3">
              <p className="text-xs text-slate-200">
                {inquiryCategoryLabels[i.category]} · {i.user_nickname ?? "名前なし"} · {formatDateTime(i.created_at)}
                {i.contact_email ? ` · ${i.contact_email}` : ""}
              </p>
              {i.body.startsWith(i.subject) ? null : <p className="font-medium">{i.subject}</p>}
              <p className="whitespace-pre-wrap text-sm text-slate-100">{i.body}</p>
            </li>
          ))}
        </ul>
      )}
      {!custom && !list.loading && list.items.length === 0 && !list.error ? (
        <p className="text-sm text-slate-200">まだありません</p>
      ) : null}
      {!custom && list.more ? (
        <button
          type="button"
          onClick={list.loadMore}
          disabled={list.loading}
          className="w-full rounded-xl border border-white/25 bg-white/10 py-2 text-sm text-slate-100 disabled:opacity-50"
        >
          {list.loading ? "読み込み中..." : "もっと見る"}
        </button>
      ) : null}
    </div>
  );
}
