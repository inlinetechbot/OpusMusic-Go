package bot

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/callbackquery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/chatjoinrequest"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/inlinequery"
	"github.com/PaulSonOfLars/gotgbot/v2/ext/handlers/filters/message"

	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/db"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/queue"
	"opusmusic-go/internal/ui"
	"opusmusic-go/internal/youtube"
)

type App struct {
	Cfg      *config.Config
	Bot      *gotgbot.Bot
	DB       *db.Database
	Lang     *lang.Manager
	Queue    *queue.Manager
	YT       *youtube.Client
	Calls    *calls.Manager
	Rich     *ui.RichManager
	Thumb    *ui.ThumbFetcher
	BootTime time.Time

	dlMu     sync.Mutex
	dlCancel map[int64]context.CancelFunc

	apMu         sync.Mutex
	apLast       map[int64]*apMemory
	apUsed       map[int64]map[string]bool
	apFailStreak map[int64]int

	plMu           sync.Mutex
	preloadState   map[int64]*preloadSession
	preloadBusy    map[int64]bool
	preloadMeta    map[string]*queue.Item
	playlistCache  map[string][]preloadSong
	jreqMu         sync.Mutex
	jreqPending    map[string]*jreqEntry
	reloadMu       sync.Mutex
	reloadCooldown map[int64]time.Time
	playLocksMu    sync.Mutex
	playLocks      map[int64]*sync.Mutex
	inChatMu       sync.RWMutex
	inChatCache    map[int64]time.Time
}

func NewApp(
	cfg *config.Config,
	b *gotgbot.Bot,
	database *db.Database,
	lm *lang.Manager,
	q *queue.Manager,
	yt *youtube.Client,
	cm *calls.Manager,
) *App {
	app := &App{
		Cfg:            cfg,
		Bot:            b,
		DB:             database,
		Lang:           lm,
		Queue:          q,
		YT:             yt,
		Calls:          cm,
		Thumb:          ui.NewThumbFetcher(cfg),
		BootTime:       time.Now(),
		dlCancel:       make(map[int64]context.CancelFunc),
		apLast:         make(map[int64]*apMemory),
		apUsed:         make(map[int64]map[string]bool),
		apFailStreak:   make(map[int64]int),
		preloadState:   make(map[int64]*preloadSession),
		preloadBusy:    make(map[int64]bool),
		preloadMeta:    make(map[string]*queue.Item),
		playlistCache:  make(map[string][]preloadSong),
		jreqPending:    make(map[string]*jreqEntry),
		reloadCooldown: make(map[int64]time.Time),
		playLocks:      make(map[int64]*sync.Mutex),
		inChatCache:    make(map[int64]time.Time),
	}
	app.Rich = ui.NewRich(cfg, b, func(chatID int64) bool {
		return app.DB.IsAutoPlay(context.Background(), chatID)
	})
	cm.SetStreamEndHandler(func(chatID int64) {
		app.onStreamEnded(chatID)
	})
	cm.SetCallDroppedHandler(func(chatID int64) {
		app.onCallDropped(chatID)
	})
	return app
}

