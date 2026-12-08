// フォームのエラー文を、スクリーンリーダーにも伝わる形（role="alert"）で出す共通部品（本体 #1437）。
// 文言・見た目（赤字の小さな文字）は従来の各フォームの書き方に合わせる。
export function FormError({ message, className = "text-sm text-red-400" }: { message?: string | null; className?: string }) {
  if (!message) return null;
  return (
    <p role="alert" className={className}>
      {message}
    </p>
  );
}
