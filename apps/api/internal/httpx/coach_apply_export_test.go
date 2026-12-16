package httpx

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// SaveCoachApplicationForTest は、自力応募の従来の検証・保存（saveCoachApplication）をテストから直接呼ぶ（httpx_test から使う）。
// 本体 #1202 で POST /v1/coach/applications は 409 で閉じたので、テストのコーチ作成は本番経路を開けずにこれで行う。
// 運営者への通知（notifyCoachApplication）は送らない。成功したら true を返し、失敗なら w にエラー応答を書く。
func SaveCoachApplicationForTest(w http.ResponseWriter, r *http.Request, pool *pgxpool.Pool, profileID uuid.UUID) bool {
	_, _, ok := saveCoachApplication(w, r, pool, profileID)
	return ok
}
