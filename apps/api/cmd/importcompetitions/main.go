package main

// 県別（01〜47）の取り込みは廃止した（#549）。このジョブは国際大会（00）の
// 取り込みだけを行い、取得失敗時は過去シーズンも含めて変更しない。
// 国内主要大会・major-hosts は別のジョブのまま。

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

// OverallTimeout はジョブ全体の期限（ワークフロー側の30分より短く）。
const OverallTimeout = 20 * time.Minute

func main() {
	_ = godotenv.Load()
	_ = godotenv.Load("../../.env")
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}

	ctx, cancel := context.WithTimeout(context.Background(), OverallTimeout)
	defer cancel()
	pool, err := db.NewPool(ctx, databaseURL, db.AppNameImport)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	allowCountChange := os.Getenv(competitions.AllowCountChangeEnv) == "1"
	if err := runImport(ctx, pool, time.Now(), competitions.FetchInternational, allowCountChange); err != nil {
		log.Fatal(err)
	}
}

type fetchFunc func(context.Context, time.Time) ([]competitions.Meet, error)

// internationalCountRule は国際大会（2シーズン分）の通常範囲。世界陸連は区分ごとに最大300件まで読む。
var internationalCountRule = competitions.ImportCountRule{Label: "国際大会", MinBaseline: 10, CheckDrop: true, Max: 2000}

func runImport(ctx context.Context, pool *pgxpool.Pool, now time.Time, fetch fetchFunc, allowCountChange bool) error {
	_, _, seasons := competitions.InternationalWindow(now)
	first := int32(seasons[0])
	// 英語原文のバックフィルが済んでいない場合は週次更新を待たない。
	var due bool
	var last *time.Time
	var previous int
	err := pool.QueryRow(ctx, `SELECT COALESCE(max(updated_at) <= $1, true)
 OR COALESCE(bool_or(btrim(name_en) = '' OR btrim(location_en) = ''), false)
, max(updated_at), count(*) FROM competitions WHERE prefecture=$2 AND season_year BETWEEN $3 AND $4`,
		now.Add(-competitions.InternationalRefreshAfter), competitions.InternationalPrefecture, first, seasons[1]).Scan(&due, &last, &previous)
	if err != nil {
		return err
	}
	if !due {
		if last != nil {
			log.Printf("international import skipped: age=%s", now.Sub(*last))
		}
		if _, err := db.New(pool).DeletePastCompetitionSeasons(ctx, first); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "今日の取り込み対象はありません")
		return nil
	}
	meets, err := fetch(ctx, now)
	if err != nil {
		return err
	}
	if len(meets) == 0 {
		return fmt.Errorf("国際大会がありません")
	}
	// 削除・置換の前に、前回の件数から大きく外れていないかを見る（#2195）。
	if err := competitions.CheckImportCount(internationalCountRule, previous, len(meets), allowCountChange); err != nil {
		return err
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	removed, err := q.DeletePastCompetitionSeasons(ctx, first)
	if err != nil {
		return err
	}
	for _, season := range seasons {
		if err := q.DeleteCompetitionsBySeason(ctx, db.DeleteCompetitionsBySeasonParams{
			Prefecture: competitions.InternationalPrefecture,
			SeasonYear: int32(season),
		}); err != nil {
			return err
		}
	}
	for _, meet := range meets {
		if err := q.UpsertCompetition(ctx, db.UpsertCompetitionParams{
			ID:           uuid.New(),
			Name:         meet.Name,
			StartsOn:     meet.StartsOn,
			EndsOn:       meet.EndsOn,
			Location:     meet.Location,
			Prefecture:   meet.Prefecture,
			SeasonYear:   int32(meet.SeasonYear),
			OrganizerUrl: meet.OrganizerURL,
			SourceUrl:    meet.SourceURL,
			LinkLabel:    meet.LinkLabel,
			NameEn:       meet.NameEn,
			LocationEn:   meet.LocationEn,
		}); err != nil {
			return err
		}
	}
	// 同一トランザクションで実際の保存件数・英語欄を検証してから公開する。
	var total, missingName, missingLocation int
	err = tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE btrim(name_en)=''),
 count(*) FILTER (WHERE btrim(location_en)='') FROM competitions
 WHERE prefecture=$1 AND season_year BETWEEN $2 AND $3`,
		competitions.InternationalPrefecture, first, seasons[1]).Scan(&total, &missingName, &missingLocation)
	if err != nil {
		return err
	}
	if total != len(meets) || missingName != 0 || missingLocation != 0 {
		return fmt.Errorf("国際大会の保存結果が不完全です: expected=%d rows=%d missing_name_en=%d missing_location_en=%d", len(meets), total, missingName, missingLocation)
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "imported %d international competitions; missing_name_en=%d missing_location_en=%d; dropped %d past competitions\n", total, missingName, missingLocation, removed)
	return nil
}
