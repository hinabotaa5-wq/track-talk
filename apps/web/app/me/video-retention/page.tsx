"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useEffect, useState } from "react";
import { useAuth } from "@/components/auth-provider";
import { useLocale } from "@/components/locale-provider";
import { PageLoading } from "@/components/page-loading";
import { VideoRetentionPanel, retentionDateTime, type VideoRetentionKind } from "@/components/video-retention";
import { apiErrorText, apiFetch } from "@/lib/api";
import { L } from "@/lib/i18n";

type RetentionOrder = { id: string; kind: VideoRetentionKind; created_at: string };

export default function VideoRetentionPage() {
  const { loading, session, token, profile } = useAuth();
  const locale = useLocale();
  const router = useRouter();
  const [orders, setOrders] = useState<RetentionOrder[] | null>(null);
  const [selected, setSelected] = useState<RetentionOrder | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    if (!loading && !session) router.replace("/login?next=%2Fme%2Fvideo-retention");
    if (!token) return;
    let active = true;
    void apiFetch<RetentionOrder[] | null>("/v1/me/video-retention", { token }).then((value) => {
      if (!active) return;
      const results = value ?? [];
      const params = new URLSearchParams(window.location.search);
      setOrders(results);
      setSelected(results.find((order) => order.id === params.get("order") && order.kind === params.get("kind")) ?? null);
    }).catch((err) => {
      if (active) setError(apiErrorText(err, L("動画の保持情報を取得できませんでした")));
    });
    return () => { active = false; };
  }, [loading, router, session, token]);

  const label = (order: RetentionOrder) => L({ review: "動画添削", contract: "継続プラン", consultation: "追加相談" }[order.kind]);
  return <main className="mx-auto max-w-md space-y-5">
    <h1 className="text-2xl font-bold">{L("動画の保持管理")}</h1>
    {error ? <p role="alert" className="text-sm text-red-400">{error}</p> : null}
    {!orders && !error ? <PageLoading label={L("読み込み中...")} /> : null}
    {orders?.length === 0 ? <p className="text-sm">{L("管理できる注文はありません")}</p> : null}
    <ul className="space-y-2">
      {orders?.map((order) => <li key={order.id}>
        <button type="button" aria-pressed={selected?.id === order.id} className="w-full rounded-xl border border-white/20 p-3 text-left text-sm" onClick={() => setSelected(order)}>
          <span className="block font-semibold">{label(order)}</span>
          {retentionDateTime(order.created_at, locale)}
        </button>
      </li>)}
    </ul>
    {selected ? <VideoRetentionPanel key={selected.id} kind={selected.kind} id={selected.id} token={token} /> : null}
    <div className="flex gap-4 text-sm text-blue-300">
      {!profile?.documents_consent || !profile?.overseas_consent ? <Link href="/consent?next=%2Fme%2Fvideo-retention" className="underline">{L("最新の規約を確認する")}</Link> : null}
      <Link href="/me/delete" className="underline">{L("退会の手続き")}</Link>
    </div>
  </main>;
}
