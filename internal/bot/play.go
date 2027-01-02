package bot

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/queue"
	"opusmusic-go/internal/ui"
	"opusmusic-go/internal/youtube"
)

func (a *App) handlePlay(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil {
		l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
		_, _ = msg.Reply(b, l["play_user_invalid"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if msg.Chat.Type != "supergroup" {
		_, _ = msg.Reply(b, l["play_chat_invalid"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		_, _ = b.LeaveChat(msg.Chat.Id, nil)
		return nil
	}

	args := a.commandArgs(msg)
	if msg.ReplyToMessage == nil && (len(args) < 2 || (len(args) == 2 && args[1] == "-f")) {
		_, _ = msg.Reply(b, l["play_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if a.Queue.Len(msg.Chat.Id) >= a.Cfg.QueueLimit {
		_, _ = msg.Reply(b, lang.Fmt(l["play_queue_full"], a.Cfg.QueueLimit), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	force := strings.HasSuffix(args[0], "force") || (len(args) > 1 && strings.Contains(args[1], "-f"))
	video := strings.HasPrefix(args[0], "v") && a.Cfg.VideoPlay
	rawURL := a.extractURL(msg)
	if rawURL != "" && youtube.InvalidURL(rawURL) {
		_, _ = msg.Reply(b, lang.Fmt(l["play_not_found"], a.Cfg.SupportChat), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	isM3U8 := rawURL != "" && !youtube.ValidURL(rawURL)

	if a.DB.GetPlayMode(msg.Chat.Id) || force {
		if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
			_, _ = msg.Reply(b, l["play_admin"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
	}

	var assistantCh chan bool
	if !a.DB.GetCall(msg.Chat.Id) {
		assistantCh = make(chan bool, 1)
		go func() {
			assistantCh <- a.ensureAssistantInChat(bg, msg, l)
		}()
	}

	go func() {
		_, _ = b.DeleteMessage(msg.Chat.Id, msg.MessageId, nil)
	}()

	type searchRes struct {
		item     *queue.Item
		playlist []*queue.Item
		errCode  string
	}
	var searchCh chan searchRes
	isDirectSearch := !(msg.ReplyToMessage != nil && hasPlayableMedia(msg.ReplyToMessage)) && !isM3U8 && !(rawURL != "" && strings.Contains(rawURL, "playlist"))

	if isDirectSearch {
		var query string
		if rawURL != "" {
			query = rawURL
		} else {
			queryParts := args[1:]
			if len(queryParts) > 0 && queryParts[0] == "-f" {
				queryParts = queryParts[1:]
			}
			if len(queryParts) > 0 && queryParts[0] == "-v" {
				video = a.Cfg.VideoPlay
				queryParts = queryParts[1:]
			}
			query = strings.TrimSpace(strings.Join(queryParts, " "))
			if query == "" {
				if assistantCh != nil {
					<-assistantCh
				}
				_, _ = msg.Reply(b, l["play_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
				return nil
			}
		}
		searchCh = make(chan searchRes, 1)
		go func(q string, vid bool) {
			found, err := a.YT.Search(bg, q, 0, vid, mentionHTML(msg.From))
			if err != nil || found == nil {
				searchCh <- searchRes{errCode: "not_found"}
				return
			}
			searchCh <- searchRes{item: found}
		}(query, video)
	}

	sent, err := b.SendMessage(msg.Chat.Id, l["play_searching"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}

	mention := mentionHTML(msg.From)
	var item *queue.Item
	var playlistTracks []*queue.Item

	if searchCh != nil {
		sr := <-searchCh
		if sr.item == nil {
			a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["play_not_found"], a.Cfg.SupportChat), nil)
			return nil
		}
		item = sr.item
		item.MessageID = sent.MessageId
	} else if msg.ReplyToMessage != nil && hasPlayableMedia(msg.ReplyToMessage) {
		item = a.downloadTelegramMedia(bg, msg.ReplyToMessage, sent.MessageId, msg.Chat.Id, l)
		if item == nil {
			return nil
		}
	} else if isM3U8 {
		item = &queue.Item{
			ID:        fmt.Sprintf("%d", sent.MessageId),
			FilePath:  rawURL,
			MessageID: sent.MessageId,
			URL:       rawURL,
			Title:     "M3U8 Stream",
			Duration:  "00:00",
			Video:     video,
			IsStream:  true,
		}
	} else if rawURL != "" && strings.Contains(rawURL, "playlist") {
		a.editText(msg.Chat.Id, sent.MessageId, l["playlist_fetch"], nil)
		tracks, err := a.YT.Playlist(bg, a.Cfg.PlaylistLimit, mention, rawURL, video)
		if err != nil || len(tracks) == 0 {
			a.editText(msg.Chat.Id, sent.MessageId, l["playlist_error"], nil)
			return nil
		}
		item = tracks[0]
		item.MessageID = sent.MessageId
		playlistTracks = tracks[1:]
	}

	if item.DurationSec > a.Cfg.DurationLimit {
		a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["play_duration_limit"], a.Cfg.DurationLimit/60), nil)
		return nil
	}

	if assistantCh != nil && !<-assistantCh {
		_, _ = b.DeleteMessage(msg.Chat.Id, sent.MessageId, nil)
		return nil
	}

	if a.DB.IsLogger() && msg.Chat.Id != a.Cfg.LoggerID {
		logTxt := lang.Fmt(
			l["play_log"],
			b.FirstName,
			msg.Chat.Id,
			html.EscapeString(msg.Chat.Title),
			msg.From.Id,
			mention,
			messageLink(&msg.Chat, sent.MessageId),
			html.EscapeString(item.Title),
			item.Duration,
		)
		go func(txt string) {
			_, _ = b.SendMessage(a.Cfg.LoggerID, txt, &gotgbot.SendMessageOpts{
				ParseMode:          "HTML",
				LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
			})
		}(logTxt)
	}

	item.User = mention
	if force {
		a.Queue.ForceAdd(msg.Chat.Id, item, 0)
	} else if a.DB.GetCall(msg.Chat.Id) && a.Queue.Len(msg.Chat.Id) > 0 {
		pos := a.Queue.Add(msg.Chat.Id, item)
		go a.YT.Prefetch(item.ID, item.Video)
		if !a.Rich.SendQueued(msg.Chat.Id, sent.MessageId, pos, item, mention, l, a.Queue.List(msg.Chat.Id)) {
			kb := ui.PlayQueued(msg.Chat.Id, item.ID, l["play_now"])
			qText := lang.Fmt(l["play_queued"], pos, item.URL, html.EscapeString(item.Title), item.Duration, mention)
			a.editText(msg.Chat.Id, sent.MessageId, qText, &kb)
		}
		a.appendPlaylistTracks(msg.Chat.Id, playlistTracks, l)
		return nil
	} else {
		// Queue was empty or no active call: clear any orphaned leftover and play immediately.
		a.Queue.ForceAdd(msg.Chat.Id, item, 0)
	}

	if item.GetFilePath() == "" {
		fp := a.YT.FindDownloaded(item.ID, item.Video)
		if fp == "" {
			a.editText(msg.Chat.Id, sent.MessageId, l["play_downloading"], nil)
			dlCtx, cancelDL := context.WithTimeout(bg, 95*time.Second)
			path, err := a.YT.Download(dlCtx, item.ID, item.Video)
			cancelDL()
			if err != nil || path == "" {
				a.Queue.RemoveCurrent(msg.Chat.Id)
				a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["error_no_file"], a.Cfg.SupportChat), nil)
				return nil
			}
			fp = path
		}
		item.SetFilePath(fp)
	}

	_ = a.PlayMedia(bg, msg.Chat.Id, sent.MessageId, item, 0)
	a.appendPlaylistTracks(msg.Chat.Id, playlistTracks, l)
	return nil
}

func (a *App) appendPlaylistTracks(chatID int64, tracks []*queue.Item, l map[string]string) {
	if len(tracks) == 0 {
		return
	}
	var sb strings.Builder
	sb.WriteString("<blockquote expandable>")
	var ids []string
	var isVid bool
	for _, tr := range tracks {
		pos := a.Queue.Add(chatID, tr)
		if tr.ID != "" {
			ids = append(ids, tr.ID)
			isVid = tr.Video
		}
		sb.WriteString(fmt.Sprintf("<b>%d.</b> %s\n", pos, html.EscapeString(tr.Title)))
	}
	if len(ids) > 0 {
		go a.YT.PrefetchQueue(ids, isVid)
	}
	txt := sb.String()
	if len(txt) > 1948 {
		txt = txt[:1948]
	}
	txt += "</blockquote>"
	_, _ = a.Bot.SendMessage(chatID, lang.Fmt(l["playlist_queued"], len(tracks))+txt, &gotgbot.SendMessageOpts{
		ParseMode:          "HTML",
		LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
	})
}

func (a *App) ensureAssistantInChat(ctx context.Context, msg *gotgbot.Message, l map[string]string) bool {
	a.inChatMu.RLock()
	lastOK, cached := a.inChatCache[msg.Chat.Id]
	a.inChatMu.RUnlock()
	if cached && time.Since(lastOK) < 10*time.Minute {
		return true
	}

	acc, err := a.Calls.GetAssistant(ctx, msg.Chat.Id)
	if err != nil || acc.Self == nil {
		return false
	}

	member, err := a.Bot.GetChatMember(msg.Chat.Id, acc.Self.ID, nil)
	if err == nil {
		st := member.GetStatus()
		if st == "kicked" {
			if _, unbanErr := a.Bot.UnbanChatMember(msg.Chat.Id, acc.Self.ID, &gotgbot.UnbanChatMemberOpts{OnlyIfBanned: true}); unbanErr != nil {
				uname := ""
				if acc.Self.Username != "" {
					uname = "@" + acc.Self.Username
				}
				_, _ = a.Bot.SendMessage(msg.Chat.Id, lang.Fmt(
					l["play_banned"], a.Bot.FirstName, acc.Self.ID, acc.Self.FirstName, uname,
				), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
				return false
			}
			// Re-invite after unbanning
			st = "left"
		}
		if st != "left" && st != "kicked" {
			if rErr := acc.ResolveChat(msg.Chat.Id); rErr != nil && msg.Chat.Username != "" {
				_, _ = acc.App.ResolveUsername(msg.Chat.Username)
			}
			a.inChatMu.Lock()
			a.inChatCache[msg.Chat.Id] = time.Now()
			a.inChatMu.Unlock()
			return true
		}
	}

	var invite string
	if msg.Chat.Username != "" {
		invite = msg.Chat.Username
	} else {
		ch, chErr := a.Bot.GetChat(msg.Chat.Id, nil)
		if chErr == nil && ch.InviteLink != "" {
			invite = ch.InviteLink
		} else {
			link, expErr := a.Bot.ExportChatInviteLink(msg.Chat.Id, nil)
			if expErr != nil {
				_, _ = a.Bot.SendMessage(msg.Chat.Id, l["admin_required"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
				return false
			}
			invite = link
		}
	}

	invMsg, _ := a.Bot.SendMessage(msg.Chat.Id, lang.Fmt(l["play_invite"], a.Bot.FirstName), &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	if joinErr := acc.JoinChat(invite); joinErr != nil {
		if strings.Contains(joinErr.Error(), "INVITE_REQUEST_SENT") {
			time.Sleep(600 * time.Millisecond)
			_, _ = a.Bot.ApproveChatJoinRequest(msg.Chat.Id, acc.Self.ID, nil)
			time.Sleep(500 * time.Millisecond)
		} else {
			if invMsg != nil {
				a.editText(msg.Chat.Id, invMsg.MessageId, lang.Fmt(l["play_invite_error"], joinErr.Error()), nil)
			}
			return false
		}
	}
	if invMsg != nil {
		go a.Bot.DeleteMessage(msg.Chat.Id, invMsg.MessageId, nil)
	}
	if rErr := acc.ResolveChat(msg.Chat.Id); rErr != nil && msg.Chat.Username != "" {
		_, _ = acc.App.ResolveUsername(msg.Chat.Username)
	}
	a.inChatMu.Lock()
	a.inChatCache[msg.Chat.Id] = time.Now()
	a.inChatMu.Unlock()
	return true
}

func hasPlayableMedia(m *gotgbot.Message) bool {
	return m.Audio != nil || m.Video != nil || m.Document != nil || m.Voice != nil
}

func (a *App) downloadTelegramMedia(ctx context.Context, target *gotgbot.Message, statusMsgID, chatID int64, l map[string]string) *queue.Item {
	var fileID, uniqueID, fileName, title string
	var fileSize, duration int64
	var isVideo bool

	switch {
	case target.Audio != nil:
		fileID = target.Audio.FileId
		uniqueID = target.Audio.FileUniqueId
		fileName = target.Audio.FileName
		title = target.Audio.Title
		fileSize = target.Audio.FileSize
		duration = target.Audio.Duration
	case target.Voice != nil:
		fileID = target.Voice.FileId
		uniqueID = target.Voice.FileUniqueId
		fileName = "voice.ogg"
		fileSize = target.Voice.FileSize
		duration = target.Voice.Duration
	case target.Video != nil:
		fileID = target.Video.FileId
		uniqueID = target.Video.FileUniqueId
		fileName = target.Video.FileName
		fileSize = target.Video.FileSize
		duration = target.Video.Duration
		isVideo = true
	case target.Document != nil:
		fileID = target.Document.FileId
		uniqueID = target.Document.FileUniqueId
		fileName = target.Document.FileName
		fileSize = target.Document.FileSize
		isVideo = strings.HasPrefix(target.Document.MimeType, "video/")
	}

	if int(duration) > a.Cfg.DurationLimit {
		a.editText(chatID, statusMsgID, lang.Fmt(l["play_duration_limit"], a.Cfg.DurationLimit/60), nil)
		return nil
	}
	if fileSize > 200*1024*1024 {
		a.editText(chatID, statusMsgID, l["dl_limit"], nil)
		return nil
	}

	ext := "mp3"
	if isVideo {
		ext = "mp4"
	}
	if parts := strings.Split(fileName, "."); len(parts) > 1 {
		ext = parts[len(parts)-1]
	}
	if title == "" {
		title = "Telegram File"
	}
	if len([]rune(title)) > 25 {
		title = string([]rune(title)[:25])
	}

	dest := filepath.Join(youtube.DownloadDir, uniqueID+"."+ext)
	if !youtube.LooksLikeMedia(dest) {
		dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		a.dlMu.Lock()
		a.dlCancel[statusMsgID] = cancel
		a.dlMu.Unlock()
		defer func() {
			cancel()
			a.dlMu.Lock()
			delete(a.dlCancel, statusMsgID)
			a.dlMu.Unlock()
		}()

		kb := ui.CancelDL(l["cancel"])
		a.editText(chatID, statusMsgID, l["play_downloading"], &kb)

		start := time.Now()
		var dlErr error
		if fileSize <= 19*1024*1024 {
			if fInfo, err := a.Bot.GetFile(fileID, nil); err == nil && fInfo.FilePath != "" {
				dlURL := fmt.Sprintf("https://api.telegram.org/file/bot%s/%s", a.Cfg.BotToken, fInfo.FilePath)
				dlErr = downloadHTTPFile(dlCtx, dlURL, dest)
			} else {
				dlErr = err
			}
		} else {
			dlErr = a.Calls.FetchCachedMedia(dlCtx, chatID, target.MessageId, fileID, dest)
		}

		if dlCtx.Err() != nil {
			return nil
		}
		if dlErr != nil {
			a.editText(chatID, statusMsgID, lang.Fmt(l["error_no_file"], a.Cfg.SupportChat), nil)
			return nil
		}
		a.editText(chatID, statusMsgID, lang.Fmt(l["dl_complete"], fmt.Sprintf("%.2f", time.Since(start).Seconds())), nil)
	}

	return &queue.Item{
		ID:          uniqueID,
		Duration:    fmtMMSS(int(duration)),
		DurationSec: int(duration),
		FilePath:    dest,
		MessageID:   statusMsgID,
		URL:         messageLink(&target.Chat, target.MessageId),
		Title:       title,
		Video:       isVideo,
	}
}

func downloadHTTPFile(ctx context.Context, rawURL, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}
