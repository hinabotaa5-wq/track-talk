import { coachingTitleEn, metadataDescriptionEn } from "@/lib/metadata-en";
import { shareMetadata } from "@/lib/share-metadata";
import { coachingDescription } from "@/lib/site";

import { coachingScreen } from "../../coaching/screen";

export default function Page() {
  return coachingScreen("en");
}
export const metadata = shareMetadata("/coaching", "en", coachingTitleEn, metadataDescriptionEn[coachingDescription]);