func (a *App) RegisterHandlers(d *ext.Dispatcher) {
	regCmds := func(cmds []string, fn handlers.Response) {
		for _, c := range cmds {
			d.AddHandler(handlers.NewCommand(c, fn))
		}
	}

	// Playback
	regCmds([]string{"play", "vplay", "playforce", "vplayforce"}, a.handlePlay)
	regCmds([]string{"pause"}, a.handlePause)
	regCmds([]string{"resume"}, a.handleResume)
	regCmds([]string{"skip", "next"}, a.handleSkip)
	regCmds([]string{"stop", "end"}, a.handleStop)
	regCmds([]string{"seek", "seekback"}, a.handleSeek)
	regCmds([]string{"loop"}, a.handleLoop)
	regCmds([]string{"queue", "playing"}, a.handleQueue)

	// Automation & Playlists
	regCmds([]string{"autoplay", "ap"}, a.handleAutoplay)
	regCmds([]string{"playlist", "pl"}, a.handlePlaylist)

	// Group & Language & Welcome
	regCmds([]string{"auth", "unauth"}, a.handleAuth)
	regCmds([]string{"authlist"}, a.handleAuthList)
	regCmds([]string{"admincache", "reload"}, a.handleReload)
	regCmds([]string{"lang", "language"}, a.handleLang)
	regCmds([]string{"playmode", "settings"}, a.handleSettings)
	regCmds([]string{"welcome", "setwelcome"}, a.handleWelcomeCmd)

	// Start, Help, Stats, Owner/Sudo
	regCmds([]string{"start"}, a.handleStart)
	regCmds([]string{"help"}, a.handleHelp)
	regCmds([]string{"ping", "alive"}, a.handlePing)
	regCmds([]string{"stats"}, a.handleStats)
	regCmds([]string{"ac", "activevc"}, a.handleActiveVC)
	regCmds([]string{"addsudo", "delsudo", "rmsudo"}, a.handleSudoEdit)
	regCmds([]string{"listsudo", "sudolist"}, a.handleSudoList)
	regCmds([]string{"blacklist", "unblacklist", "whitelist"}, a.handleBlacklist)
	regCmds([]string{"broadcast"}, a.handleBroadcast)
	regCmds([]string{"getlink", "getlinks"}, a.handleGetLink)
	regCmds([]string{"logs"}, a.handleLogs)
	regCmds([]string{"logger"}, a.handleLogger)
	regCmds([]string{"restart"}, a.handleRestart)

	// Callbacks
	d.AddHandler(handlers.NewCallback(callbackquery.Equal("cancel_dl"), a.cbCancelDL))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("controls"), a.cbControls))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("help"), a.cbHelp))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("settings"), a.cbSettings))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("lang"), a.cbLang))
	d.AddHandler(handlers.NewCallback(callbackquery.Equal("source_menu"), a.cbSourceMenu))
	d.AddHandler(handlers.NewCallback(callbackquery.Equal("source_back"), a.cbSourceBack))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("preload "), a.cbPreload))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("welcome_toggle "), a.cbWelcomeToggle))
	d.AddHandler(handlers.NewCallback(callbackquery.Prefix("jreq "), a.cbJoinRequest))

	// Join requests, inline queries, VC events, new members
	d.AddHandler(handlers.NewChatJoinRequest(chatjoinrequest.All, a.handleJoinRequest))
	d.AddHandler(handlers.NewInlineQuery(inlinequery.All, a.handleInlineQuery))
	d.AddHandler(handlers.NewMessage(message.All, a.handleServiceEvents))
}

func (a *App) StartBackgroundTasks(ctx context.Context) {
	go a.trackTimeLoop(ctx)
	go a.updateTimerLoop(ctx)
	if a.Cfg.AutoEnd {
		go a.vcWatcherLoop(ctx)
	}
	if a.Cfg.AutoLeave {
		go a.autoLeaveLoop(ctx)
	}
}

// ── Playback Core ────────────────────────────────────────────────────────────

func (a *App) playMu(chatID int64) *sync.Mutex {
	a.playLocksMu.Lock()
	defer a.playLocksMu.Unlock()
	lk, ok := a.playLocks[chatID]
	if !ok {
		lk = &sync.Mutex{}
		a.playLocks[chatID] = lk
	}
	return lk
}

func (a *App) PlayMedia(ctx context.Context, chatID, msgID int64, item *queue.Item, seekSec int) error {
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	return a.playMediaLocked(ctx, chatID, msgID, item, seekSec)
}

