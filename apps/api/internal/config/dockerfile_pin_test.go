package config

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// fromLine は Dockerfile の FROM 行（--platform などの指定・AS の名前を含む）を読む。
var fromLine = regexp.MustCompile(`(?i)^FROM\s+(?:--\S+\s+)*(\S+)(?:\s+AS\s+(\S+))?\s*$`)

// pinnedImage は、タグに加えて内容の digest（@sha256:64桁）で固定したイメージ名。
var pinnedImage = regexp.MustCompile(`^[^@\s]+@sha256:[0-9a-f]{64}$`)

// TestAppDockerfilesPinBaseImagesByDigest は、apps/ と deploy/ の下のすべての Dockerfile が、ベースイメージを
// digest で固定していることを確かめる。タグ（golang:1.27.5-alpine など）は配布元で付け替えられるので、
// 固定していないと、配布元が侵害されたときに中身の違うイメージでビルドされる。身元専用サービス
// （Dockerfile.identity）は氏名・住所の暗号鍵を、deploy/ の運用ジョブは DB のバックアップや金庫の輸出の接続を扱うため、
// API と同じく固定する。
// 同じ Dockerfile の中の前の段（AS で名付けたもの）を参照する FROM は対象外。
func TestAppDockerfilesPinBaseImagesByDigest(t *testing.T) {
	var checked int
	for _, root := range []string{
		filepath.Join("..", "..", ".."),                 // apps/
		filepath.Join("..", "..", "..", "..", "deploy"), // deploy/
	} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == ".next" || strings.HasPrefix(d.Name(), ".") && path != root {
					return filepath.SkipDir
				}
				return nil
			}
			name := d.Name()
			if name != "Dockerfile" && !strings.HasPrefix(name, "Dockerfile.") {
				return nil
			}
			checked++
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			stages := map[string]bool{}
			sc := bufio.NewScanner(f)
			for n := 1; sc.Scan(); n++ {
				m := fromLine.FindStringSubmatch(strings.TrimSpace(sc.Text()))
				if m == nil {
					continue
				}
				image := m[1]
				if !stages[strings.ToLower(image)] && image != "scratch" && !pinnedImage.MatchString(image) {
					t.Errorf("%s:%d: ベースイメージ %q を digest（@sha256:…）で固定してください", path, n, image)
				}
				if m[2] != "" {
					stages[strings.ToLower(m[2])] = true
				}
			}
			return sc.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("apps/・deploy/ の下に Dockerfile が見つかりません（探す場所が変わった）")
	}
}
