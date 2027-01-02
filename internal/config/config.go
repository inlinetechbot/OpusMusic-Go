package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/joho/godotenv"
)

// Non-sensitive bot defaults live directly in config.go so .env only needs secrets/IDs.
const (
	defaultDurationLimitMin = 60
	defaultQueueLimit       = 20
	defaultPlaylistLimit    = 20
	defaultStickerID        = "CAACAgEAAxkBAAEgP2NqTxzvHmExFQoQgMKgpgMOuWjqDAACYwUAAtXZYEXWX3FvXNx8kzwE"
	defaultSupportChannel   = "https://t.me/Alfabots_update"
	defaultSupportChat      = "https://t.me/Alfabots_support"
	defaultAutoLeave        = false
	defaultAutoEnd          = false
	defaultThumbGen         = true
	defaultVideoPlay        = true
	defaultLangCode         = "en"
	defaultThumbURL         = "https://te.legra.ph/file/3e40a408286d4eda24191.jpg"
	defaultPingImg          = "https://files.catbox.moe/1pd1yz.png"
	defaultAPIRace          = 3
	defaultAPITotalTimeout  = 60
	defaultUseAPI           = true
	defaultUseAPIMeta       = true
	defaultAPIPrefetch      = true
	defaultOPUSDLURL        = "https://www.riteshyt.in"
	defaultFoxyAPIURL       = "https://foxry.in"
	defaultRichStart        = true
	defaultRichHelp         = true
	defaultRichQueue        = true
	defaultRichQuote        = true
	defaultRichTimerGap     = 12
	defaultPort             = "8000"
)

type Config struct {
	// Sensitive credentials & IDs (loaded from .env / environment)
	APIID      int32
	APIHash    string
	BotToken   string
	MongoURL   string
	LoggerID   int64
	OwnerIDs   []int64
	Session1   string
	Session2   string
	Session3   string
	CacheID       int64
	OpusDLURL     string
	OpusDLURLSet  bool
	OpusDLKeys    []string
	FoxyAPIURL    string
	FoxyAPIURLSet bool
	FoxyAPIKeys   []string
	CookiesURL    []string

	// Bot settings & UI configuration (filled with built-in defaults; env override optional)
	DurationLimit   int // seconds
	QueueLimit      int
	PlaylistLimit   int
	StickerID       string
	SupportChannel  string
	SupportChat     string
	AutoLeave       bool
	AutoEnd         bool
	ThumbGen        bool
	VideoPlay       bool
	LangCode        string
	DefaultThumb    string
	PingImg         string
	StartImg        []string
	StartVideo      []string
	APIRace         int
	APITotalTimeout int
	UseAPI          bool
	UseAPIMeta      bool
	APIPrefetch     bool
	RichStart       bool
	RichHelp        bool
	RichQueue       bool
	RichQuote       bool
	RichTimerGap    int
	Port            string
}

