package ui

import (
	"fmt"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/lang"
)

const (
	StylePrimary = "primary"
	StyleSuccess = "success"
	StyleDanger  = "danger"
	StyleLink    = "link"
)

func strOr(m map[string]string, key, def string) string {
	if v := m[key]; v != "" {
		return v
	}
	return def
}

func CancelDL(text string) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: text, CallbackData: "cancel_dl", Style: StyleDanger},
		}},
	}
}

func Controls(chatID int64, status, timer string, remove, autoplayOn bool) gotgbot.InlineKeyboardMarkup {
	var rows [][]gotgbot.InlineKeyboardButton
	if status != "" {
		rows = append(rows, []gotgbot.InlineKeyboardButton{{
			Text: status, CallbackData: fmt.Sprintf("controls status %d", chatID), Style: StylePrimary,
		}})
	} else if timer != "" {
		rows = append(rows, []gotgbot.InlineKeyboardButton{{
			Text: timer, CallbackData: fmt.Sprintf("controls status %d", chatID), Style: StylePrimary,
		}})
	}

	if !remove {
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: "▷", CallbackData: fmt.Sprintf("controls resume %d", chatID), Style: StyleSuccess},
			{Text: "II", CallbackData: fmt.Sprintf("controls pause %d", chatID), Style: StylePrimary},
			{Text: "⥁", CallbackData: fmt.Sprintf("controls replay %d", chatID), Style: StylePrimary},
			{Text: "‣‣I", CallbackData: fmt.Sprintf("controls skip %d", chatID), Style: StylePrimary},
			{Text: "▢", CallbackData: fmt.Sprintf("controls stop %d", chatID), Style: StyleDanger},
		})
		apText := "ᴀᴜᴛᴏᴘʟᴀʏ: ᴏꜰꜰ ❌"
		apStyle := StyleDanger
		if autoplayOn {
			apText = "ᴀᴜᴛᴏᴘʟᴀʏ: ᴏɴ ✅"
			apStyle = StyleSuccess
		}
		rows = append(rows, []gotgbot.InlineKeyboardButton{
			{Text: apText, CallbackData: fmt.Sprintf("controls autoplay %d", chatID), Style: apStyle},
			{Text: "🎛 ꜰɪʟᴛᴇʀꜱ", CallbackData: fmt.Sprintf("filters open %d", chatID), Style: StylePrimary},
			{Text: "ᴘʀᴇʟᴏᴀᴅᴇᴅ 🎧", CallbackData: fmt.Sprintf("preload open %d", chatID), Style: StylePrimary},
		})
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func FiltersMarkup(chatID int64, activeKey string, fromPlayer bool) gotgbot.InlineKeyboardMarkup {
	if activeKey == "" {
		activeKey = "normal"
	}
	var rows [][]gotgbot.InlineKeyboardButton
	var row []gotgbot.InlineKeyboardButton
	for _, f := range calls.FilterPresets {
		if f.Key == "normal" {
			continue
		}
		txt := f.Label
		style := StylePrimary
		if f.Key == activeKey {
			txt += " ✅"
			style = StyleSuccess
		}
		row = append(row, gotgbot.InlineKeyboardButton{
			Text:         txt,
			CallbackData: fmt.Sprintf("filters set %d %s", chatID, f.Key),
			Style:        style,
		})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}

	resetStyle := StyleDanger
	resetLabel := "🔄 ʀᴇꜱᴇᴛ (ɴᴏʀᴍᴀʟ)"
	if activeKey == "normal" {
		resetStyle = StyleSuccess
		resetLabel = "✅ ɴᴏʀᴍᴀʟ (ᴀᴄᴛɪᴠᴇ)"
	}

	navBtn := gotgbot.InlineKeyboardButton{
		Text:         "✖ ᴄʟᴏꜱᴇ",
		CallbackData: fmt.Sprintf("filters close %d", chatID),
		Style:        StyleDanger,
	}
	if fromPlayer {
		navBtn = gotgbot.InlineKeyboardButton{
			Text:         "🔙 ʙᴀᴄᴋ",
			CallbackData: fmt.Sprintf("filters back %d", chatID),
			Style:        StylePrimary,
		}
	}
	rows = append(rows, []gotgbot.InlineKeyboardButton{
		{Text: resetLabel, CallbackData: fmt.Sprintf("filters set %d normal", chatID), Style: resetStyle},
		navBtn,
	})
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func HelpMarkup(l map[string]string, back bool, page int) gotgbot.InlineKeyboardMarkup {
	sec := func(i int, cb string) gotgbot.InlineKeyboardButton {
		return gotgbot.InlineKeyboardButton{
			Text:         l[fmt.Sprintf("help_%d", i)],
			CallbackData: fmt.Sprintf("help %s %d", cb, page),
			Style:        StylePrimary,
		}
	}
	backText := strOr(l, "back", "𝐁𝖺𝖼𝗄")
	closeText := strOr(l, "close", "✖ 𝐂𝗅𝗈𝗌𝖾")

	if back {
		return gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
				{Text: backText, CallbackData: fmt.Sprintf("help page %d", page), Style: StylePrimary},
				{Text: closeText, CallbackData: "help close", Style: StyleDanger},
			}},
		}
	}
	if page == 2 {
		return gotgbot.InlineKeyboardMarkup{
			InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
				{sec(6, "queue"), sec(7, "stats")},
				{sec(8, "sudo")},
				{
					{Text: backText, CallbackData: "help page 1", Style: StylePrimary},
					{Text: closeText, CallbackData: "help close", Style: StyleDanger},
				},
			},
		}
	}
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{sec(0, "admins"), sec(1, "auth")},
			{sec(2, "blist"), sec(3, "lang")},
			{sec(4, "ping"), sec(5, "play")},
			{
				{Text: backText, CallbackData: "help close", Style: StylePrimary},
				{Text: strOr(l, "next", "𝐍𝖾𝗑𝗍 ➻"), CallbackData: "help page 2", Style: StyleSuccess},
			},
		},
	}
}

