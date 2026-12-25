import { L } from "@/lib/i18n";
export type FormProblem = { id: string; label: string; selector: string };
export function FormProblems({ problemsNow, jumpToProblem, plan }: {
 problemsNow: FormProblem[]; jumpToProblem: (p: FormProblem) => void; plan: "standard" | "premium";
}) {
  if (!problemsNow.length) return null;
  return (
    <div role="alert" data-testid={plan + "-problems"} className="space-y-1 rounded-xl border border-red-400/40 bg-red-500/10 p-3">
      <p className="font-semibold text-red-300">{L("入力を確認してください")}</p>
      <ul className="space-y-1">
        {problemsNow.map((problem) => (
          <li key={problem.id}>
            <button type="button" className="text-left text-sm text-red-200 underline" onClick={() => jumpToProblem(problem)}>{problem.label}</button>
          </li>
        ))}
      </ul>
    </div>
  );
}
