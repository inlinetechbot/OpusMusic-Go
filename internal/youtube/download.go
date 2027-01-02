package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/db"
	"opusmusic-go/internal/queue"
)

const (
	DownloadDir        = "downloads"
	CookieDir          = "cookies"
	FailThreshold      = 3
	BlockDuration      = 10 * time.Minute
	QuotaBlockDuration = 60 * time.Minute
	MetaTimeout        = 12 * time.Second
	MetaCooldown       = 60 * time.Second
	PrefetchDedup      = 30 * time.Second
	DefaultStallTimout = 15 * time.Second
	FastFailoverCap    = 20 * time.Second
	MaxUploadBytes     = 48 * 1024 * 1024
	MinMediaBytes      = 10_000

	providerAlone = "alone"
	providerFoxy  = "foxy"
)

var (
	audioExts = []string{"mp3", "m4a", "webm", "opus", "ogg", "aac", "mp4"}
	videoExts = []string{"mp4", "mkv", "webm"}
)

type apiEndpoint struct {
	baseURL  string
	key      string
	provider string
	index    int
}

type CacheStorage interface {
	FetchCachedMedia(ctx context.Context, cacheChatID, msgID int64, fileID, destPath string) error
	UploadCachedMedia(ctx context.Context, cacheChatID int64, videoID, filePath string, video bool) (fileID string, msgID int64, err error)
}

type Client struct {
	cfg          *config.Config
	db           *db.Database
	bot          *gotgbot.Bot
	storage      CacheStorage
	baseURL      string
	httpClient   *http.Client
	apis         []apiEndpoint
	fallbackAPIs []apiEndpoint
	stallTimeout time.Duration

	cbMu         sync.Mutex
	failCount    map[string]int
	blockedUntil map[string]time.Time
	apiIdx       int

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex

	uploadMu  sync.Mutex
	uploading map[string]bool

	searchMu    sync.RWMutex
	searchCache map[string]cachedSearch

	metaMu        sync.Mutex
	metaDownUntil time.Time
	prefetchMu    sync.Mutex
	prefetches    map[string]time.Time

	cookieMu sync.RWMutex
	cookies  []string
}

type cachedSearch struct {
	item      *queue.Item
	expiresAt time.Time
}

func New(cfg *config.Config, database *db.Database, bot *gotgbot.Bot) *Client {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   12 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       90 * time.Second,
	}
	c := &Client{
		cfg:          cfg,
		db:           database,
		bot:          bot,
		baseURL:      "https://www.youtube.com/watch?v=",
		httpClient:   &http.Client{Transport: transport},
		stallTimeout: DefaultStallTimout,
		failCount:    make(map[string]int),
		blockedUntil: make(map[string]time.Time),
		locks:        make(map[string]*sync.Mutex),
		uploading:    make(map[string]bool),
		searchCache:  make(map[string]cachedSearch),
		prefetches:   make(map[string]time.Time),
	}

	detectProvider := func(rawURL string) string {
		if strings.Contains(strings.ToLower(rawURL), "foxry") {
			return providerFoxy
		}
		return providerAlone
	}

	if cfg.OpusDLURL != "" {
		prov := detectProvider(cfg.OpusDLURL)
		if len(cfg.OpusDLKeys) > 0 {
			for i, k := range cfg.OpusDLKeys {
				c.apis = append(c.apis, apiEndpoint{
					baseURL:  cfg.OpusDLURL,
					key:      k,
					provider: prov,
					index:    i + 1,
				})
			}
		} else if cfg.OpusDLURLSet {
			c.apis = append(c.apis, apiEndpoint{
				baseURL:  cfg.OpusDLURL,
				provider: prov,
				index:    1,
			})
		}
	}

	if cfg.FoxyAPIURL != "" {
		if len(cfg.FoxyAPIKeys) > 0 {
			for i, k := range cfg.FoxyAPIKeys {
				c.fallbackAPIs = append(c.fallbackAPIs, apiEndpoint{
					baseURL:  cfg.FoxyAPIURL,
					key:      k,
					provider: providerFoxy,
					index:    i + 1,
				})
			}
		} else if cfg.FoxyAPIURLSet {
			c.fallbackAPIs = append(c.fallbackAPIs, apiEndpoint{
				baseURL:  cfg.FoxyAPIURL,
				provider: providerFoxy,
				index:    1,
			})
		}
	}

	if !cfg.UseAPI {
		slog.Warn("Download API disabled via USE_API=false; yt-dlp fallback only")
	} else {
		if len(c.apis) > 0 {
			slog.Info("Primary download API ready", "provider", c.apis[0].provider, "url", cfg.OpusDLURL, "slots", len(c.apis), "race", cfg.APIRace, "timeout_sec", cfg.APITotalTimeout)
		}
		if len(c.fallbackAPIs) > 0 {
			slog.Info("Fallback download API ready", "provider", providerFoxy, "url", cfg.FoxyAPIURL, "slots", len(c.fallbackAPIs))
		}
		if len(c.apis) == 0 && len(c.fallbackAPIs) == 0 {
			slog.Warn("No OPUSDL_KEY or FOXY_API_KEY configured; yt-dlp fallback only")
		}
	}
	_ = os.MkdirAll(DownloadDir, 0o755)
	_ = os.MkdirAll(CookieDir, 0o755)
	c.scanCookies()
	return c
}

