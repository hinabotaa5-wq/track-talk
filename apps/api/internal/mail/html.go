package mail

import (
	"html"
	"regexp"
	"strings"
)

// HTML版はSupabase認証メールテンプレート（apps/web/emails/confirm-signup.html）の
// 実物値に一致させる。色・寸法を推測で変えないこと。
const mailFontFamily = "-apple-system,BlinkMacSystemFont,'Hiragino Sans','Hiragino Kaku Gothic ProN',Meiryo,sans-serif"

var urlPattern = regexp.MustCompile(`https?://[^\s<>"']+`)

// htmlBody はテキスト本文から青デザインのHTML版を生成する。
// 件名・本文の利用者入力はHTMLエスケープし、URLだけリンク化する。
func htmlBody(subject, text string) string {
	var b strings.Builder
	b.WriteString("<!DOCTYPE html>\n")
	b.WriteString("<html lang=\"ja\">\n<head>\n")
	b.WriteString("  <meta charset=\"utf-8\">\n")
	b.WriteString("  <meta name=\"viewport\" content=\"width=device-width, initial-scale=1.0\">\n")
	b.WriteString("  <meta name=\"color-scheme\" content=\"light only\">\n")
	b.WriteString("  <meta name=\"supported-color-schemes\" content=\"light only\">\n")
	b.WriteString("  <title>" + html.EscapeString(subject) + "</title>\n")
	b.WriteString("</head>\n")
	b.WriteString("<body style=\"margin:0;padding:0;background-color:#0c2654;\">\n")
	b.WriteString("  <table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" bgcolor=\"#0c2654\" style=\"background-color:#0c2654;\">\n")
	b.WriteString("    <tr>\n      <td align=\"center\" style=\"padding:40px 16px;\">\n")
	b.WriteString("        <table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" bgcolor=\"#0d3d8f\" style=\"max-width:480px;background-color:#0d3d8f;border:1px solid #0a5cff;border-radius:16px;\">\n")
	b.WriteString("          <tr>\n            <td style=\"padding:32px 28px;font-family:" + mailFontFamily + ";\">\n")
	b.WriteString("              <p style=\"margin:0 0 28px;font-size:22px;font-weight:900;color:#ffffff;\">Track<span style=\"font-weight:700;color:#6ccdff;\">Talk</span></p>\n")
	b.WriteString("              <h1 style=\"margin:0 0 12px;font-size:22px;line-height:1.4;font-weight:700;color:#ecf8ff;\">" + html.EscapeString(subject) + "</h1>\n")
	for _, para := range splitParagraphs(text) {
		b.WriteString("              <p style=\"margin:0 0 24px;font-size:15px;line-height:1.7;color:#d4f0ff;\">" + linkify(para) + "</p>\n")
	}
	b.WriteString("            </td>\n          </tr>\n        </table>\n      </td>\n    </tr>\n  </table>\n</body>\n</html>\n")
	return b.String()
}

func splitParagraphs(text string) []string {
	normalized := strings.ReplaceAll(text, "\r\n", "\n")
	var paras []string
	for _, p := range strings.Split(normalized, "\n\n") {
		if strings.TrimSpace(p) == "" {
			continue
		}
		paras = append(paras, p)
	}
	if len(paras) == 0 {
		paras = append(paras, "")
	}
	return paras
}

// linkify は段落をエスケープし、http(s) URLだけリンク化する。改行は <br> にする。
func linkify(para string) string {
	lines := strings.Split(para, "\n")
	for i, line := range lines {
		lines[i] = linkifyLine(line)
	}
	return strings.Join(lines, "<br>")
}

func linkifyLine(line string) string {
	var b strings.Builder
	rest := line
	for {
		loc := urlPattern.FindStringIndex(rest)
		if loc == nil {
			b.WriteString(html.EscapeString(rest))
			break
		}
		b.WriteString(html.EscapeString(rest[:loc[0]]))
		url := rest[loc[0]:loc[1]]
		trailing := ""
		for _, suffix := range []string{"。", "、", "）", "】", "」", ".", ",", ")"} {
			if strings.HasSuffix(url, suffix) {
				trailing = suffix + trailing
				url = strings.TrimSuffix(url, suffix)
			}
		}
		escaped := html.EscapeString(url)
		b.WriteString("<a href=\"" + escaped + "\" style=\"color:#6ccdff;word-break:break-all;\">" + escaped + "</a>")
		b.WriteString(html.EscapeString(trailing))
		rest = rest[loc[1]:]
	}
	return b.String()
}
