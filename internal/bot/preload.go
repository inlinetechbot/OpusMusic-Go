package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/queue"
	"opusmusic-go/internal/ui"
)

const (
	preloadTitle = "Preloaded Songs"
	preloadThumb = "assets/preload.png"
	preloadText  = "𝘋𝘪𝘴𝘤𝘰𝘷𝘦𝘳 𝘠𝘰𝘶𝘳 𝘧𝘢𝘷𝘰𝘳𝘪𝘵𝘦 𝘵𝘳𝘢𝘤𝘬𝘴 𝘧𝘳𝘰𝘮 𝘰𝘶𝘳 𝘦𝘹𝘤𝘭𝘶𝘴𝘪𝘷𝘦 𝘱𝘳𝘦𝘭𝘰𝘢𝘥𝘦𝘥 𝘮𝘶𝘴𝘪𝘤 𝘭𝘪𝘣𝘳𝘢𝘳𝘺.\n" +
		"<blockquote expandable>" +
		"<b>𝘗𝘭𝘦𝘢𝘴𝘦 𝘴𝘦𝘭𝘦𝘤𝘵 𝘢𝘯𝘺 𝘰𝘯𝘦 𝘱𝘭𝘢𝘺𝘭𝘪𝘴𝘵 𝘢𝘯𝘥 𝘦𝘯𝘫𝘰𝘺 𝘯𝘰𝘯𝘴𝘵𝘰𝘱 𝘴𝘰𝘯𝘨</b>\n" +
		"<b>✤ 𝘏𝘢𝘯𝘥𝘱𝘪𝘤𝘬𝘦𝘥 𝘚𝘰𝘯𝘨 𝘊𝘰𝘭𝘭𝘦𝘤𝘵𝘪𝘰𝘯</b>\n" +
		"<b>✤ 𝘔𝘶𝘭𝘵𝘪𝘱𝘭𝘦 𝘔𝘶𝘴𝘪𝘤 𝘊𝘢𝘵𝘦𝘨𝘰𝘳𝘪𝘦𝘴</b>\n" +
		"<b>✤ 𝘊𝘰𝘯𝘵𝘪𝘯𝘶𝘰𝘶𝘴 𝘗𝘭𝘢𝘺𝘭𝘪𝘴𝘵 𝘗𝘭𝘢𝘺𝘣𝘢𝘤𝘬</b>" +
		"</blockquote>"
)

type preloadEntry struct {
	Label string
	Key   string
}

var (
	preloadPage1 = []preloadEntry{
		{"𝐎𝗐𝗇𝖾𝗋 𝐏𝗅𝖺𝗒𝗅𝗂𝗌𝗍", "owner_playlist"},
		{"𝐎𝗐𝗇𝖾𝗋 𝐏𝗅𝖺𝗒𝗅𝗂𝗌𝗍 2", "owner_playlist_2"},
		{"𝐄𝗇𝗀𝗅𝗂𝗌𝗁 𝐒𝗈𝗇𝗀𝗌", "english"},
		{"𝐁𝗈𝗅𝗅𝗒𝗐𝗈𝗈𝖽 𝐇𝗂𝗍𝗌", "bollywood_hits"},
		{"90 𝐇𝗂𝗍𝗌", "hits_90s"},
		{"𝐏𝖺𝗋𝗍𝗒 𝐒𝗈𝗇𝗀𝗌", "party_songs"},
	}
	preloadPage2 = []preloadEntry{
		{"𝐒𝖺𝖽 𝐒𝗈𝗇𝗀𝗌", "sad_songs"},
		{"𝐋𝗈𝗏𝖾 𝐒𝗈𝗇𝗀𝗌", "love_songs"},
		{"𝐁𝗁𝗈𝗃𝗉𝗎𝗋𝗂 𝐒𝗈𝗇𝗀𝗌", "bhojpuri"},
		{"𝐓𝗈𝗉𝐂𝗈𝗏𝖾𝗋 𝐒𝗈𝗇𝗀𝗌", "top_cover_songs"},
	}
)

