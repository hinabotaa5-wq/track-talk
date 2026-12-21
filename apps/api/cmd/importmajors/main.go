package main

import (
	"context"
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
	_ = godotenv.Load()
	_ = godotenv.Load("../../.env")
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := db.NewPool(ctx, databaseURL, db.AppNameImport)
	if err != nil {
		log.Fatal(err)
	}
	defer pool.Close()

	now := time.Now()
	allowCountChange := os.Getenv(competitions.AllowCountChangeEnv) == "1"
	failed := false
	for _, kind := range []string{competitions.MajorWorlds, competitions.MajorOlympics} {
		hosts, err := competitions.FetchMajorHosts(ctx, kind, now)
		if err != nil {
			log.Printf("%s: %v", kind, err)
			failed = true
			continue
		}
		next, replace := competitions.MajorHostsForStore(hosts)
		if !replace {
			fmt.Fprintf(os.Stdout, "%s: 今後の開催地が無いので前回のデータを残します\n", kind)
			continue
		}
		if err := guardMajorHostsCount(ctx, pool, kind, next, allowCountChange); err != nil {
			log.Printf("%s: %v", kind, err)
			failed = true
			continue
		}
		if err := storeMajorHosts(ctx, pool, kind, next); err != nil {
			log.Printf("%s: %v", kind, err)
			failed = true
			continue
		}
		fmt.Fprintf(os.Stdout, "imported %d %s hosts\n", len(next), kind)
	}
	if failed {
		os.Exit(1)
	}
}

// majorHostsCountRule は今後の開催地（数回分）の通常範囲。取り込みで外れた年の行を消すので、減少でも止める（#2195）。
var majorHostsCountRule = competitions.ImportCountRule{MinBaseline: 3, CheckDrop: true, Max: 20}

// guardMajorHostsCount は、前回の件数から大きく外れていれば保存（と外れた年の削除）の前に止める。
func guardMajorHostsCount(ctx context.Context, pool *pgxpool.Pool, kind string, hosts []competitions.MajorHost, allowCountChange bool) error {
	var previous int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM major_hosts WHERE kind = $1`, kind).Scan(&previous); err != nil {
		return err
	}
	rule := majorHostsCountRule
	rule.Label = "開催地（" + kind + "）"
	return competitions.CheckImportCount(rule, previous, len(hosts), allowCountChange)
}

func storeMajorHosts(ctx context.Context, pool *pgxpool.Pool, kind string, hosts []competitions.MajorHost) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)
	years := make([]int32, 0, len(hosts))
	for _, host := range hosts {
		years = append(years, int32(host.Year))
	}
	if err := q.DeleteMajorHostsNotInYears(ctx, db.DeleteMajorHostsNotInYearsParams{Kind: kind, Years: years}); err != nil {
		return err
	}
	for _, host := range hosts {
		if err := q.UpsertMajorHost(ctx, db.UpsertMajorHostParams{
			Kind:          host.Kind,
			Year:          int32(host.Year),
			Name:          host.Name,
			City:          host.City,
			Country:       host.Country,
			Venue:         host.Venue,
			StartsOn:      host.StartsOn,
			EndsOn:        host.EndsOn,
			ScheduleLabel: host.ScheduleLabel,
			ImageUrl:      host.ImageURL,
			PageUrl:       host.PageURL,
			// 写真の表示情報は ImageURL と組で渡す（#1553）。
			ImageAuthor:     host.ImageAuthor,
			ImageLicense:    host.ImageLicense,
			ImageLicenseUrl: host.ImageLicenseURL,
			ImageSourceUrl:  host.ImageSourceURL,
			ImageTitle:      host.ImageTitle,
		}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
