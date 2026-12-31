package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/ui"
)

func (a *App) handlePause(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.IsPlaying(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["play_already_paused"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	_, _ = a.Calls.Pause(bg, msg.Chat.Id)
	a.Rich.UpdatePlayer(msg.Chat.Id, 0, nil, "", nil, 0, false, 0, true)
	kb := ui.Controls(msg.Chat.Id, "", "", false, a.DB.IsAutoPlay(bg, msg.Chat.Id))
	pausedTxt := lang.Fmt(l["play_paused"], mentionHTML(msg.From))
	if _, sentOK := a.Rich.SendStatusCard(msg.Chat.Id, 0, "⏸ Paused", pausedTxt, &kb); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, pausedTxt, &gotgbot.SendMessageOpts{
		ParseMode:   "HTML",
		ReplyMarkup: kb,
	})
	return nil
}

func (a *App) handleResume(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if a.DB.IsPlaying(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["play_not_paused"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	_, _ = a.Calls.Resume(bg, msg.Chat.Id)
	a.Rich.UpdatePlayer(msg.Chat.Id, 0, nil, "", nil, 0, false, 0, true)
	kb := ui.Controls(msg.Chat.Id, "", "", false, a.DB.IsAutoPlay(bg, msg.Chat.Id))
	resumedTxt := lang.Fmt(l["play_resumed"], mentionHTML(msg.From))
	if _, sentOK := a.Rich.SendStatusCard(msg.Chat.Id, 0, "▶ Resumed", resumedTxt, &kb); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, resumedTxt, &gotgbot.SendMessageOpts{
		ParseMode:   "HTML",
		ReplyMarkup: kb,
	})
	return nil
}

func (a *App) handleSkip(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	a.PlayNext(bg, msg.Chat.Id)
	skipTxt := lang.Fmt(l["play_skipped"], mentionHTML(msg.From))
	if _, sentOK := a.Rich.SendStatusCard(msg.Chat.Id, 0, "⏭ Skipped", skipTxt, nil); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, skipTxt, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	return nil
}

func (a *App) handleStop(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if len(a.commandArgs(msg)) > 1 {
		return nil
	}
	hasCall := a.DB.GetCall(msg.Chat.Id)
	a.StopChat(bg, msg.Chat.Id)
	if !hasCall {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	stopTxt := lang.Fmt(l["play_stopped"], mentionHTML(msg.From))
	if _, sentOK := a.Rich.SendStatusCard(msg.Chat.Id, 0, "⏹ Stopped", stopTxt, nil); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, stopTxt, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	return nil
}

func (a *App) handleSeek(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	args := a.commandArgs(msg)
	if len(args) < 2 {
		_, _ = msg.Reply(b, lang.Fmt(l["play_seek_usage"], args[0]), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	toSeek, err := strconv.Atoi(args[1])
	if err != nil {
		_, _ = msg.Reply(b, lang.Fmt(l["play_seek_usage"], args[0]), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if toSeek < 10 {
		_, _ = msg.Reply(b, l["play_seek_min"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.IsPlaying(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["play_already_paused"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	item := a.Queue.GetCurrent(msg.Chat.Id)
	if item == nil || item.DurationSec == 0 {
		_, _ = msg.Reply(b, l["play_seek_no_dur"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	sent, err := msg.Reply(b, l["play_seeking"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}

	stype := l["forward"]
	startFrom := item.Time + toSeek
	if args[0] == "seekback" {
		stype = l["backward"]
		startFrom = max(1, item.Time-toSeek)
	} else if startFrom+10 > item.DurationSec {
		startFrom = max(1, item.DurationSec-5)
	}

	if err := a.PlayMedia(bg, msg.Chat.Id, sent.MessageId, item, startFrom); err == nil {
		item.Time = startFrom
		a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["play_seeked"], stype, startFrom, mentionHTML(msg.From)), nil)
	}
	return nil
}

func (a *App) handleLoop(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	args := a.commandArgs(msg)
	if len(args) < 2 {
		if cnt := a.DB.GetLoop(msg.Chat.Id); cnt > 0 {
			_, _ = msg.Reply(b, lang.Fmt(l["loop_count"], cnt), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		} else {
			_, _ = msg.Reply(b, l["loop_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		}
		return nil
	}

	low := strings.ToLower(args[1])
	if low == "off" || low == "disable" {
		a.DB.SetLoop(msg.Chat.Id, 0)
		_, _ = msg.Reply(b, l["loop_off"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	count, err := strconv.Atoi(args[1])
	if err != nil {
		_, _ = msg.Reply(b, l["loop_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if count < 1 {
		count = 0
	} else if count > 10 {
		count = 10
	}
	a.DB.SetLoop(msg.Chat.Id, count)
	if count == 0 {
		_, _ = msg.Reply(b, l["loop_off"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	} else {
		_, _ = msg.Reply(b, lang.Fmt(l["loop_set"], count), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) handleQueue(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.DB.GetCall(msg.Chat.Id) {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	items := a.Queue.List(msg.Chat.Id)
	if len(items) == 0 {
		_, _ = msg.Reply(b, l["not_playing"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	reply, err := msg.Reply(b, l["queue_fetching"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}

	curr := items[0]
	title50 := curr.Title
	if len([]rune(title50)) > 50 {
		title50 = string([]rune(title50)[:50])
	}
	var sb strings.Builder
	sb.WriteString(lang.Fmt(l["queue_curr"], curr.URL, html.EscapeString(title50), curr.Duration, curr.User))
	if len(items) > 1 {
		sb.WriteString("<blockquote expandable>")
		for i, it := range items[1:] {
			if i == 14 {
				break
			}
			sb.WriteString(lang.Fmt(l["queue_item"], i+2, html.EscapeString(it.Title), it.Duration))
		}
		sb.WriteString("</blockquote>")
	}

	playing := a.DB.IsPlaying(msg.Chat.Id)
	lbl := l["paused"]
	if playing {
		lbl = l["playing"]
	}
	thumbRef := a.Thumb.Get(bg, curr)
	if a.Rich.SendQueueCard(msg.Chat.Id, reply.MessageId, thumbRef, curr, items, playing, l) {
		return nil
	}
	kb := ui.QueueMarkup(msg.Chat.Id, lbl, playing)
	if thumbRef != "" {
		if sent := a.replaceWithPhoto(msg.Chat.Id, reply.MessageId, thumbRef, sb.String(), kb); sent != nil {
			return nil
		}
	}
	a.editText(msg.Chat.Id, reply.MessageId, sb.String(), &kb)
	return nil
}

// ── Callbacks ────────────────────────────────────────────────────────────────

func (a *App) cbCancelDL(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	l, ok := a.checkAccess(bg, cq.Message.GetChat().Id, cq.From.Id)
	if !ok {
		return nil
	}
	msgID := cq.Message.GetMessageId()
	a.dlMu.Lock()
	cancel := a.dlCancel[msgID]
	delete(a.dlCancel, msgID)
	a.dlMu.Unlock()

	if cancel != nil {
		cancel()
		a.editText(cq.Message.GetChat().Id, msgID, lang.Fmt(l["dl_cancel"], mentionHTML(&cq.From)), nil)
		_, _ = cq.Answer(b, nil)
	} else {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["dl_not_found"], ShowAlert: true})
	}
	return nil
}

func (a *App) cbControls(b *gotgbot.Bot, ctx *ext.Context) error {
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
	if len(args) < 3 {
		_, _ = cq.Answer(b, nil)
		return nil
	}
	action := args[1]
	targetChat, _ := strconv.ParseInt(args[2], 10, 64)
	qAction := len(args) == 4
	userMention := mentionHTML(&cq.From)

	if !a.DB.GetCall(targetChat) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["not_playing"], ShowAlert: true})
		return nil
	}
	if action == "status" {
		_, _ = cq.Answer(b, nil)
		return nil
	}

	switch action {
	case "pause":
		if !a.DB.IsPlaying(targetChat) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["play_already_paused"], ShowAlert: true})
			return nil
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		_, _ = a.Calls.Pause(bg, targetChat)
		if qAction {
			kb := ui.QueueMarkup(targetChat, l["paused"], false)
			_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})
			return nil
		}
		note := lang.Fmt(l["play_paused"], userMention)
		if a.Rich.UpdatePlayer(targetChat, msgID, &note, l["paused"], nil, 0, false, 0, true) {
			return nil
		}
		kb := ui.Controls(targetChat, l["paused"], "", false, a.DB.IsAutoPlay(bg, targetChat))
		_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})

	case "resume":
		if a.DB.IsPlaying(targetChat) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["play_not_paused"], ShowAlert: true})
			return nil
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		_, _ = a.Calls.Resume(bg, targetChat)
		if qAction {
			kb := ui.QueueMarkup(targetChat, l["playing"], true)
			_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})
			return nil
		}
		note := lang.Fmt(l["play_resumed"], userMention)
		if a.Rich.UpdatePlayer(targetChat, msgID, &note, "", nil, 0, false, 0, true) {
			return nil
		}
		kb := ui.Controls(targetChat, "", "", false, a.DB.IsAutoPlay(bg, targetChat))
		_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})

	case "skip":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		a.PlayNext(bg, targetChat)
		skipTxt := lang.Fmt(l["play_skipped"], userMention)
		if _, sentOK := a.Rich.SendStatusCard(chatID, 0, "⏭ Skipped", skipTxt, nil); !sentOK {
			_, _ = b.SendMessage(chatID, skipTxt, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		}
		_, _ = b.DeleteMessage(chatID, msgID, nil)

	case "force":
		if len(args) < 4 {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		pos, item := a.Queue.CheckItem(targetChat, args[3])
		if item == nil || pos == -1 {
			a.editText(chatID, msgID, l["play_expired"], nil)
			_, _ = cq.Answer(b, nil)
			return nil
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		if cur := a.Queue.GetCurrent(targetChat); cur != nil && cur.MessageID != 0 {
			_, _ = b.DeleteMessage(targetChat, cur.MessageID, nil)
		}
		a.Queue.ForceAdd(targetChat, item, pos)
		_, _ = b.DeleteMessage(chatID, msgID, nil)

		nextMsg, err := b.SendMessage(targetChat, l["play_next"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		if err != nil {
			return nil
		}
		if item.GetFilePath() == "" {
			if p, dlErr := a.YT.Download(bg, item.ID, item.Video); dlErr == nil {
				item.SetFilePath(p)
			}
		}
		item.MessageID = nextMsg.MessageId
		_ = a.PlayMedia(bg, targetChat, nextMsg.MessageId, item, 0)

	case "replay":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		if cur := a.Queue.GetCurrent(targetChat); cur != nil {
			cur.User = userMention
		}
		a.Replay(bg, targetChat)
		replayTxt := lang.Fmt(l["play_replayed"], userMention)
		if _, sentOK := a.Rich.SendStatusCard(chatID, 0, "🔁 Replayed", replayTxt, nil); !sentOK {
			_, _ = b.SendMessage(chatID, replayTxt, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		}
		_, _ = b.DeleteMessage(chatID, msgID, nil)

	case "autoplay":
		newState := !a.DB.IsAutoPlay(bg, targetChat)
		a.DB.SetAutoPlay(bg, targetChat, newState)
		alertTxt := "❌ AutoPlay OFF"
		if newState {
			alertTxt = "✅ AutoPlay ON"
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: alertTxt, ShowAlert: true})
		if !a.Rich.UpdatePlayer(targetChat, msgID, nil, "", nil, 0, false, 0, true) {
			kb := ui.Controls(targetChat, "", "", false, newState)
			_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})
		}

	case "delete", "close":
		if action == "delete" && a.Rich.PlayerMessageID(targetChat) == msgID {
			a.Rich.ClearPlayer(targetChat)
		}
		_, _ = b.DeleteMessage(chatID, msgID, nil)
		_, _ = cq.Answer(b, nil)

	case "stop":
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"]})
		a.StopChat(bg, targetChat)
		stopTxt := lang.Fmt(l["play_stopped"], userMention)
		if _, sentOK := a.Rich.SendStatusCard(chatID, 0, "⏹ Stopped", stopTxt, nil); !sentOK {
			_, _ = b.SendMessage(chatID, stopTxt, &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		}
		_, _ = b.DeleteMessage(chatID, msgID, nil)
	}
	return nil
}

func (a *App) cbHelp(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chat := cq.Message.GetChat()
	msgID := cq.Message.GetMessageId()
	l, ok := a.checkAccess(bg, chat.Id, cq.From.Id)
	if !ok {
		return nil
	}

	args := strings.Fields(cq.Data)
	if len(args) == 1 {
		if chat.Type == "private" {
			_, _ = cq.Answer(b, nil)
			mk := ui.HelpMarkup(l, false, 1)
			if _, sentOK := a.Rich.SendTitledMenu(chat.Id, "", "", "📚 Command Center", l["help_menu"], &mk, a.Cfg.RichHelp, false); sentOK {
				return nil
			}
			_, _ = b.SendMessage(chat.Id, l["help_menu"], &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
			return nil
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Url: fmt.Sprintf("https://t.me/%s?start=help", b.Username)})
		return nil
	}

	_, _ = cq.Answer(b, nil)
	if args[1] == "close" {
		_, _ = b.DeleteMessage(chat.Id, msgID, nil)
		return nil
	}

	var text string
	title := "📚 Command Center"
	var mk gotgbot.InlineKeyboardMarkup
	if args[1] == "back" || args[1] == "page" {
		page := 1
		if args[1] == "page" && len(args) > 2 {
			if p, err := strconv.Atoi(args[2]); err == nil && p == 2 {
				page = 2
			}
		}
		text = l["help_menu"]
		mk = ui.HelpMarkup(l, false, page)
	} else {
		page := 1
		if len(args) > 2 {
			if p, err := strconv.Atoi(args[2]); err == nil && p == 2 {
				page = 2
			}
		}
		text = l["help_"+args[1]]
		if text == "" {
			text = l["help_menu"]
		}
		title = "📖 " + strings.ToUpper(args[1])
		mk = ui.HelpMarkup(l, true, page)
	}

	if a.Rich.EditTitledMenu(chat.Id, msgID, &mk, &title, &text) {
		return nil
	}
	a.editText(chat.Id, msgID, text, &mk)
	return nil
}

func (a *App) cbSettings(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()
	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}
	if !a.isAdmin(bg, chatID, cq.From.Id) && !a.DB.IsSudo(cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["user_no_perms"], ShowAlert: true})
		return nil
	}

	args := strings.Fields(cq.Data)
	if len(args) == 1 {
		_, _ = cq.Answer(b, nil)
		return nil
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"], ShowAlert: true})

	adminOnly := a.DB.GetPlayMode(chatID)
	cmdDelete := a.DB.GetCmdDelete(chatID)
	language := a.DB.GetLang(bg, chatID)

	if args[1] == "delete" {
		cmdDelete = !cmdDelete
		a.DB.SetCmdDelete(bg, chatID, cmdDelete)
	} else if args[1] == "play" {
		adminOnly = !adminOnly
		a.DB.SetPlayMode(bg, chatID, adminOnly)
	}

	kb := ui.SettingsMarkup(l, adminOnly, cmdDelete, language)
	if a.Rich.EditMenu(chatID, msgID, &kb, nil) {
		return nil
	}
	_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		ReplyMarkup: kb,
	})
	return nil
}

func (a *App) cbLang(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()
	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}
	if chatID < 0 && !a.isAdmin(bg, chatID, cq.From.Id) && !a.DB.IsSudo(cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["user_no_perms"], ShowAlert: true})
		return nil
	}

	args := strings.Fields(cq.Data)
	if args[0] == "language" {
		_, _ = cq.Answer(b, nil)
		kb := ui.LangMarkup(a.Lang, a.DB.GetLang(bg, chatID))
		txt := l["lang_choose"]
		if a.Rich.EditMenu(chatID, msgID, &kb, &txt) {
			return nil
		}
		a.editText(chatID, msgID, txt, &kb)
		return nil
	}
	if len(args) < 2 {
		_, _ = cq.Answer(b, nil)
		return nil
	}

	targetLang := args[1]
	current := a.DB.GetLang(bg, chatID)
	if current == targetLang {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: lang.Fmt(l["lang_same"], current), ShowAlert: true})
		return nil
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: lang.Fmt(l["lang_change"], targetLang), ShowAlert: true})
	a.DB.SetLang(bg, chatID, targetLang)

	txt := lang.Fmt(l["lang_changed"], targetLang)
	if a.Rich.EditMenu(chatID, msgID, nil, &txt) {
		return nil
	}
	a.editText(chatID, msgID, txt, nil)
	return nil
}

func (a *App) cbSourceMenu(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()
	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["processing"], ShowAlert: true})
	kb := ui.SourceMarkup(l)
	if a.Rich.EditMenu(chatID, msgID, &kb, nil) {
		return nil
	}
	_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})
	return nil
}

func (a *App) cbSourceBack(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()
	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}
	_, _ = cq.Answer(b, nil)
	kb := ui.StartKey(l, b.Username, a.Cfg, true)
	if a.Rich.EditMenu(chatID, msgID, &kb, nil) {
		return nil
	}
	_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{ChatId: chatID, MessageId: msgID, ReplyMarkup: kb})
	return nil
}
