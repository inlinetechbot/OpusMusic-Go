package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/ui"
)

const filtersTitle = "Audio Filters"

func filtersCaption(activeKey string) string {
	name := "🎛 Normal (Off)"
	if preset, ok := calls.FindFilter(activeKey); ok {
		name = preset.Label
	}
	return fmt.Sprintf(
		"<b>🎛 ʀᴇᴀʟ-ᴛɪᴍᴇ ᴀᴜᴅɪᴏ ꜰɪʟᴛᴇʀꜱ</b>\n\n"+
			"<b>ᴀᴄᴛɪᴠᴇ ꜰɪʟᴛᴇʀ:</b> <code>%s</code>\n"+
			"<blockquote expandable>"+
			"<b>• ᴛᴀᴘ ᴀɴʏ ꜰɪʟᴛᴇʀ ᴛᴏ ᴀᴘᴘʟʏ ɪɴꜱᴛᴀɴᴛʟʏ ɪɴ ᴠᴄ</b>\n"+
			"<b>• ᴀᴜᴅɪᴏ ᴄᴏɴᴛɪɴᴜᴇꜱ ꜰʀᴏᴍ ᴄᴜʀʀᴇɴᴛ ᴘᴏꜱɪᴛɪᴏɴ</b>\n"+
			"<b>• ᴜꜱᴇ ʀᴇꜱᴇᴛ ᴛᴏ ʀᴇᴛᴜʀɴ ᴛᴏ ɴᴏʀᴍᴀʟ ꜱᴏᴜɴᴅ</b>"+
			"</blockquote>",
		html.EscapeString(name),
	)
}

func (a *App) applyFilterAndStream(ctx context.Context, chatID int64, key string) (calls.FilterPreset, error) {
	preset, ok := calls.FindFilter(key)
	if !ok {
		return calls.FilterPreset{}, fmt.Errorf("unknown filter: %s", key)
	}
	lk := a.playMu(chatID)
	lk.Lock()
	defer lk.Unlock()

	a.Calls.SetFilter(chatID, preset.Key)
	if !a.DB.GetCall(chatID) {
		return preset, nil
	}
	cur := a.Queue.GetCurrent(chatID)
	if cur == nil {
		return preset, nil
	}
	fp := cur.GetFilePath()
	if fp == "" {
		return preset, nil
	}
	seekSec := 0
	if !cur.IsStream && cur.Time > 1 {
		seekSec = cur.Time
	}
	if err := a.Calls.PlayStream(ctx, chatID, fp, cur.Video, seekSec); err != nil {
		return preset, err
	}
	if !a.DB.IsPlaying(chatID) {
		_, _ = a.Calls.Pause(ctx, chatID)
	}
	return preset, nil
}

func (a *App) handleFilters(b *gotgbot.Bot, ctx *ext.Context) error {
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

	args := a.commandArgs(msg)
	if len(args) > 1 {
		if !a.canManageVC(bg, msg.Chat.Id, msg.From.Id) {
			_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		key := strings.ToLower(args[1])
		if key == "off" || key == "reset" {
			key = "normal"
		}
		preset, err := a.applyFilterAndStream(bg, msg.Chat.Id, key)
		if err != nil {
			_, _ = msg.Reply(b, "❌ Invalid filter. Use <code>/filters</code> to pick from menu.", &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		_ = a.Rich.UpdatePlayer(msg.Chat.Id, 0, nil, "", nil, 0, false, 0, true)
		mk := ui.FiltersMarkup(msg.Chat.Id, preset.Key, false)
		caption := filtersCaption(preset.Key)
		if _, sentOK := a.Rich.SendMenu(msg.Chat.Id, "", "", caption, &mk, true, false); sentOK {
			return nil
		}
		_, _ = msg.Reply(b, caption, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
		return nil
	}

	active := a.Calls.GetFilter(msg.Chat.Id)
	mk := ui.FiltersMarkup(msg.Chat.Id, active, false)
	caption := filtersCaption(active)
	if _, sentOK := a.Rich.SendMenu(msg.Chat.Id, "", "", caption, &mk, true, false); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, caption, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
	return nil
}

func (a *App) cbFilters(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	chatID := cq.Message.GetChat().Id
	msgID := cq.Message.GetMessageId()

	l, ok := a.checkAccess(bg, chatID, cq.From.Id)
	if !ok {
		return nil
	}

	args := strings.Fields(cq.Data)
	if len(args) < 3 {
		_, _ = cq.Answer(b, nil)
		return nil
	}
	action := args[1]
	targetChat, err := strconv.ParseInt(args[2], 10, 64)
	if err != nil || targetChat == 0 {
		targetChat = chatID
	}

	if !a.canManageVC(bg, targetChat, cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["user_no_perms"], ShowAlert: true})
		return nil
	}

	switch action {
	case "open":
		if !a.DB.GetCall(targetChat) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["not_playing"], ShowAlert: true})
			return nil
		}
		active := a.Calls.GetFilter(targetChat)
		caption := filtersCaption(active)
		mk := ui.FiltersMarkup(targetChat, active, true)
		if a.Rich.SwapToMenu(targetChat, "", filtersTitle, caption, &mk) {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		mkStandalone := ui.FiltersMarkup(targetChat, active, false)
		if _, sentOK := a.Rich.SendMenu(chatID, "", "", caption, &mkStandalone, true, false); sentOK {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		_, _ = b.SendMessage(chatID, caption, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mkStandalone})
		_, _ = cq.Answer(b, nil)

	case "set":
		if len(args) < 4 {
			_, _ = cq.Answer(b, nil)
			return nil
		}
		if !a.DB.GetCall(targetChat) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: l["not_playing"], ShowAlert: true})
			return nil
		}
		key := args[3]
		if key == a.Calls.GetFilter(targetChat) {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "✅ Ye filter pehle se active hai."})
			return nil
		}
		preset, err := a.applyFilterAndStream(bg, targetChat, key)
		if err != nil {
			_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "❌ Filter apply nahi ho paya.", ShowAlert: true})
			return nil
		}
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: preset.Label + " applied!"})

		fromPlayer := a.Rich.IsMenuFromPlayer(chatID, msgID)
		mk := ui.FiltersMarkup(targetChat, preset.Key, fromPlayer)
		caption := filtersCaption(preset.Key)
		if a.Rich.EditMenu(chatID, msgID, &mk, &caption) {
			if !fromPlayer {
				_ = a.Rich.UpdatePlayer(targetChat, 0, nil, "", nil, 0, false, 0, true)
			}
			return nil
		}
		a.editText(chatID, msgID, caption, &mk)
		_ = a.Rich.UpdatePlayer(targetChat, 0, nil, "", nil, 0, false, 0, true)

	case "back":
		if !a.Rich.RestorePlayer(targetChat) {
			_, _ = b.DeleteMessage(chatID, msgID, nil)
		}
		_, _ = cq.Answer(b, nil)

	case "close":
		_, _ = b.DeleteMessage(chatID, msgID, nil)
		_, _ = cq.Answer(b, nil)
	}
	return nil
}
