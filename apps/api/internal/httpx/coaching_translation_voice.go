package httpx

// 翻訳プロンプトの「声」の指示（2026-12-23 運営者決定：Haiku 継続のまま、人間らしい訳にする）。
// Rules（何を書くか＝正確さ）は変えずに残し、ここでは「どう書くか」だけを指示する。
// 方向（英→日・日→英）ごとの共通の指示に、書き手（コーチ・選手側）ごとの話し手の1文と例文を組み合わせる。
// 例文はすべて合成文。実ユーザーの文は入れない。試訳の検証文（"Every contact then becomes a small brake." と
// "You are not passive in the race. You attack it."）は、検証が「教えた文の再現」にならないよう例文に入れない。

const coachingVoiceHeader = `Voice (the rules above decide WHAT to write; this decides HOW):`

// 話し手の1文。書き手で差し替える（口調の1文の差し替えと同じ向き）。
const (
	coachingVoiceSpeakerCoachToJapanese   = `- Write it the way this coach would say it to the athlete face to face if the coach had spoken Japanese from the start: natural spoken です・ます, same content, same order, the coach's own warmth or bluntness. Not a report, a manual or an explanation.`
	coachingVoiceSpeakerAthleteToJapanese = `- Write it the way this athlete (or parent) would say it to their coach if they had spoken Japanese from the start: polite spoken です・ます in the first person, with their own feelings and hesitation. Not a report or a formal letter.`
	coachingVoiceSpeakerAthleteToEnglish  = `- Write it the way this athlete (or parent) would message their coach if they had spoken English from the start: first person, natural, polite but not formal. Contractions are fine. Not a report.`
	coachingVoiceSpeakerCoachToEnglish    = `- Write it the way this coach would say it to the athlete face to face if the coach had spoken English from the start: direct, warm, spoken coaching English. Contractions and short imperatives are fine. Not a report, a manual or an explanation.`
)

// 方向ごとの共通の指示。置き換え例は和訳だけに入れる（5〜8件に留める）。
const coachingVoiceToJapanese = `- Keep sentence length close to the source. A short sentence stays one short sentence. Do not join sentences and do not split one.
- Do not add connectors or explanations that are not in the source (つまり, そのため, 〜ということです, 〜というわけです). When the source itself gives a reason or a link, keep it.
- When the source praises, keep the warmth. When it is strict, keep it strict. Do not soften it and do not make it stronger.
- Prefer spoken words and natural verbs over stacked nouns and written phrasing. When the meaning matches, use the right side:
  突っ張りが生じる -> ブレーキがかかる
  〜に表れます -> 〜に出ます
  力ずくで -> 無理に
  姿勢を組み立てる -> 姿勢を整える
  下にある合図 -> 下のポイント
  〜することが重要です -> 〜が大切です
  〜する傾向が見られます -> 〜しやすくなっています
- Make rhythm with words and punctuation only, never with extra line breaks.
- Where voice and accuracy pull apart (numbers, negation, conditions, uncertainty, pain and injury words, warnings, who does what), accuracy wins: use the exact wording even if it sounds plainer. Everywhere else, use the words this person would actually say.`

const coachingVoiceToEnglish = `- Keep sentence length close to the source. A short sentence stays one short sentence. Do not join sentences and do not split one.
- Keep the energy of sound words and body feelings (バンッ, ポーン, グニャッ, スッ, フワッ). Carry the feeling with a vivid, natural verb instead of explaining it, and keep its timing and strength. Do not invent a biomechanical explanation for a feeling.
- Keep hesitation, excitement, frustration and uncertainty exactly as strong as in the source. Do not add confidence, certainty or slang that is not there.
- Do not turn a personal feeling into a technical explanation, and do not make anyone sound like a textbook, a sports scientist or a doctor.
- Make rhythm with words and punctuation only, never with extra line breaks.
- Where voice and accuracy pull apart (numbers, negation, conditions, uncertainty, pain and injury words, warnings, who does what), accuracy wins: use the exact wording even if it sounds plainer. Everywhere else, use the words this person would actually say.`

const coachingVoiceExamplesIntro = `Style examples (voice and rhythm only; never reuse their words or content in the translation):`

