"use client";

import { useEffect } from "react";
import { useSearchParams } from "next/navigation";
import { rememberPurchaseSource } from "@/lib/purchase-source";

export function PurchaseSourceEntry() {
  const search = useSearchParams();
  useEffect(() => {
    rememberPurchaseSource(new URLSearchParams(window.location.search));
  }, [search]);
  return null;
}
