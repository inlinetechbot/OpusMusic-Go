package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"opusmusic-go/internal/config"
)

func TestAloneAPIProtocolAndPrefetchAndLookup(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	fakeMedia := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte{0x55}, MinMediaBytes+1024)...)
	var prefetchHit atomic.Bool
	var bulkHit atomic.Bool

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			q := r.URL.Query()
			if q.Get("api_key") != "k1" && q.Get("api_key") != "" {
				http.Error(w, "bad key", http.StatusUnauthorized)
				return
			}
			// Verify Alone API parameters: query=<videoID>&dl_type=audio|video
			vid := q.Get("query")
			dlType := q.Get("dl_type")
			if vid == "" || (dlType != "audio" && dlType != "video") {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"detail":"Media not found."}`))
				return
			}
			if q.Get("prefetch") == "true" {
				prefetchHit.Store(true)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"status":"queued"}`))
				return
			}
			if vid == "vidjson1234" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{
					"url": srv.URL + "/cdn/audio.mp3",
				})
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMedia)
		case "/cdn/audio.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMedia)
		case "/prefetch_bulk":
			bulkHit.Store(true)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/details":
			if r.URL.Query().Get("link") == "" {
				http.Error(w, "missing link", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"vidid":        "HrnrqYxYrbk",
				"title":        "Alone Test Track",
				"duration_min": "03:45",
				"duration_sec": 225,
				"thumbnail":    "https://i.ytimg.com/vi/HrnrqYxYrbk/hqdefault.jpg",
			})
		case "/search":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{{
					"id":       "HrnrqYxYrbk",
					"title":    "Search Track",
					"duration": "04:10",
				}},
			})
		case "/playlist":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"videos": []map[string]any{{
					"id":       "HrnrqYxYrbk",
					"title":    "Playlist Track 1",
					"duration": "02:30",
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		OpusDLURL:       srv.URL,
		OpusDLKeys:      []string{"k1"},
		UseAPI:          true,
		UseAPIMeta:      true,
		APIPrefetch:     true,
		APIRace:         2,
		APITotalTimeout: 10,
	}
	c := New(cfg, nil, nil)

	// 1) Binary download via query=<id>&dl_type=audio
	p1, err := c.Download(context.Background(), "vidbin12345", false)
	if err != nil || p1 == "" {
		t.Fatalf("expected binary API download success, got p=%q err=%v", p1, err)
	}

	// 2) JSON URL download
	p2, err := c.Download(context.Background(), "vidjson1234", false)
	if err != nil || p2 == "" {
		t.Fatalf("expected JSON URL API download success, got p=%q err=%v", p2, err)
	}

	// 3) Prefetch & bulk prefetch
	if !c.Prefetch("prefvid1234", false) || !prefetchHit.Load() {
		t.Fatalf("expected Prefetch to hit /download?prefetch=true")
	}
	if !c.PrefetchQueue([]string{"a1234567890", "b1234567890"}, false) || !bulkHit.Load() {
		t.Fatalf("expected PrefetchQueue to hit /prefetch_bulk")
	}

	// 4) /details, /search, /playlist
	itLink, err := c.Search(context.Background(), "https://youtu.be/HrnrqYxYrbk?si=test123", 1, false, "Tester")
	if err != nil || itLink == nil || itLink.ID != "HrnrqYxYrbk" || itLink.DurationSec != 225 {
		t.Fatalf("expected /details lookup success, got %+v err=%v", itLink, err)
	}
	itText, err := c.Search(context.Background(), "some song name", 2, false, "Tester")
	if err != nil || itText == nil || itText.ID != "HrnrqYxYrbk" || itText.DurationSec != 250 {
		t.Fatalf("expected /search lookup success, got %+v err=%v", itText, err)
	}
	pl, err := c.Playlist(context.Background(), 5, "Tester", "https://youtube.com/playlist?list=PL123&si=abc", false)
	if err != nil || len(pl) != 1 || pl[0].ID != "HrnrqYxYrbk" {
		t.Fatalf("expected /playlist lookup success, got %+v err=%v", pl, err)
	}
}

func TestPrimaryFailAndStallAutoFallbackToFoxyAPI(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origDir) }()

	fakeMedia := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte{0x77}, MinMediaBytes+1024)...)
	var primaryCalls atomic.Int32
	var foxyCalls atomic.Int32

	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/download" || r.URL.Query().Get("prefetch") == "true" {
			w.WriteHeader(http.StatusOK)
			return
		}
		primaryCalls.Add(1)
		vid := r.URL.Query().Get("query")
		if vid == "stallvid123" {
			w.Header().Set("Content-Type", "audio/mpeg")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ID3partial"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			// Stall longer than client stallTimeout
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"detail":"invalid api key"}`))
	}))
	defer primarySrv.Close()

	var foxySrv *httptest.Server
	foxySrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			foxyCalls.Add(1)
			if r.Header.Get("X-API-Key") != "foxy-secret" || r.Header.Get("Authorization") != "Bearer foxy-secret" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			if r.URL.Query().Get("api_key") != "" {
				t.Errorf("foxy must not leak api_key in URL query")
			}
			q := r.URL.Query().Get("query")
			if q == "https://www.youtube.com/watch?v=stallvid123" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]string{"stream_url": foxySrv.URL + "/cdn/stall.mp3"},
				})
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMedia)
		case "/cdn/stall.mp3":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(fakeMedia)
		default:
			http.NotFound(w, r)
		}
	}))
	defer foxySrv.Close()

	cfg := &config.Config{
		OpusDLURL:       primarySrv.URL,
		OpusDLKeys:      []string{"bad-key"},
		FoxyAPIURL:      foxySrv.URL,
		FoxyAPIKeys:     []string{"foxy-secret"},
		UseAPI:          true,
		APIRace:         1,
		APITotalTimeout: 5,
	}
	c := New(cfg, nil, nil)
	c.stallTimeout = 150 * time.Millisecond

	// Case 1: Primary 403 -> instant circuit break + fallback to FoxyAPI
	p1, err := c.Download(context.Background(), "badkeyvid12", false)
	if err != nil || p1 == "" {
		t.Fatalf("expected fallback to FoxyAPI on 403, got p=%q err=%v", p1, err)
	}
	if foxyCalls.Load() != 1 {
		t.Fatalf("expected 1 foxy call, got %d", foxyCalls.Load())
	}

	// Reset circuit breaker to test Case 2: Primary stalls mid-stream -> fast switch to FoxyAPI
	c.markSuccess(c.apis[0])
	start := time.Now()
	p2, err := c.Download(context.Background(), "stallvid123", false)
	elapsed := time.Since(start)
	if err != nil || p2 == "" {
		t.Fatalf("expected fallback to FoxyAPI on primary stall, got p=%q err=%v", p2, err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("expected fast stall failover (<2s), took %v", elapsed)
	}
	if primaryCalls.Load() < 2 || foxyCalls.Load() != 2 {
		t.Fatalf("unexpected call counts primary=%d foxy=%d", primaryCalls.Load(), foxyCalls.Load())
	}
}

func TestIsNetscapeCookieBOM(t *testing.T) {
	p := filepath.Join(t.TempDir(), "cookie.txt")
	content := "\xef\xbb\xbf# Netscape HTTP Cookie File\n.youtube.com\tTRUE\t/\tTRUE\t0\tPREF\t1\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if !isNetscapeCookie(p) {
		t.Fatalf("expected BOM-prefixed Netscape cookie to be recognized")
	}
}
