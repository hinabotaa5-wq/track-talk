// 回答画面の初回警告専用。病名や症状だけではなく、断定や指示との組み合わせを見る。
const japanese = [
  /(?:シンスプリント|骨折|捻挫|肉離れ|腱炎|腱鞘炎|アキレス腱炎|炎症|靭帯損傷|骨膜炎|足底筋膜炎|半月板損傷|脱臼|打撲|脳震盪|軽症|重症|軽傷|重傷)(?:です|だ[。!、]|だ$|では(?:ない|ありません)|じゃない|に違いない|の可能性[はが]?(?:高い|低い))/,
  /(?:痛み止め|鎮痛剤|ロキソニン|薬)を?(?:飲んで|飲みましょう|服用して)|湿布を?(?:貼って|貼りましょう)|サポーターを?(?:着けて|つけて)/,
  /(?:アイシング|冷却)[はが]?(?:不要|必要ない|必要ありません|して)|(?:ストレッチ|運動|ドリル)で治(?:ります|る)/,
  /(?:試合|大会|レース|練習)[にはをもへ]*(?:出て|出場して|参加して|再開して|復帰して|して)も?(?:大丈夫|よい|いい|問題ない|ok)|(?:練習再開|試合出場)しても?(?:よい|いい|大丈夫)/i,
  /(?:練習|試合|大会|レース)(?:を再開|に出場|に復帰)(?:できます|できる|して大丈夫)/,
  /(?:医師|医者|病院)の(?:安静)?指示[はを]?(?:無視|気にしなくて)/,
  /(?:病院|医療機関)に行く必要[はが]?(?:ない|ありません)|受診(?:する必要[はが]?(?:ない|ありません)|[はが]?(?:不要|必要ない|必要ありません|しなくて(?:いい|よい)))/,
];

const english = [
  /\b(?:you have|you've got|it is|it's|this is|this isn't|it's not|it isn't|this is not|you don't have) (?:an? )?(?:stress fracture|fracture|shin splints?|tend[io]nitis|sprain|strain|muscle tear|torn ligament|concussion|minor injury)\b/i,
  /\b(?:high|low) (?:chance|risk|probability) of (?:an? )?(?:fracture|stress fracture|sprain|tend[io]nitis|shin splints?)\b/i,
  /\b(?:take (?:some )?(?:ibuprofen|aspirin|painkillers?|paracetamol)|apply (?:a )?(?:patch|ice)|you (?:don't|do not) need (?:to )?ice|this (?:stretch )?will (?:heal|cure) (?:it|you))\b/i,
  /\b(?:safe to (?:compete|race|train|return to training)|you can (?:return to training|resume training|compete|race)|ignore (?:your|the) doctor)\b/i,
  /\b(?:no need|you don't need|you do not need) to (?:see|visit|consult) (?:a |your |the )?(?:doctor|physician|medical professional|hospital)\b/i,
];

export function looksLikeMedicalAdvice(text: string): boolean {
  const normalized = text.normalize("NFKC").replace(/[\p{Cf}\p{Me}\p{Variation_Selector}]/gu, "").replace(/’/g, "'");
  const compact = normalized.replace(/\s+/g, "");
  const words = normalized.replace(/\s+/g, " ");
  return japanese.some((pattern) => pattern.test(compact)) || english.some((pattern) => pattern.test(words));
}
