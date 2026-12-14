import { formatDateTime } from "./format";
import { L } from "./i18n";
import type { ReviewRequest } from "./types";

export function saveTextFile(text: string, filename: string) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain;charset=utf-8" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(url);
}

export function reviewTextForDownload(request: ReviewRequest): string | null {
  const response = request.response;
  if (!response || response.hidden) return null;
  const sections = [
    L("指導の回答文"),
    formatDateTime(response.created_at),
    request.question,
    ...((request.premium_groups ?? []).map((group) => [group.title, group.focus_note].filter(Boolean).join("\n"))),
    response.good_point,
    ...(response.fix_points ?? []),
    response.drill,
    response.hitokoto,
    response.cue,
    response.success_criteria,
    response.next_video,
    response.demo_video_note,
    ...((response.offer_items ?? []).map((item) => `${item.title}\n${item.body}`)),
    ...((response.sections ?? []).map((section) => `${section.title}\n${section.body}`)),
    response.summary,
    response.clarify_body,
    response.clarification,
  ];
  return sections.filter(Boolean).join("\n\n") + "\n";
}
