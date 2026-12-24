package ui

import (
	"fmt"
	"html"
	"log/slog"
	"math/rand"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/queue"
)

var (
	colors       = []string{StylePrimary, StyleSuccess, StyleDanger}
	bqBlockRe    = regexp.MustCompile(`(?is)<blockquote\b([^>]*)>(.*?)</blockquote>`)
	bqTagRe      = regexp.MustCompile(`(?is)</?blockquote[^>]*>`)
	inlineTagRe  = regexp.MustCompile(`(?is)<(/?)(b|a|code)(?:\s+href=([^>]+))?>`)
	otherTagRe   = regexp.MustCompile(`(?is)</?(?:i|u|pre|s|em|strong|span)[^>]*>`)
	anyHTMLTagRe = regexp.MustCompile(`<[^>]+>`)
)

type playerState struct {
	photo    string
	caption  string
	note     string
	msgID    int64
	last     time.Time
	played   int
	duration int
	hold     bool
}

type menuState struct {
	photo   string
	video   string
	title   string
	caption string
	merge   bool
	msgID   int64
}

type menuKey struct {
	chatID int64
	msgID  int64
}

type RichManager struct {
	cfg        *config.Config
	bot        *gotgbot.Bot
	isAutoplay func(chatID int64) bool

	mu    sync.RWMutex
	np    map[int64]*playerState
	menus map[menuKey]*menuState
}

func NewRich(cfg *config.Config, bot *gotgbot.Bot, isAP func(int64) bool) *RichManager {
	return &RichManager{
		cfg:        cfg,
		bot:        bot,
		isAutoplay: isAP,
		np:         make(map[int64]*playerState),
		menus:      make(map[menuKey]*menuState),
	}
}

func randStyles(n int) []string {
	out := make([]string, n)
	for attempt := 0; attempt < 10; attempt++ {
		seen := make(map[string]bool)
		for i := 0; i < n; i++ {
			c := colors[rand.Intn(len(colors))]
			out[i] = c
			seen[c] = true
		}
		if len(seen) > 1 {
			break
		}
	}
	return out
}

func fmtClock(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func ProgressBar(played, duration, width int) string {
	ratio := 0.0
	if duration > 0 {
		ratio = float64(played) / float64(duration)
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
	}
	done := int(ratio*float64(width) + 0.5)
	if done < 0 {
		done = 0
	} else if done > width {
		done = width
	}
	return fmt.Sprintf("%s  %s%s  %s", fmtClock(played), strings.Repeat("●", done), strings.Repeat("○", width-done), fmtClock(duration))
}

func richBtn(text, style, data, url string) gotgbot.RichMessageButton {
	b := gotgbot.RichMessageButton{
		Text:  gotgbot.RichTextString(text),
		Style: style,
	}
	if url != "" {
		b.Url = url
	} else {
		b.CallbackData = data
	}
	return b
}

func inputFileFromRef(ref string) (gotgbot.InputFileOrString, *os.File) {
	if ref == "" {
		return nil, nil
	}
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return gotgbot.InputFileByURL(ref), nil
	}
	f, err := os.Open(ref)
	if err != nil {
		return nil, nil
	}
	return gotgbot.InputFileByReader(f.Name(), f), f
}

