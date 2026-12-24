# OpusMusic-Go (High-Speed Go Edition)

Lightweight, high-concurrency Go rewrite of OpusMusic focused on **maximum song play speed**, **low RAM (~30–60MB)**, **Telegram Bot API 10.1+ Rich Messages**, and **Colored Inline Buttons** (`primary` / `success` / `danger`).

## Architecture
- **Bot UI & Commands:** `github.com/PaulSonOfLars/gotgbot/v2` (`SendRichMessage`, `InputRichMessage`, `InlineKeyboardButton.Style`)
- **Assistant (Userbot):** `github.com/xAmarnath/gogram` (supports both Pyrogram v2 `SESSION` strings and Gogram strings)
- **Voice/Video Chat Engine:** `pytgcalls/ntgcalls` (`v3.0.7` native C++ WebRTC via CGO) + `ffmpeg`
- **Fast Search & Download Pipeline:**
  1. Disk cache reuse (`downloads/<id>.<ext>`)
  2. Telegram `CACHE_ID` + MongoDB `songcache` (MTProto assistant fast fetch)
  3. Connection-pooled parallel `OPUSDL_URL` API race (`API_RACE=3`) with circuit breaker
  4. `yt-dlp` fallback (cookie -> no-cookie retry)
  5. Direct YouTube Innertube HTTP search (~150–300ms) with `yt-dlp` fallback

## Build & Run (Docker / Linux / Render)

```bash
cp sample.env .env
# Fill API_ID, API_HASH, BOT_TOKEN, MONGO_URL, LOGGER_ID, OWNER_ID, SESSION

# Local Linux build
go mod tidy
go run setup_ntgcalls.go
CGO_ENABLED=1 go build -ldflags="-w -s" -o opusmusic .
./opusmusic
```

Or with Docker:
```bash
docker build -t opusmusic-go .
docker run --env-file .env -p 8000:8000 opusmusic-go
```
