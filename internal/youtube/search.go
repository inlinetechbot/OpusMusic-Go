package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"opusmusic-go/internal/queue"
)

const searchCacheTTL = 15 * time.Minute

var (
	ytValidRe   = regexp.MustCompile(`(?i)(https?://)?(www\.|m\.|music\.)?(youtube\.com/(watch\?v=|shorts/|playlist\?list=)|youtu\.be/)([A-Za-z0-9_-]{11}|[A-Za-z0-9_-]{12,})`)
	ytInvalidRe = regexp.MustCompile(`(?i)(https?://)?(www\.|m\.|music\.)?youtube\.com/(channel/|c/|user/|@|results\?|feed/|clip/|live/|embed/|hashtag/|post/|community)`)
	ytIDRe      = regexp.MustCompile(`(?:youtube\.com/(?:[^/]+/.+/|(?:v|e(?:mbed)?)/|shorts/|.*[?&]v=)|youtu\.be/)([A-Za-z0-9_-]{11})`)
	siParamRe   = regexp.MustCompile(`[?&]si=[^&]*`)
)

func cleanLink(link string) string {
	return siParamRe.ReplaceAllString(strings.TrimSpace(link), "")
}

func ValidURL(raw string) bool {
	return raw != "" && ytValidRe.MatchString(raw)
}

func InvalidURL(raw string) bool {
	return raw != "" && ytInvalidRe.MatchString(raw)
}