func (a *App) playMediaLocked(ctx context.Context, chatID, msgID int64, item *queue.Item, seekSec int) error {
	l := a.Lang.Get(a.DB.GetLang(ctx, chatID))
	fp := item.GetFilePath()
	if fp == "" {
		a.editText(chatID, msgID, lang.Fmt(l["error_no_file"], a.Cfg.SupportChat), nil)
		a.playNextLocked(ctx, chatID)
		return fmt.Errorf("missing file path")
	}

	if err := a.Calls.PlayStream(ctx, chatID, fp, item.Video, seekSec); err != nil {
		errMsg := err.Error()
		slog.Warn("PlayStream failed", "chat_id", chatID, "track_id", item.ID, "error", errMsg)
		switch {
		case strings.Contains(errMsg, "NO_ACTIVE_CALL") || strings.Contains(errMsg, "GROUPCALL_INVALID"):
			a.stopChatLocked(ctx, chatID)
			if _, ok := a.Rich.SendStatusCard(chatID, msgID, "🎙 Voice Chat Required", l["error_no_call"], nil); !ok {
				a.editText(chatID, msgID, l["error_no_call"], nil)
			}
		case strings.Contains(errMsg, "GROUPCALL_FORBIDDEN") || strings.Contains(errMsg, "GROUPCALL_ANONYMOUS_FORBIDDEN"):
			a.stopChatLocked(ctx, chatID)
			permMsg := "❌ <b>Assistant cannot join this Voice Chat.</b>\n\nPlease make sure the assistant is in the group, not banned from the Voice Chat, and allowed to speak."
			if _, ok := a.Rich.SendStatusCard(chatID, msgID, "🚫 Permission Error", permMsg, nil); !ok {
				a.editText(chatID, msgID, permMsg, nil)
			}
		default:
			// If more tracks are queued or preload is active, skip this bad track instead of leaving VC.
			if a.Queue.PeekNext(chatID) != nil || a.isPreloadActive(chatID) {
				a.editText(chatID, msgID, l["error_no_audio"], nil)
				a.playNextLocked(ctx, chatID)
			} else {
				a.stopChatLocked(ctx, chatID)
				if _, ok := a.Rich.SendStatusCard(chatID, msgID, "⚠️ Stream Error", l["error_tg_server"], nil); !ok {
					a.editText(chatID, msgID, l["error_tg_server"], nil)
				}
			}
		}
		return err
	}

	if seekSec == 0 {
		item.Time = 1
		a.DB.AddCall(chatID)
		thumbRef := a.Thumb.Get(ctx, item)
		caption := lang.Fmt(l["play_media"], item.URL, html.EscapeString(item.Title), item.Duration, item.User)

		if richMsgID, ok := a.Rich.SendPlayer(chatID, msgID, thumbRef, caption, item.DurationSec); ok {
			item.MessageID = richMsgID
			return nil
		}

		apOn := a.DB.IsAutoPlay(ctx, chatID)
		kb := ui.Controls(chatID, "", "", false, apOn)
		if thumbRef != "" {
			if sent := a.replaceWithPhoto(chatID, msgID, thumbRef, caption, kb); sent != nil {
				item.MessageID = sent.MessageId
				return nil
			}
		}
		if sent := a.editOrSendText(chatID, msgID, caption, &kb); sent != nil {
			item.MessageID = sent.MessageId
		}
	}
	return nil
}

func (a *App) Replay(ctx context.Context, chatID int64) {
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	a.replayLocked(ctx, chatID)
}