func parseInlineRich(seg string) gotgbot.RichText {
	seg = otherTagRe.ReplaceAllString(seg, "")
	type openTag struct {
		tag   string
		href  string
		start int
	}
	var parts []gotgbot.RichText
	var stack []openTag
	pos := 0

	matches := inlineTagRe.FindAllStringSubmatchIndex(seg, -1)
	for _, loc := range matches {
		if loc[0] > pos {
			parts = append(parts, gotgbot.RichTextString(html.UnescapeString(seg[pos:loc[0]])))
		}
		pos = loc[1]
		closing := seg[loc[2]:loc[3]] == "/"
		tag := strings.ToLower(seg[loc[4]:loc[5]])
		href := ""
		if loc[6] >= 0 && loc[7] >= 0 {
			href = strings.Trim(seg[loc[6]:loc[7]], `"'`)
		}

		if !closing {
			stack = append(stack, openTag{tag: tag, href: href, start: len(parts)})
		} else if len(stack) > 0 && stack[len(stack)-1].tag == tag {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			innerParts := parts[top.start:]
			parts = parts[:top.start]
			var inner gotgbot.RichText
			if len(innerParts) == 0 {
				inner = gotgbot.RichTextString("")
			} else if len(innerParts) == 1 {
				inner = innerParts[0]
			} else {
				cp := make(gotgbot.RichTextArray, len(innerParts))
				copy(cp, innerParts)
				inner = cp
			}
			switch top.tag {
			case "code":
				parts = append(parts, gotgbot.RichTextCode{Text: inner})
			case "a":
				if top.href != "" {
					parts = append(parts, gotgbot.RichTextUrl{Text: inner, Url: top.href})
				} else {
					parts = append(parts, gotgbot.RichTextBold{Text: inner})
				}
			default:
				parts = append(parts, gotgbot.RichTextBold{Text: inner})
			}
		}
	}
	if pos < len(seg) {
		parts = append(parts, gotgbot.RichTextString(html.UnescapeString(seg[pos:])))
	}
	if len(parts) == 0 {
		return gotgbot.RichTextString("")
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return gotgbot.RichTextArray(parts)
}

func splitCleanLines(s string) []string {
	var out []string
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimSpace(ln)
		if t != "" && t != "." {
			out = append(out, t)
		}
	}
	return out
}

func plainBlocks(s string) []gotgbot.InputRichBlock {
	clean := bqTagRe.ReplaceAllString(s, "")
	var out []gotgbot.InputRichBlock
	for _, ln := range splitCleanLines(clean) {
		out = append(out, gotgbot.InputRichBlockParagraph{Text: parseInlineRich(ln)})
	}
	return out
}

func quoteBlocks(inner string, expandable bool, allowQuote bool) []gotgbot.InputRichBlock {
	lines := splitCleanLines(inner)
	if len(lines) == 0 {
		return nil
	}
	if !allowQuote {
		return plainBlocks(inner)
	}
	var paraBlocks []gotgbot.InputRichBlock
	for _, ln := range lines {
		paraBlocks = append(paraBlocks, gotgbot.InputRichBlockParagraph{Text: parseInlineRich(ln)})
	}
	if expandable {
		return []gotgbot.InputRichBlock{
			gotgbot.InputRichBlockExpandableBlockQuotation{Blocks: paraBlocks},
		}
	}
	return []gotgbot.InputRichBlock{
		gotgbot.InputRichBlockBlockQuotation{Blocks: paraBlocks},
	}
}

func paragraphBlocks(s string, allowQuote bool) []gotgbot.InputRichBlock {
	if !allowQuote {
		return plainBlocks(s)
	}
	var blocks []gotgbot.InputRichBlock
	pos := 0
	for _, loc := range bqBlockRe.FindAllStringSubmatchIndex(s, -1) {
		blocks = append(blocks, plainBlocks(s[pos:loc[0]])...)
		attrs := strings.ToLower(s[loc[2]:loc[3]])
		inner := s[loc[4]:loc[5]]
		blocks = append(blocks, quoteBlocks(inner, strings.Contains(attrs, "expandable"), true)...)
		pos = loc[1]
	}
	blocks = append(blocks, plainBlocks(s[pos:])...)
	return blocks
}

func playerTextBlocks(s string, allowQuote bool) []gotgbot.InputRichBlock {
	matches := bqBlockRe.FindAllStringSubmatch(s, -1)
	if len(matches) < 2 || !allowQuote {
		return paragraphBlocks(s, allowQuote)
	}
	title := strings.TrimSpace(html.UnescapeString(anyHTMLTagRe.ReplaceAllString(matches[0][2], "")))
	var blocks []gotgbot.InputRichBlock
	blocks = append(blocks, gotgbot.InputRichBlockSectionHeading{
		Text: gotgbot.RichTextString(title),
		Size: 2,
	})
	var rest []string
	for _, m := range matches[1:] {
		rest = append(rest, m[2])
	}
	blocks = append(blocks, quoteBlocks(strings.Join(rest, "\n"), true, true)...)
	blocks = append(blocks, plainBlocks(bqBlockRe.ReplaceAllString(s, ""))...)
	return blocks
}

