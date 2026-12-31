package ui

import (
	"context"
	"strings"

	"opusmusic-go/internal/config"
	"opusmusic-go/internal/queue"
)

type ThumbFetcher struct {
	cfg *config.Config
}

func NewThumbFetcher(cfg *config.Config) *ThumbFetcher {
	return &ThumbFetcher{cfg: cfg}
}

// Get returns the best thumbnail URL/ref immediately with zero blocking disk/HTTP I/O.
func (t *ThumbFetcher) Get(_ context.Context, item *queue.Item) string {
	if !t.cfg.ThumbGen {
		return ""
	}
	if item != nil && item.Thumbnail != "" {
		if strings.HasPrefix(item.Thumbnail, "http://") || strings.HasPrefix(item.Thumbnail, "https://") {
			return item.Thumbnail
		}
	}
	return t.cfg.DefaultThumb
}
