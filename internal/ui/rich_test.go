package ui

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"strings"
	"testing"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"opusmusic-go/internal/config"
)

func TestExpandableBlockquoteMarshalsBlocksForBotAPI105(t *testing.T) {
	blocks := quoteBlocks("<b>Line 1</b>\nLine 2", true, true)
	if len(blocks) != 1 {
		t.Fatalf("expected 1 expandable block, got %d", len(blocks))
	}
	payload, err := json.Marshal(attachableRichMessage{Blocks: blocks})
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}

	var parsed struct {
		Blocks []struct {
			Type   string            `json:"type"`
			Blocks []json.RawMessage `json:"blocks"`
			Text   json.RawMessage   `json:"text"`
		} `json:"blocks"`
	}
	if err := json.Unmarshal(payload, &parsed); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len(parsed.Blocks) != 1 {
		t.Fatalf("expected 1 block in JSON, got %d", len(parsed.Blocks))
	}
	b := parsed.Blocks[0]
	if b.Type != "expandable_blockquote" {
		t.Fatalf("expected type=expandable_blockquote, got %q", b.Type)
	}
	if len(b.Blocks) != 2 {
		t.Fatalf("expected 2 child paragraph blocks, got %d", len(b.Blocks))
	}
	if len(b.Text) != 0 {
		t.Fatalf("unexpected legacy 'text' field in expandable_blockquote: %s", string(b.Text))
	}
}

func TestPlayerBlocksHaveNoFiltersAndHaveCherryFooter(t *testing.T) {
	cfg := &config.Config{RichQuote: true}
	r := NewRich(cfg, &gotgbot.Bot{}, func(int64) bool { return true })
	st := &playerState{
		caption:  "<blockquote><b>Now Playing</b></blockquote>\n<blockquote><b>Title:</b> <a href=https://youtu.be/abc>Test Song</a>\n<b>Duration:</b> 03:20\n<b>By:</b> Tester</blockquote>",
		duration: 200,
		played:   40,
	}
	blocks, _ := r.playerBlocks(-100123, st, "", false, false)
	payload, err := json.Marshal(attachableRichMessage{Blocks: blocks})
	if err != nil {
		t.Fatalf("marshal playerBlocks failed: %v", err)
	}
	s := string(payload)
	if strings.Contains(strings.ToLower(s), "filter") {
		t.Fatalf("playerBlocks unexpectedly contains filter reference: %s", s)
	}
	if !strings.Contains(s, "CherryBot (@unxsaid)") {
		t.Fatalf("playerBlocks missing CherryBot footer: %s", s)
	}
	if !strings.Contains(s, "ᴀᴜᴛᴏᴘʟᴀʏ ✅") || !strings.Contains(s, "ᴘʀᴇʟᴏᴀᴅᴇᴅ 🎧") {
		t.Fatalf("playerBlocks missing expected utility buttons: %s", s)
	}
}

func TestControlsAndMarkupIncludeStylesAndCopyText(t *testing.T) {
	ctrl := Controls(-100123, "", "", false, false)
	for _, row := range ctrl.InlineKeyboard {
		for _, btn := range row {
			if strings.Contains(strings.ToLower(btn.Text), "filter") || strings.HasPrefix(btn.CallbackData, "filters ") {
				t.Fatalf("Controls still contains filter button: %+v", btn)
			}
			if btn.Style == "" {
				t.Fatalf("Controls button missing Bot API style: %+v", btn)
			}
		}
	}

	r := NewRich(&config.Config{RichQuote: true}, &gotgbot.Bot{User: gotgbot.User{Username: "CherryMusicBot"}}, nil)
	yt := YouTubeKey("https://youtu.be/xyz")
	blocks := r.markupToBlocks(&yt)
	payload, err := json.Marshal(attachableRichMessage{Blocks: blocks})
	if err != nil {
		t.Fatalf("marshal markupToBlocks failed: %v", err)
	}
	s := string(payload)
	if !strings.Contains(s, `"copy_text"`) || !strings.Contains(s, "https://youtu.be/xyz") {
		t.Fatalf("markupToBlocks dropped CopyText button: %s", s)
	}
}

func TestAttachableRichMessageAttachNested(t *testing.T) {
	blocks := quoteBlocks("Hello world", true, true)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := (attachableRichMessage{Blocks: blocks}).Attach("rich_message", w); err != nil {
		t.Fatalf("Attach failed on expandable_blockquote: %v", err)
	}
	_ = w.Close()
}