func mergeQuotesBlocks(s string, allowQuote bool) []gotgbot.InputRichBlock {
	locs := bqBlockRe.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 || !allowQuote {
		return paragraphBlocks(s, allowQuote)
	}
	var merged []string
	for _, loc := range locs {
		merged = append(merged, s[loc[4]:loc[5]])
	}
	var out []gotgbot.InputRichBlock
	out = append(out, plainBlocks(s[:locs[0][0]])...)
	out = append(out, quoteBlocks(strings.Join(merged, "\n"), true, true)...)
	out = append(out, plainBlocks(s[locs[len(locs)-1][1]:])...)
	return out
}

func (r *RichManager) playerBlocks(chatID int64, st *playerState, status string, remove bool) ([]gotgbot.InputRichBlock, []*os.File) {
	var blocks []gotgbot.InputRichBlock
	var files []*os.File

	if st.photo != "" {
		if f, fh := inputFileFromRef(st.photo); f != nil {
			blocks = append(blocks, gotgbot.InputRichBlockPhoto{
				Photo: gotgbot.InputMediaPhoto{Media: f},
			})
			if fh != nil {
				files = append(files, fh)
			}
		}
	}

	blocks = append(blocks, playerTextBlocks(st.caption, r.cfg.RichQuote)...)
	blocks = append(blocks, gotgbot.InputRichBlockParagraph{
		Text: gotgbot.RichTextArray{
			gotgbot.RichTextString("𝘖𝘸𝘯𝘦𝘳 "),
			gotgbot.RichTextUrl{Text: gotgbot.RichTextString("🦋 ᥴ˫꧊𖾔៵𝆭៵𝆭ꭚ🍒"), Url: "https://t.me/ll_cherruu"},
		},
	})
	if st.note != "" {
		blocks = append(blocks, paragraphBlocks(st.note, r.cfg.RichQuote)...)
	}

	c := randStyles(9)
	top := status
	if top == "" && st.duration > 0 {
		top = ProgressBar(st.played, st.duration, 12)
	}
	if top != "" {
		blocks = append(blocks, gotgbot.InputRichBlockButtons{
			Buttons: []gotgbot.RichMessageButton{
				richBtn(top, c[0], fmt.Sprintf("controls status %d", chatID), ""),
			},
		})
	}
	if remove {
		return blocks, files
	}

	apText := "ᴀᴜᴛᴏᴘʟᴀʏ ❌"
	if r.isAutoplay != nil && r.isAutoplay(chatID) {
		apText = "ᴀᴜᴛᴏᴘʟᴀʏ ✅"
	}

	blocks = append(blocks,
		gotgbot.InputRichBlockButtons{
			Buttons: []gotgbot.RichMessageButton{
				richBtn("▷", c[1], fmt.Sprintf("controls resume %d", chatID), ""),
				richBtn("II", c[2], fmt.Sprintf("controls pause %d", chatID), ""),
				richBtn("⥁", c[3], fmt.Sprintf("controls replay %d", chatID), ""),
				richBtn("‣‣I", c[4], fmt.Sprintf("controls skip %d", chatID), ""),
				richBtn("▢", c[5], fmt.Sprintf("controls stop %d", chatID), ""),
			},
		},
		gotgbot.InputRichBlockButtons{
			Buttons: []gotgbot.RichMessageButton{
				richBtn(apText, c[6], fmt.Sprintf("controls autoplay %d", chatID), ""),
				richBtn("ᴘʀᴇʟᴏᴀᴅᴇᴅ 🎧", c[7], fmt.Sprintf("preload open %d", chatID), ""),
			},
		},
		gotgbot.InputRichBlockButtons{
			Buttons: []gotgbot.RichMessageButton{
				richBtn("ᴅᴇʟᴇᴛᴇ 🗑", c[8], fmt.Sprintf("controls delete %d", chatID), ""),
			},
		},
	)
	return blocks, files
}