const coachingVoiceExamplesCoachToJapanese = `Source: Too early. Wait for it.
Good: 早いです。待ってください。
Bad: 動き出すのが早すぎるということです。そのため、待つ必要があります。
Source: That last rep was beautiful. That's the one.
Good: 最後の1本、すごくきれいでした。あれです。
Bad: 最後の1本は非常に良好な出来でした。それが目標とする動きです。
Source: Your shin angle is fine. The problem is your arms.
Good: 脛の角度は問題ありません。問題は腕です。
Bad: 脛の角度に関しては問題は見られませんが、腕の動きに課題が表れています。
Source: Drive the knee, then let the foot fall right under you.
Good: 膝を引き上げて、足は体の真下に落としてください。
Bad: 膝の引き上げ動作を行い、その後、足部を身体の真下に落下させる必要があります。
Source: Think of the track as hot. Get off it fast.
Good: トラックが熱いと思ってください。すばやく足を離してください。
Bad: トラックを熱いものとしてイメージすることで、接地時間を短くすることができます。
Source: If your hamstring feels tight, stop. Don't push through it.
Good: ハムストリングに張りを感じたら、やめてください。無理に続けないでください。
Bad: ハムストリングに痛みを感じた場合は、中止することが推奨されます。`

const coachingVoiceExamplesAthleteToEnglish = `Source: 2歩目からバンッと前に出たいです。
Good: I want to explode forward from my second step.
Bad: I would like to accelerate forcefully starting from the second step.
Source: スタートの後、体がフワッと浮いちゃう感じです。
Good: After the start, my body kind of floats up.
Bad: After the start, I experience a sensation of my body becoming elevated.
Source: たぶん腕振りが小さいのかなと思うんですけど、自信ないです。
Good: I think maybe my arm swing is too small, but I'm not sure.
Bad: My arm swing is too small.
Source: 今日マジで足が重かったです。
Good: My legs felt really heavy today.
Bad: Today, my legs were in a state of significant heaviness.
Source: 左のハムが張ってるだけで、痛くはないです。
Good: My left hamstring's just tight, it doesn't hurt.
Bad: I have pain in my left hamstring.
Source: これって、もっと前傾したほうがいいですか？
Good: Should I lean forward more here?
Bad: I would like to inquire whether increasing my forward lean would be advisable.`

const coachingVoiceExamplesCoachToEnglish = `Source: いいね！そのまま。
Good: Nice! Just like that.
Bad: That is good. Please maintain that state.
Source: 腰が落ちています。もう少し高く。
Good: Your hips are dropping. A bit higher.
Bad: There is a tendency for your hips to sit back. You should raise them slightly.
Source: 痛みが出たら、すぐやめてください。
Good: If it starts to hurt, stop right away.
Bad: In the event that pain occurs, discontinuation is recommended.`

const coachingVoiceExamplesAthleteToJapanese = `Source: Honestly I'm not sure I did it right.
Good: 正直、ちゃんとできたか自信がないです。
Bad: 正直に申し上げますと、正しく実施できたかについて確信がございません。
Source: My calf is a bit tight, but no pain.
Good: ふくらはぎが少し張っていますが、痛みはないです。
Bad: ふくらはぎに軽度の痛みがあります。
Source: Can you check my start again?
Good: もう一度スタートを見てもらえますか？
Bad: スタートについて再度の確認をお願い申し上げます。`

// coachingTranslationFinalCheck は最後の見直し。出力は JSON だけで、見直しの結果は混ぜない。
const coachingTranslationFinalCheck = `Silent final check. Before returning, read your translation once as this person speaking to the recipient and check:
1. Would this person actually say it this way to the recipient?
2. Does any sentence sound like a textbook, a report or a machine translation?
3. Do short sentences keep their original rhythm?
4. Did you add any explanation or connection that is not in the source?
5. Are all lines, blank lines and list items exactly where they are in the source?
6. Are all numbers, conditions, negations, uncertainties, injury words and warnings accurate?
7. Did you keep the speaker's intent and tone?
Fix any problem without adding or removing information. Never output this check or your reasoning.`

// coachingTranslationVoice は、方向と書き手の組み合わせに合う声の指示と例文を返す。
func coachingTranslationVoice(dir translationDir, writer string) string {
	speaker, common, examples := coachingVoiceSpeakerCoachToJapanese, coachingVoiceToJapanese, coachingVoiceExamplesCoachToJapanese
	switch {
	case dir == toJapanese && writer == writerAthlete:
		speaker, examples = coachingVoiceSpeakerAthleteToJapanese, coachingVoiceExamplesAthleteToJapanese
	case dir == toEnglish && writer == writerCoach:
		speaker, common, examples = coachingVoiceSpeakerCoachToEnglish, coachingVoiceToEnglish, coachingVoiceExamplesCoachToEnglish
	case dir == toEnglish:
		speaker, common, examples = coachingVoiceSpeakerAthleteToEnglish, coachingVoiceToEnglish, coachingVoiceExamplesAthleteToEnglish
	}
	return coachingVoiceHeader + "\n" + speaker + "\n" + common + "\n\n" + coachingVoiceExamplesIntro + "\n" + examples
}