func (a *App) replayLocked(ctx context.Context, chatID int64) {
	if !a.DB.GetCall(chatID) {
		return
	}
	item := a.Queue.GetCurrent(chatID)
	if item == nil {
		return
	}
	l := a.Lang.Get(a.DB.GetLang(ctx, chatID))
	sent, err := a.Bot.SendMessage(chatID, l["play_again"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return
	}
	item.MessageID = sent.MessageId
	_ = a.playMediaLocked(ctx, chatID, sent.MessageId, item, 0)
}

func (a *App) PlayNext(ctx context.Context, chatID int64) {
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	a.playNextLocked(ctx, chatID)
}

func (a *App) playNextLocked(ctx context.Context, chatID int64) {
	current := a.Queue.GetCurrent(chatID)
	a.recordTrackForAutoplay(chatID, current)

	if lp := a.DB.GetLoop(chatID); lp > 0 {
		a.DB.SetLoop(chatID, lp-1)
		a.replayLocked(ctx, chatID)
		return
	}

	// Preload hook or Autoplay hook when queue has no waiting items
	if a.Queue.PeekNext(chatID) == nil {
		if !a.maybeQueuePreload(ctx, chatID) {
			a.maybeQueueAutoplay(ctx, chatID)
		}
	}

	next := a.Queue.PopNext(chatID)
	if next == nil {
		a.stopChatLocked(ctx, chatID)
		return
	}

	if next.MessageID != 0 {
		go a.Bot.DeleteMessage(chatID, next.MessageID, nil)
		next.MessageID = 0
	}

	l := a.Lang.Get(a.DB.GetLang(ctx, chatID))
	var statusMsgID int64
	if sent, err := a.Bot.SendMessage(chatID, l["play_next"], &gotgbot.SendMessageOpts{ParseMode: "HTML"}); err == nil && sent != nil {
		statusMsgID = sent.MessageId
	}
	if next.GetFilePath() == "" {
		path, dlErr := a.YT.Download(ctx, next.ID, next.Video)
		if dlErr != nil || path == "" {
			if statusMsgID != 0 {
				a.editText(chatID, statusMsgID, lang.Fmt(l["error_no_file"], a.Cfg.SupportChat), nil)
			}
			a.playNextLocked(ctx, chatID)
			return
		}
		next.SetFilePath(path)
	}
	next.MessageID = statusMsgID
	_ = a.playMediaLocked(ctx, chatID, statusMsgID, next, 0)
	if a.isPreloadActive(chatID) {
		a.kickPrefetch(chatID)
	}
}

func (a *App) StopChat(ctx context.Context, chatID int64) {
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	a.stopChatLocked(ctx, chatID)
}

func (a *App) stopChatLocked(ctx context.Context, chatID int64) {
	a.stopPreload(chatID)
	a.Rich.ClearPlayer(chatID)
	a.Calls.Stop(ctx, chatID)
}

func (a *App) onStreamEnded(chatID int64) {
	ctx := context.Background()
	lk := a.playMu(chatID)
	lk.Lock()
	finished := a.Queue.GetCurrent(chatID)
	looping := a.DB.GetLoop(chatID) > 0
	a.playNextLocked(ctx, chatID)
	lk.Unlock()

	if finished != nil && !looping {
		if fp := finished.GetFilePath(); fp != "" {
			calls.ScheduleCleanup(fp)
		}
	}
}

func (a *App) onCallDropped(chatID int64) {
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	a.stopPreload(chatID)
	a.Rich.ClearPlayer(chatID)
	oldQueue := a.Queue.Clear(chatID)
	for _, it := range oldQueue {
		if it != nil {
			if fp := it.GetFilePath(); fp != "" {
				calls.ScheduleCleanup(fp)
			}
		}
	}
}

// ── Background Loops ─────────────────────────────────────────────────────────

func (a *App) trackTimeLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, chatID := range a.DB.ActiveCallIDs() {
				if !a.DB.IsPlaying(chatID) {
					continue
				}
				if item := a.Queue.GetCurrent(chatID); item != nil {
					item.Time++
				}
			}
		}
	}
}

