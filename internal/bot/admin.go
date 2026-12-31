package bot

import (
	"context"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/ui"
)

const (
	welcomeImg   = "https://files.catbox.moe/kdeoz4.jpg"
	joinReqImg   = "https://files.catbox.moe/payr5b.png"
)

type jreqEntry struct {
	Messages map[int64]int64 // ownerID -> msgID
	Handled  bool
}

// ── Auth & Admin Cache ───────────────────────────────────────────────────────

func (a *App) handleAuth(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.isAdmin(bg, msg.Chat.Id, msg.From.Id) && !a.DB.IsSudo(msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	user := a.extractUser(bg, msg)
	if user == nil {
		_, _ = msg.Reply(b, l["user_not_found"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	args := a.commandArgs(msg)
	if args[0] == "auth" {
		if a.isAdmin(bg, msg.Chat.Id, user.Id) {
			_, _ = msg.Reply(b, l["auth_is_admin"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		a.DB.AddAuth(bg, msg.Chat.Id, user.Id)
		_, _ = msg.Reply(b, lang.Fmt(l["auth_added"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	} else {
		a.DB.RemoveAuth(bg, msg.Chat.Id, user.Id)
		_, _ = msg.Reply(b, lang.Fmt(l["auth_removed"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) handleAuthList(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	if !a.isAdmin(bg, msg.Chat.Id, msg.From.Id) && !a.DB.IsSudo(msg.From.Id) {
		_, _ = msg.Reply(b, l["user_no_perms"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	authIDs := a.DB.ListAuth(bg, msg.Chat.Id)
	if len(authIDs) == 0 {
		_, _ = msg.Reply(b, l["auth_empty"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	var sb strings.Builder
	sb.WriteString(lang.Fmt(l["auth_list"], html.EscapeString(msg.Chat.Title)))
	for i, uid := range authIDs {
		sb.WriteString(fmt.Sprintf("\n%d. <a href=\"tg://user?id=%d\">%d</a>", i+1, uid, uid))
	}
	_, _ = msg.Reply(b, sb.String(), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	return nil
}

func (a *App) handleReload(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}

	a.reloadMu.Lock()
	until, exists := a.reloadCooldown[msg.From.Id]
	if exists && time.Now().Before(until) {
		a.reloadMu.Unlock()
		_, _ = msg.Reply(b, l["admin_cache_wait"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	a.reloadCooldown[msg.From.Id] = time.Now().Add(10 * time.Minute)
	a.reloadMu.Unlock()

	sent, err := msg.Reply(b, l["admin_cache_reloading"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}
	a.getAdmins(bg, msg.Chat.Id, true)
	a.editText(msg.Chat.Id, sent.MessageId, l["admin_cache_reloaded"], nil)
	return nil
}

// ── Language & Settings ──────────────────────────────────────────────────────

func (a *App) handleLang(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	cur := a.DB.GetLang(bg, msg.Chat.Id)
	kb := ui.LangMarkup(a.Lang, cur)
	if _, sentOK := a.Rich.SendTitledMenu(msg.Chat.Id, "", "", "🌐 Language Settings", l["lang_choose"], &kb, true, false); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, l["lang_choose"], &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: kb})
	return nil
}

func (a *App) handleSettings(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	kb := ui.SettingsMarkup(l, a.DB.GetPlayMode(msg.Chat.Id), a.DB.GetCmdDelete(msg.Chat.Id), a.DB.GetLang(bg, msg.Chat.Id))
	txt := lang.Fmt(l["start_settings"], html.EscapeString(msg.Chat.Title))
	if _, sentOK := a.Rich.SendTitledMenu(msg.Chat.Id, "", "", "⚙ Chat Settings", txt, &kb, true, false); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, txt, &gotgbot.SendMessageOpts{
		ParseMode:   "HTML",
		ReplyMarkup: kb,
	})
	return nil
}

// ── Welcome ──────────────────────────────────────────────────────────────────

func welcomeButtons(chatID int64, isOn bool, supportChat string) gotgbot.InlineKeyboardMarkup {
	lbl := "❌ ᴡᴇʟᴄᴏᴍᴇ ᴏꜰꜰ"
	st := ui.StyleDanger
	if isOn {
		lbl = "✅ ᴡᴇʟᴄᴏᴍᴇ ᴏɴ"
		st = ui.StyleSuccess
	}
	return gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: lbl, CallbackData: fmt.Sprintf("welcome_toggle %d", chatID), Style: st}},
			{{Text: "🍒 𝐏𝗈𝗐𝖾𝗋𝖾𝖽 𝐛𝗒 𝐂𝗁𝖾𝗋𝗋𝗒𝐁𝗈𝗍", Url: "https://t.me/unxsaid", Style: ui.StylePrimary}},
		},
	}
}

func (a *App) handleWelcomeCmd(b *gotgbot.Bot, ctx *ext.Context) error {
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

	sendStatus := func(text string, kb gotgbot.InlineKeyboardMarkup) {
		if _, sentOK := a.Rich.SendMenu(msg.Chat.Id, "", "", text, &kb, true, false); sentOK {
			return
		}
		_, _ = msg.Reply(b, text, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: kb})
	}

	args := a.commandArgs(msg)
	if len(args) < 2 {
		state := a.DB.IsWelcome(bg, msg.Chat.Id)
		st := "❌ ᴏꜰꜰ"
		if state {
			st = "✅ ᴏɴ"
		}
		sendStatus("<b>ᴡᴇʟᴄᴏᴍᴇ ꜱᴛᴀᴛᴜꜱ:</b> "+st, welcomeButtons(msg.Chat.Id, state, a.Cfg.SupportChat))
		return nil
	}

	switch strings.ToLower(args[1]) {
	case "on", "enable", "1":
		a.DB.SetWelcome(bg, msg.Chat.Id, true)
		sendStatus("✅ ᴡᴇʟᴄᴏᴍᴇ <b>ᴇɴᴀʙʟᴇᴅ</b>.", welcomeButtons(msg.Chat.Id, true, a.Cfg.SupportChat))
	case "off", "disable", "0":
		a.DB.SetWelcome(bg, msg.Chat.Id, false)
		sendStatus("❌ ᴡᴇʟᴄᴏᴍᴇ <b>ᴅɪꜱᴀʙʟᴇᴅ</b>.", welcomeButtons(msg.Chat.Id, false, a.Cfg.SupportChat))
	default:
		_, _ = msg.Reply(b, "<b>ᴜꜱᴀɢᴇ:</b> <code>/welcome on</code> | <code>/welcome off</code>", &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) cbWelcomeToggle(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	bg := context.Background()
	parts := strings.Fields(cq.Data)
	if len(parts) < 2 {
		return nil
	}
	chatID, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return nil
	}
	if !a.isAdmin(bg, chatID, cq.From.Id) && !a.DB.IsSudo(cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "⚠️ Sirf admins toggle kar sakte hain!", ShowAlert: true})
		return nil
	}
	newState := !a.DB.IsWelcome(bg, chatID)
	a.DB.SetWelcome(bg, chatID, newState)
	stTxt := "❌ ᴅɪꜱᴀʙʟᴇᴅ"
	if newState {
		stTxt = "✅ ᴇɴᴀʙʟᴇᴅ"
	}
	_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "ᴡᴇʟᴄᴏᴍᴇ " + stTxt, ShowAlert: true})
	mk := welcomeButtons(chatID, newState, a.Cfg.SupportChat)
	if !a.Rich.EditMenu(cq.Message.GetChat().Id, cq.Message.GetMessageId(), &mk, nil) {
		_, _, _ = b.EditMessageReplyMarkup(&gotgbot.EditMessageReplyMarkupOpts{
			ChatId:      cq.Message.GetChat().Id,
			MessageId:   cq.Message.GetMessageId(),
			ReplyMarkup: mk,
		})
	}
	return nil
}

func (a *App) sendWelcomeForUser(b *gotgbot.Bot, chat *gotgbot.Chat, user gotgbot.User) {
	if user.IsBot {
		return
	}
	uname := "ɴᴏɴᴇ"
	if user.Username != "" {
		uname = "@" + user.Username
	}
	groupName := html.EscapeString(chat.Title)
	if groupName == "" {
		groupName = "ɢʀᴏᴜᴘ"
	}
	text := fmt.Sprintf(
		"ㅤㅤㅤ◦•●◉✿ ᴡᴇʟᴄᴏᴍᴇ ʙᴀʙʏ ✿◉●•◦\n"+
			"▰▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▰\n\n"+
			"● ɢʀᴏᴜᴘ ➥ %s\n"+
			"● ɴᴀᴍᴇ ➥ %s\n"+
			"● ᴜsᴇʀ ɪᴅ ➥ <code>%d</code>\n"+
			"● ᴜsᴇʀɴᴀᴍᴇ ➥ %s\n\n"+
			"❖ ᴘᴏᴡᴇʀᴇᴅ ʙʏ ➥ <a href='https://t.me/unxsaid'>CherryBot (@unxsaid)</a>\n"+
			"▰▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▰",
		groupName, mentionHTML(&user), user.Id, uname,
	)
	mk := welcomeButtons(chat.Id, true, a.Cfg.SupportChat)
	if _, ok := a.Rich.SendMenu(chat.Id, welcomeImg, "", text, &mk, true, false); ok {
		return
	}
	_, _ = b.SendPhoto(chat.Id, gotgbot.InputFileByURL(welcomeImg), &gotgbot.SendPhotoOpts{
		Caption:     text,
		ParseMode:   "HTML",
		ReplyMarkup: mk,
	})
}

// ── Join Requests ────────────────────────────────────────────────────────────

func (a *App) handleJoinRequest(b *gotgbot.Bot, ctx *ext.Context) error {
	req := ctx.ChatJoinRequest
	if req == nil || req.From.IsBot {
		return nil
	}
	user := req.From
	chat := req.Chat
	chatTitle := chat.Title
	if chatTitle == "" {
		chatTitle = "ɢʀᴏᴜᴘ"
	}

	// Instant welcome DM to requester
	go a.sendJoinRequestWelcomeDM(b, req.UserChatId, user.Id, user.FirstName, chatTitle)

	fullName := strings.TrimSpace(user.FirstName + " " + user.LastName)
	uname := "ɴᴏɴᴇ"
	if user.Username != "" {
		uname = "@" + user.Username
	}
	text := fmt.Sprintf(
		"📥 <b>ɴᴇᴡ ᴊᴏɪɴ ʀᴇǫᴜᴇsᴛ</b>\n\n"+
			"👤 ɴᴀᴍᴇ: %s\n"+
			"🆔 ᴜsᴇʀ ɪᴅ: <code>%d</code>\n"+
			"🔗 ᴜsᴇʀɴᴀᴍᴇ: %s\n"+
			"💬 ᴄʜᴀᴛ: %s (<code>%d</code>)\n\n"+
			"ᴀᴄᴄᴇᴘᴛ ᴏʀ ʀᴇᴊᴇᴄᴛ ᴛʜɪs ʀᴇǫᴜᴇsᴛ?",
		html.EscapeString(fullName), user.Id, uname, html.EscapeString(chatTitle), chat.Id,
	)

	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{{
			{Text: "✅ 𝐀𝖼𝖼𝖾𝗉𝗍", CallbackData: fmt.Sprintf("jreq accept %d %d", chat.Id, user.Id), Style: ui.StyleSuccess},
			{Text: "❌ 𝐑𝖾𝗃𝖾𝖼𝗍", CallbackData: fmt.Sprintf("jreq reject %d %d", chat.Id, user.Id), Style: ui.StyleDanger},
		}},
	}

	key := fmt.Sprintf("%d:%d", chat.Id, user.Id)
	entry := &jreqEntry{Messages: make(map[int64]int64)}
	for _, ownerID := range a.Cfg.OwnerIDs {
		if msgID, ok := a.Rich.SendMenu(ownerID, "", "", text, &mk, a.Cfg.RichStart, false); ok {
			entry.Messages[ownerID] = msgID
			continue
		}
		if sent, err := b.SendMessage(ownerID, text, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk}); err == nil {
			entry.Messages[ownerID] = sent.MessageId
		}
	}

	a.jreqMu.Lock()
	a.jreqPending[key] = entry
	a.jreqMu.Unlock()
	return nil
}

func (a *App) sendJoinRequestWelcomeDM(b *gotgbot.Bot, userChatID, userID int64, firstName, chatTitle string) {
	targetID := userChatID
	if targetID == 0 {
		targetID = userID
	}
	if firstName == "" {
		firstName = "ᴜꜱᴇʀ"
	}
	heading := fmt.Sprintf("💐 ʜᴇʏ %s 👋", firstName)
	text := fmt.Sprintf(
		"<b>%s</b>\n\n<blockquote expandable>"+
			"<b>🏵 ᴛʜᴀɴᴋ ʏᴏᴜ ꜰᴏʀ ʀᴇǫᴜᴇꜱᴛɪɴɢ %s</b>\n⠀\n"+
			"<b>ɪ'ᴍ %s - ᴀ ʜɪɢʜ ǫᴜᴀʟɪᴛʏ ᴍᴜꜱɪᴄ ꜱᴛʀᴇᴀᴍɪɴɢ ʙᴏᴛ ꜰᴏʀ ᴛᴇʟᴇɢʀᴀᴍ ɢʀᴏᴜᴘꜱ &amp; ᴄʜᴀɴɴᴇʟꜱ 🚀</b>\n⠀\n"+
			"<b>ᴊᴜꜱᴛ ꜱᴇɴᴅ /start ᴛᴏ ꜱᴇᴇ ʙᴏᴛ ᴍᴇɴᴜ ᴀɴᴅ ᴄᴏᴍᴍᴀɴᴅꜱ 📋</b>"+
			"</blockquote>",
		html.EscapeString(heading), html.EscapeString(chatTitle), html.EscapeString(b.FirstName),
	)
	mk := gotgbot.InlineKeyboardMarkup{
		InlineKeyboard: [][]gotgbot.InlineKeyboardButton{
			{{Text: "➕ 𝐀𝖽𝖽 𝐌𝖾", Url: fmt.Sprintf("https://t.me/%s?startgroup=true", b.Username), Style: ui.StyleSuccess}},
			{
				{Text: "ꜱᴜᴘᴘᴏʀᴛ", Url: a.Cfg.SupportChat, Style: ui.StyleSuccess},
				{Text: "ᴜᴘᴅᴀᴛᴇ", Url: a.Cfg.SupportChannel, Style: ui.StyleDanger},
			},
			{{Text: "🎁 𝐓𝖺𝗉 𝐭𝗈 𝐂𝗅𝖺𝗂𝗆 𝐘𝗈𝗎𝗋 𝐒𝗎𝗋𝗉𝗋𝗂𝗌𝖾", Url: fmt.Sprintf("https://t.me/%s?start=claim", b.Username), Style: ui.StyleSuccess}},
		},
	}

	img := joinReqImg
	if img == "" {
		img = a.randomStartImg()
	}
	if _, ok := a.Rich.SendMenu(targetID, img, "", text, &mk, a.Cfg.RichStart, true); ok {
		return
	}
	if img != "" {
		if _, err := b.SendPhoto(targetID, gotgbot.InputFileByURL(img), &gotgbot.SendPhotoOpts{
			Caption:     text,
			ParseMode:   "HTML",
			ReplyMarkup: mk,
		}); err == nil {
			return
		}
	}
	_, _ = b.SendMessage(targetID, text, &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
}

func (a *App) cbJoinRequest(b *gotgbot.Bot, ctx *ext.Context) error {
	cq := ctx.CallbackQuery
	args := strings.Fields(cq.Data)
	if len(args) < 4 {
		_, _ = cq.Answer(b, nil)
		return nil
	}
	action := args[1]
	chatID, _ := strconv.ParseInt(args[2], 10, 64)
	userID, _ := strconv.ParseInt(args[3], 10, 64)

	if !a.Cfg.IsOwner(cq.From.Id) {
		_, _ = cq.Answer(b, &gotgbot.AnswerCallbackQueryOpts{Text: "ʏᴇ ʙᴜᴛᴛᴏɴ ꜱɪʀꜰ ᴏᴡɴᴇʀ ᴋᴇ ʟɪʏᴇ ʜᴀɪ.", ShowAlert: true})
		return nil
	}

	key := fmt.Sprintf("%d:%d", chatID, userID)
	a.jreqMu.Lock()
	entry := a.jreqPending[key]
	if entry == nil || entry.Handled {
		a.jreqMu.Unlock()
		txt := "⚠️ ʏᴇ ʀᴇǫᴜᴇsᴛ ᴘᴀʜᴀʟᴇ ʜɪ ᴋɪꜱɪ ᴀᴜʀ ᴏᴡɴᴇʀ ɴᴇ ʜᴀɴᴅʟᴇ ᴋᴀʀ ᴅɪ ʜᴀɪ."
		if !a.Rich.FinishMenu(cq.Message.GetChat().Id, cq.Message.GetMessageId(), txt) {
			a.editText(cq.Message.GetChat().Id, cq.Message.GetMessageId(), txt, nil)
		}
		_, _ = cq.Answer(b, nil)
		return nil
	}
	entry.Handled = true
	delete(a.jreqPending, key)
	a.jreqMu.Unlock()

	decidedBy := mentionHTML(&cq.From)
	var resultText string
	if action == "accept" {
		if _, err := b.ApproveChatJoinRequest(chatID, userID, nil); err != nil {
			failTxt := "❌ ʀᴇǫᴜᴇsᴛ ᴀᴄᴄᴇᴘᴛ ɴᴀʜɪ ʜᴏ ᴘᴀᴀʏɪ (ʙᴏᴛ ᴋᴇ ᴘᴀᴀꜱ ᴘᴇʀᴍɪꜱꜱɪᴏɴ ɴᴀʜɪ ʜᴀɪ)."
			for oid, mid := range entry.Messages {
				if !a.Rich.FinishMenu(oid, mid, failTxt) {
					a.editText(oid, mid, failTxt, nil)
				}
			}
			_, _ = cq.Answer(b, nil)
			return nil
		}
		resultText = "✅ ʀᴇǫᴜᴇsᴛ ᴀᴄᴄᴇᴘᴛ ᴋᴀʀ ᴅɪ ɢᴀʏɪ ʙʏ " + decidedBy
	} else {
		_, _ = b.DeclineChatJoinRequest(chatID, userID, nil)
		resultText = "❌ ʀᴇǫᴜᴇsᴛ ʀᴇᴊᴇᴄᴛ ᴋᴀʀ ᴅɪ ɢᴀʏɪ ʙʏ " + decidedBy
	}

	for oid, mid := range entry.Messages {
		if !a.Rich.FinishMenu(oid, mid, resultText) {
			a.editText(oid, mid, resultText, nil)
		}
	}
	_, _ = cq.Answer(b, nil)
	return nil
}
