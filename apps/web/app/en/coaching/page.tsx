import { coachingTitleEn, metadataDescriptionEn } from "@/lib/metadata-en";
import { shareMetadata } from "@/lib/share-metadata";
import { coachingDescription } from "@/lib/site";

export { default } from "../../coaching/page";
export const metadata = shareMetadata("/coaching", "en", coachingTitleEn, metadataDescriptionEn[coachingDescription]);
