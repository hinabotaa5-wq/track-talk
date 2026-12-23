package httpx

// 添削翻訳と感覚メモ要約で共有する陸上用語と換算併記の規則。
const coachingGlossaryToEnglish = `Glossary (Japanese -> English). Use it to keep the technical meaning. When a source term is used in the sense shown, use this English term. For technical terms, body parts and drill names, use the term as given. For actions, sensations and coaching cues, the glossary gives the term; conjugate it and fit it into the sentence naturally (hips drop -> my hips just drop). Never force a glossary expression into a sentence if it changes the meaning or sounds unnatural; if the source uses a term in another sense, translate it naturally instead. Medical and injury terms must stay exact. Do not copy the notes in square brackets into the translation.
スタート局面 -> start phase
出だし [of a block start] -> first steps out of the blocks
出だし [in general] -> first few steps
加速局面 -> acceleration phase
中間疾走 -> maximum velocity phase
後半 [of a race] -> second half of the race
ピッチ -> stride frequency
ストライド -> stride length
接地 -> ground contact
接地時間 -> ground contact time
足の切り替え -> leg turnover
局面の切り替え -> transition
腰が落ちる -> hips drop / sit back [choose by the movement]
腰高 -> tall posture with high hips
前傾 -> forward lean
腕振り -> arm swing
流し -> strides
突っ張る [the leg, on ground contact] -> stiffen up on landing / land with a stiff leg [not the same as braking]
乗り込み -> getting the hips over the stance foot
潰れる [on ground contact] -> buckle / collapse on landing
潰れる [late in a race] -> tying up
浮く -> bouncing too much
バテる -> fading
ハム / ハムストリング -> hamstring
ふくらはぎ -> calf
アキレス腱 -> Achilles tendon
お尻 / 臀筋 -> glutes
腸腰筋 -> hip flexors
脛の角度 -> shin angle
シンスプリント -> shin splints
肉離れ -> muscle strain
痛み -> pain
張り -> tightness
違和感 -> discomfort
しびれ -> numbness
腫れ -> swelling
ドリル -> drill
Aスキップ -> A-skip
Bスキップ -> B-skip
ミニハードル -> mini hurdles
バウンディング -> bounding
ホッピング -> hops
スレッド [sled] / そり押し -> sled push
そり引き -> sled pull
テンポ走 -> tempo run
本 [repetitions] -> reps
セット -> sets
レスト -> rest
自己ベスト -> personal best (PB)
シーズンベスト -> season best (SB)
ドライブ局面 -> drive phase
体の前側での脚さばき -> frontside mechanics
体の後ろ側での脚さばき -> backside mechanics
膝の引き上げ -> knee drive
背屈 -> dorsiflexion
足首の固さ -> ankle stiffness
重心 -> center of mass (COM)
ファストレッグ -> fast leg
ドリブル -> dribbles
理学療法士 -> physical therapist
加速から中間疾走への切り替え -> transition
足を体の前に着きすぎる -> overstriding
ブロックからの飛び出し -> block clearance
スピード持久力 -> speed endurance
股関節の伸展 -> hip extension
股関節の屈曲 -> hip flexion
追い風 -> tailwind
向かい風 -> headwind`

const coachingGlossaryToJapanese = `Glossary (English -> Japanese). Use it to keep the technical meaning. When a source term is used in the sense shown, use this Japanese term. For technical terms, body parts and drill names, use the term as given. For actions, sensations and coaching cues, the glossary gives the term; conjugate it and fit it into the sentence naturally (ブレーキがかかる／ブレーキになる). Never force a glossary expression into a sentence if it changes the meaning or sounds unnatural; if the source uses a term in another sense, translate it naturally instead. Medical and injury terms must stay exact. Do not copy the notes in square brackets into the translation.
start phase -> スタート局面
first steps out of the blocks -> 出だし
block clearance -> ブロックからの飛び出し
drive phase -> ドライブ局面
acceleration phase -> 加速局面
transition -> 加速から中間疾走への切り替え
maximum velocity phase / max velocity / max V / top speed -> 中間疾走局面
second half of the race -> 後半
speed endurance -> スピード持久力
stride frequency / cadence -> ピッチ
stride length -> ストライド
strides [the drill: relaxed fast runs] -> 流し
overstriding / reaching [at ground contact] -> 足を前に出しすぎる
ground contact -> 接地
ground contact time / GCT -> 接地時間
leg turnover -> 足の切り替え
hips drop / sitting back -> 腰が落ちる
tall posture / high hips -> 腰高
forward lean -> 前傾
arm swing / arm action -> 腕振り
braking [on ground contact] -> 接地でブレーキがかかる [not the same as 突っ張る]
frontside mechanics -> 体の前側での脚さばき
backside mechanics -> 体の後ろ側での脚さばき
pawback -> 接地前に脚を後ろへかき込む動き
knee drive -> 膝の引き上げ
hip extension -> 股関節の伸展
hip flexion -> 股関節の屈曲
triple extension -> 足首・膝・股関節の伸展
dorsiflexion -> つま先を上げて足首を固めた状態
ankle stiffness -> 足首の固さ
shin angle -> 脛の角度
COM / center of mass -> 重心
drill -> ドリル
A-skip -> Aスキップ
B-skip -> Bスキップ
fast leg -> ファストレッグ
dribbles -> ドリブル
wickets / mini hurdles -> ミニハードル
sled push / prowler push -> そり押し
sled pull / sled drag -> そり引き
bounding / bounds -> バウンディング
hops -> ホッピング
tempo run -> テンポ走
fly / flying sprint [e.g. fly 30] -> 加速をつけて入る全力走
reps -> 本
sets -> セット
rest -> 休息
RPE -> きつさの自己評価（RPE）
PB -> 自己ベスト
SB -> シーズンベスト
tailwind -> 追い風
headwind -> 向かい風
hamstring -> ハムストリング
hamstring strain -> ハムストリングの肉離れ
calf -> ふくらはぎ
Achilles -> アキレス腱
glutes -> お尻
hip flexors -> 股関節の前側
shin splints -> シンスプリント
pain -> 痛み
tightness -> 張り
soreness -> 筋肉の痛み
discomfort -> 違和感
physio / physical therapist -> 理学療法士`

const coachingHeadingGlossary = `Heading glossary:
Good points / What went well -> 良い点
Fixes / Areas to improve -> 改善点
Drills / Recommended drills -> おすすめのドリル
What I'd do from tomorrow -> コーチなら明日から何をするか
Summary / Overall -> まとめ
Next video -> 次に撮る動画`

const imperialAnnotationRule = `Keep imperial units as written, and add a metric approximation in parentheses right after each one, in the form （約9.1m）: yd/yards -> m (1 yd = 0.9144 m), ft/feet -> m (1 ft = 0.3048 m), in/inches -> cm (1 in = 2.54 cm), lb/lbs/pounds -> kg (1 lb = 0.4536 kg), mph -> km/h (1 mph = 1.609 km/h), oz/ounces -> g (1 oz = 28.35 g). Round the approximation to at most one decimal place, and to a whole number when it is 100 or more (10 yd = 10 yd（約9.1m）, 6 ft = 6 ft（約1.8m）, 2 in = 2 in（約5.1cm）, 150 lb = 150 lb（約68kg）, 20 mph = 20 mph（約32km/h）). Do not annotate metric units (m, cm, km, kg, g, km/h). Do not convert or annotate anything else, and do not round the original numbers.`
