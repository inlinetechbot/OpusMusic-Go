package ui

import (
	"encoding/json"
	"fmt"
	"html"
	"log/slog"
	"math/rand"
	"mime/multipart"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"opusmusic-go/internal/calls"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/queue"
)

const (
	CherryBotName = "CherryBot"
	CherryBotUser = "@unxsaid"
	CherryBotURL  = "https://t.me/unxsaid"
)

var (
	colors       = []string{StylePrimary, StyleSuccess, StyleDanger}
	bqBlockRe    = regexp.MustCompile(`(?is)<blockquote\b([^>]*)>(.*?)</blockquote>`)
	bqTagRe      = regexp.MustCompile(`(?is)</?blockquote[^>]*>`)
	inlineTagRe  = regexp.MustCompile(`(?is)<(/?)(b|strong|i|em|u|s|del|strike|code|pre|tg-spoiler|a)(?:\s+[^>]*?href\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))[^>]*|\s[^>]*)?>`)
	otherTagRe   = regexp.MustCompile(`(?is)</?(?:span|p|div|br)[^>]*>`)
	anyHTMLTagRe = regexp.MustCompile(`<[^>]+>`)
)

// attachableRichMessage wraps gotgbot.InputRichMessage so local files inside
// InputRichBlock* / Media are properly attached as multipart form parts.
type attachableRichMessage struct {
	msg gotgbot.InputRichMessage
}

func (a attachableRichMessage) MarshalJSON() ([]byte, error) {
	return json.Marshal(a.msg)
}