func (c *Client) SetCacheStorage(s CacheStorage) {
	c.storage = s
}

func (c *Client) LogVersion() {
	out, err := exec.Command("yt-dlp", "--version").Output()
	if err != nil {
		slog.Warn("yt-dlp version check failed", "error", err)
		return
	}
	slog.Info("yt-dlp version", "version", strings.TrimSpace(string(out)))
}

func (c *Client) SaveCookies(ctx context.Context, urls []string) {
	if len(urls) == 0 {
		return
	}
	saved := 0
	for i, raw := range urls {
		link := raw
		if strings.Contains(raw, "batbin.me") {
			parts := strings.Split(strings.TrimRight(raw, "/"), "/")
			link = "https://batbin.me/raw/" + parts[len(parts)-1]
		}
		dest := filepath.Join(CookieDir, fmt.Sprintf("cookie_%d.txt", i))
		var body []byte
		for attempt := 0; attempt < 3; attempt++ {
			reqCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, link, nil)
			if err != nil {
				cancel()
				break
			}
			req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/126.0 Safari/537.36")
			req.Header.Set("Accept", "text/plain,*/*")
			resp, err := c.httpClient.Do(req)
			if err == nil && resp.StatusCode == http.StatusOK {
				body, _ = io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024))
				resp.Body.Close()
				cancel()
				break
			}
			if resp != nil {
				resp.Body.Close()
			}
			cancel()
			time.Sleep(2 * time.Second)
		}
		if len(body) == 0 {
			continue
		}
		if err := os.WriteFile(dest, body, 0o644); err != nil {
			continue
		}
		if isNetscapeCookie(dest) {
			saved++
		} else {
			_ = os.Remove(dest)
		}
	}
	c.scanCookies()
	slog.Info("Cookies saved", "saved", saved, "total", len(urls))
}

func (c *Client) scanCookies() {
	entries, err := os.ReadDir(CookieDir)
	if err != nil {
		return
	}
	var valid []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		p := filepath.Join(CookieDir, e.Name())
		if isNetscapeCookie(p) {
			valid = append(valid, p)
		}
	}
	c.cookieMu.Lock()
	c.cookies = valid
	c.cookieMu.Unlock()
}

func (c *Client) randomCookie() string {
	c.cookieMu.RLock()
	defer c.cookieMu.RUnlock()
	if len(c.cookies) == 0 {
		return ""
	}
	return c.cookies[rand.Intn(len(c.cookies))]
}

func isNetscapeCookie(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, _ := f.Read(buf)
	head := strings.TrimPrefix(string(buf[:n]), "\xef\xbb\xbf")
	head = strings.TrimLeft(head, " \t\r\n")
	if strings.HasPrefix(head, "# Netscape") || strings.HasPrefix(head, "# HTTP Cookie") {
		return true
	}
	for _, ln := range strings.Split(head, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if strings.Count(ln, "\t") >= 6 {
			return true
		}
		break
	}
	return false
}

