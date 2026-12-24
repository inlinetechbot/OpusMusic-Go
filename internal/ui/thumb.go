package ui

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"opusmusic-go/internal/config"
	"opusmusic-go/internal/queue"
)

type ThumbFetcher struct {
	cfg    *config.Config
	client *http.Client
}

func NewThumbFetcher(cfg *config.Config) *ThumbFetcher {
	_ = os.MkdirAll("cache", 0o755)
	return &ThumbFetcher{
		cfg: cfg,
		client: &http.Client{
			Timeout: 8 * time.Second,
		},
	}
}

// Get returns a thumbnail path or URL quickly without adding heavy CPU delay to playback.
func (t *ThumbFetcher) Get(ctx context.Context, item *queue.Item) string {
	if !t.cfg.ThumbGen {
		return ""
	}
	if item == nil || item.Thumbnail == "" {
		return t.cfg.DefaultThumb
	}
	out := filepath.Join("cache", item.ID+".jpg")
	if st, err := os.Stat(out); err == nil && st.Size() > 1024 {
		return out
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.Thumbnail, nil)
	if err != nil {
		return item.Thumbnail
	}
	resp, err := t.client.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		if resp != nil {
			resp.Body.Close()
		}
		return item.Thumbnail
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
	if err != nil || len(data) < 1024 {
		return item.Thumbnail
	}
	if err := os.WriteFile(out, data, 0o644); err == nil {
		return out
	}
	return item.Thumbnail
}