func Load() (*Config, error) {
	_ = godotenv.Load()

	rawOpusDLURL := strings.TrimRight(strings.TrimSpace(os.Getenv("OPUSDL_URL")), "/")
	opusDLURLSet := rawOpusDLURL != ""
	opusDLURL := rawOpusDLURL
	if opusDLURL == "" {
		opusDLURL = defaultOPUSDLURL
	} else if !strings.HasPrefix(opusDLURL, "http://") && !strings.HasPrefix(opusDLURL, "https://") {
		opusDLURL = "https://" + opusDLURL
	}

	rawFoxyURL := strings.TrimRight(strings.TrimSpace(os.Getenv("FOXY_API_URL")), "/")
	if rawFoxyURL == "" {
		rawFoxyURL = strings.TrimRight(strings.TrimSpace(os.Getenv("FALLBACK_API_URL")), "/")
	}
	foxyURLSet := rawFoxyURL != ""
	foxyAPIURL := rawFoxyURL
	if foxyAPIURL == "" {
		foxyAPIURL = defaultFoxyAPIURL
	} else if !strings.HasPrefix(foxyAPIURL, "http://") && !strings.HasPrefix(foxyAPIURL, "https://") {
		foxyAPIURL = "https://" + foxyAPIURL
	}

	cacheID := envInt64("CACHE_ID", 0)
	if cacheID == 0 {
		cacheID = envInt64("CASH_ID", 0)
	}

	cfg := &Config{
		// Sensitive environment variables
		APIID:         int32(envInt("API_ID", 0)),
		APIHash:       strings.TrimSpace(os.Getenv("API_HASH")),
		BotToken:      strings.TrimSpace(os.Getenv("BOT_TOKEN")),
		MongoURL:      strings.TrimSpace(os.Getenv("MONGO_URL")),
		LoggerID:      envInt64("LOGGER_ID", 0),
		OwnerIDs:      parseInt64List(os.Getenv("OWNER_ID")),
		Session1:      strings.TrimSpace(os.Getenv("SESSION")),
		Session2:      strings.TrimSpace(os.Getenv("SESSION2")),
		Session3:      strings.TrimSpace(os.Getenv("SESSION3")),
		CacheID:       cacheID,
		OpusDLURL:     opusDLURL,
		OpusDLURLSet:  opusDLURLSet,
		FoxyAPIURL:    foxyAPIURL,
		FoxyAPIURLSet: foxyURLSet,

		// Non-sensitive defaults (configured here; env overrides still respected if set)
		DurationLimit:   envInt("DURATION_LIMIT", defaultDurationLimitMin) * 60,
		QueueLimit:      envInt("QUEUE_LIMIT", defaultQueueLimit),
		PlaylistLimit:   envInt("PLAYLIST_LIMIT", defaultPlaylistLimit),
		StickerID:       envStr("STICKER_ID", defaultStickerID),
		SupportChannel:  envStr("SUPPORT_CHANNEL", defaultSupportChannel),
		SupportChat:     envStr("SUPPORT_CHAT", defaultSupportChat),
		AutoLeave:       envBool("AUTO_LEAVE", defaultAutoLeave),
		AutoEnd:         envBool("AUTO_END", defaultAutoEnd),
		ThumbGen:        envBool("THUMB_GEN", defaultThumbGen),
		VideoPlay:       envBool("VIDEO_PLAY", defaultVideoPlay),
		LangCode:        envStr("LANG_CODE", defaultLangCode),
		DefaultThumb:    envStr("DEFAULT_THUMB", defaultThumbURL),
		PingImg:         envStr("PING_IMG", defaultPingImg),
		StartImg:        strings.Fields(os.Getenv("START_IMG")),
		StartVideo:      strings.Fields(os.Getenv("START_VIDEO")),
		APIRace:         maxInt(1, envInt("API_RACE", defaultAPIRace)),
		APITotalTimeout: maxInt(5, envInt("API_TOTAL_TIMEOUT", defaultAPITotalTimeout)),
		UseAPI:          envBool("USE_API", defaultUseAPI),
		UseAPIMeta:      envBool("USE_API_META", defaultUseAPIMeta),
		APIPrefetch:     envBool("API_PREFETCH", defaultAPIPrefetch),
		RichStart:       envBoolDefault("RICH_START", defaultRichStart),
		RichHelp:        envBoolDefault("RICH_HELP", defaultRichHelp),
		RichQueue:       envBoolDefault("RICH_QUEUE", defaultRichQueue),
		RichQuote:       envBoolDefault("RICH_QUOTE", defaultRichQuote),
		RichTimerGap:    maxInt(3, envInt("RICH_TIMER_GAP", defaultRichTimerGap)),
		Port:            envStr("PORT", defaultPort),
	}

	for _, u := range strings.Fields(os.Getenv("COOKIES_URL")) {
		if strings.HasPrefix(u, "http") {
			cfg.CookiesURL = append(cfg.CookiesURL, u)
		}
	}
	parseAPIKeys := func(raw string) []string {
		seen := make(map[string]struct{})
		var out []string
		for _, k := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
			k = strings.TrimSpace(k)
			if k == "" || k == "YOUR_API_KEY" || k == "YOUR_FOXY_API_KEY" {
				continue
			}
			if _, ok := seen[k]; !ok {
				seen[k] = struct{}{}
				out = append(out, k)
			}
		}
		return out
	}

	rawKeys := strings.TrimSpace(os.Getenv("OPUSDL_KEY"))
	if rawKeys == "" {
		rawKeys = strings.TrimSpace(os.Getenv("OPUSDL_KEYS"))
	}
	cfg.OpusDLKeys = parseAPIKeys(rawKeys)

	rawFoxyKeys := strings.TrimSpace(os.Getenv("FOXY_API_KEY"))
	if rawFoxyKeys == "" {
		rawFoxyKeys = strings.TrimSpace(os.Getenv("FOXY_API_KEYS"))
	}
	if rawFoxyKeys == "" {
		rawFoxyKeys = strings.TrimSpace(os.Getenv("FALLBACK_API_KEY"))
	}
	cfg.FoxyAPIKeys = parseAPIKeys(rawFoxyKeys)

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

func envBoolDefault(key string, def bool) bool {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	return v != "0" && !strings.EqualFold(v, "false")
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