func LooksLikeMedia(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.Size() < MinMediaBytes {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 16)
	n, err := f.Read(buf)
	if err != nil || n == 0 {
		return false
	}
	trimmed := strings.TrimSpace(string(buf[:n]))
	if trimmed == "" {
		return false
	}
	return trimmed[0] != '{' && trimmed[0] != '<' && trimmed[0] != '['
}

// ValidateMediaFile verifies both basic media sanity and (if ffprobe is available)
// that the file actually contains a decodable audio stream so ffmpeg won't crash in VC.
func ValidateMediaFile(path string) bool {
	if !LooksLikeMedia(path) {
		return false
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(
		ctx,
		"ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_type",
		"-of", "csv=p=0",
		path,
	).Output()
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(out)), "audio")
}

func (c *Client) FindDownloaded(videoID string, video bool) string {
	exts := audioExts
	if video {
		exts = videoExts
	}
	for _, ext := range exts {
		p := filepath.Join(DownloadDir, videoID+"."+ext)
		if LooksLikeMedia(p) {
			return p
		}
	}
	return ""
}

func (c *Client) videoLock(videoID string, video bool) *sync.Mutex {
	vint := 0
	if video {
		vint = 1
	}
	key := fmt.Sprintf("%s:%d", videoID, vint)

	c.locksMu.Lock()
	defer c.locksMu.Unlock()
	if len(c.locks) > 500 {
		c.locks = make(map[string]*sync.Mutex)
	}
	mu, ok := c.locks[key]
	if !ok {
		mu = &sync.Mutex{}
		c.locks[key] = mu
	}
	return mu
}

// Download runs singleflight-locked lookup: Disk -> Telegram Cache -> OPUSDL API race -> yt-dlp fallback.
func (c *Client) Download(ctx context.Context, videoID string, video bool) (string, error) {
	mu := c.videoLock(videoID, video)
	mu.Lock()
	defer mu.Unlock()

	if p := c.FindDownloaded(videoID, video); p != "" {
		if ValidateMediaFile(p) {
			return p, nil
		}
		_ = os.Remove(p)
	}

	if c.cfg.CacheID != 0 {
		if p := c.cacheGet(ctx, videoID, video); p != "" {
			return p, nil
		}
	}

	start := time.Now()
	var filePath string
	if c.cfg.UseAPI {
		if len(c.apis) > 0 {
			if c.apis[0].provider == providerAlone {
				go c.Prefetch(videoID, video)
			}
			primaryTimeout := time.Duration(c.cfg.APITotalTimeout) * time.Second
			if len(c.fallbackAPIs) > 0 && (primaryTimeout <= 0 || primaryTimeout > FastFailoverCap) {
				primaryTimeout = FastFailoverCap
			}
			filePath = c.apiDownloadTier(ctx, "primary", c.apis, videoID, video, primaryTimeout)
			if filePath != "" {
				slog.Info("Primary API download success", "id", videoID, "elapsed", time.Since(start).Round(time.Millisecond))
			} else if len(c.fallbackAPIs) > 0 {
				slog.Warn("Primary API failed/stalled, switching fast to fallback API", "id", videoID, "fallback", cfgProviderName(c.fallbackAPIs))
			}
		}
		if filePath == "" && len(c.fallbackAPIs) > 0 {
			fbStart := time.Now()
			fbTimeout := time.Duration(c.cfg.APITotalTimeout) * time.Second
			if fbTimeout <= 0 {
				fbTimeout = 60 * time.Second
			}
			filePath = c.apiDownloadTier(ctx, "fallback", c.fallbackAPIs, videoID, video, fbTimeout)
			if filePath != "" {
				slog.Info("Fallback API download success", "id", videoID, "provider", cfgProviderName(c.fallbackAPIs), "elapsed", time.Since(fbStart).Round(time.Millisecond))
			}
		}
	}

	if filePath == "" {
		t1 := time.Now()
		filePath = c.ytdlpDownload(ctx, videoID, video)
		if filePath != "" {
			slog.Info("yt-dlp download success", "id", videoID, "elapsed", time.Since(t1).Round(time.Millisecond))
		}
	}

	if filePath == "" {
		return "", fmt.Errorf("download failed for %s", videoID)
	}

	if c.cfg.CacheID != 0 {
		go c.cachePut(videoID, filePath, video)
	}
	return filePath, nil
}

