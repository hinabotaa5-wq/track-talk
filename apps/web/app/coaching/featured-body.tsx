import { featuredCoachIDs } from "@/lib/features";
import { FeaturedCoachView } from "./featured-coach-view";
import { LazyCoachesView } from "./lazy-coaches-view";

// 特集の環境変数が入っているときの /coaching の本体（本体 #1165）。page.tsx がこのときだけ読み込む。
// 値が区切りだけ（"," など）で特集コーチが1人もいないときは、従来どおりコーチ一覧を出す。
// その一覧は使うときだけ読み込み、特集ページの起動時の JS に一覧の部品を含めない。
export default function FeaturedBody() {
  return featuredCoachIDs.length ? <FeaturedCoachView coachIDs={featuredCoachIDs} /> : <LazyCoachesView />;
}