func ExtractVideoID(raw string) string {
	m := ytIDRe.FindStringSubmatch(raw)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func ToSeconds(dur string) int {
	dur = strings.TrimSpace(dur)
	if dur == "" {
		return 0
	}
	parts := strings.Split(dur, ":")
	total := 0
	mul := 1
	for i := len(parts) - 1; i >= 0; i-- {
		v, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil {
			return 0
		}
		total += v * mul
		mul *= 60
	}
	return total
}

func FormatDuration(sec int) string {
	if sec <= 0 {
		return "00:00"
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// Search searches YouTube quickly via in-memory TTL cache -> OPUSDL API (/details,/search) -> Innertube HTTP -> yt-dlp fallback.
func (c *Client) Search(ctx context.Context, query string, msgID int64, video bool, user string) (*queue.Item, error) {
	query = cleanLink(query)
	if query == "" {
		return nil, fmt.Errorf("empty query")
	}

	cacheKey := fmt.Sprintf("%s:%v", strings.ToLower(query), video)
	if vid := ExtractVideoID(query); vid != "" {
		cacheKey = fmt.Sprintf("vid:%s:%v", vid, video)
	}

	c.searchMu.RLock()
	if ce, ok := c.searchCache[cacheKey]; ok && time.Now().Before(ce.expiresAt) && ce.item != nil {
		cp := ce.item.Clone()
		cp.MessageID = msgID
		cp.User = user
		c.searchMu.RUnlock()
		return cp, nil
	}
	c.searchMu.RUnlock()

	var result *queue.Item
	var err error
	if item := c.apiLookup(ctx, query, msgID, video, user); item != nil {
		result = item
	} else if vid := ExtractVideoID(query); vid != "" {
		if item, e := c.fetchInnertubePlayer(ctx, vid, msgID, video, user); e == nil && item != nil {
			result = item
		} else if item, e := c.searchInnertubeOne(ctx, vid, msgID, video, user); e == nil && item != nil {
			result = item
		} else {
			result, err = c.searchYtDlpOne(ctx, c.baseURL+vid, msgID, video, user)
		}
	} else {
		items, e := c.SearchMany(ctx, query, 3, video, user)
		if e == nil && len(items) > 0 {
			items[0].MessageID = msgID
			result = items[0]
		} else {
			result, err = c.searchYtDlpOne(ctx, "ytsearch1:"+query, msgID, video, user)
		}
	}

	if err == nil && result != nil {
		cp := result.Clone()
		cp.MessageID = 0
		cp.User = ""
		cp.FilePath = ""
		c.searchMu.Lock()
		if len(c.searchCache) > 500 {
			clear(c.searchCache)
		}
		c.searchCache[cacheKey] = cachedSearch{
			item:      cp,
			expiresAt: time.Now().Add(searchCacheTTL),
		}
		c.searchMu.Unlock()
	}
	return result, err
}

func (c *Client) fetchInnertubePlayer(ctx context.Context, vid string, msgID int64, video bool, user string) (*queue.Item, error) {
	payload := map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "ANDROID",
				"clientVersion": "19.09.37",
				"hl":            "en",
				"gl":            "US",
			},
		},
		"videoId": vid,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://www.youtube.com/youtubei/v1/player?prettyPrint=false", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "com.google.android.youtube/19.09.37 (Linux; U; Android 11) gzip")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("player status %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		VideoDetails struct {
			VideoID       string `json:"videoId"`
			Title         string `json:"title"`
			LengthSeconds string `json:"lengthSeconds"`
			Author        string `json:"author"`
			ViewCount     string `json:"viewCount"`
			IsLiveContent bool   `json:"isLiveContent"`
			Thumbnail     struct {
				Thumbnails []struct {
					URL string `json:"url"`
				} `json:"thumbnails"`
			} `json:"thumbnail"`
		} `json:"videoDetails"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	vd := parsed.VideoDetails
	if vd.VideoID == "" || vd.Title == "" || vd.IsLiveContent {
		return nil, fmt.Errorf("invalid player details")
	}
	durSec, _ := strconv.Atoi(vd.LengthSeconds)
	if durSec <= 0 {
		return nil, fmt.Errorf("zero duration")
	}
	title := vd.Title
	if len([]rune(title)) > 48 {
		title = string([]rune(title)[:48])
	}
	thumb := fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", vd.VideoID)
	if n := len(vd.Thumbnail.Thumbnails); n > 0 && vd.Thumbnail.Thumbnails[n-1].URL != "" {
		thumb = strings.Split(vd.Thumbnail.Thumbnails[n-1].URL, "?")[0]
	}
	return &queue.Item{
		ID:          vd.VideoID,
		ChannelName: vd.Author,
		Duration:    FormatDuration(durSec),
		DurationSec: durSec,
		MessageID:   msgID,
		Title:       title,
		Thumbnail:   thumb,
		URL:         c.baseURL + vd.VideoID,
		User:        user,
		ViewCount:   vd.ViewCount,
		Video:       video,
	}, nil
}

func (c *Client) searchInnertubeOne(ctx context.Context, vid string, msgID int64, video bool, user string) (*queue.Item, error) {
	items, err := c.SearchMany(ctx, vid, 5, video, user)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.ID == vid {
			it.MessageID = msgID
			return it, nil
		}
	}
	if len(items) > 0 {
		items[0].MessageID = msgID
		return items[0], nil
	}
	return nil, fmt.Errorf("not found")
}

// SearchMany performs a single fast YouTube Innertube HTTP search returning up to limit results.
func (c *Client) SearchMany(ctx context.Context, query string, limit int, video bool, user string) ([]*queue.Item, error) {
	payload := map[string]any{
		"context": map[string]any{
			"client": map[string]any{
				"clientName":    "WEB",
				"clientVersion": "2.20250601.00.00",
				"hl":            "en",
				"gl":            "US",
			},
		},
		"query": query,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, "https://www.youtube.com/youtubei/v1/search?prettyPrint=false", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("innertube status %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, err
	}

	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}

	var items []*queue.Item
	extractVideoRenderers(parsed, limit, func(vr map[string]any) {
		it := videoRendererToItem(vr, c.baseURL, video, user)
		if it != nil {
			items = append(items, it)
		}
	})
	if len(items) == 0 {
		return nil, fmt.Errorf("innertube returned 0 results")
	}
	return items, nil
}

func extractVideoRenderers(node any, limit int, onFound func(map[string]any)) {
	if limit > 0 {
		// walk recursively until limit items collected
	}
	var count int
	var walk func(any)
	walk = func(n any) {
		if limit > 0 && count >= limit {
			return
		}
		switch v := n.(type) {
		case map[string]any:
			if vr, ok := v["videoRenderer"].(map[string]any); ok {
				onFound(vr)
				count++
				return
			}
			for _, child := range v {
				walk(child)
				if limit > 0 && count >= limit {
					return
				}
			}
		case []any:
			for _, child := range v {
				walk(child)
				if limit > 0 && count >= limit {
					return
				}
			}
		}
	}
	walk(node)
}

func videoRendererToItem(vr map[string]any, baseURL string, video bool, user string) *queue.Item {
	vid, _ := vr["videoId"].(string)
	if vid == "" {
		return nil
	}
	title := extractRunsText(vr["title"])
	if title == "" {
		title = "Unknown"
	}
	if len([]rune(title)) > 48 {
		r := []rune(title)
		title = string(r[:48])
	}

	dur := extractSimpleOrRuns(vr["lengthText"])
	if dur == "" {
		dur = "00:00"
	}
	durSec := ToSeconds(dur)
	if durSec == 0 {
		// Live streams typically lack lengthText
		return nil
	}

	channel := extractRunsText(vr["ownerText"])
	if channel == "" {
		channel = extractRunsText(vr["longBylineText"])
	}
	views := extractSimpleOrRuns(vr["shortViewCountText"])

	thumb := fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", vid)
	if thObj, ok := vr["thumbnail"].(map[string]any); ok {
		if arr, ok := thObj["thumbnails"].([]any); ok && len(arr) > 0 {
			if last, ok := arr[len(arr)-1].(map[string]any); ok {
				if u, _ := last["url"].(string); u != "" {
					thumb = strings.Split(u, "?")[0]
				}
			}
		}
	}

	return &queue.Item{
		ID:          vid,
		ChannelName: channel,
		Duration:    dur,
		DurationSec: durSec,
		Title:       title,
		URL:         baseURL + vid,
		Thumbnail:   thumb,
		User:        user,
		ViewCount:   views,
		Video:       video,
	}
}

func extractRunsText(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return ""
	}
	if s, ok := m["simpleText"].(string); ok {
		return s
	}
	if runs, ok := m["runs"].([]any); ok {
		var sb strings.Builder
		for _, r := range runs {
			if rm, ok := r.(map[string]any); ok {
				if t, ok := rm["text"].(string); ok {
					sb.WriteString(t)
				}
			}
		}
		return sb.String()
	}
	return ""
}

func extractSimpleOrRuns(v any) string {
	return extractRunsText(v)
}

type ytdlpInfo struct {
	ID          string      `json:"id"`
	Title       string      `json:"title"`
	Uploader    string      `json:"uploader"`
	Channel     string      `json:"channel"`
	Duration    float64     `json:"duration"`
	Thumbnail   string      `json:"thumbnail"`
	WebpageURL  string      `json:"webpage_url"`
	URL         string      `json:"url"`
	ViewCount   int64       `json:"view_count"`
	Entries     []ytdlpInfo `json:"entries"`
}

func (c *Client) searchYtDlpOne(ctx context.Context, target string, msgID int64, video bool, user string) (*queue.Item, error) {
	runCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(runCtx, "yt-dlp", "--no-warnings", "--flat-playlist", "--dump-single-json", target)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("yt-dlp search: %w", err)
	}

	var info ytdlpInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, err
	}
	if len(info.Entries) > 0 {
		info = info.Entries[0]
	}
	if info.ID == "" {
		return nil, fmt.Errorf("no entry found")
	}

	durSec := int(info.Duration)
	ch := info.Channel
	if ch == "" {
		ch = info.Uploader
	}
	link := info.WebpageURL
	if link == "" {
		link = c.baseURL + info.ID
	}
	thumb := info.Thumbnail
	if thumb == "" {
		thumb = fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", info.ID)
	}
	title := info.Title
	if len([]rune(title)) > 48 {
		title = string([]rune(title)[:48])
	}
	return &queue.Item{
		ID:          info.ID,
		ChannelName: ch,
		Duration:    FormatDuration(durSec),
		DurationSec: durSec,
		MessageID:   msgID,
		Title:       title,
		Thumbnail:   strings.Split(thumb, "?")[0],
		URL:         link,
		User:        user,
		Video:       video,
	}, nil
}

func (c *Client) apiItemToQueue(raw map[string]any, msgID int64, video bool, user string) *queue.Item {
	if raw == nil {
		return nil
	}
	vid, _ := raw["id"].(string)
	if vid == "" {
		vid, _ = raw["vidid"].(string)
	}
	if vid == "" {
		return nil
	}
	title, _ := raw["title"].(string)
	if title == "" {
		title = "Unknown"
	}
	if len([]rune(title)) > 48 {
		title = string([]rune(title)[:48])
	}

	dur, _ := raw["duration"].(string)
	if dur == "" {
		dur, _ = raw["duration_min"].(string)
	}
	var durSec int
	switch v := raw["duration_sec"].(type) {
	case float64:
		durSec = int(v)
	case int:
		durSec = v
	case string:
		durSec, _ = strconv.Atoi(v)
	}
	if durSec <= 0 && dur != "" {
		durSec = ToSeconds(dur)
	}
	if dur == "" {
		dur = FormatDuration(durSec)
	}

	link, _ := raw["link"].(string)
	if link == "" {
		link = c.baseURL + vid
	}
	link = strings.Split(link, "&list=")[0]

	thumb := fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", vid)
	if t, ok := raw["thumbnail"].(string); ok && t != "" {
		thumb = strings.Split(t, "?")[0]
	} else if arr, ok := raw["thumbnails"].([]any); ok && len(arr) > 0 {
		last := arr[len(arr)-1]
		switch lt := last.(type) {
		case string:
			if lt != "" {
				thumb = strings.Split(lt, "?")[0]
			}
		case map[string]any:
			if u, _ := lt["url"].(string); u != "" {
				thumb = strings.Split(u, "?")[0]
			}
		}
	}

	var channelName string
	switch ch := raw["channel"].(type) {
	case string:
		channelName = ch
	case map[string]any:
		channelName, _ = ch["name"].(string)
	}

	var viewCount string
	switch vc := raw["viewCount"].(type) {
	case string:
		viewCount = vc
	case map[string]any:
		viewCount, _ = vc["short"].(string)
	}

	return &queue.Item{
		ID:          vid,
		ChannelName: channelName,
		Duration:    dur,
		DurationSec: durSec,
		MessageID:   msgID,
		Title:       title,
		Thumbnail:   thumb,
		URL:         link,
		User:        user,
		ViewCount:   viewCount,
		Video:       video,
	}
}

func unwrapAPIMap(doc map[string]any) map[string]any {
	if doc == nil {
		return nil
	}
	for _, k := range []string{"data", "result", "video", "track", "song", "info"} {
		if sub, ok := doc[k].(map[string]any); ok {
			return sub
		}
	}
	return doc
}

func extractAPIItems(raw []byte, keys ...string) []map[string]any {
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	toSlice := func(arr []any) []map[string]any {
		var out []map[string]any
		for _, el := range arr {
			if m, ok := el.(map[string]any); ok {
				out = append(out, unwrapAPIMap(m))
			}
		}
		return out
	}
	if arr, ok := parsed.([]any); ok {
		return toSlice(arr)
	}
	doc, ok := parsed.(map[string]any)
	if !ok {
		return nil
	}
	for _, k := range keys {
		if arr, ok := doc[k].([]any); ok {
			return toSlice(arr)
		}
	}
	for _, k := range []string{"data", "result", "video", "track", "song", "info"} {
		if sub, ok := doc[k].(map[string]any); ok {
			for _, listKey := range keys {
				if arr, ok := sub[listKey].([]any); ok {
					return toSlice(arr)
				}
			}
		}
	}
	return nil
}

func (c *Client) apiLookup(ctx context.Context, query string, msgID int64, video bool, user string) *queue.Item {
	if vid := ExtractVideoID(query); vid != "" {
		p := url.Values{}
		p.Set("link", c.baseURL+vid)
		raw, ok := c.apiGetJSON(ctx, "/details", p)
		if !ok {
			return nil
		}
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			return nil
		}
		return c.apiItemToQueue(unwrapAPIMap(doc), msgID, video, user)
	}
	p := url.Values{}
	p.Set("query", query)
	p.Set("limit", "1")
	raw, ok := c.apiGetJSON(ctx, "/search", p)
	if !ok {
		return nil
	}
	items := extractAPIItems(raw, "result", "results", "tracks", "items", "videos", "data")
	if len(items) == 0 {
		return nil
	}
	return c.apiItemToQueue(items[0], msgID, video, user)
}

func (c *Client) Playlist(ctx context.Context, limit int, user, rawURL string, video bool) ([]*queue.Item, error) {
	cleaned := cleanLink(rawURL)
	p := url.Values{}
	p.Set("link", cleaned)
	p.Set("limit", strconv.Itoa(limit))
	if raw, ok := c.apiGetJSON(ctx, "/playlist", p); ok {
		items := extractAPIItems(raw, "videos", "results", "tracks", "items", "playlist", "data")
		if len(items) > 0 {
			var tracks []*queue.Item
			for _, v := range items {
				if len(tracks) >= limit {
					break
				}
				if it := c.apiItemToQueue(v, 0, video, user); it != nil {
					it.ViewCount = ""
					tracks = append(tracks, it)
				}
			}
			if len(tracks) > 0 {
				return tracks, nil
			}
		}
	}

	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	cmd := exec.CommandContext(
		runCtx,
		"yt-dlp",
		"--no-warnings",
		"--flat-playlist",
		"--playlist-end", strconv.Itoa(limit),
		"--dump-single-json",
		cleaned,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var info ytdlpInfo
	if err := json.Unmarshal(out, &info); err != nil {
		return nil, err
	}

	var tracks []*queue.Item
	for _, entry := range info.Entries {
		if entry.ID == "" {
			continue
		}
		durSec := int(entry.Duration)
		ch := entry.Channel
		if ch == "" {
			ch = entry.Uploader
		}
		thumb := entry.Thumbnail
		if thumb == "" {
			thumb = fmt.Sprintf("https://i.ytimg.com/vi/%s/hqdefault.jpg", entry.ID)
		}
		title := entry.Title
		if title == "" {
			title = "Unknown"
		}
		if len([]rune(title)) > 48 {
			title = string([]rune(title)[:48])
		}
		tracks = append(tracks, &queue.Item{
			ID:          entry.ID,
			ChannelName: ch,
			Duration:    FormatDuration(durSec),
			DurationSec: durSec,
			Title:       title,
			Thumbnail:   strings.Split(thumb, "?")[0],
			URL:         c.baseURL + entry.ID,
			User:        user,
			Video:       video,
		})
	}
	return tracks, nil
}
