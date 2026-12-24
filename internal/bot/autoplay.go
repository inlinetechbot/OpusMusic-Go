package bot

import (
	"context"
	"math/rand"
	"regexp"
	"strings"
	"time"

	"github.com/PaulSonOfLars/gotgbot/v2"
	"github.com/PaulSonOfLars/gotgbot/v2/ext"
	"opusmusic-go/internal/lang"
	"opusmusic-go/internal/queue"
)

const (
	apMaxSongSec    = 600
	apMinSongSec    = 60
	apMaxFailStreak = 3
	apMaxUsedIDs    = 300
)

var (
	apNoiseRe = regexp.MustCompile(`(?i)\(.*?\)|\[.*?\]|official|video|audio|lyrics?|lyrical|full song|hd|4k|remix|song|music|feat\.?|ft\.?`)
	apSpaceRe = regexp.MustCompile(`\s+`)
	apNormRe  = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

type apMemory struct {
	Title   string
	Channel string
	ID      string
}

func apClean(title string) string {
	return strings.TrimSpace(apSpaceRe.ReplaceAllString(apNoiseRe.ReplaceAllString(title, " "), " "))
}

func apNorm(text string) string {
	return apNormRe.ReplaceAllString(strings.ToLower(text), "")
}

func (a *App) recordTrackForAutoplay(chatID int64, item *queue.Item) {
	if item == nil {
		return
	}
	a.apMu.Lock()
	defer a.apMu.Unlock()

	used, ok := a.apUsed[chatID]
	if !ok {
		used = make(map[string]bool)
		a.apUsed[chatID] = used
	}
	if len(used) > apMaxUsedIDs {
		clear(used)
	}
	if item.ID != "" {
		used[item.ID] = true
	}

	if item.Time > 0 {
		a.apFailStreak[chatID] = 0
		a.apLast[chatID] = &apMemory{
			Title:   item.Title,
			Channel: item.ChannelName,
			ID:      item.ID,
		}
	} else {
		a.apFailStreak[chatID]++
	}
}

func (a *App) buildAutoplayQueries(last *apMemory) []string {
	title := apClean(last.Title)
	ch := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(last.Channel, "VEVO", ""), "- Topic", ""))

	var queries []string
	if ch != "" {
		queries = append(queries, ch+" songs")
	}
	if title != "" {
		queries = append(queries, "songs like "+title, title+" similar songs")
	}
	year := time.Now().Format("2006")
	genres := []string{
		"latest hindi songs " + year,
		"best bollywood songs",
		"hindi hit songs playlist",
		"popular hindi songs",
	}
	queries = append(queries, genres[rand.Intn(len(genres))])
	return queries
}

func (a *App) findRelated(ctx context.Context, chatID int64) *queue.Item {
	a.apMu.Lock()
	last := a.apLast[chatID]
	usedCopy := make(map[string]bool, len(a.apUsed[chatID]))
	for k, v := range a.apUsed[chatID] {
		usedCopy[k] = v
	}
	a.apMu.Unlock()

	if last == nil {
		return nil
	}
	lastNorm := apNorm(apClean(last.Title))
	limit := min(a.Cfg.DurationLimit, apMaxSongSec)

	for _, q := range a.buildAutoplayQueries(last) {
		results, err := a.YT.SearchMany(ctx, q, 20, false, a.Bot.FirstName)
		if err != nil || len(results) == 0 {
			continue
		}
		rand.Shuffle(len(results), func(i, j int) { results[i], results[j] = results[j], results[i] })
		for _, tr := range results {
			if tr == nil || usedCopy[tr.ID] {
				continue
			}
			if tr.DurationSec < apMinSongSec || tr.DurationSec > limit {
				continue
			}
			fullNorm := apNorm(tr.Title)
			if len(lastNorm) > 4 && strings.Contains(fullNorm, lastNorm) {
				continue
			}
			return tr
		}
	}
	return nil
}

func (a *App) maybeQueueAutoplay(ctx context.Context, chatID int64) {
	if a.DB.GetLoop(chatID) > 0 || a.isPreloadActive(chatID) || !a.DB.IsAutoPlay(ctx, chatID) {
		return
	}
	a.apMu.Lock()
	streak := a.apFailStreak[chatID]
	last := a.apLast[chatID]
	a.apMu.Unlock()
	if streak >= apMaxFailStreak || last == nil {
		return
	}

	l := a.Lang.Get(a.DB.GetLang(ctx, chatID))
	searchingMsg, _ := a.Bot.SendMessage(chatID, lang.Fmt(l["autoplay_searching"], last.Title), &gotgbot.SendMessageOpts{ParseMode: "HTML"})

	tr := a.findRelated(ctx, chatID)
	if tr == nil {
		if searchingMsg != nil {
			a.editText(chatID, searchingMsg.MessageId, l["autoplay_not_found"], nil)
		}
		return
	}
	tr.User = a.Bot.FirstName
	a.Queue.Add(chatID, tr)

	a.apMu.Lock()
	if a.apUsed[chatID] == nil {
		a.apUsed[chatID] = make(map[string]bool)
	}
	a.apUsed[chatID][tr.ID] = true
	a.apMu.Unlock()

	if searchingMsg != nil {
		_, _ = a.Bot.DeleteMessage(chatID, searchingMsg.MessageId, nil)
	}
}

func (a *App) handleAutoplay(b *gotgbot.Bot, ctx *ext.Context) error {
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
		key := "autoplay_off"
		if a.DB.IsAutoPlay(bg, msg.Chat.Id) {
			key = "autoplay_on"
		}
		_, _ = msg.Reply(b, lang.Fmt(l["autoplay_status"], l[key]), &gotgbot.SendMessageOpts{ParseMode: "HTML"})
		return nil
	}

	switch strings.ToLower(args[1]) {
	case "on", "enable", "1", "true":
		a.DB.SetAutoPlay(bg, msg.Chat.Id, true)
		_, _ = msg.Reply(b, l["autoplay_enabled"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	case "off", "disable", "0", "false":
		a.DB.SetAutoPlay(bg, msg.Chat.Id, false)
		_, _ = msg.Reply(b, l["autoplay_disabled"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	default:
		_, _ = msg.Reply(b, l["autoplay_usage"], &gotgbot.SendMessageOpts{ParseMode: "HTML"})
	}
	return nil
}