func closeFiles(files []*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

func (r *RichManager) SendPlayer(chatID, placeholderMsgID int64, photo, captionHTML string, duration int) (int64, bool) {
	st := &playerState{
		photo:    photo,
		caption:  captionHTML,
		msgID:    placeholderMsgID,
		duration: duration,
		last:     time.Now(),
	}
	blocks, files := r.playerBlocks(chatID, st, "", false)
	defer closeFiles(files)

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	if placeholderMsgID != 0 {
		if _, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
			ChatId:      chatID,
			MessageId:   placeholderMsgID,
			RichMessage: &richMsg,
		}); err == nil {
			r.mu.Lock()
			r.np[chatID] = st
			r.mu.Unlock()
			return placeholderMsgID, true
		}
		_, _ = r.bot.DeleteMessage(chatID, placeholderMsgID, nil)
	}

	sent, err := r.bot.SendRichMessage(chatID, richMsg, nil)
	if err != nil {
		slog.Warn("SendRichMessage player failed, falling back", "chat_id", chatID, "error", err)
		return 0, false
	}
	st.msgID = sent.MessageId
	r.mu.Lock()
	r.np[chatID] = st
	r.mu.Unlock()
	return sent.MessageId, true
}

func (r *RichManager) UpdatePlayer(chatID, msgID int64, note *string, status string, played *int, duration int, remove bool, minGap time.Duration, force bool) bool {
	r.mu.Lock()
	st, ok := r.np[chatID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	if msgID != 0 && msgID != st.msgID {
		r.mu.Unlock()
		return false
	}
	if st.hold && !force {
		r.mu.Unlock()
		return true
	}
	if minGap > 0 && !remove && time.Since(st.last) < minGap {
		r.mu.Unlock()
		return true
	}
	if note != nil {
		st.note = *note
	}
	if played != nil {
		st.played = *played
	}
	if duration > 0 {
		st.duration = duration
	}
	stCopy := *st
	r.mu.Unlock()

	blocks, files := r.playerBlocks(chatID, &stCopy, status, remove)
	defer closeFiles(files)

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	_, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
		ChatId:      chatID,
		MessageId:   stCopy.msgID,
		RichMessage: &richMsg,
	})
	if err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return false
	}
	r.mu.Lock()
	if cur, exists := r.np[chatID]; exists && cur.msgID == stCopy.msgID {
		cur.last = time.Now()
	}
	r.mu.Unlock()
	return true
}

func (r *RichManager) PlayerMessageID(chatID int64) int64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if st, ok := r.np[chatID]; ok {
		return st.msgID
	}
	return 0
}

func (r *RichManager) ClearPlayer(chatID int64) {
	r.mu.Lock()
	delete(r.np, chatID)
	r.mu.Unlock()
}

// ── Rich Menus ───────────────────────────────────────────────────────────────

func (r *RichManager) markupToBlocks(markup *gotgbot.InlineKeyboardMarkup) []gotgbot.InputRichBlock {
	if markup == nil {
		return nil
	}
	var blocks []gotgbot.InputRichBlock
	for _, row := range markup.InlineKeyboard {
		var btns []gotgbot.RichMessageButton
		for _, b := range row {
			style := b.Style
			if style == "" {
				style = colors[rand.Intn(len(colors))]
			}
			switch {
			case b.Url != "":
				btns = append(btns, richBtn(b.Text, style, "", b.Url))
			case b.CallbackData != "":
				if b.CallbackData == "help" && r.bot.Username != "" {
					btns = append(btns, richBtn(b.Text, style, "", fmt.Sprintf("https://t.me/%s?start=help", r.bot.Username)))
				} else {
					btns = append(btns, richBtn(b.Text, style, b.CallbackData, ""))
				}
			}
		}
		if len(btns) > 0 {
			blocks = append(blocks, gotgbot.InputRichBlockButtons{Buttons: btns})
		}
	}
	return blocks
}