type preloadSong struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	URL    string `json:"url"`
}

type preloadSession struct {
	Name        string
	Pool        []preloadSong
	Idx         int
	User        string
	LastKey     string
	Next        *queue.Item
	Prefetching bool
	Cancel      context.CancelFunc
}

func preloadLabel(key string) string {
	for _, e := range append(preloadPage1, preloadPage2...) {
		if e.Key == key {
			return e.Label
		}
	}
	return key
}

func preloadMenuMarkup(page int) gotgbot.InlineKeyboardMarkup {
	items := preloadPage1
	if page == 2 {
		items = preloadPage2
	}
	var rows [][]gotgbot.InlineKeyboardButton
	for i := 0; i < len(items); i += 2 {
		var row []gotgbot.InlineKeyboardButton
		for j := i; j < i+2 && j < len(items); j++ {
			row = append(row, gotgbot.InlineKeyboardButton{
				Text:         items[j].Label,
				CallbackData: "preload play " + items[j].Key,
				Style:        ui.StylePrimary,
			})
		}
		rows = append(rows, row)
	}
	if page == 1 {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: "Back", CallbackData: "preload back", Style: ui.StyleDanger},
			{Text: "Next", CallbackData: "preload page 2", Style: ui.StyleSuccess},
		})
	} else {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: "Back", CallbackData: "preload page 1", Style: ui.StyleDanger},
		})
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (a *App) loadPreloadPlaylist(key string) []preloadSong {
	a.plMu.Lock()
	if cached, ok := a.playlistCache[key]; ok {
		out := make([]preloadSong, len(cached))
		copy(out, cached)
		a.plMu.Unlock()
		return out
	}
	a.plMu.Unlock()

	raw, err := os.ReadFile(filepath.Join("locales", "playlists", key+".json"))
	if err != nil {
		return nil
	}
	var doc struct {
		Songs []preloadSong `json:"songs"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	var valid []preloadSong
	for _, s := range doc.Songs {
		if s.Title != "" || s.URL != "" {
			valid = append(valid, s)
		}
	}

	a.plMu.Lock()
	a.playlistCache[key] = valid
	a.plMu.Unlock()

	out := make([]preloadSong, len(valid))
	copy(out, valid)
	return out
}

func (a *App) isPreloadActive(chatID int64) bool {
	a.plMu.Lock()
	defer a.plMu.Unlock()
	_, ok := a.preloadState[chatID]
	return ok
}

func (a *App) stopPreload(chatID int64) {
	a.plMu.Lock()
	st := a.preloadState[chatID]
	delete(a.preloadState, chatID)
	a.plMu.Unlock()

	if st != nil {
		if st.Cancel != nil {
			st.Cancel()
		}
		if st.Next != nil {
			if p := st.Next.GetFilePath(); p != "" {
				calls.ScheduleCleanup(p)
			}
		}
	}
}

func cloneQueueItem(src *queue.Item, user string) *queue.Item {
	if src == nil {
		return nil
	}
	return &queue.Item{
		ID:          src.ID,
		ChannelName: src.ChannelName,
		Duration:    src.Duration,
		DurationSec: src.DurationSec,
		Title:       src.Title,
		URL:         src.URL,
		Thumbnail:   src.Thumbnail,
		User:        user,
		ViewCount:   src.ViewCount,
		Video:       src.Video,
	}
}

func (a *App) nextPreloadTrack(ctx context.Context, chatID int64) *queue.Item {
	for attempt := 0; attempt < 10; attempt++ {
		if ctx.Err() != nil {
			return nil
		}
		a.plMu.Lock()
		st := a.preloadState[chatID]
		if st == nil || len(st.Pool) == 0 {
			a.plMu.Unlock()
			return nil
		}
		if st.Idx >= len(st.Pool) {
			rand.Shuffle(len(st.Pool), func(i, j int) { st.Pool[i], st.Pool[j] = st.Pool[j], st.Pool[i] })
			st.Idx = 0
		}
		song := st.Pool[st.Idx]
		st.Idx++
		key := song.URL
		if key == "" {
			key = song.Title
		}
		skipDup := st.Idx == 1 && st.LastKey == key
		user := st.User
		a.plMu.Unlock()

		if skipDup {
			continue
		}
		query := song.URL
		if query == "" {
			query = strings.TrimSpace(song.Title + " " + song.Artist)
		}

		// Fast path: reuse cached metadata for already-resolved playlist songs
		a.plMu.Lock()
		cachedMeta := a.preloadMeta[query]
		a.plMu.Unlock()

		var tr *queue.Item
		if cachedMeta != nil {
			tr = cloneQueueItem(cachedMeta, user)
		} else {
			found, err := a.YT.Search(ctx, query, 0, false, user)
			if err != nil || found == nil {
				continue
			}
			tr = found
			a.plMu.Lock()
			if len(a.preloadMeta) > 1000 {
				clear(a.preloadMeta)
			}
			a.preloadMeta[query] = cloneQueueItem(tr, "")
			a.plMu.Unlock()
		}

		if tr.DurationSec <= 0 || tr.DurationSec > a.Cfg.DurationLimit {
			continue
		}
		a.plMu.Lock()
		if cur, ok := a.preloadState[chatID]; ok {
			cur.LastKey = key
		}
		a.plMu.Unlock()
		return tr
	}
	return nil
}

func (a *App) kickPrefetch(chatID int64) {
	a.plMu.Lock()
	st := a.preloadState[chatID]
	if st == nil || st.Next != nil || st.Prefetching {
		a.plMu.Unlock()
		return
	}
	st.Prefetching = true
	pfCtx, cancel := context.WithCancel(context.Background())
	st.Cancel = cancel
	a.plMu.Unlock()

	go func() {
		defer func() {
			a.plMu.Lock()
			if cur, ok := a.preloadState[chatID]; ok {
				cur.Prefetching = false
			}
			a.plMu.Unlock()
		}()

		for attempt := 0; attempt < 4; attempt++ {
			if pfCtx.Err() != nil {
				return
			}
			tr := a.nextPreloadTrack(pfCtx, chatID)
			if tr == nil || pfCtx.Err() != nil {
				return
			}
			p := a.YT.FindDownloaded(tr.ID, false)
			if p == "" {
				var err error
				p, err = a.YT.Download(pfCtx, tr.ID, false)
				if err != nil || p == "" {
					continue
				}
			}
			tr.SetFilePath(p)

			a.plMu.Lock()
			cur := a.preloadState[chatID]
			if cur != nil && pfCtx.Err() == nil {
				cur.Next = tr
				a.plMu.Unlock()
				return
			}
			a.plMu.Unlock()
			calls.ScheduleCleanup(p)
			return
		}
	}()
}

func (a *App) maybeQueuePreload(ctx context.Context, chatID int64) bool {
	if a.DB.GetLoop(chatID) > 0 {
		return false
	}
	a.plMu.Lock()
	st := a.preloadState[chatID]
	if st == nil {
		a.plMu.Unlock()
		return false
	}
	tr := st.Next
	st.Next = nil
	a.plMu.Unlock()

	if tr == nil {
		tr = a.nextPreloadTrack(ctx, chatID)
	}
	if tr == nil {
		return false
	}
	a.Queue.Add(chatID, tr)
	return true
}

func (a *App) cbPreload(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()

	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, chatID, cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["user_no_perms"], ShowAlert: true})
		return nil
	}

	args := strings.Fields(cq.Data)
	if len(args) < 2 {
		_, _ = cq.Answer(b, nil)
		return nil
	}

	switch args[1] {
	case "open":
		if !a.DB.GetCall(chatID) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["not_playing"], ShowAlert: true})
			return nil
		}
		mk := preloadMenuMarkup(1)
		if a.Rich.SwapToMenu(chatID, preloadThumb, preloadTitle, preloadText, &mk) {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		if _, sentOK := a.Rich.SendMenu(chatID, preloadThumb, "", preloadText, &mk, true, false); sentOK {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		_, _ = b.SendMessage(chatID, preloadText, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
		_, _ = cq.Answer(b, nil)

	case "page":
		page := 1
		if len(args) > 2 && args[2] == "2" {
			page = 2
		}
		mk := preloadMenuMarkup(page)
		if a.Rich.EditMenu(chatID, msgID, &mk, nil) {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		_, _, err := b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{
			ChatId:      chatID,
			MessageId:   msgID,
			ReplyMarkup: mk,
		})
		if err != nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Menu expire ho gaya. Player se Preloaded dobara kholo.", ShowAlert: true})
			return nil
		}
		_, _ = cq.Answer(b, nil)

	case "back":
		if !a.Rich.RestorePlayer(chatID) {
			_, _ = b.DeleteMessage(chatID, msgID, nil)
		}
		_, _ = cq.Answer(b, nil)

	case "play":
		if len(args) < 3 {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		if !a.DB.GetCall(chatID) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["not_playing"], ShowAlert: true})
			return nil
		}

		a.plMu.Lock()
		if a.preloadBusy[chatID] {
			a.plMu.Unlock()
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "⏳ Ek song already load ho raha hai, thoda wait karo..."})
			return nil
		}
		a.preloadBusy[chatID] = true
		a.plMu.Unlock()
		defer func() {
			a.plMu.Lock()
			delete(a.preloadBusy, chatID)
			a.plMu.Unlock()
		}()

		key := args[2]
		songs := a.loadPreloadPlaylist(key)
		if len(songs) == 0 {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "Is list me abhi songs nahi hain.", ShowAlert: true})
			return nil
		}
		label := preloadLabel(key)
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: label + " shuru ho rahi hai..."})

		loadingTxt := fmt.Sprintf("<b>⏳ %s load ho raha hai...</b>", label)
		_ = a.Rich.EditMenu(chatID, msgID, nil, &loadingTxt)

		rand.Shuffle(len(songs), func(i, j int) { songs[i], songs[j] = songs[j], songs[i] })

		a.stopPreload(chatID)
		a.plMu.Lock()
		a.preloadState[chatID] = &preloadSession{
			Name: label,
			Pool: songs,
			User: mentionHTML(&cq.From),
		}
		a.plMu.Unlock()

		// Search & download BEFORE replacing queue[0], retrying up to 4 songs if one fails download.
		var tr *queue.Item
		var p string
		for attempt := 0; attempt < 4; attempt++ {
			cand := a.nextPreloadTrack(bg, chatID)
			if cand == nil {
				break
			}
			dlPath := a.YT.FindDownloaded(cand.ID, false)
			if dlPath == "" {
				var dlErr error
				dlPath, dlErr = a.YT.Download(bg, cand.ID, false)
				if dlErr != nil || dlPath == "" {
					continue
				}
			}
			tr = cand
			p = dlPath
			break
		}
		if tr == nil || p == "" {
			a.stopPreload(chatID)
			if !a.Rich.RestorePlayer(chatID) {
				a.editText(chatID, msgID, "Gaana load nahi hua, doosri list try karo.", nil)
			} else {
				_, _ = b.SendMessage(chatID, "Gaana load nahi hua, doosri list try karo.", nil)
			}
			return nil
		}
		tr.SetFilePath(p)

		lk := a.playMu(chatID)
		lk.Lock()
		if cur := a.Queue.GetCurrent(chatID); cur != nil {
			if cp := cur.GetFilePath(); cp != "" && cp != p {
				calls.ScheduleCleanup(cp)
			}
		}
		a.Queue.ForceAdd(chatID, tr, 0)
		tr.MessageID = msgID
		err := a.playMediaLocked(bg, chatID, msgID, tr, 0)
		lk.Unlock()

		if err == nil {
			a.kickPrefetch(chatID)
		}
	}
	return nil
}