// ── OPUSDL API Race + Circuit Breaker ────────────────────────────────────────

func cfgProviderName(apis []apiEndpoint) string {
	if len(apis) == 0 {
		return "none"
	}
	return apis[0].provider
}

func (c *Client) apiKeyID(api apiEndpoint) string {
	return api.provider + "::" + api.baseURL + "::" + api.key
}

func (c *Client) isBlocked(api apiEndpoint) bool {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	id := c.apiKeyID(api)
	if until, ok := c.blockedUntil[id]; ok && time.Now().Before(until) {
		return true
	}
	if c.failCount[id] >= FailThreshold {
		c.failCount[id] = 0
	}
	return false
}

func (c *Client) markFail(api apiEndpoint, dur time.Duration, instant bool) {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	id := c.apiKeyID(api)
	if instant {
		c.failCount[id] = FailThreshold
	} else {
		c.failCount[id]++
	}
	if c.failCount[id] >= FailThreshold {
		c.blockedUntil[id] = time.Now().Add(dur)
		slog.Warn("API slot blocked", "slot", api.index, "minutes", int(dur.Minutes()))
	}
}

func (c *Client) markSuccess(api apiEndpoint) {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	id := c.apiKeyID(api)
	c.failCount[id] = 0
	delete(c.blockedUntil, id)
}

func (c *Client) pickAPI(pool ...[]apiEndpoint) (apiEndpoint, bool) {
	c.cbMu.Lock()
	defer c.cbMu.Unlock()
	now := time.Now()
	lists := pool
	if len(lists) == 0 {
		lists = [][]apiEndpoint{c.apis, c.fallbackAPIs}
	}
	for _, list := range lists {
		for _, api := range list {
			until, ok := c.blockedUntil[c.apiKeyID(api)]
			if !ok || !now.Before(until) {
				return api, true
			}
		}
	}
	return apiEndpoint{}, false
}

func (c *Client) applyAuth(req *http.Request, q url.Values, api apiEndpoint) {
	if api.provider == providerFoxy {
		req.Header.Set("Accept", "*/*")
		req.Header.Set("User-Agent", "FoxyAPI-Youtube/1.0")
		if api.key != "" {
			req.Header.Set("X-API-Key", api.key)
			req.Header.Set("Authorization", "Bearer "+api.key)
		}
		return
	}
	if api.key != "" {
		q.Set("api_key", api.key)
	}
}