func (a attachableRichMessage) Attach(name string, w *multipart.Writer) error {
	idx := 0
	nextKey := func() string {
		k := fmt.Sprintf("%s_media_%d", name, idx)
		idx++
		return k
	}
	var attachBlocks func([]gotgbot.InputRichBlock) error
	attachBlocks = func(blocks []gotgbot.InputRichBlock) error {
		for _, blk := range blocks {
			switch b := blk.(type) {
			case gotgbot.InputRichBlockPhoto:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockVideo:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockAnimation:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockAudio:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockDocument:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockVoiceNote:
				if err := b.Attach(nextKey(), w); err != nil {
					return err
				}
			case gotgbot.InputRichBlockCollage:
				if err := attachBlocks(b.Blocks); err != nil {
					return err
				}
			case gotgbot.InputRichBlockSlideshow:
				if err := attachBlocks(b.Blocks); err != nil {
					return err
				}
			case gotgbot.InputRichBlockBlockQuotation:
				if err := attachBlocks(b.Blocks); err != nil {
					return err
				}
			case gotgbot.InputRichBlockDetails:
				if err := attachBlocks(b.Blocks); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := attachBlocks(a.msg.Blocks); err != nil {
		return err
	}
	for _, m := range a.msg.Media {
		if att, ok := m.Media.(gotgbot.Attach); ok {
			if err := att.Attach(nextKey(), w); err != nil {
				return err
			}
		}
	}
	return nil
}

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
	photo      string
	video      string
	title      string
	caption    string
	merge      bool
	fromPlayer bool
	msgID      int64
}

type menuKey struct {
	chatID int64
	msgID  int64
}

type RichManager struct {
	cfg        *config.Config
	bot        *gotgbot.Bot
	isAutoplay func(chatID int64) bool
	getFilter  func(chatID int64) string

	mu          sync.RWMutex
	np          map[int64]*playerState
	menus       map[menuKey]*menuState
	fileIDCache map[string]string
}

func NewRich(cfg *config.Config, bot *gotgbot.Bot, isAP func(int64) bool, getFilter func(int64) string) *RichManager {
	return &RichManager{
		cfg:         cfg,
		bot:         bot,
		isAutoplay:  isAP,
		getFilter:   getFilter,
		np:          make(map[int64]*playerState),
		menus:       make(map[menuKey]*menuState),
		fileIDCache: make(map[string]string),
	}
}

func cherryFooterBlock() gotgbot.InputRichBlockFooter {
	return gotgbot.InputRichBlockFooter{
		Text: gotgbot.RichTextArray{
			gotgbot.RichTextString("Powered by "),
			gotgbot.RichTextUrl{
				Text: gotgbot.RichTextString(CherryBotName + " (" + CherryBotUser + ")"),
				Url:  CherryBotURL,
			},
		},
	}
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

func (r *RichManager) inputFileFromRef(ref string) (gotgbot.InputFileOrString, *os.File) {
	if ref == "" {
		return nil, nil
	}
	r.mu.RLock()
	fid := r.fileIDCache[ref]
	r.mu.RUnlock()
	if fid != "" {
		return gotgbot.InputFileByID(fid), nil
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

func (r *RichManager) cachePhotoFileID(ref string, msg *gotgbot.Message) {
	if ref == "" || msg == nil || msg.RichMessage == nil {
		return
	}
	for _, blk := range msg.RichMessage.Blocks {
		if pb, ok := blk.(gotgbot.RichBlockPhoto); ok && len(pb.Photo) > 0 {
			fid := pb.Photo[len(pb.Photo)-1].FileId
			if fid != "" {
				r.mu.Lock()
				if len(r.fileIDCache) > 500 {
					clear(r.fileIDCache)
				}
				r.fileIDCache[ref] = fid
				r.mu.Unlock()
			}
			return
		}
	}
}

func (r *RichManager) sendRich(chatID int64, richMsg gotgbot.InputRichMessage) (*gotgbot.Message, error) {
	return r.bot.SendRichMessage(chatID, richMsg, &gotgbot.SendRichMessageOpts{
		RequestOpts: &gotgbot.RequestOpts{
			OverrideParams: map[string]any{
				"rich_message": attachableRichMessage{msg: richMsg},
			},
		},
	})
}

func (r *RichManager) editRich(chatID, msgID int64, richMsg gotgbot.InputRichMessage) (*gotgbot.Message, error) {
	msg, _, err := r.bot.EditMessageText(&gotgbot.EditMessageTextOpts{
		ChatId:      chatID,
		MessageId:   msgID,
		RichMessage: &richMsg,
		RequestOpts: &gotgbot.RequestOpts{
			OverrideParams: map[string]any{
				"rich_message": attachableRichMessage{msg: richMsg},
			},
		},
	})
	return msg, err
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
		for _, pair := range [][2]int{{6, 7}, {8, 9}, {10, 11}} {
			if loc[pair[0]] >= 0 && loc[pair[1]] >= 0 {
				href = seg[loc[pair[0]]:loc[pair[1]]]
				break
			}
		}

		if !closing {
			stack = append(stack, openTag{tag: tag, href: href, start: len(parts)})
		} else {
			matchIdx := -1
			for idx := len(stack) - 1; idx >= 0; idx-- {
				if stack[idx].tag == tag {
					matchIdx = idx
					break
				}
			}
			if matchIdx >= 0 {
				top := stack[matchIdx]
				stack = stack[:matchIdx]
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
				case "code", "pre":
					parts = append(parts, gotgbot.RichTextCode{Text: inner})
				case "i", "em":
					parts = append(parts, gotgbot.RichTextItalic{Text: inner})
				case "u":
					parts = append(parts, gotgbot.RichTextUnderline{Text: inner})
				case "s", "del", "strike":
					parts = append(parts, gotgbot.RichTextStrikethrough{Text: inner})
				case "tg-spoiler":
					parts = append(parts, gotgbot.RichTextSpoiler{Text: inner})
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
	if expandable {
		var rtParts gotgbot.RichTextArray
		for i, ln := range lines {
			if i > 0 {
				rtParts = append(rtParts, gotgbot.RichTextString("\n"))
			}
			rtParts = append(rtParts, parseInlineRich(ln))
		}
		return []gotgbot.InputRichBlock{
			gotgbot.InputRichBlockExpandableBlockQuotation{
				Text:   rtParts,
				Credit: gotgbot.RichTextString(CherryBotName),
			},
		}
	}
	var paraBlocks []gotgbot.InputRichBlock
	for _, ln := range lines {
		paraBlocks = append(paraBlocks, gotgbot.InputRichBlockParagraph{Text: parseInlineRich(ln)})
	}
	return []gotgbot.InputRichBlock{
		gotgbot.InputRichBlockBlockQuotation{
			Blocks: paraBlocks,
		},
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
	if title != "" {
		blocks = append(blocks, gotgbot.InputRichBlockSectionHeading{
			Text: gotgbot.RichTextString(title),
			Size: 2,
		})
	}
	var rest []string
	for _, m := range matches[1:] {
		rest = append(rest, m[2])
	}
	// Standard BlockQuotation keeps track title, duration, and requester immediately visible.
	blocks = append(blocks, quoteBlocks(strings.Join(rest, "\n"), false, true)...)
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

func (r *RichManager) playerBlocks(chatID int64, st *playerState, status string, remove bool, includePhoto bool) ([]gotgbot.InputRichBlock, []*os.File) {
	var blocks []gotgbot.InputRichBlock
	var files []*os.File

	if includePhoto && st.photo != "" {
		if f, fh := r.inputFileFromRef(st.photo); f != nil {
			blocks = append(blocks, gotgbot.InputRichBlockPhoto{
				Photo: gotgbot.InputMediaPhoto{Media: f},
			})
			if fh != nil {
				files = append(files, fh)
			}
		}
	}

	blocks = append(blocks, playerTextBlocks(st.caption, r.cfg.RichQuote)...)

	filterKey := "normal"
	if r.getFilter != nil {
		if fk := r.getFilter(chatID); fk != "" {
			filterKey = fk
		}
	}
	if filterKey != "normal" {
		if preset, ok := calls.FindFilter(filterKey); ok {
			blocks = append(blocks, gotgbot.InputRichBlockPullQuotation{
				Text:   gotgbot.RichTextString("🎛 Active Audio Filter: " + preset.Label),
				Credit: gotgbot.RichTextString(CherryBotName),
			})
		}
	}

	if st.note != "" {
		blocks = append(blocks, gotgbot.InputRichBlockPullQuotation{
			Text: parseInlineRich(st.note),
		})
	}

	top := status
	if top == "" && st.duration > 0 {
		top = ProgressBar(st.played, st.duration, 12)
	}
	if top != "" {
		blocks = append(blocks, gotgbot.InputRichBlockButtons{
			Buttons: []gotgbot.RichMessageButton{
				richBtn(top, StylePrimary, fmt.Sprintf("controls status %d", chatID), ""),
			},
		})
	}
	if !remove {
		apText := "ᴀᴜᴛᴏᴘʟᴀʏ ❌"
		apStyle := StyleDanger
		if r.isAutoplay != nil && r.isAutoplay(chatID) {
			apText = "ᴀᴜᴛᴏᴘʟᴀʏ ✅"
			apStyle = StyleSuccess
		}

		filterStyle := StylePrimary
		filterLabel := "🎛 ꜰɪʟᴛᴇʀꜱ"
		if filterKey != "normal" {
			filterStyle = StyleSuccess
			if preset, ok := calls.FindFilter(filterKey); ok {
				filterLabel = "🎛 " + preset.ShortName
			}
		}

		blocks = append(blocks,
			gotgbot.InputRichBlockButtons{
				Buttons: []gotgbot.RichMessageButton{
					richBtn("▷", StyleSuccess, fmt.Sprintf("controls resume %d", chatID), ""),
					richBtn("II", StylePrimary, fmt.Sprintf("controls pause %d", chatID), ""),
					richBtn("⥁", StylePrimary, fmt.Sprintf("controls replay %d", chatID), ""),
					richBtn("‣‣I", StylePrimary, fmt.Sprintf("controls skip %d", chatID), ""),
					richBtn("▢", StyleDanger, fmt.Sprintf("controls stop %d", chatID), ""),
				},
			},
			gotgbot.InputRichBlockButtons{
				Buttons: []gotgbot.RichMessageButton{
					richBtn(apText, apStyle, fmt.Sprintf("controls autoplay %d", chatID), ""),
					richBtn(filterLabel, filterStyle, fmt.Sprintf("filters open %d", chatID), ""),
					richBtn("ᴘʀᴇʟᴏᴀᴅᴇᴅ 🎧", StylePrimary, fmt.Sprintf("preload open %d", chatID), ""),
				},
			},
			gotgbot.InputRichBlockButtons{
				Buttons: []gotgbot.RichMessageButton{
					richBtn("ᴅᴇʟᴇᴛᴇ 🗑", StyleDanger, fmt.Sprintf("controls delete %d", chatID), ""),
				},
			},
		)
	}

	blocks = append(blocks, cherryFooterBlock())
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
	blocks, files := r.playerBlocks(chatID, st, "", false, true)
	richMsg := gotgbot.InputRichMessage{Blocks: blocks}

	if placeholderMsgID != 0 {
		edited, err := r.editRich(chatID, placeholderMsgID, richMsg)
		closeFiles(files)
		if err == nil {
			r.cachePhotoFileID(photo, edited)
			r.mu.Lock()
			delete(r.menus, menuKey{chatID: chatID, msgID: placeholderMsgID})
			r.np[chatID] = st
			r.mu.Unlock()
			return placeholderMsgID, true
		}
		_, _ = r.bot.DeleteMessage(chatID, placeholderMsgID, nil)
		r.mu.Lock()
		delete(r.menus, menuKey{chatID: chatID, msgID: placeholderMsgID})
		r.mu.Unlock()

		blocks, files = r.playerBlocks(chatID, st, "", false, true)
		richMsg = gotgbot.InputRichMessage{Blocks: blocks}
	}

	sent, err := r.sendRich(chatID, richMsg)
	closeFiles(files)
	if err != nil && photo != "" {
		slog.Warn("SendRichMessage player with photo failed, retrying without photo", "chat_id", chatID, "error", err)
		st.photo = ""
		blocks, _ = r.playerBlocks(chatID, st, "", false, false)
		sent, err = r.sendRich(chatID, gotgbot.InputRichMessage{Blocks: blocks})
	}
	if err != nil {
		slog.Warn("SendRichMessage player failed, falling back", "chat_id", chatID, "error", err)
		return 0, false
	}
	r.cachePhotoFileID(photo, sent)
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
	if minGap > 0 && !remove && !force && time.Since(st.last) < minGap {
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

	blocks, files := r.playerBlocks(chatID, &stCopy, status, remove, true)
	defer closeFiles(files)

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	edited, err := r.editRich(chatID, stCopy.msgID, richMsg)
	if err != nil && !strings.Contains(err.Error(), "message is not modified") {
		return false
	}
	r.cachePhotoFileID(stCopy.photo, edited)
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

// ── Rich Menus & Tables (Free Bot API 10.1+ Blocks) ──────────────────────────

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
				if style == StyleLink {
					style = StylePrimary
				}
				btns = append(btns, richBtn(b.Text, style, "", b.Url))
			case b.CallbackData != "":
				if b.CallbackData == "help" && r.bot.Username != "" {
					if style == StyleLink {
						style = StylePrimary
					}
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
		if f, fh := r.inputFileFromRef(st.video); f != nil {
			blocks = append(blocks, gotgbot.InputRichBlockVideo{Video: gotgbot.InputMediaVideo{Media: f}})
			if fh != nil {
				files = append(files, fh)
			}
		}
	} else if st.photo != "" {
		if f, fh := r.inputFileFromRef(st.photo); f != nil {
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
	blocks = append(blocks, cherryFooterBlock())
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

	type mediaMode int
	const (
		modeVideo mediaMode = iota
		modePhoto
		modeTextOnly
	)
	modes := []mediaMode{modePhoto, modeTextOnly}
	if video != "" {
		modes = []mediaMode{modeVideo, modePhoto, modeTextOnly}
	} else if photo == "" {
		modes = []mediaMode{modeTextOnly}
	}

	var sent *gotgbot.Message
	for _, mode := range modes {
		cur := *st
		switch mode {
		case modePhoto:
			cur.video = ""
		case modeTextOnly:
			cur.video = ""
			cur.photo = ""
		}
		blocks, files := r.menuBlocks(&cur, markup)
		richMsg := gotgbot.InputRichMessage{Blocks: blocks}
		m, err := r.sendRich(chatID, richMsg)
		closeFiles(files)
		if err == nil {
			sent = m
			*st = cur
			r.cachePhotoFileID(cur.photo, m)
			break
		}
		slog.Warn("Rich SendMenu attempt failed", "chat_id", chatID, "mode", mode, "error", err)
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
	edited, err := r.editRich(chatID, msgID, richMsg)
	if err == nil {
		r.cachePhotoFileID(stCopy.photo, edited)
		return true
	}
	return strings.Contains(err.Error(), "message is not modified")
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
	_, err := r.editRich(chatID, msgID, richMsg)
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
		photo:      photo,
		title:      title,
		caption:    captionHTML,
		fromPlayer: true,
		msgID:      msgID,
	}
	r.mu.Unlock()

	blocks, files := r.menuBlocks(ms, markup)
	defer closeFiles(files)
	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	edited, err := r.editRich(chatID, msgID, richMsg)
	if err != nil && !strings.Contains(err.Error(), "message is not modified") {
		slog.Warn("Rich SwapToMenu failed", "chat_id", chatID, "error", err)
		return false
	}
	r.cachePhotoFileID(photo, edited)

	r.mu.Lock()
	if cur, exists := r.np[chatID]; exists {
		cur.hold = true
	}
	r.menus[menuKey{chatID: chatID, msgID: msgID}] = ms
	r.mu.Unlock()
	return true
}

func (r *RichManager) IsMenuFromPlayer(chatID, msgID int64) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if ms, ok := r.menus[menuKey{chatID: chatID, msgID: msgID}]; ok {
		return ms.fromPlayer
	}
	return false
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

type TableRow struct {
	Key   string
	Value string
}

// SendStartCard renders the /start welcome message with clean free Bot API 10.1+ blocks
// (Media + SectionHeading + PullQuotation + BlockQuotation + Buttons + Footer).
func (r *RichManager) SendStartCard(chatID int64, photo, video, heading, pullQuote, detailsHTML, hintHTML string, markup *gotgbot.InlineKeyboardMarkup) bool {
	if !r.cfg.RichStart {
		return false
	}

	type mediaMode int
	const (
		modeVideo mediaMode = iota
		modePhoto
		modeTextOnly
	)
	modes := []mediaMode{modePhoto, modeTextOnly}
	if video != "" {
		modes = []mediaMode{modeVideo, modePhoto, modeTextOnly}
	} else if photo == "" {
		modes = []mediaMode{modeTextOnly}
	}

	var sent *gotgbot.Message
	for _, mode := range modes {
		var blocks []gotgbot.InputRichBlock
		var files []*os.File
		switch mode {
		case modeVideo:
			if f, fh := r.inputFileFromRef(video); f != nil {
				blocks = append(blocks, gotgbot.InputRichBlockVideo{Video: gotgbot.InputMediaVideo{Media: f}})
				if fh != nil {
					files = append(files, fh)
				}
			}
		case modePhoto:
			if f, fh := r.inputFileFromRef(photo); f != nil {
				blocks = append(blocks, gotgbot.InputRichBlockPhoto{Photo: gotgbot.InputMediaPhoto{Media: f}})
				if fh != nil {
					files = append(files, fh)
				}
			}
		}
		if heading != "" {
			blocks = append(blocks, gotgbot.InputRichBlockSectionHeading{
				Text: gotgbot.RichTextString(heading),
				Size: 2,
			})
		}
		if pullQuote != "" {
			blocks = append(blocks, gotgbot.InputRichBlockPullQuotation{
				Text:   gotgbot.RichTextString(pullQuote),
				Credit: gotgbot.RichTextString(CherryBotName),
			})
		}
		if detailsHTML != "" {
			blocks = append(blocks, quoteBlocks(detailsHTML, false, r.cfg.RichQuote)...)
		}
		if hintHTML != "" {
			blocks = append(blocks, plainBlocks(hintHTML)...)
		}
		blocks = append(blocks, r.markupToBlocks(markup)...)
		blocks = append(blocks, cherryFooterBlock())

		m, err := r.sendRich(chatID, gotgbot.InputRichMessage{Blocks: blocks})
		closeFiles(files)
		if err == nil {
			sent = m
			if mode == modePhoto {
				r.cachePhotoFileID(photo, m)
			}
			break
		}
		slog.Warn("Rich SendStartCard attempt failed", "chat_id", chatID, "mode", mode, "error", err)
	}
	return sent != nil
}

// SendTableCard sends a structured Rich Table message using free Bot API 10.1+ blocks
// (Photo + Heading + Table + PullQuote + Buttons + Footer).
func (r *RichManager) SendTableCard(chatID, placeholderMsgID int64, photo, heading, col1, col2 string, rows []TableRow, quote string, markup *gotgbot.InlineKeyboardMarkup) bool {
	var blocks []gotgbot.InputRichBlock
	var files []*os.File
	defer closeFiles(files)

	hasPhoto := false
	if photo != "" {
		if f, fh := r.inputFileFromRef(photo); f != nil {
			hasPhoto = true
			blocks = append(blocks, gotgbot.InputRichBlockPhoto{
				Photo: gotgbot.InputMediaPhoto{Media: f},
			})
			if fh != nil {
				files = append(files, fh)
			}
		}
	}
	if heading != "" {
		blocks = append(blocks, gotgbot.InputRichBlockSectionHeading{
			Text: gotgbot.RichTextString(heading),
			Size: 2,
		})
	}
	if len(rows) > 0 {
		cells := [][]gotgbot.RichBlockTableCell{{
			{Text: gotgbot.RichTextBold{Text: gotgbot.RichTextString(col1)}, IsHeader: true, Align: "left", Valign: "middle"},
			{Text: gotgbot.RichTextBold{Text: gotgbot.RichTextString(col2)}, IsHeader: true, Align: "right", Valign: "middle"},
		}}
		for _, row := range rows {
			cells = append(cells, []gotgbot.RichBlockTableCell{
				{Text: gotgbot.RichTextString(row.Key), Align: "left", Valign: "middle"},
				{Text: gotgbot.RichTextCode{Text: gotgbot.RichTextString(row.Value)}, Align: "right", Valign: "middle"},
			})
		}
		blocks = append(blocks, gotgbot.InputRichBlockTable{
			Cells:      cells,
			IsBordered: true,
			IsStriped:  true,
			IsCompact:  true,
		})
	}
	if quote != "" {
		blocks = append(blocks, gotgbot.InputRichBlockPullQuotation{
			Text:   gotgbot.RichTextString(quote),
			Credit: gotgbot.RichTextString(CherryBotName),
		})
	}
	blocks = append(blocks, r.markupToBlocks(markup)...)
	blocks = append(blocks, cherryFooterBlock())

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	if placeholderMsgID != 0 {
		if edited, err := r.editRich(chatID, placeholderMsgID, richMsg); err == nil {
			r.cachePhotoFileID(photo, edited)
			return true
		}
		_, _ = r.bot.DeleteMessage(chatID, placeholderMsgID, nil)
	}
	sent, err := r.sendRich(chatID, richMsg)
	if err != nil && hasPhoto {
		sent, err = r.sendRich(chatID, gotgbot.InputRichMessage{Blocks: blocks[1:]})
	}
	if err != nil {
		slog.Warn("Rich SendTableCard failed", "chat_id", chatID, "error", err)
		return false
	}
	r.cachePhotoFileID(photo, sent)
	return true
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
		gotgbot.InputRichBlockBlockQuotation{
			Blocks: []gotgbot.InputRichBlock{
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
			},
		},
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
	blocks = append(blocks, cherryFooterBlock())

	richMsg := gotgbot.InputRichMessage{Blocks: blocks}
	if placeholderMsgID != 0 {
		if _, err := r.editRich(chatID, placeholderMsgID, richMsg); err == nil {
			return true
		}
		_, _ = r.bot.DeleteMessage(chatID, placeholderMsgID, nil)
	}
	_, err := r.sendRich(chatID, richMsg)
	return err == nil
}
