package bot

import (
	"context"
	"fmt"
	"html"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/shirou/gopsutil/v3/process"

	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/ui"
)

var (
	startReactions = []string{"🎵", "✨", "💎", "🎶", "👑", "🌟", "🎼", "💫", "🎧"}
	loadingFrames  = []string{
		"░░░░░░░░░░  <b>Connecting...</b>",
		"███░░░░░░░  <b>Loading modules...</b>",
		"██████░░░░  <b>Syncing audio engine...</b>",
		"█████████░  <b>Almost ready...</b>",
		"██████████  <b>✦ Welcome to %s ✦</b>",
	}
	bcastMu sync.Mutex
)

func (a *App) randomStartImg() string {
	if len(a.Cfg.StartImg) > 0 {
		return a.Cfg.StartImg[rand.Intn(len(a.Cfg.StartImg))]
	}
	return a.Cfg.DefaultThumb
}

func (a *App) randomStartVideo() string {
	if len(a.Cfg.StartVideo) > 0 {
		return a.Cfg.StartVideo[rand.Intn(len(a.Cfg.StartVideo))]
	}
	return ""
}

func (a *App) handleStart(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	if a.DB.IsBlacklistedUser(msg.From.Id) {
		_, _ = msg.Reply(b, lang.Fmt(l["bl_user_notify"], a.Cfg.SupportChat), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	args := a.commandArgs(msg)
	if len(args) > 1 && args[1] == "help" {
		return a.handleHelp(b, ctx)
	}

	private := msg.Chat.Type == "private"
	_, _ = b.SendChatAction(msg.Chat.Id, "typing", nil)
	_, _ = b.SetMessageReaction(msg.Chat.Id, msg.MessageId, &gotgbot.SetMessageReactionOpts{
		Reaction: []gotgbot.ReactionType{gotgbot.ReactionTypeEmoji{Emoji: startReactions[rand.Intn(len(startReactions))]}},
		IsBig:    true,
	})

	if private {
		botName := html.EscapeString(b.FirstName)
		if lMsg, err := msg.Reply(b, loadingFrames[0], &gotgbot.SendMessageOpts{ParseMode: "HTML"}); err == nil {
			for _, f := range loadingFrames[1:] {
				time.Sleep(350 * time.Millisecond)
				a.editText(msg.Chat.Id, lMsg.MessageId, strings.ReplaceAll(f, "%s", botName), nil)
			}
			time.Sleep(400 * time.Millisecond)
			_, _ = b.DeleteMessage(msg.Chat.Id, lMsg.MessageId, nil)
		}

		if a.Cfg.StickerID != "" {
			go func() {
				if stMsg, err := b.SendSticker(msg.Chat.Id, gotgbot.InputFileByID(a.Cfg.StickerID), nil); err == nil {
					time.Sleep(2 * time.Second)
					_, _ = b.DeleteMessage(msg.Chat.Id, stMsg.MessageId, nil)
				}
			}()
		}
	}

	botLink := html.EscapeString(b.FirstName)
	if b.Username != "" {
		botLink = fmt.Sprintf(`<a href="https://t.me/%s">%s</a>`, b.Username, html.EscapeString(b.FirstName))
	}

	var text string
	if private {
		text = lang.Fmt(l["start_pm"], mentionHTML(msg.From), botLink)
	} else {
		text = lang.Fmt(l["start_gp"], botLink)
	}

	key := ui.StartKey(l, b.Username, a.Cfg, private)
	img := a.randomStartImg()
	vid := a.randomStartVideo()

	sent := false
	if a.Cfg.RichStart {
		if private {
			userName := msg.From.FirstName
			if userName == "" {
				userName = "there"
			}
			heading := fmt.Sprintf("Hey %s! 👋 Welcome to %s", userName, b.FirstName)
			pullQuote := "Fast, crystal-clear music & video streaming right inside your Telegram Voice Chats."
			details := "<b>✦ Supported Sources:</b> YouTube, Playlists &amp; Direct Media\n" +
				"<b>✦ Live Controls:</b> Play, Pause, Resume, Skip, Seek &amp; Replay\n" +
				"<b>✦ Audio Filters:</b> Bass Boost, 8D Audio, Nightcore, Slowed &amp; more\n" +
				"<b>✦ Smart Playback:</b> AutoPlay, Preloaded Playlists, Loop &amp; Queue\n" +
				"<b>✦ High Performance:</b> Instant caching with low-latency audio"
			hint := "🎵 Add me to your group, start a Voice Chat, and type <code>/play song name</code>. Tap <b>Help</b> below to explore all commands."
			sent = a.Rich.SendStartCard(msg.Chat.Id, img, vid, heading, pullQuote, details, hint, &key)
		} else {
			heading := fmt.Sprintf("%s is Active!", b.FirstName)
			pullQuote := "Ready to stream high-quality music in this group's Voice Chat."
			details := "<b>1. Make me an Admin with invite permissions</b>\n" +
				"<b>2. Start a Voice Chat in this group</b>\n" +
				"<b>3. Send</b> <code>/play [song name]</code> <b>to start streaming</b>"
			sent = a.Rich.SendStartCard(msg.Chat.Id, img, vid, heading, pullQuote, details, "🎧 Enjoy uninterrupted music!", &key)
		}
	}
	if !sent && vid != "" {
		if _, err := b.SendVideo(msg.Chat.Id, gotgbot.InputFileByURL(vid), &gotgbot.SendVideoOpts{
			Caption:     text,
			ParseMode:   "HTML",
			ReplyMarkup: key,
		}); err == nil {
			sent = true
		}
	}
	if !sent && img != "" {
		if _, err := b.SendPhoto(msg.Chat.Id, gotgbot.InputFileByURL(img), &gotgbot.SendPhotoOpts{
			Caption:     text,
			ParseMode:   "HTML",
			ReplyMarkup: key,
		}); err == nil {
			sent = true
		}
	}
	if !sent {
		_, _ = msg.Reply(b, text, &gotgbot.SendMessageOpts{
			ParseMode:          "HTML",
			ReplyMarkup:        key,
			LinkPreviewOptions: &gotgbot.LinkPreviewOptions{IsDisabled: true},
		})
	}

	if private {
		if !a.DB.IsUser(msg.From.Id) {
			uname := ""
			if msg.From.Username != "" {
				uname = "@" + msg.From.Username
			}
			_, _ = b.SendMessage(a.Cfg.LoggerID, lang.Fmt(l["log_user"], msg.From.Id, uname, mentionHTML(msg.From)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			a.DB.AddUser(bg, msg.From.Id)
		}
	} else if !a.DB.IsChat(msg.Chat.Id) {
		_, _ = b.SendMessage(a.Cfg.LoggerID, lang.Fmt(l["log_chat"], msg.Chat.Id, html.EscapeString(msg.Chat.Title), msg.From.Id, mentionHTML(msg.From)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		a.DB.AddChat(bg, msg.Chat.Id)
	}
	return nil
}

func (a *App) handleHelp(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type != "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	mk := ui.HelpMarkup(l, false, 1)
	if _, sentOK := a.Rich.SendMenu(msg.Chat.Id, "", "", l["help_menu"], &mk, a.Cfg.RichHelp, false); sentOK {
		return nil
	}
	_, _ = msg.Reply(b, l["help_menu"], &gotgbot.SendMessageOpts{ParseMode: "HTML", ReplyMarkup: mk})
	return nil
}

func formatUptime(d time.Duration) string {
	s := int(d.Seconds())
	days := s / 86400
	hrs := (s / 3600) % 24
	mins := (s / 60) % 60
	secs := s % 60
	if days > 0 {
		return fmt.Sprintf("%ddays, %02dh:%02dm:%02ds", days, hrs, mins, secs)
	}
	return fmt.Sprintf("%02dh:%02dm:%02ds", hrs, mins, secs)
}

func (a *App) handlePing(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}
	start := time.Now()
	sent, err := msg.Reply(b, l["pinging"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}
	latencyMs := float64(time.Since(start).Microseconds()) / 1000.0
	cpuPct, _ := cpu.Percent(0, false)
	cpuVal := 0.0
	if len(cpuPct) > 0 {
		cpuVal = cpuPct[0]
	}
	vm, _ := mem.VirtualMemory()
	du, _ := disk.Usage("/")
	memPct, diskPct := 0.0, 0.0
	if vm != nil {
		memPct = vm.UsedPercent
	}
	if du != nil {
		diskPct = du.UsedPercent
	}

	caption := lang.Fmt(
		l["ping_pong"],
		fmt.Sprintf("%.2f", latencyMs),
		formatUptime(time.Since(a.BootTime)),
		fmt.Sprintf("%.1f", cpuVal),
		fmt.Sprintf("%.1f", memPct),
		fmt.Sprintf("%.1f", diskPct),
		fmt.Sprintf("%.2f", a.Calls.Ping()),
	)
	mk := ui.PingMarkup(l["support"], a.Cfg.SupportChat)
	rows := []ui.TableRow{
		{Key: "API Latency", Value: fmt.Sprintf("%.2f ms", latencyMs)},
		{Key: "Uptime", Value: formatUptime(time.Since(a.BootTime))},
		{Key: "CPU", Value: fmt.Sprintf("%.1f%%", cpuVal)},
		{Key: "RAM", Value: fmt.Sprintf("%.1f%%", memPct)},
		{Key: "Disk", Value: fmt.Sprintf("%.1f%%", diskPct)},
		{Key: "NTgCalls Ping", Value: fmt.Sprintf("%.2f ms", a.Calls.Ping())},
	}
	if a.Rich.SendTableCard(msg.Chat.Id, sent.MessageId, a.Cfg.PingImg, "🏓 Pong — System Status", "Metric", "Value", rows, "High-speed VC streaming active", &mk) {
		return nil
	}
	a.replaceWithPhoto(msg.Chat.Id, sent.MessageId, a.Cfg.PingImg, caption, mk)
	return nil
}

func (a *App) handleStats(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || msg.Chat.Type == "private" {
		return nil
	}
	l, ok := a.checkAccess(bg, msg.Chat.Id, msg.From.Id)
	if !ok {
		return nil
	}

	sent, err := b.SendPhoto(msg.Chat.Id, gotgbot.InputFileByURL(a.Cfg.PingImg), &gotgbot.SendPhotoOpts{
		Caption:   l["stats_fetching"],
		ParseMode: "HTML",
	})
	if err != nil {
		return nil
	}

	blChats, blUsers := a.DB.BlacklistedCounts()
	statsRows := []ui.TableRow{
		{Key: "Assistants", Value: fmt.Sprintf("%d", a.Calls.AssistantsCount())},
		{Key: "Auto Leave", Value: fmt.Sprintf("%v", a.Cfg.AutoLeave)},
		{Key: "Blocked Chats / Users", Value: fmt.Sprintf("%d / %d", blChats, blUsers)},
		{Key: "Sudo Users", Value: fmt.Sprintf("%d", len(a.DB.Sudoers()))},
		{Key: "Served Chats / Users", Value: fmt.Sprintf("%d / %d", len(a.DB.Chats()), len(a.DB.Users()))},
	}
	txt := lang.Fmt(
		l["stats_user"],
		html.EscapeString(b.FirstName),
		a.Calls.AssistantsCount(),
		a.Cfg.AutoLeave,
		blChats,
		blUsers,
		len(a.DB.Sudoers()),
		len(a.DB.Chats()),
		len(a.DB.Users()),
	)

	if a.DB.IsSudo(msg.From.Id) {
		p, _ := process.NewProcess(int32(os.Getpid()))
		var rssMB float64
		var pCPU float64
		if p != nil {
			if mi, err := p.MemoryInfo(); err == nil && mi != nil {
				rssMB = float64(mi.RSS) / (1024 * 1024)
			}
			pCPU, _ = p.CPUPercent()
		}
		vm, _ := mem.VirtualMemory()
		du, _ := disk.Usage("/")
		var totalRAMGB int
		var diskUsedGB, diskTotalGB float64
		if vm != nil {
			totalRAMGB = int(vm.Total / (1024 * 1024 * 1024))
		}
		if du != nil {
			diskUsedGB = float64(du.Used) / (1024 * 1024 * 1024)
			diskTotalGB = float64(du.Total) / (1024 * 1024 * 1024)
		}
		statsRows = append(statsRows,
			ui.TableRow{Key: "Platform", Value: fmt.Sprintf("%s (%d cores)", runtime.GOOS, runtime.NumCPU())},
			ui.TableRow{Key: "RAM Usage", Value: fmt.Sprintf("%.2f MB / %d GB", rssMB, totalRAMGB)},
			ui.TableRow{Key: "CPU Usage", Value: fmt.Sprintf("%.1f%%", pCPU)},
			ui.TableRow{Key: "Storage", Value: fmt.Sprintf("%.2f / %.2f GB", diskUsedGB, diskTotalGB)},
			ui.TableRow{Key: "Engine", Value: fmt.Sprintf("Go %s · ntgcalls v3.0.7", strings.TrimPrefix(runtime.Version(), "go"))},
		)
		txt += lang.Fmt(
			l["stats_sudo"],
			10,
			runtime.GOOS,
			fmt.Sprintf("%.2f", rssMB),
			totalRAMGB,
			fmt.Sprintf("%.1f", pCPU),
			runtime.NumCPU(),
			fmt.Sprintf("%.2f", diskUsedGB),
			fmt.Sprintf("%.2f", diskTotalGB),
			strings.TrimPrefix(runtime.Version(), "go"),
			"gotgbot/v2",
			"ntgcalls/v3.0.7",
		)
	}

	mk := ui.PingMarkup(l["support"], a.Cfg.SupportChat)
	if a.Rich.SendTableCard(msg.Chat.Id, sent.MessageId, a.Cfg.PingImg, fmt.Sprintf("📊 %s Stats", b.FirstName), "Stat", "Value", statsRows, "Powered by CherryBot", &mk) {
		return nil
	}

	_, _, _ = b.EditMessageCaption(&gotgbot.EditMessageCaptionOpts{
		ChatId:    msg.Chat.Id,
		MessageId: sent.MessageId,
		Caption:   txt,
		ParseMode: "HTML",
	})
	return nil
}

func (a *App) handleActiveVC(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	active := a.DB.ActiveCallIDs()
	if len(active) == 0 {
		_, _ = msg.Reply(b, l["vc_empty"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	args := a.commandArgs(msg)
	if args[0] == "ac" {
		_, _ = msg.Reply(b, lang.Fmt(l["vc_count"], len(active)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	sent, _ := msg.Reply(b, l["vc_fetching"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	var sb strings.Builder
	for i, cid := range active {
		title := "Unknown"
		if cur := a.Queue.GetCurrent(cid); cur != nil {
			title = cur.Title
		}
		sb.WriteString(fmt.Sprintf("\n%d. <code>%d</code>\n    ➜ %s", i+1, cid, html.EscapeString(title)))
	}
	if sent != nil {
		a.editText(msg.Chat.Id, sent.MessageId, l["vc_list"]+sb.String(), nil)
	}
	return nil
}

func (a *App) handleSudoEdit(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.Cfg.IsOwner(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	user := a.extractUser(bg, msg)
	if user == nil {
		_, _ = msg.Reply(b, l["user_not_found"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	args := a.commandArgs(msg)
	if args[0] == "addsudo" {
		if a.DB.IsSudo(user.Id) {
			_, _ = msg.Reply(b, lang.Fmt(l["sudo_already"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		a.DB.AddSudo(bg, user.Id)
		_, _ = msg.Reply(b, lang.Fmt(l["sudo_added"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	} else {
		if !a.DB.IsSudo(user.Id) {
			_, _ = msg.Reply(b, lang.Fmt(l["sudo_not"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		a.DB.RemoveSudo(bg, user.Id)
		_, _ = msg.Reply(b, lang.Fmt(l["sudo_removed"], mentionHTML(user)), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) handleSudoList(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	sent, err := msg.Reply(b, l["sudo_fetching"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	if err != nil {
		return nil
	}

	var owners []string
	for _, oid := range a.Cfg.OwnerIDs {
		if ch, err := b.GetChat(oid, nil); err == nil {
			owners = append(owners, mentionHTML(&gotgbot.User{Id: oid, FirstName: ch.FirstName}))
		} else {
			owners = append(owners, fmt.Sprintf(`<a href="tg://user?id=%d">%d</a>`, oid, oid))
		}
	}
	txt := lang.Fmt(l["sudo_owner"], strings.Join(owners, ", "))
	sudoers := a.DB.SudoersDB(bg)
	if len(sudoers) > 0 {
		txt += l["sudo_users"]
		for _, uid := range sudoers {
			if ch, err := b.GetChat(uid, nil); err == nil {
				txt += "\n- " + mentionHTML(&gotgbot.User{Id: uid, FirstName: ch.FirstName})
			}
		}
	}
	a.editText(msg.Chat.Id, sent.MessageId, txt, nil)
	return nil
}

func (a *App) handleBlacklist(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	args := a.commandArgs(msg)
	if len(args) < 2 {
		_, _ = msg.Reply(b, lang.Fmt(l["bl_usage"], args[0]), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	targetID, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil {
		_, _ = msg.Reply(b, l["bl_invalid"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if args[0] == "blacklist" {
		if a.DB.IsBlacklistedChat(targetID) || a.DB.IsBlacklistedUser(targetID) {
			_, _ = msg.Reply(b, l["bl_already"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		a.DB.AddBlacklist(bg, targetID)
		_, _ = msg.Reply(b, l["bl_added"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	} else {
		if !a.DB.IsBlacklistedChat(targetID) && !a.DB.IsBlacklistedUser(targetID) {
			_, _ = msg.Reply(b, l["bl_not"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
			return nil
		}
		a.DB.RemoveBlacklist(bg, targetID)
		_, _ = msg.Reply(b, l["bl_removed"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) handleBroadcast(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	if msg.ReplyToMessage == nil {
		_, _ = msg.Reply(b, l["gcast_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if !bcastMu.TryLock() {
		_, _ = msg.Reply(b, l["gcast_active"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	defer bcastMu.Unlock()

	args := a.commandArgs(msg)
	hasFlag := func(f string) bool {
		for _, ar := range args {
			if ar == f {
				return true
			}
		}
		return false
	}
	copyMode := hasFlag("-copy")
	noChat := hasFlag("-nochat")
	incUser := hasFlag("-user")

	sent, _ := msg.Reply(b, l["gcast_start"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	var chatTargets []int64
	var userTargets []int64
	if !noChat {
		chatTargets = a.DB.Chats()
	}
	if incUser {
		userTargets = a.DB.Users()
	}

	gCount, uCount := 0, 0
	sendTo := func(cid int64) error {
		if copyMode {
			_, err := b.CopyMessage(cid, msg.Chat.Id, msg.ReplyToMessage.MessageId, nil)
			return err
		}
		_, err := b.ForwardMessage(cid, msg.Chat.Id, msg.ReplyToMessage.MessageId, nil)
		return err
	}
	for _, cid := range chatTargets {
		if err := sendTo(cid); err == nil {
			gCount++
		}
		time.Sleep(150 * time.Millisecond)
	}
	for _, uid := range userTargets {
		if err := sendTo(uid); err == nil {
			uCount++
		}
		time.Sleep(150 * time.Millisecond)
	}

	if sent != nil {
		a.editText(msg.Chat.Id, sent.MessageId, lang.Fmt(l["gcast_end"], gCount, uCount), nil)
	}
	return nil
}

func (a *App) handleGetLink(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	sent, err := msg.Reply(b, "⏳ ꜰᴇᴛᴄʜɪɴɢ ɢʀᴏᴜᴘ ʟɪɴᴋꜱ...", nil)
	if err != nil {
		return nil
	}
	chats := a.DB.Chats()
	if len(chats) == 0 {
		a.editText(msg.Chat.Id, sent.MessageId, "ʙᴏᴛ ᴋɪꜱɪ ɢʀᴏᴜᴘ ᴍᴇɪɴ ɴᴀʜɪɴ ʜᴀɪ.", nil)
		return nil
	}
	var results []string
	failed := 0
	for _, cid := range chats {
		ch, err := b.GetChat(cid, nil)
		if err != nil {
			failed++
			continue
		}
		link := ch.InviteLink
		if link == "" {
			if l, err := b.ExportChatInviteLink(cid, nil); err == nil {
				link = l
			} else {
				link = "ɴᴏ ᴘᴇʀᴍɪꜱꜱɪᴏɴ"
			}
		}
		results = append(results, fmt.Sprintf("<b>%d.</b>\n📛 <b>ɴᴀᴍᴇ ➥</b> %s\n🆔 <b>ɪᴅ ➥</b> <code>%d</code>\n🔗 <b>ʟɪɴᴋ ➥</b> %s\n", len(results)+1, html.EscapeString(ch.Title), cid, link))
	}
	if len(results) == 0 {
		a.editText(msg.Chat.Id, sent.MessageId, "❌ ᴋᴏɪ ʟɪɴᴋ ꜰᴇᴛᴄʜ ɴᴀʜɪɴ ʜᴏ ᴘᴀʏᴀ.", nil)
		return nil
	}
	full := fmt.Sprintf("<b>🔗 ʙᴏᴛ ɢʀᴏᴜᴘ ʟɪɴᴋꜱ — %d ɢʀᴏᴜᴘꜱ</b>\n▰▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▱▰\n\n%s", len(results), strings.Join(results, "\n"))
	if failed > 0 {
		full += fmt.Sprintf("\n\n⚠️ <b>%d ɢʀᴏᴜᴘꜱ ꜰᴇᴛᴄʜ ɴᴀʜɪɴ ʜᴜᴇ</b>", failed)
	}
	if len(full) > 4096 {
		full = full[:4090] + "..."
	}
	a.editText(msg.Chat.Id, sent.MessageId, full, nil)
	return nil
}

func (a *App) handleLogs(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	f, err := os.Open("log.txt")
	if err != nil {
		_, _ = msg.Reply(b, l["log_not_found"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	defer f.Close()
	_, _ = b.SendDocument(msg.Chat.Id, gotgbot.InputFileByReader("log.txt", f), &gotgbot.SendDocumentOpts{
		Caption:   lang.Fmt(l["log_sent"], b.FirstName),
		ParseMode: "HTML",
	})
	return nil
}

func (a *App) handleLogger(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	args := a.commandArgs(msg)
	if len(args) < 2 || (args[1] != "on" && args[1] != "off") {
		_, _ = msg.Reply(b, lang.Fmt(l["logger_usage"], args[0]), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}
	if args[1] == "on" {
		a.DB.SetLogger(bg, true)
		_, _ = msg.Reply(b, l["logger_on"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	} else {
		a.DB.SetLogger(bg, false)
		_, _ = msg.Reply(b, l["logger_off"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}

func (a *App) handleRestart(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	bg := context.Background()
	if msg.From == nil || !a.DB.IsSudo(msg.From.Id) {
		return nil
	}
	l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
	_, _ = msg.Reply(b, l["restarted"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	_ = os.RemoveAll("cache")
	_ = os.RemoveAll("downloads")
	os.Exit(0)
	return nil
}

func (a *App) handleServiceEvents(b *gotgbot.Bot, ctx *ext.Context) error {
	msg := ctx.EffectiveMessage
	if msg == nil {
		return nil
	}
	bg := context.Background()

	if msg.VideoChatStarted != nil {
		if !a.DB.GetCall(msg.Chat.Id) {
			a.Calls.InvalidateGroupCall(msg.Chat.Id)
		}
		return nil
	}
	if msg.VideoChatEnded != nil {
		a.StopChat(bg, msg.Chat.Id)
		return nil
	}

	if len(msg.NewChatMembers) > 0 && msg.Chat.Type != "private" {
		for _, member := range msg.NewChatMembers {
			if member.Id == b.Id {
				if msg.Chat.Type != "supergroup" {
					_, _ = b.LeaveChat(msg.Chat.Id, nil)
					return nil
				}
				if !a.DB.IsChat(msg.Chat.Id) {
					l := a.Lang.Get(a.DB.GetLang(bg, msg.Chat.Id))
					var uid int64
					uMention := "Anonymous"
					if msg.From != nil {
						uid = msg.From.Id
						uMention = mentionHTML(msg.From)
					}
					_, _ = b.SendMessage(a.Cfg.LoggerID, lang.Fmt(l["log_chat"], msg.Chat.Id, html.EscapeString(msg.Chat.Title), uid, uMention), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
					a.DB.AddChat(bg, msg.Chat.Id)
				}
				continue
			}
			if a.DB.IsWelcome(bg, msg.Chat.Id) {
				go a.sendWelcomeForUser(b, &msg.Chat, member)
			}
		}
	}
	return nil
}
