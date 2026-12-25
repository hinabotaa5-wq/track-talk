import { useRef, useState, type FocusEvent, type RefObject } from "react";
import { useSolicitationGuard } from "@/components/contact-notice";
import { coachResponseWarningText, looksLikePrivateSolicitation } from "@/lib/solicitation";
import { looksLikeMedicalAdvice } from "@/lib/medical-boundary";
import { t, type Locale } from "@/lib/i18n";

const templates = ["care", "urgent", "wellbeing", "technique"] as const;

type AnswerField = {
  key: string;
  value: string;
  limit: number;
  update: (value: string) => void;
};

export function useAnswerSafety(locale: Locale, form: RefObject<HTMLFormElement | null>) {
  const lastField = useRef<string | undefined>(undefined);
  const [duplicate, setDuplicate] = useState(false);
  const [overflow, setOverflow] = useState(false);
  const [warned, setWarned] = useState<string | null>(null);
  const alerts = useRef<HTMLDivElement>(null);
  const solicitation = useSolicitationGuard({ detect: looksLikePrivateSolicitation, warningText: coachResponseWarningText });

  function onFocus(event: FocusEvent<HTMLFormElement>) {
    const field = event.target.dataset.answerField;
    if (field) {
      lastField.current = field;
      setOverflow(false);
      setDuplicate(false);
    }
  }

  function insert(fields: AnswerField[], fallback: number, text: string) {
    const field = fields.find(({ key }) => key === lastField.current) ?? fields.find(f => !f.value.trim()) ?? fields[fallback];
    if (!field) return;
    setOverflow(false);
    setDuplicate(false);
    if (field.value.split("\n").some(line => line.trim() === text.trim())) {
      setDuplicate(true);
      return;
    }
    const next = field.value ? field.value + "\n\n" + text : text;
    if ([...next.trim()].length > field.limit) {
      setOverflow(true);
      return;
    }
    field.update(next);
    setWarned(null);
    form.current?.querySelector<HTMLTextAreaElement>(`textarea[data-answer-field="${field.key}"]`)?.focus();
  }

  function allow(text: string) {
    // 短絡評価で片方を飛ばさず、両方の警告を一度に確認できるようにする。
    const privateAllowed = solicitation.allow(text);
    const medicalWarning = warned !== text && looksLikeMedicalAdvice(text);
    setWarned(medicalWarning ? text : null);
    if (!privateAllowed || medicalWarning) {
      requestAnimationFrame(() => alerts.current?.scrollIntoView({ block: "center" }));
      return false;
    }
    return true;
  }

  return {
    onFocus,
    onInput: () => setWarned(null),
    allow,
    notice: (fields: AnswerField[], fallback = 0) => (
      <div className="space-y-2 rounded-lg border border-sky-400/40 bg-sky-500/10 p-3 text-sm">
        <p>{t(locale, "coach.medical.notice")}</p>
        {templates.map((key) => {
          const body = t(locale, `coach.medical.${key}`);
          return (
            <details key={key}>
              <summary className="cursor-pointer font-semibold text-sky-200">{t(locale, `coach.medical.${key}Title`)}</summary>
              <p className="my-2">{body}</p>
              <button type="button" className="rounded-lg border border-sky-300 px-3 py-2" onClick={() => insert(fields, fallback, body)}>
                {t(locale, "coach.medical.insert")}
              </button>
            </details>
          );
        })}
        {duplicate && <p role="status">{locale === "en" ? "This text is already in this field." : "この文は既に入っています"}</p>}
        {overflow && <p role="alert" className="text-red-300">{t(locale, "coach.medical.overflow")}</p>}
      </div>
    ),
    warning: (
      <div ref={alerts} className="space-y-2 empty:hidden">
        {solicitation.warning}
        {warned && <p role="alert" className="rounded-lg border border-amber-400/40 bg-amber-500/15 p-2 text-sm text-amber-100">{t(locale, "coach.medical.warning")}</p>}
      </div>
    ),
  };
}
