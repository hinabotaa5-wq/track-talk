import type { Metadata } from "next";
import { OssLicensesView } from "./page-view";

export const metadata: Metadata = {
  title: "OSSライセンス表記",
  description: "TrackTalk が利用しているオープンソースソフトウェアと、それぞれのライセンスの一覧。",
};

// 文言は表示言語に合わせて画面側で描く（本体 #2317）。日本語文書ではないので JapaneseLegalGate は使わない。
export default function Page() {
  return <OssLicensesView />;
}