func (a *App) updateTimerLoop(ctx context.Context) {
	ticker := time.NewTicker(6 * time.Second)
	defer ticker.Stop()
	const barLen = 10
	richGap := time.Duration(a.Cfg.RichTimerGap) * time.Second

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, chatID := range a.DB.ActiveCallIDs() {
				if !a.DB.IsPlaying(chatID) {
					continue
				}
				item := a.Queue.GetCurrent(chatID)
				if item == nil || item.DurationSec == 0 || item.MessageID == 0 || item.Time == 0 {
					continue
				}
				played := item.Time
				remaining := max(item.DurationSec-played, 0)

				// Zero-gap prefetch when 35s left
				if remaining <= 35 {
					if next := a.Queue.PeekNext(chatID); next != nil && next.GetFilePath() == "" {
						go func(it *queue.Item) {
							if p, err := a.YT.Download(context.Background(), it.ID, it.Video); err == nil && p != "" {
								it.SetFilePath(p)
							}
						}(next)
					}
				}

				remove := remaining < 10
				if a.Rich.UpdatePlayer(chatID, item.MessageID, nil, "", &played, item.DurationSec, remove, richGap, false) {
					continue
				}

				var timer string
				if !remove && a.Cfg.ThumbGen {
					pos := min(int(float64(played)/float64(item.DurationSec)*barLen), barLen-1)
					bar := strings.Repeat("—", pos) + "◉" + strings.Repeat("—", barLen-pos-1)
					timer = fmt.Sprintf("%s | %s | -%s", fmtMMSS(played), bar, fmtMMSS(remaining))
				}
				if timer == "" && !remove {
					continue
				}
				kb := ui.Controls(chatID, "", timer, remove, a.DB.IsAutoPlay(ctx, chatID))
				_, _, _ = a.Bot.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{
					ChatId:      chatID,
					MessageId:   item.MessageID,
					ReplyMarkup: kb,
				})
			}
		}
	}
}

func (a *App) vcWatcherLoop(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, chatID := range a.DB.ActiveCallIDs() {
				item := a.Queue.GetCurrent(chatID)
				if item == nil || item.Time <= 30 {
					continue
				}
				acc, err := a.Calls.GetAssistant(ctx, chatID)
				if err != nil {
					continue
				}
				cnt, err := acc.GetGroupParticipantsCount(chatID)
				if err != nil || cnt >= 2 {
					continue
				}
				l := a.Lang.Get(a.DB.GetLang(ctx, chatID))
				if a.Rich.UpdatePlayer(chatID, item.MessageID, nil, l["stopped"], nil, 0, true, 0, true) {
					_, _ = a.Bot.SendMessage(chatID, l["auto_left"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
					a.StopChat(ctx, chatID)
					continue
				}
				kb := ui.Controls(chatID, l["stopped"], "", true, false)
				_, _, _ = a.Bot.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{
					ChatId:      chatID,
					MessageId:   item.MessageID,
					ReplyMarkup: kb,
				})
				a.StopChat(ctx, chatID)
				_, _ = a.Bot.SendMessage(chatID, l["auto_left"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			}
		}
	}
}

func (a *App) autoLeaveLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, acc := range a.Calls.Assistants() {
				dialogs, err := acc.App.GetDialogs()
				if err != nil {
					continue
				}
				start := max(0, len(dialogs)-20)
				for _, d := range dialogs[start:] {
					cid := d.GetChannelID()
					if cid == 0 || cid == a.Cfg.LoggerID || a.DB.GetCall(cid) {
						continue
					}
					if d.IsChat() || d.IsChannel() {
						_ = acc.LeaveChat(cid)
						time.Sleep(12 * time.Second)
					}
				}
			}
		}
	}
}

// ── Guard & Utility Helpers ──────────────────────────────────────────────────

func (a *App) checkAccess(ctx context.Context, chatID, userID int64) (map[string]string, bool) {
	if a.DB.IsBlacklistedUser(userID) {
		return nil, false
	}
	if chatID < 0 && a.DB.IsBlacklistedChat(chatID) {
		_, _ = a.Bot.LeaveChat(chatID, nil)
		return nil, false
	}
	return a.Lang.Get(a.DB.GetLang(ctx, chatID)), true
}

func (a *App) getAdmins(ctx context.Context, chatID int64, reload bool) []int64 {
	if !reload {
		if list, ok := a.DB.GetCachedAdmins(chatID); ok {
			return list
		}
	}
	members, err := a.Bot.GetChatAdministrators(chatID, nil)
	if err != nil {
		return nil
	}
	var ids []int64
	for _, m := range members {
		u := m.GetUser()
		if !u.IsBot {
			ids = append(ids, u.Id)
		}
	}
	a.DB.SetCachedAdmins(chatID, ids)
	return ids
}

