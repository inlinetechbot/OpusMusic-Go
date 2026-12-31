package bot

import (
	"context"
	"html"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/db"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/queue"
)

func (a *App) handlePlaylist(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}

	args := a.commandArgs(msg)[1:]
	if len(args) == 0 {
		_, _ = msg.Reply(b, l["playlist_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	sub := strings.ToLower(args[0])
	switch sub {
	case "list":
		pls := a.DB.GetPlaylists(bg, msg.Chat.Id)
		if len(pls) == 0 {
			_, _ = msg.Reply(b, l["playlist_none"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		var sb strings.Builder
		sb.WriteString(l["playlist_list_header"])
		i := 1
		for name, tracks := range pls {
			sb.WriteString(lang.Fmt(l["playlist_list_item"], i, html.EscapeString(name), len(tracks)))
			i++
		}
		_, _ = msg.Reply(b, sb.String(), &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	case "save":
		if len(args) < 2 {
			_, _ = msg.Reply(b, l["playlist_save_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		name := strings.TrimSpace(strings.Join(args[1:], " "))
		if len([]rune(name)) > 32 {
			name = string([]rune(name)[:32])
		}
		if name == "" {
			_, _ = msg.Reply(b, l["playlist_save_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		curQ := a.Queue.List(msg.Chat.Id)
		if len(curQ) == 0 {
			_, _ = msg.Reply(b, l["playlist_queue_empty"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		pls := a.DB.GetPlaylists(bg, msg.Chat.Id)
		if len(pls) >= 10 {
			_, _ = msg.Reply(b, l["playlist_limit"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		serialized := make([]db.SavedTrack, 0, len(curQ))
		for _, t := range curQ {
			title := t.Title
			if title == "" {
				title = "Unknown"
			}
			dur := t.Duration
			if dur == "" {
				dur = "00:00"
			}
			serialized = append(serialized, db.SavedTrack{
				ID:          t.ID,
				Title:       title,
				URL:         t.URL,
				Duration:    dur,
				DurationSec: t.DurationSec,
				Video:       t.Video,
			})
		}
		pls[name] = serialized
		_ = a.DB.SavePlaylists(bg, msg.Chat.Id, pls)
		_, _ = msg.Reply(b, lang.Fmt(l["playlist_saved"], html.EscapeString(name), len(serialized)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	case "play":
		if len(args) < 2 {
			_, _ = msg.Reply(b, l["playlist_play_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		name := strings.TrimSpace(strings.Join(args[1:], " "))
		pls := a.DB.GetPlaylists(bg, msg.Chat.Id)
		tracksData, ok := pls[name]
		if !ok {
			_, _ = msg.Reply(b, lang.Fmt(l["playlist_not_found"], html.EscapeString(name)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		if len(tracksData) == 0 {
			_, _ = msg.Reply(b, l["playlist_empty_saved"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		if !a.DB.GetCall(msg.Chat.Id) {
			if !a.ensureAssistantInChat(bg, msg, l) {
				return nil
			}
		}

		sent, err := msg.Reply(b, lang.Fmt(l["playlist_loading"], html.EscapeString(name), len(tracksData)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		if err != nil {
			return nil
		}
		mention := mentionHTML(msg.From)
		a.Queue.Clear(msg.Chat.Id)
		for _, td := range tracksData {
			a.Queue.Add(msg.Chat.Id, &queue.Item{
				ID:          td.ID,
				Title:       td.Title,
				URL:         td.URL,
				Duration:    td.Duration,
				DurationSec: td.DurationSec,
				Video:       td.Video,
				User:        mention,
			})
		}
		first := a.Queue.GetCurrent(msg.Chat.Id)
		if first == nil {
			return nil
		}
		a.editText(msg.Chat.Id, sent.MessageId, l["play_downloading"], nil)
		path, dlErr := a.YT.Download(bg, first.ID, first.Video)
		if dlErr != nil || path == "" {
			a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["error_no_file"], a.Cfg.SupportChat), nil)
			return nil
		}
		first.SetFilePath(path)
		first.MessageID = sent.MessageId
		if err := a.PlayMedia(bg, msg.Chat.Id, sent.MessageId, first, 0); err == nil {
			_, _ = b.SendMessage(msg.Chat.Id, lang.Fmt(l["playlist_loaded"], html.EscapeString(name), len(tracksData)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		}

	case "delete", "del", "remove":
		if len(args) < 2 {
			_, _ = msg.Reply(b, l["playlist_delete_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		name := strings.TrimSpace(strings.Join(args[1:], " "))
		pls := a.DB.GetPlaylists(bg, msg.Chat.Id)
		if _, ok := pls[name]; !ok {
			_, _ = msg.Reply(b, lang.Fmt(l["playlist_not_found"], html.EscapeString(name)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		delete(pls, name)
		_ = a.DB.SavePlaylists(bg, msg.Chat.Id, pls)
		_, _ = msg.Reply(b, lang.Fmt(l["playlist_deleted"], html.EscapeString(name)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	case "clear":
		_ = a.DB.SavePlaylists(bg, msg.Chat.Id, map[string][]db.SavedTrack{})
		_, _ = msg.Reply(b, l["playlist_cleared"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	default:
		_, _ = msg.Reply(b, l["playlist_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}
