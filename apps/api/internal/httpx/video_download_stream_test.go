package httpx

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hinata/track-talk/apps/api/internal/cloudinary"
)

type downloadTransport func(*http.Request) (*http.Response, error)

func (f downloadTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestVideoDownloadRelay(t *testing.T) {
	video, err := os.ReadFile("../../../web/public/samples/vertical.mp4")
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "video/mp4" {
			t.Error("missing MP4 request header")
		}
		if r.URL.Query().Get("hold") != "" {
			entered <- struct{}{}
			<-release
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "video.mp4", time.Time{}, bytes.NewReader(video))
	}))
	defer upstream.Close()
	defer unblock()

	client := cloudinary.Client{
		Cloud: "demo", Secret: "test-only",
		HTTP: &http.Client{Transport: downloadTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "res.cloudinary.com" || !bytes.Contains([]byte(r.URL.Path), []byte("/authenticated/s--")) {
				t.Errorf("unexpected playback source: %s %s", r.URL.Host, r.URL.Path)
			}
			target := upstream.URL
			if r.Header.Get("Range") == "bytes=32-" {
				target += "?hold=1"
			}
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, target, nil)
			if err != nil {
				return nil, err
			}
			req.Header = r.Header.Clone()
			return http.DefaultTransport.RoundTrip(req)
		})},
	}
	const asset = "track-talk-coaching/00000000-0000-4000-8000-000000000001"
	router := http.NewServeMux()
	router.HandleFunc("/download", func(w http.ResponseWriter, r *http.Request) {
		if err := streamVideoDownload(w, r, client, asset); err != nil {
			t.Errorf("relay: %v", err)
		}
	})
	router.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server := httptest.NewServer(router)
	defer server.Close()

	checkDownload := func(byteRange string, expectedStatus int, expected []byte) {
		req, err := http.NewRequest(http.MethodGet, server.URL+"/download", nil)
		if err != nil {
			t.Error(err)
			return
		}
		req.Header.Set("Range", byteRange)
		res, err := server.Client().Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer res.Body.Close()
		got, err := io.ReadAll(res.Body)
		if err != nil || !bytes.Equal(got, expected) || res.StatusCode != expectedStatus {
			t.Errorf("relay range %q: status %d, bytes %d, want %d, err %v", byteRange, res.StatusCode, len(got), len(expected), err)
		}
		if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Content-Type") != "video/mp4" || res.Header.Get("Location") != "" {
			t.Errorf("unexpected relay headers: %v", res.Header)
		}
		if expectedStatus == http.StatusPartialContent && res.Header.Get("Content-Range") == "" {
			t.Error("missing Content-Range")
		}
	}

	checkDownload("", http.StatusOK, video)
	checkDownload("bytes=8-31", http.StatusPartialContent, video[8:32])

	measureHealth := func() time.Duration {
		start := time.Now()
		for i := 0; i < 100; i++ {
			res, err := server.Client().Get(server.URL + "/health")
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusNoContent {
				t.Fatalf("health status: %d", res.StatusCode)
			}
		}
		return time.Since(start)
	}
	baseline := min(measureHealth(), measureHealth(), measureHealth())
	var downloads sync.WaitGroup
	downloads.Add(2)
	for i := 0; i < 2; i++ {
		go func() {
			defer downloads.Done()
			checkDownload("bytes=32-", http.StatusPartialContent, video[32:])
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			unblock()
			t.Fatal("two relays did not reach upstream")
		}
	}
	concurrent := min(measureHealth(), measureHealth(), measureHealth())
	unblock()
	downloads.Wait()
	t.Logf("relayed %d bytes; 100 health requests: baseline %v, two downloads %v (%.2fx)",
		len(video), baseline, concurrent, float64(concurrent)/float64(baseline))
	if concurrent > 2*baseline {
		t.Errorf("two downloads raised health response time to more than twice baseline")
	}
}
