import { shareMetadata } from "@/lib/share-metadata";
import { coachingDescription } from "@/lib/site";
import { coachingScreen } from "./screen";

export const metadata = shareMetadata("/coaching", "ja", "動画で陸上フォーム診断", coachingDescription);

export default function Page() {
  return coachingScreen("ja");
}
