package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"opusmusic-go/internal/config"
)

func TestAPIDownloadBinaryAndJSON(t *testing.T) {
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

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			urlParam := r.URL.Query().Get("url")
			if bytes.Contains([]byte(urlParam), []byte("vidjson")) {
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
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := &config.Config{
		OpusDLURL:       srv.URL,
		OpusDLKeys:      []string{"k1"},
		UseAPI:          true,
		APIRace:         2,
		APITotalTimeout: 10,
	}
	c := New(cfg, nil, nil)
	if len(c.apis) != 1 {
		t.Fatalf("expected 1 API slot, got %d", len(c.apis))
	}

	p1, err := c.Download(context.Background(), "vidbin12345", false)
	if err != nil || p1 == "" {
		t.Fatalf("expected binary API download success, got p=%q err=%v", p1, err)
	}

	p2, err := c.Download(context.Background(), "vidjson1234", false)
	if err != nil || p2 == "" {
		t.Fatalf("expected JSON URL API download success, got p=%q err=%v", p2, err)
	}

	// Keyless OPUSDL_URL should still register 1 endpoint
	cfgKeyless := &config.Config{
		OpusDLURL:       srv.URL,
		UseAPI:          true,
		APIRace:         1,
		APITotalTimeout: 10,
	}
	c2 := New(cfgKeyless, nil, nil)
	if len(c2.apis) != 1 {
		t.Fatalf("expected 1 keyless API slot, got %d", len(c2.apis))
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
