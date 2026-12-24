package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	APIID           int32
	APIHash         string
	BotToken        string
	MongoURL        string
	LoggerID        int64
	OwnerIDs        []int64
	DurationLimit   int // seconds
	QueueLimit      int
	PlaylistLimit   int
	StickerID       string
	Session1        string
	Session2        string
	Session3        string
	SupportChannel  string
	SupportChat     string
	AutoLeave       bool
	AutoEnd         bool
	ThumbGen        bool
	VideoPlay       bool
	LangCode        string
	CookiesURL      []string
	DefaultThumb    string
	PingImg         string
	StartImg        []string
	StartVideo      []string
	CacheID         int64
	OpusDLURL       string
	OpusDLKeys      []string
	APIRace         int
	APITotalTimeout int
	UseAPI          bool
	RichStart       bool
	RichHelp        bool
	RichQueue       bool
	RichQuote       bool
	RichTimerGap    int
	Port            string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	cfg := &Config{
		APIID:           int32(envInt("API_ID", 0)),
		APIHash:         strings.TrimSpace(os.Getenv("API_HASH")),
		BotToken:        strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		MongoURL:        strings.TrimSpace(os.Getenv("MONGO_URL")),
		LoggerID:        envInt64("LOGGER_ID", 0),
		OwnerIDs:        parseInt64List(os.Getenv("OWNER_ID")),
		DurationLimit:   envInt("DURATION_LIMIT", 60) * 60,
		QueueLimit:      envInt("QUEUE_LIMIT", 20),
		PlaylistLimit:   envInt("PLAYLIST_LIMIT", 20),
		StickerID:       envStr("STICKER_ID", "CAACAgEAAxkBAAEgP2NqTxzvHmExFQoQgMKgpgMOuWjqDAACYwUAAtXZYEXWX3FvXNx8kzwE"),
		Session1:        strings.TrimSpace(os.Getenv("SESSION")),
		Session2:        strings.TrimSpace(os.Getenv("SESSION2")),
		Session3:        strings.TrimSpace(os.Getenv("SESSION3")),
		SupportChannel:  envStr("SUPPORT_CHANNEL", "https://t.me/Alfabots_update"),
		SupportChat:     envStr("SUPPORT_CHAT", "https://t.me/Alfabots_support"),
		AutoLeave:       envBool("AUTO_LEAVE", false),
		AutoEnd:         envBool("AUTO_END", false),
		ThumbGen:        envBool("THUMB_GEN", true),
		VideoPlay:       envBool("VIDEO_PLAY", true),
		LangCode:        envStr("LANG_CODE", "en"),
		DefaultThumb:    envStr("DEFAULT_THUMB", "https://te.legra.ph/file/3e40a408286d4eda24191.jpg"),
		PingImg:         envStr("PING_IMG", "https://files.catbox.moe/1pd1yz.png"),
		StartImg:        strings.Fields(os.Getenv("START_IMG")),
		StartVideo:      strings.Fields(os.Getenv("START_VIDEO")),
		CacheID:         envInt64("CACHE_ID", 0),
		OpusDLURL:       strings.TrimRight(strings.TrimSpace(os.Getenv("OPUSDL_URL")), "/"),
		APIRace:         maxInt(1, envInt("API_RACE", 3)),
		APITotalTimeout: maxInt(5, envInt("API_TOTAL_TIMEOUT", 60)),
		UseAPI:          envBool("USE_API", true),
		RichStart:       os.Getenv("RICH_START") != "0",
		RichHelp:        os.Getenv("RICH_HELP") != "0",
		RichQueue:       os.Getenv("RICH_QUEUE") != "0",
		RichQuote:       os.Getenv("RICH_QUOTE") != "0",
		RichTimerGap:    maxInt(3, envInt("RICH_TIMER_GAP", 12)),
		Port:            envStr("PORT", "8000"),
	}

	for _, u := range strings.Fields(os.Getenv("COOKIES_URL")) {
		if strings.HasPrefix(u, "http") {
			cfg.CookiesURL = append(cfg.CookiesURL, u)
		}
	}
	seenKeys := make(map[string]struct{})
	for _, k := range strings.Split(os.Getenv("OPUSDL_KEY"), ",") {
		k = strings.TrimSpace(k)
		if k != "" {
			if _, ok := seenKeys[k]; !ok {
				seenKeys[k] = struct{}{}
				cfg.OpusDLKeys = append(cfg.OpusDLKeys, k)
			}
		}
	}

	var missing []string
	if cfg.APIID == 0 {
		missing = append(missing, "API_ID")
	}
	if cfg.APIHash == "" {
		missing = append(missing, "API_HASH")
	}
	if cfg.BotToken == "" {
		missing = append(missing, "BOT_TOKEN")
	}
	if cfg.MongoURL == "" {
		missing = append(missing, "MONGO_URL")
	}
	if cfg.LoggerID == 0 {
		missing = append(missing, "LOGGER_ID")
	}
	if len(cfg.OwnerIDs) == 0 {
		missing = append(missing, "OWNER_ID")
	}
	if cfg.Session1 == "" {
		missing = append(missing, "SESSION")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}
	return cfg, nil
}

func (c *Config) IsOwner(userID int64) bool {
	for _, id := range c.OwnerIDs {
		if id == userID {
			return true
		}
	}
	return false
}

func envStr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envInt64(key string, def int64) int64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func envBool(key string, def bool) bool {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return strings.EqualFold(v, "true") || v == "1"
	}
	return def
}

func parseInt64List(raw string) []int64 {
	var ids []int64
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if id, err := strconv.ParseInt(part, 10, 64); err == nil && id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
