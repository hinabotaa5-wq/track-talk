// Netlify は *.netlify.app で配信する HTML の <head> 先頭(charset の直後)に、
// 案内コメントと改行を差し込む。コメント自体は無害だが、改行が <head> 内の
// テキストノードになり、React のハイドレーションが想定する head の子と
// 食い違ってエラー #418 になる(本体 #1290)。
// React が動き出す前に、head 内のテキストノードだけを取り除く。
// アプリが head に出す要素はすべて要素ノードで、テキストノードは置かない。
export const headCleanupScript = `(()=>{try{const h=document.head;if(!h)return;const n=h.childNodes;for(let i=n.length-1;i>=0;i--){if(n[i].nodeType===3)n[i].remove();}}catch{}})();`;
