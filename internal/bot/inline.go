package bot

import (
	"context"
	"fmt"
	"html"
	"strings"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/ui"
)

func (a *App) handleInlineQuery(b *gotgbot.Bot, ctx *ext.Context) error {
	iq := ctx.InlineQuery
	if iq == nil || a.DB.IsBlacklistedUser(iq.From.Id) {
		return nil
	}
	query := strings.TrimSpace(iq.Query)
	if query == "" {
		return nil
	}

	items, err := a.YT.SearchMany(context.Background(), query, 15, false, iq.From.FirstName)
	if err != nil || len(items) == 0 {
		return nil
	}

	results := make([]gotgbot.InlineQueryResult, 0, len(items))
	for _, it := range items {
		views := it.ViewCount
		if views == "" {
			views = "N/A"
		}
		ch := it.ChannelName
		if ch == "" {
			ch = "Unknown Channel"
		}
		caption := fmt.Sprintf(
			"<b>Title:</b> <a href='%s'>%s</a>\n\n"+
				"<b>Duration:</b> %s\n"+
				"<b>Views:</b> <code>%s</code>\n"+
				"<b>Channel:</b> %s\n\n"+
				"<u><i>Fetched by %s</i></u>",
			it.URL, html.EscapeString(it.Title), it.Duration, html.EscapeString(views), html.EscapeString(ch), html.EscapeString(b.FirstName),
		)
		mk := ui.YouTubeKey(it.URL)
		results = append(results, gotgbot.InlineQueryResultPhoto{
			Id:           it.ID,
			PhotoUrl:     it.Thumbnail,
			ThumbnailUrl: it.Thumbnail,
			Title:        it.Title,
			Description:  fmt.Sprintf("%s | %s | %s", views, it.Duration, ch),
			Caption:      caption,
			ParseMode:    "HTML",
			ReplyMarkup:  &mk,
		})
	}

	cacheSec := int64(5)
	_, _ = b.AnswerInlineQuery(iq.Id, results, &gotgbot.AnswerInlineQueryOpts{
		CacheTime: &cacheSec,
	})
	return nil
}
