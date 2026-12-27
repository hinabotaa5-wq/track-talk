package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/competitions"
	"github.com/hinata/track-talk/apps/api/internal/db"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "print what would be stored without touching the database")
	reminders := flag.Bool("schedule-reminders", false, "list US schedules due for review as JSON")
	flag.Parse()
	if *reminders {
		due, err := competitions.DueUSMajors(time.Now().UTC())
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(due); err != nil {
			log.Fatal(err)
		}
		return
	}

	_ = godotenv.Load()
	_ = godotenv.Load("../../.env")
	var pool *pgxpool.Pool
	if !*dryRun {
		databaseURL := os.Getenv("DATABASE_URL")
		if databaseURL == "" {
			log.Fatal("DATABASE_URL is required")
		}
		var err error
		pool, err = db.NewPool(context.Background(), databaseURL, db.AppNameImport)
		if err != nil {
			log.Fatal(err)
		}
		defer pool.Close()
	}
	allowCountChange := os.Getenv(competitions.AllowCountChangeEnv) == "1"
	if err := run(context.Background(), pool, time.Now(), competitions.FetchDomesticMajors, competitions.FetchUSMajors, allowCountChange); err != nil {
		log.Fatal(err)
	}
}

type fetchMajors func(context.Context, time.Time) ([]competitions.DomesticMajor, error)

// domesticCountRules は国ごとの通常範囲（#2195）。upsert だけで前回の行は消さないので、減少では止めない。
// 日本は対象大会の一覧（2シーズン分）に余裕を見た数、米国は USATF の一覧（最大20ページ）から読む。
var domesticCountRules = map[string]competitions.ImportCountRule{
	"jp": {Label: "国内主要大会（日本）", MinBaseline: 10, Max: len(competitions.DomesticMeets) * 3},
	"us": {Label: "国内主要大会（米国）", MinBaseline: 10, Max: 500},
}

// 国ごとに取得期限とトランザクションを分ける。nil の pool は dry-run。
func run(ctx context.Context, pool *pgxpool.Pool, now time.Time, japan, usa fetchMajors, allowCountChange bool) error {
	var errs []error
	for _, source := range []struct {
		country string
		fetch   fetchMajors
	}{{"jp", japan}, {"us", usa}} {
		country := source.country
		fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		majors, err := source.fetch(fetchCtx, now)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", country, err))
		}
		if country == "jp" {
			n, missing := domesticCoverage(majors)
			fmt.Printf("[jp] distinct=%d missing=%v\n", n, missing)
			// 不足時も得られた行は保存し、米国分も処理してから失敗を返す。
			if n < 25 {
				errs = append(errs, fmt.Errorf("jp: only %d distinct meets, need 25", n))
			}
		}
		if len(majors) == 0 {
			fmt.Printf("[%s] 取り込める大会が無いので前回のデータを残します\n", country)
			continue
		}
		if pool == nil {
			for _, major := range majors {
				fmt.Printf("[%s] %-20s %s  %s  %s  %s\n", country, major.Slug, major.ScheduleLabel, major.Name, major.Venue, major.SiteURL)
			}
			continue
		}
		saveCtx, stop := context.WithTimeout(ctx, time.Minute)
		err = guardDomesticCount(saveCtx, pool, country, majors, allowCountChange)
		if err == nil {
			err = storeDomesticMajors(saveCtx, pool, country, majors)
		}
		stop()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", country, err))
			continue
		}
		fmt.Printf("[%s] imported %d domestic majors\n", country, len(majors))
	}
	return errors.Join(errs...)
}

// guardDomesticCount は、今回取れた年の前回件数と比べて、件数が大きく外れていれば保存の前に止める（#2195）。
func guardDomesticCount(ctx context.Context, pool *pgxpool.Pool, country string, majors []competitions.DomesticMajor, allowCountChange bool) error {
	years := map[int32]bool{}
	list := []int32{}
	for _, m := range majors {
		if y := int32(m.Year); !years[y] {
			years[y] = true
			list = append(list, y)
		}
	}
	var previous int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM domestic_majors WHERE country=$1 AND year = ANY($2)`, country, list).Scan(&previous); err != nil {
		return err
	}
	return competitions.CheckImportCount(domesticCountRules[country], previous, len(majors), allowCountChange)
}

// storeDomesticMajors は (country, slug, year) で upsert するので、今回の実行で見つからなかった回は前の行が残る。
func storeDomesticMajors(ctx context.Context, pool *pgxpool.Pool, country string, majors []competitions.DomesticMajor) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	for _, major := range majors {
		if err := q.UpsertDomesticMajor(ctx, db.UpsertDomesticMajorParams{
			Country:       country,
			Slug:          major.Slug,
			Year:          int32(major.Year),
			Name:          major.Name,
			Category:      major.Category,
			Venue:         major.Venue,
			StartsOn:      major.StartsOn,
			EndsOn:        major.EndsOn,
			ScheduleLabel: major.ScheduleLabel,
			SiteUrl:       major.SiteURL,
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func domesticCoverage(majors []competitions.DomesticMajor) (int, []string) {
	seen := map[string]bool{}
	for _, m := range majors {
		seen[m.Slug] = true
	}
	var missing []string
	for _, m := range competitions.DomesticMeets {
		if !seen[m.Slug] {
			missing = append(missing, m.Slug)
		}
	}
	return len(competitions.DomesticMeets) - len(missing), missing
}
