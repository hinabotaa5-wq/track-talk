package migrate_test

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"
)

// 旧版DB前提のテスト（版 N を作って権限やトリガを確かめるもの）で、現行の sqlc クエリを流すときの共通の判定
// （本体 #1977 フェーズ3）。
//
// 現行のクエリは最新の schema に合わせて書かれているので、後の migration で足した列・表・関数を読むと、
// 旧版の DB では「無い」エラーになる。これは権限の問題ではないので、手書きの除外リストで避けるのではなく
// SQLSTATE で見分ける。以前は除外するステップ名を手で列挙していて、後続の PR が読む列を足すたびに CI が
// 落ちていた（#1973、#2015 の TestWithdrawAPIGrantsMigration）。
//
// ただし、検証の中心になるステップ（障害を再現する・解消を確かめる文）が「無い」エラーで素通りすると、
// テストが何も確かめずに通ってしまう。そういうステップは呼び出し側で必須として扱い、無いエラーなら
// 旧版の準備（列の補い）を足すよう失敗させる。

// laterSchemaError は、文が後の migration で足した列（42703）・表（42P01）・関数（42883）を参照して
// 失敗したかを返す。
func laterSchemaError(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "42703", "42P01", "42883":
		return true
	}
	return false
}

// laterSchemaHint は、旧版DBで流した必須の文が後の版の列・表・関数が無いエラーで落ちたとき、
// 失敗文に直し方を足す。where は旧版の準備（列の補い）を書く場所。
func laterSchemaHint(err error, where string) string {
	if !laterSchemaError(err) {
		return ""
	}
	return "\n→ 後の migration で足した列・表・関数を読むようになった（旧版DBには無い）。" + where + " に、そのクエリが読む列を補う準備を足す"
}