func (a *App) isAdmin(ctx context.Context, chatID, userID int64) bool {
	if slices.Contains(a.getAdmins(ctx, chatID, false), userID) {
		return true
	}
	member, err := a.Bot.GetChatMember(chatID, userID, nil)
	if err != nil {
		return false
	}
	st := member.GetStatus()
	return st == "administrator" || st == "creator"
}

func (a *App) canManageVC(ctx context.Context, chatID, userID int64) bool {
	if a.DB.IsSudo(userID) || a.DB.IsAuth(ctx, chatID, userID) {
		return true
	}
	return slices.Contains(a.getAdmins(ctx, chatID, false), userID)
}

func (a *App) commandArgs(msg *gotgbot.Message) []string {
	if msg == nil {
		return nil
	}
	txt := strings.TrimSpace(msg.Text)
	if txt == "" {
		return nil
	}
	parts := strings.Fields(txt)
	if len(parts) == 0 {
		return nil
	}
	cmd := strings.TrimPrefix(parts[0], "/")
	if idx := strings.IndexByte(cmd, '@'); idx != -1 {
		cmd = cmd[:idx]
	}
	parts[0] = strings.ToLower(cmd)
	return parts
}

func (a *App) extractURL(msg *gotgbot.Message) string {
	var msgs []*gotgbot.Message
	if msg != nil {
		msgs = append(msgs, msg)
		if msg.ReplyToMessage != nil {
			msgs = append(msgs, msg.ReplyToMessage)
		}
	}
	var link string
	for _, m := range msgs {
		entities := m.Entities
		text := m.Text
		if len(entities) == 0 {
			entities = m.CaptionEntities
			text = m.Caption
		}
		for _, e := range entities {
			if e.Type == "text_link" && e.Url != "" {
				link = e.Url
				break
			}
			if e.Type == "url" && text != "" {
				runes := []rune(text)
				start := int(e.Offset)
				end := int(e.Offset + e.Length)
				if start >= 0 && end <= len(runes) {
					link = string(runes[start:end])
					break
				}
			}
		}
	}
	if link == "" {
		return ""
	}
	link = strings.Split(link, "&si")[0]
	link = strings.Split(link, "?si")[0]
	return link
}

var (
	reUsername = regexp.MustCompile(`@(\w{5,32})`)
	reUserID   = regexp.MustCompile(`\b\d{6,15}\b`)
)

func (a *App) extractUser(ctx context.Context, msg *gotgbot.Message) *gotgbot.User {
	if msg.ReplyToMessage != nil && msg.ReplyToMessage.From != nil {
		return msg.ReplyToMessage.From
	}
	for _, e := range msg.Entities {
		if e.Type == "text_mention" && e.User != nil {
			return e.User
		}
	}
	if m := reUserID.FindString(msg.Text); m != "" {
		if id, err := strconv.ParseInt(m, 10, 64); err == nil {
			if ch, err := a.Bot.GetChat(id, nil); err == nil {
				return &gotgbot.User{Id: ch.Id, FirstName: ch.FirstName, Username: ch.Username}
			}
			return &gotgbot.User{Id: id, FirstName: strconv.FormatInt(id, 10)}
		}
	}
	if m := reUsername.FindString(msg.Text); m != "" {
		if acc, err := a.Calls.GetAssistant(ctx, msg.Chat.Id); err == nil {
			if peer, err := acc.App.ResolveUsername(strings.TrimPrefix(m, "@")); err == nil {
				if u, ok := peer.(interface{ GetID() int64 }); ok {
					return &gotgbot.User{Id: u.GetID(), FirstName: m}
				}
			}
		}
	}
	return nil
}

