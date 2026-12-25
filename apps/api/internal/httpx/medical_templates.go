package httpx

import "strings"

// Web の医療定型文と段落全体が一致したときだけ、対訳を使う。
var medicalTemplates = [][2]string{
	{"痛みや症状については、動画だけでは原因や状態を判断できません。私は競技技術の指導を行う立場で、診断や治療、練習再開の可否判断はできません。痛みが続く場合や不安がある場合は、無理に練習を続けず、保護者や顧問の先生（成人の方はご自身の判断で）に相談のうえ、医療機関を受診してください。受診の結果、練習内容に制限がかかる場合は、その指示を優先してください。", "I can't determine the cause or severity of pain or symptoms from a video. As a coach, I provide technical guidance on form and training; I can't diagnose, treat, or decide whether you should return to training or competition. If pain continues or you're unsure, please don't push through it — consult a medical professional, and follow their guidance over anything in this review."},
	{"書かれている症状は、技術指導の範囲を超えています。練習を中止し、すぐに医療機関を受診してください。強い症状がある場合は119番（救急）への連絡も検討してください。未成年の方は、保護者や顧問の先生へもすぐに伝えてください。", "What you describe is beyond technical coaching. Please stop training and seek medical care right away. If symptoms are severe, contact your local emergency number. If you are a minor, tell a parent/guardian or your school coach immediately."},
	{"体調や気持ちの面でつらい状態が続いている場合は、競技指導の範囲では対応できません。保護者や顧問の先生、学校の相談窓口、医療機関など、身近な相談先へ早めに相談してください。無理に練習を続ける必要はありません。", "If you're struggling physically or mentally, that's beyond what coaching feedback can address. Please reach out early to a trusted adult, a school counselor, or a medical professional. You don't need to keep training through it."},
	{"健康面の情報ありがとうございます。診断や治療に関する助言はできませんので、ここではフォームの技術的な点についてお答えします。", "Thanks for sharing that context. I can't give medical advice, so I'll focus my feedback on the technical side of your form."},
}

func medicalParagraph(u translationUnit, line string) string {
	if u.writer == writerCoach {
		for _, pair := range medicalTemplates {
			if u.dir == toJapanese && line == pair[1] {
				return pair[0]
			}
			if u.dir == toEnglish && line == pair[0] {
				return pair[1]
			}
		}
	}
	return ""
}

func hasMedicalParagraph(u translationUnit) bool {
	for _, line := range strings.Split(u.source, "\n") {
		if medicalParagraph(u, line) != "" {
			return true
		}
	}
	return false
}