func (r *RichManager) menuBlocks(st *menuState, markup *gotgbot.InlineKeyboardMarkup) ([]gotgbot.InputRichBlock, []*os.File) {
	var blocks []gotgbot.InputRichBlock
	var files []*os.File

	if st.video != "" {
		if f, fh := inputFileFromRef(st.video); f != nil {
			blocks = append(blocks, gotgbot.InputRichBlockVideo{Video: gotgbot.InputMediaVideo{Media: f}})
			if fh != nil {
				files = append(files, fh)
			}
		}
	} else if st.photo != "" {
		if f, fh := inputFileFromRef(st.photo); f != nil {
			blocks = append(blocks, gotgbot.InputRichBlockPhoto{Photo: gotgbot.InputMediaPhoto{Media: f}})
			if fh != nil {
				files = append(files, fh)
			}
		}
	}

	if st.title != "" {
		blocks = append(blocks, gotgbot.InputRichBlockSectionHeading{
			Text: gotgbot.RichTextString(st.title),
			Size: 2,
		})
	}
	if st.merge {
		blocks = append(blocks, mergeQuotesBlocks(st.caption, r.cfg.RichQuote)...)
	} else {
		blocks = append(blocks, paragraphBlocks(st.caption, r.cfg.RichQuote)...)
	}
	blocks = append(blocks, r.markupToBlocks(markup)...)
	return blocks, files
}

func (r *RichManager) SendMenu(chatID int64, photo, video, captionHTML string, markup *gotgbot.InlineKeyboardMarkup, enabled, merge bool) (int64, bool) {
	if !enabled {
		return 0, false
	}
	st := &menuState{
		photo:   photo,
		video:   video,
		caption: captionHTML,
		merge:   merge,
	}

	tryOrder := []bool{false}
	if video != "" {
		tryOrder = []bool{true, false}
	}
	var sent *gotgbot.Message
	for _, useVid := range tryOrder {
		if !useVid {
			st.video = ""
		}
		blocks, files := r.menuBlocks(st, markup)
		richMsg := gotgbot.InputRichMessage{Blocks: blocks}
		m, err := r.bot.SendRichMessage(chatID, richMsg, nil)
		closeFiles(files)
		if err == nil {
			sent = m
			break
		}
		slog.Warn("Rich SendMenu attempt failed", "chat_id", chatID, "video", useVid, "error", err)
	}
	if sent == nil {
		return 0, false
	}
	st.msgID = sent.MessageId
	r.mu.Lock()
	if len(r.menus) > 500 {
		for k := range r.menus {
			delete(r.menus, k)
			break
		}
	}
	r.menus[menuKey{chatID: chatID, msgID: sent.MessageId}] = st
	r.mu.Unlock()
	return sent.MessageId, true
}

func (r *RichManager) EditMenu(chatID, msgID int64, markup *gotgbot.InlineKeyboardMarkup, newCaption *string) bool {
	r.mu.Lock()
	st, ok := r.menus[menuKey{chatID: chatID, msgID: msgID}]
	if !ok {
		r.mu.Unlock()
		return false
	}
	if newCaption != nil {
		st.caption = *newCaption
	}
	stCopy := *st
	r.mu.Unlock()

	blocks, files := r.menuBlocks(&stCopy, markup)
	defer closeFiles(files)
	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	_, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		RichMessage: &richMsg,
	})
	return err == nil || strings.Contains(err.Error(), "message is not modified")
}

func (r *RichManager) FinishMenu(chatID, msgID int64, captionHTML string) bool {
	r.mu.Lock()
	st, ok := r.menus[menuKey{chatID: chatID, msgID: msgID}]
	if !ok {
		r.mu.Unlock()
		return false
	}
	st.caption = captionHTML
	st.photo = ""
	st.video = ""
	stCopy := *st
	r.mu.Unlock()

	blocks, files := r.menuBlocks(&stCopy, nil)
	defer closeFiles(files)
	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	_, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		RichMessage: &richMsg,
	})
	return err == nil || strings.Contains(err.Error(), "message is not modified")
}

func (r *RichManager) SwapToMenu(chatID int64, photo, title, captionHTML string, markup *gotgbot.InlineKeyboardMarkup) bool {
	r.mu.Lock()
	st, ok := r.np[chatID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	msgID := st.msgID
	ms := &menuState{
		photo:   photo,
		title:   title,
		caption: captionHTML,
		msgID:   msgID,
	}
	r.mu.Unlock()

	blocks, files := r.menuBlocks(ms, markup)
	defer closeFiles(files)
	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	if _, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		RichMessage: &richMsg,
	}); err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return false
	}

	r.mu.Lock()
	if cur, exists := r.np[chatID]; exists {
		cur.hold = true
	}
	r.menus[menuKey{chatID: chatID, msgID: msgID}] = ms
	r.mu.Unlock()
	return true
}