func LangMarkup(lm *lang.Manager, current string) gotgbot.InlineKeyboardMarkup {
	codes := lm.Available()
	var rows [][]gotgbot.InlineKeyboardButton
	var row []gotgbot.InlineKeyboardButton
	for _, code := range codes {
		name := lang.Codes[code]
		if name == "" {
			name = code
		}
		tick := ""
		style := StylePrimary
		if code == current {
			tick = " ✔️"
			style = StyleSuccess
		}
		row = append(row, gotgbot.InlineKeyboardButton{
			Text:         fmt.Sprintf("%s (%s)%s", name, code, tick),
			CallbackData: "lang_change " + code,
			Style:        style,
		})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func PingMarkup(text, supportChat string) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: text, Url: supportChat, Style: StylePrimary},
		}},
	}
}

func PlayQueued(chatID int64, itemID, text string) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: text, CallbackData: fmt.Sprintf("controls force %d %s", chatID, itemID), Style: StyleSuccess},
		}},
	}
}

func QueueMarkup(chatID int64, text string, playing bool) gotgbot.InlineKeyboardMarkup {
	action := "resume"
	style := StyleSuccess
	if playing {
		action = "pause"
		style = StylePrimary
	}
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: text, CallbackData: fmt.Sprintf("controls %s %d q", action, chatID), Style: style},
		}},
	}
}

func SettingsMarkup(l map[string]string, adminOnly, cmdDelete bool, language string) gotgbot.InlineKeyboardMarkup {
	boolTxt := func(b bool) string {
		if b {
			return "✅"
		}
		return "❌"
	}
	langName := lang.Codes[language]
	if langName == "" {
		langName = language
	}
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				{Text: l["play_mode"] + " ➜", CallbackData: "settings", Style: StylePrimary},
				{Text: boolTxt(adminOnly), CallbackData: "settings play", Style: StyleSuccess},
			},
			{
				{Text: l["cmd_delete"] + " ➜", CallbackData: "settings", Style: StylePrimary},
				{Text: boolTxt(cmdDelete), CallbackData: "settings delete", Style: StyleSuccess},
			},
			{
				{Text: l["language"] + " ➜", CallbackData: "settings", Style: StylePrimary},
				{Text: langName, CallbackData: "language", Style: StyleSuccess},
			},
		},
	}
}

func StartKey(l map[string]string, botUsername string, cfg *config.Config, private bool) gotgbot.InlineKeyboardMarkup {
	rows := [][]gotgbot.InlineKeyboardButton{
		{{
			Text:  l["add_me"],
			Url:   fmt.Sprintf("https://t.me/%s?startgroup=true", botUsername),
			Style: StyleSuccess,
		}},
		{{
			Text:         l["help"],
			CallbackData: "help",
			Style:        StylePrimary,
		}},
		{
			{Text: l["support"], Url: cfg.SupportChat, Style: StyleSuccess},
			{Text: l["channel"], Url: cfg.SupportChannel, Style: StyleDanger},
		},
	}
	if private {
		rows = append(rows, []gotgbot.InlineKeyboardButton{{
			Text:         l["source"],
			CallbackData: "source_menu",
			Style:        StylePrimary,
		}})
	} else {
		rows = append(rows, []gotgbot.InlineKeyboardButton{{
			Text:         l["language"],
			CallbackData: "language",
			Style:        StylePrimary,
		}})
	}
	return gotgbot.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func SourceMarkup(l map[string]string) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{
				{Text: "👑 𝐎𝗐𝗇𝖾𝗋", Url: "https://t.me/realitywasalie", Style: StylePrimary},
				{Text: "💻 𝐃𝖾𝗏𝖾𝗅𝗈𝗉𝖾𝗋", Url: "https://t.me/UffSexyboi", Style: StylePrimary},
			},
			{
				{Text: "🔧 𝐒𝗈𝗎𝗋𝖼𝖾 𝐂𝗈𝖽𝖾", Url: "https://t.me/UffSexyboi", Style: StylePrimary},
				{Text: "💬 𝐀𝗇𝗒 𝐐𝗎𝖾𝗌𝗍𝗂𝗈𝗇", Url: "https://t.me/MissLisaz1bot", Style: StylePrimary},
			},
			{
				{Text: strOr(l, "back", "⇲ 𝐁𝖺𝖼𝗄"), CallbackData: "source_back", Style: StyleSuccess},
				{Text: strOr(l, "close", "❌ 𝐂𝗅𝗈𝗌𝖾"), CallbackData: "help close", Style: StyleDanger},
			},
		},
	}
}

func YouTubeKey(link string) gotgbot.InlineKeyboardMarkup {
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: "❐", CopyText: &gotgbot.CopyTextButton{Text: link}, Style: StylePrimary},
			{Text: "YouTube", Url: link, Style: StyleDanger},
		}},
	}
}