func mentionHTML(u *gotgbot.User) string {
	if u == nil {
		return "User"
	}
	name := u.FirstName
	if name == "" {
		name = "User"
	}
	return fmt.Sprintf(`<a href="tg://user?id=%d">%s</a>`, u.Id, html.EscapeString(name))
}

func messageLink(chat *gotgbot.Chat, msgID int64) string {
	if chat.Username != "" {
		return fmt.Sprintf("https://t.me/%s/%d", chat.Username, msgID)
	}
	cid := strings.TrimPrefix(strconv.FormatInt(chat.Id, 10), "-100")
	return fmt.Sprintf("https://t.me/c/%s/%d", cid, msgID)
}

func fmtMMSS(sec int) string {
	if sec < 0 {
		sec = 0
	}
	return fmt.Sprintf("%02d:%02d", sec/60, sec%60)
}

func (a *App) editText(chatID, msgID int64, text string, kb *gotgbot.InlineKeyboardMarkup) {
	opts := &gotgbot.EditMessageTextOpts{
		ChatId:             chatID,
		MessageId:          msgID,
		Text:               text,
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if kb != nil {
		opts.ReplyMarkup = *kb
	}
	_, _, _ = a.Bot.EditMessageText(opts)
}

func (a *App) editOrSendText(chatID, msgID int64, text string, kb *gotgbot.InlineKeyboardMarkup) *gotgbot.Message {
	opts := &gotgbot.EditMessageTextOpts{
		ChatId:             chatID,
		MessageId:          msgID,
		Text:               text,
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if kb != nil {
		opts.ReplyMarkup = *kb
	}
	if msg, _, err := a.Bot.EditMessageText(opts); err == nil && msg != nil {
		return msg
	}
	sopts := &gotgbot.SendMessageOpts{
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	}
	if kb != nil {
		sopts.ReplyMarkup = *kb
	}
	sent, _ := a.Bot.SendMessage(chatID, text, sopts)
	return sent
}

func (a *App) replaceWithPhoto(chatID, msgID int64, photoRef, caption string, kb gotgbot.InlineKeyboardMarkup) *gotgbot.Message {
	var file gotgbot.InputFileOrString
	var fh *os.File
	if strings.HasPrefix(photoRef, "http://") || strings.HasPrefix(photoRef, "https://") {
		file = gotgbot.InputFileByURL(photoRef)
	} else {
		f, err := os.Open(photoRef)
		if err != nil {
			file = gotgbot.InputFileByURL(a.Cfg.DefaultThumb)
		} else {
			fh = f
			file = gotgbot.InputFileByReader(filepath.Base(photoRef), f)
		}
	}
	if fh != nil {
		defer fh.Close()
	}

	media := gotgbot.InputMediaPhoto{
		Media:     file,
		Caption:   caption,
		ParseMode: "HTML",
	}
	if msg, _, err := a.Bot.EditMessageMedia(media, &gotgbot.EditMessageMediaOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		ReplyMarkup: kb,
	}); err == nil && msg != nil {
		return msg
	}
	_, _ = a.Bot.DeleteMessage(chatID, msgID, nil)

	// Re-open if local file was consumed
	var sendFile gotgbot.InputFileOrString
	if strings.HasPrefix(photoRef, "http://") || strings.HasPrefix(photoRef, "https://") {
		sendFile = gotgbot.InputFileByURL(photoRef)
	} else if f2, err := os.Open(photoRef); err == nil {
		defer f2.Close()
		sendFile = gotgbot.InputFileByReader(filepath.Base(photoRef), f2)
	} else {
		sendFile = gotgbot.InputFileByURL(a.Cfg.DefaultThumb)
	}
	sent, err := a.Bot.SendPhoto(chatID, sendFile, &gotgbot.SendPhotoOpts{
		Caption:     caption,
		ParseMode:   "HTML",
		ReplyMarkup: kb,
	})
	if err != nil {
		slog.Warn("SendPhoto fallback failed", "error", err)
		return nil
	}
	return sent
}