func (r *RichManager) RestorePlayer(chatID int64) bool {
	r.mu.Lock()
	st, ok := r.np[chatID]
	if !ok {
		r.mu.Unlock()
		return false
	}
	st.hold = false
	msgID := st.msgID
	delete(r.menus, menuKey{chatID: chatID, msgID: msgID})
	r.mu.Unlock()

	return r.UpdatePlayer(chatID, msgID, nil, "", nil, 0, false, 0, true)
}

func (r *RichManager) SendQueued(chatID, placeholderMsgID int64, pos int, item *queue.Item, userHTML string, l map[string]string, items []*queue.Item) bool {
	if !r.cfg.RichQueue {
		return false
	}
	var titleNode gotgbot.RichText = gotgbot.RichTextString(item.Title)
	if item.URL != "" {
		titleNode = gotgbot.RichTextUrl{Text: gotgbot.RichTextString(item.Title), Url: item.URL}
	}

	blocks := []gotgbot.InputRichBlock{
		gotgbot.InputRichBlockSectionHeading{Text: gotgbot.RichTextString("Added to Queue"), Size: 2},
		gotgbot.InputRichBlockParagraph{Text: gotgbot.RichTextArray{gotgbot.RichTextString("• Track: "), titleNode}},
		gotgbot.InputRichBlockParagraph{Text: gotgbot.RichTextArray{
			gotgbot.RichTextString("• Position: "),
			gotgbot.RichTextBold{Text: gotgbot.RichTextString(fmt.Sprintf("%d", pos))},
			gotgbot.RichTextString("  |  Duration: "),
			gotgbot.RichTextBold{Text: gotgbot.RichTextString(item.Duration)},
		}},
		gotgbot.InputRichBlockParagraph{Text: gotgbot.RichTextArray{
			gotgbot.RichTextString("• Requested by: "),
			parseInlineRich(userHTML),
		}},
	}

	if len(items) > 1 {
		waiting := items[1:]
		shown := waiting
		if len(shown) > 15 {
			shown = shown[:15]
		}
		var lines []string
		lines = append(lines, "<b>Up next</b>")
		for i, it := range shown {
			t := it.Title
			if len([]rune(t)) > 42 {
				t = string([]rune(t)[:41]) + "…"
			}
			lines = append(lines, fmt.Sprintf("%d. %s · %s", i+1, html.EscapeString(t), html.EscapeString(it.Duration)))
		}
		if len(waiting) > len(shown) {
			lines = append(lines, fmt.Sprintf("+%d more", len(waiting)-len(shown)))
		}
		suffix := "s"
		if len(waiting) == 1 {
			suffix = ""
		}
		blocks = append(blocks, gotgbot.InputRichBlockParagraph{Text: gotgbot.RichTextArray{
			gotgbot.RichTextString("• In queue: "),
			gotgbot.RichTextBold{Text: gotgbot.RichTextString(fmt.Sprintf("%d track%s", len(waiting), suffix))},
		}})
		blocks = append(blocks, quoteBlocks(strings.Join(lines, "\n"), true, r.cfg.RichQuote)...)
	}

	playNow := strOr(l, "play_now", "Play Now")
	closeTxt := strOr(l, "close", "Close")
	blocks = append(blocks, gotgbot.InputRichBlockButtons{
		Buttons: []gotgbot.RichMessageButton{
			richBtn(playNow, StyleSuccess, fmt.Sprintf("controls force %d %s", chatID, item.ID), ""),
			richBtn(closeTxt, StyleDanger, fmt.Sprintf("controls close %d", chatID), ""),
		},
	})

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	if placeholderMsgID != 0 {
		if _, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
			ChatId:      chatID,
			MessageId:   placeholderMsgID,
			RichMessage: &richMsg,
		}); err == nil {
			return true
		}
		_, _ = r.bot.DeleteMessage(chatID, placeholderMsgID, nil)
	}
	_, err := r.bot.SendRichMessage(chatID, richMsg, nil)
	return err == nil
}