// Prefetch notifies the OPUSDL API server in advance to warm up the track.
func (c *Client) Prefetch(videoID string, video bool) bool {
	if !c.cfg.UseAPI || !c.cfg.APIPrefetch || len(c.apis) == 0 || videoID == "" {
		return false
	}
	dlType := "audio"
	if video {
		dlType = "video"
	}
	ck := videoID + "_" + dlType
	now := time.Now()

	c.prefetchMu.Lock()
	if exp, ok := c.prefetches[ck]; ok && now.Before(exp) {
		c.prefetchMu.Unlock()
		return true
	}
	if len(c.prefetches) > 100 {
		for k, v := range c.prefetches {
			if now.After(v) {
				delete(c.prefetches, k)
			}
		}
	}
	c.prefetches[ck] = now.Add(PrefetchDedup)
	c.prefetchMu.Unlock()

	api, ok := c.pickAPI(c.apis)
	if !ok || api.provider != providerAlone {
		return false
	}
	q := url.Values{}
	q.Set("query", videoID)
	q.Set("dl_type", dlType)
	q.Set("prefetch", "true")
	if api.key != "" {
		q.Set("api_key", api.key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api.baseURL+"/download?"+q.Encode(), nil)
	if err != nil {
		return false
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// PrefetchQueue sends a bulk prefetch hint to /prefetch_bulk for upcoming tracks.
func (c *Client) PrefetchQueue(videoIDs []string, video bool) bool {
	if !c.cfg.UseAPI || !c.cfg.APIPrefetch || len(c.apis) == 0 || len(videoIDs) == 0 {
		return false
	}
	api, ok := c.pickAPI(c.apis)
	if !ok || api.provider != providerAlone {
		return false
	}
	dlType := "audio"
	if video {
		dlType = "video"
	}
	payload, err := json.Marshal(map[string]any{
		"queries": videoIDs,
		"dl_type": dlType,
	})
	if err != nil {
		return false
	}
	u := api.baseURL + "/prefetch_bulk"
	if api.key != "" {
		u += "?api_key=" + url.QueryEscape(api.key)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (c *Client) apiGetJSON(ctx context.Context, path string, params url.Values) ([]byte, bool) {
	if !c.cfg.UseAPI || !c.cfg.UseAPIMeta || (len(c.apis) == 0 && len(c.fallbackAPIs) == 0) {
		return nil, false
	}
	c.metaMu.Lock()
	down := time.Now().Before(c.metaDownUntil)
	c.metaMu.Unlock()
	if down {
		return nil, false
	}
	api, ok := c.pickAPI(c.apis, c.fallbackAPIs)
	if !ok {
		return nil, false
	}
	q := url.Values{}
	for k, vs := range params {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	reqCtx, cancel := context.WithTimeout(ctx, MetaTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, api.baseURL+path, nil)
	if err != nil {
		return nil, false
	}
	c.applyAuth(req, q, api)
	if enc := q.Encode(); enc != "" {
		req.URL.RawQuery = enc
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		slog.Warn("Meta API error", "provider", api.provider, "path", path, "slot", api.index, "error", err)
		c.metaMu.Lock()
		c.metaDownUntil = time.Now().Add(MetaCooldown)
		c.metaMu.Unlock()
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		slog.Warn("Meta API status", "provider", api.provider, "path", path, "slot", api.index, "status", resp.StatusCode)
		c.metaMu.Lock()
		c.metaDownUntil = time.Now().Add(MetaCooldown)
		c.metaMu.Unlock()
		return nil, false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil || len(raw) == 0 {
		return nil, false
	}
	return raw, true
}

func (c *Client) apiDownloadTier(ctx context.Context, tier string, endpoints []apiEndpoint, videoID string, video bool, totalTimeout time.Duration) string {
	startTime := time.Now()
	var available []apiEndpoint
	for _, api := range endpoints {
		if !c.isBlocked(api) {
			available = append(available, api)
		}
	}
	if len(available) == 0 {
		slog.Warn("All API slots blocked in tier", "tier", tier, "id", videoID, "slots", len(endpoints))
		return ""
	}

	c.cbMu.Lock()
	start := c.apiIdx % len(available)
	c.apiIdx++
	c.cbMu.Unlock()

	ordered := append(available[start:], available[:start]...)
	if len(ordered) > c.cfg.APIRace {
		ordered = ordered[:c.cfg.APIRace]
	}

	ext := "mp3"
	if video {
		ext = "mp4"
	}
	finalPath := filepath.Join(DownloadDir, videoID+"."+ext)

	if totalTimeout <= 0 {
		totalTimeout = 60 * time.Second
	}
	raceCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()

	type raceResult struct {
		tmpPath string
		api     apiEndpoint
	}
	winCh := make(chan raceResult, len(ordered))
	var wg sync.WaitGroup

	for slot, api := range ordered {
		wg.Add(1)
		go func(slot int, api apiEndpoint) {
			defer wg.Done()
			tmp := c.trySingleAPI(raceCtx, tier, api, videoID, video, ext, slot)
			if tmp != "" {
				select {
				case winCh <- raceResult{tmpPath: tmp, api: api}:
				default:
					_ = os.Remove(tmp)
				}
			}
		}(slot, api)
	}

	go func() {
		wg.Wait()
		close(winCh)
	}()

	winner, ok := <-winCh
	cancel() // immediately cancel losing API downloads
	if !ok || winner.tmpPath == "" {
		slog.Warn("API tier failed", "tier", tier, "id", videoID, "video", video, "elapsed", time.Since(startTime).Round(time.Millisecond))
		return ""
	}

	if err := os.Rename(winner.tmpPath, finalPath); err != nil {
		_ = os.Remove(winner.tmpPath)
		return ""
	}
	// Clean any stray winners
	for extra := range winCh {
		if extra.tmpPath != "" && extra.tmpPath != winner.tmpPath {
			_ = os.Remove(extra.tmpPath)
		}
	}
	return finalPath
}

func extractMediaURLFromJSON(raw []byte) string {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	preferred := []string{
		"stream_url", "streamUrl", "stream", "audio_url", "video_url",
		"direct_url", "download_url", "downloadUrl", "url", "file_url", "source", "link",
	}
	var walk func(any) string
	walk = func(node any) string {
		switch v := node.(type) {
		case string:
			if strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") {
				return v
			}
		case map[string]any:
			for _, k := range preferred {
				if s, ok := v[k].(string); ok && (strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")) {
					return s
				}
			}
			for _, child := range v {
				if found := walk(child); found != "" {
					return found
				}
			}
		case []any:
			for _, child := range v {
				if found := walk(child); found != "" {
					return found
				}
			}
		}
		return ""
	}
	return walk(parsed)
}

type stallReader struct {
	r       io.Reader
	timeout time.Duration
	cancel  context.CancelFunc
	timer   *time.Timer
	mu      sync.Mutex
	stopped bool
}

func newStallReader(r io.Reader, timeout time.Duration, cancel context.CancelFunc) *stallReader {
	sr := &stallReader{r: r, timeout: timeout, cancel: cancel}
	if timeout > 0 {
		sr.timer = time.AfterFunc(timeout, func() {
			sr.mu.Lock()
			stopped := sr.stopped
			sr.mu.Unlock()
			if !stopped {
				cancel()
			}
		})
	}
	return sr
}

func (sr *stallReader) Read(p []byte) (int, error) {
	n, err := sr.r.Read(p)
	if n > 0 && sr.timer != nil {
		sr.timer.Reset(sr.timeout)
	}
	return n, err
}

func (sr *stallReader) Close() {
	sr.mu.Lock()
	sr.stopped = true
	if sr.timer != nil {
		sr.timer.Stop()
	}
	sr.mu.Unlock()
}

func (c *Client) downloadMediaBodyToFile(ctx context.Context, body io.Reader, tmp string) (int64, error) {
	f, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	buf := make([]byte, 128*1024)
	n, copyErr := io.CopyBuffer(f, body, buf)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return n, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return n, closeErr
	}
	_ = ctx
	return n, nil
}

func (c *Client) trySingleAPI(ctx context.Context, tier string, api apiEndpoint, videoID string, video bool, ext string, slot int) string {
	tmp := filepath.Join(DownloadDir, fmt.Sprintf("%s.%s.%s.%d.part", videoID, ext, tier, slot))
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()

	q := url.Values{}
	if api.provider == providerFoxy {
		q.Set("query", c.baseURL+videoID)
	} else {
		q.Set("query", videoID)
	}
	if video {
		q.Set("dl_type", "video")
	} else {
		q.Set("dl_type", "audio")
	}

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, api.baseURL+"/download", nil)
	if err != nil {
		return ""
	}
	c.applyAuth(req, q, api)
	req.URL.RawQuery = q.Encode()

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("Download API request error", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "error", err)
			c.markFail(api, BlockDuration, false)
		}
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		snipRaw, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		slog.Warn("Download API bad status", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "status", resp.StatusCode, "body", strings.TrimSpace(string(snipRaw)))
		if resp.StatusCode == 401 || resp.StatusCode == 402 || resp.StatusCode == 403 || resp.StatusCode == 429 {
			c.markFail(api, QuotaBlockDuration, true)
		} else {
			c.markFail(api, BlockDuration, false)
		}
		return ""
	}

	sr := newStallReader(resp.Body, c.stallTimeout, cancelReq)
	defer sr.Close()

	fetchStreamURL := func(mediaURL string) bool {
		req2Ctx, cancel2 := context.WithCancel(ctx)
		defer cancel2()
		req2, err2 := http.NewRequestWithContext(req2Ctx, http.MethodGet, mediaURL, nil)
		if err2 != nil {
			return false
		}
		resp2, err2 := c.httpClient.Do(req2)
		if err2 != nil {
			return false
		}
		defer resp2.Body.Close()
		if resp2.StatusCode != http.StatusOK {
			return false
		}
		sr2 := newStallReader(resp2.Body, c.stallTimeout, cancel2)
		defer sr2.Close()
		if _, err3 := c.downloadMediaBodyToFile(req2Ctx, sr2, tmp); err3 == nil && LooksLikeMedia(tmp) {
			return true
		}
		return false
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "json") || strings.Contains(ct, "text/") {
		raw, err := io.ReadAll(io.LimitReader(sr, 512*1024))
		if err != nil {
			if ctx.Err() == nil {
				c.markFail(api, BlockDuration, false)
			}
			return ""
		}
		if mediaURL := extractMediaURLFromJSON(raw); mediaURL != "" && fetchStreamURL(mediaURL) {
			c.markSuccess(api)
			return tmp
		}
		_ = os.Remove(tmp)
		slog.Warn("Download API returned non-media JSON/text", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "body", strings.TrimSpace(string(raw[:min(len(raw), 200)])))
		c.markFail(api, BlockDuration, false)
		return ""
	}

	// Peek initial bytes in case server sent JSON without application/json Content-Type.
	head := make([]byte, 512)
	hn, readErr := io.ReadFull(sr, head)
	if readErr != nil && readErr != io.ErrUnexpectedEOF && readErr != io.EOF {
		if ctx.Err() == nil {
			slog.Warn("Download API read/stall error", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "error", readErr)
			c.markFail(api, BlockDuration, false)
		}
		return ""
	}
	head = head[:hn]
	trimmed := bytes.TrimSpace(head)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		rest, _ := io.ReadAll(io.LimitReader(sr, 512*1024))
		full := append(head, rest...)
		if mediaURL := extractMediaURLFromJSON(full); mediaURL != "" && fetchStreamURL(mediaURL) {
			c.markSuccess(api)
			return tmp
		}
		_ = os.Remove(tmp)
		slog.Warn("Download API returned JSON error", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "body", strings.TrimSpace(string(full[:min(len(full), 200)])))
		c.markFail(api, BlockDuration, false)
		return ""
	}

	if _, err := c.downloadMediaBodyToFile(reqCtx, io.MultiReader(bytes.NewReader(head), sr), tmp); err != nil {
		if ctx.Err() == nil {
			slog.Warn("Download API stream stalled/failed", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "error", err)
			c.markFail(api, BlockDuration, false)
		}
		return ""
	}

	if LooksLikeMedia(tmp) {
		c.markSuccess(api)
		return tmp
	}
	_ = os.Remove(tmp)
	slog.Warn("Download API returned invalid/small media", "tier", tier, "provider", api.provider, "slot", api.index, "id", videoID, "content_type", ct)
	c.markFail(api, BlockDuration, false)
	return ""
}

// ── yt-dlp fallback ──────────────────────────────────────────────────────────

func (c *Client) ytdlpDownload(ctx context.Context, videoID string, video bool) string {
	cookie := c.randomCookie()
	attempts := []string{""}
	if cookie != "" {
		attempts = []string{cookie, ""}
	}

	for _, ck := range attempts {
		if p := c.ytdlpRun(ctx, videoID, video, ck); p != "" {
			return p
		}
	}
	return ""
}

func (c *Client) ytdlpRun(ctx context.Context, videoID string, video bool, cookie string) string {
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	args := []string{
		"--quiet",
		"--no-warnings",
		"--no-playlist",
		"--no-check-certificates",
		"--retries", "2",
		"--fragment-retries", "2",
		"--concurrent-fragments", "4",
		"--no-mtime",
		"--socket-timeout", "10",
		"--geo-bypass",
		"--match-filter", fmt.Sprintf("duration < %d", c.cfg.DurationLimit),
		"-o", filepath.Join(DownloadDir, "%(id)s.%(ext)s"),
	}
	if video {
		args = append(args, "-f", "bestvideo[height<=720]+bestaudio/best[height<=720]/best", "--merge-output-format", "mp4")
	} else {
		args = append(args, "-f", "bestaudio[ext=m4a]/bestaudio/best")
	}
	if cookie != "" {
		args = append(args, "--cookies", cookie)
	} else {
		args = append(args, "--extractor-args", "youtube:player_client=android_vr,ios,android")
	}
	args = append(args, "--no-cache-dir", c.baseURL+videoID)

	cmd := exec.CommandContext(runCtx, "yt-dlp", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		slog.Warn("yt-dlp failed", "id", videoID, "cookie", cookie != "", "error", err, "output", msg)
	}

	if p := c.FindDownloaded(videoID, video); p != "" && ValidateMediaFile(p) {
		return p
	}
	matches, _ := filepath.Glob(filepath.Join(DownloadDir, videoID+".*"))
	for _, m := range matches {
		if strings.HasSuffix(m, ".part") || strings.HasSuffix(m, ".ytdl") {
			continue
		}
		if ValidateMediaFile(m) {
			return m
		}
	}
	return ""
}

// ── Telegram Cache Group (MongoDB songcache + MTProto storage) ───────────────

func cacheKey(videoID string, video bool) string {
	if video {
		return videoID + ":v"
	}
	return videoID
}

func (c *Client) cacheGet(ctx context.Context, videoID string, video bool) string {
	if c.storage == nil {
		return ""
	}
	key := cacheKey(videoID, video)
	entry, err := c.db.GetSongCache(ctx, key)
	if err != nil || entry == nil {
		return ""
	}

	ext := entry.Ext
	if ext == "" {
		if video {
			ext = "mp4"
		} else {
			ext = "mp3"
		}
	}
	dest := filepath.Join(DownloadDir, videoID+"."+ext)
	_ = os.Remove(dest)

	fetchCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()

	if err := c.storage.FetchCachedMedia(fetchCtx, c.cfg.CacheID, entry.MessageID, entry.FileID, dest); err == nil && ValidateMediaFile(dest) {
		slog.Info("Cache hit", "id", videoID, "video", video)
		return dest
	}
	_ = os.Remove(dest)
	c.db.DeleteSongCache(ctx, key)
	return ""
}

func (c *Client) cachePut(videoID, filePath string, video bool) {
	if c.storage == nil || c.cfg.CacheID == 0 || filePath == "" {
		return
	}
	key := cacheKey(videoID, video)

	c.uploadMu.Lock()
	if c.uploading[key] {
		c.uploadMu.Unlock()
		return
	}
	c.uploading[key] = true
	c.uploadMu.Unlock()

	defer func() {
		c.uploadMu.Lock()
		delete(c.uploading, key)
		c.uploadMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if existing, _ := c.db.GetSongCache(ctx, key); existing != nil {
		return
	}
	st, err := os.Stat(filePath)
	if err != nil || st.Size() > MaxUploadBytes {
		return
	}

	// One upload at a time to keep RAM tiny
	c.uploadMu.Lock()
	fileID, msgID, err := c.storage.UploadCachedMedia(ctx, c.cfg.CacheID, videoID, filePath, video)
	c.uploadMu.Unlock()
	if err != nil {
		slog.Warn("Cache upload failed", "id", videoID, "error", err)
		return
	}

	ext := strings.TrimPrefix(filepath.Ext(filePath), ".")
	if ext == "" {
		if video {
			ext = "mp4"
		} else {
			ext = "mp3"
		}
	}
	_ = c.db.PutSongCache(ctx, db.SongCacheEntry{
		ID:        key,
		FileID:    fileID,
		MessageID: msgID,
		Ext:       ext,
	})
	slog.Info("Saved to cache group", "id", videoID)
}
