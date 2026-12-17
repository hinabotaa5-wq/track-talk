package httpx

import "net/http"

// publicUSStatus は、未ログインの登録画面が米国の受付開始前の告知を出すかを決めるための
// 読み取り専用の状態（本体 #1991）。米国購入スイッチの開閉だけを返し、他の情報は返さない。
func (s *Server) publicUSStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", publicListCache)
	JSON(w, http.StatusOK, map[string]bool{"us_purchase_open": s.cfg.USPurchaseEnabled})
}
