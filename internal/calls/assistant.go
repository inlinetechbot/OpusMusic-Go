package calls

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	tg "github.com/xAmarnath/gogram/telegram"
	"opusmusic-go/internal/config"
	"opusmusic-go/ntgcalls"
)

type Assistant struct {
	Num             int
	App             *tg.Client
	Self            *tg.UserObj
	Binding         *ntgcalls.Client
	mu              sync.RWMutex
	inputGroupCalls map[int64]tg.InputGroupCall
	waitConnect     map[int64]chan error
}

func startAssistant(num int, cfg *config.Config, sessionStr string) (*Assistant, error) {
	clientCfg := tg.ClientConfig{
		AppID:         cfg.APIID,
		AppHash:       cfg.APIHash,
		MemorySession: true,
		SessionName:   fmt.Sprintf("OpusUB%d", num),
		LogLevel:      tg.WarnLevel,
		FloodHandler: func(err error) bool {
			return tg.GetFloodWait(err) > 0
		},
	}

	if sess, err := DecodePyrogramSession(sessionStr); err == nil {
		clientCfg.StringSession = sess.Encode()
	} else {
		// Also support native gogram session strings directly
		clientCfg.StringSession = sessionStr
	}

	client, err := tg.NewClient(clientCfg)
	if err != nil {
		return nil, fmt.Errorf("assistant %d NewClient: %w", num, err)
	}
	if err := client.Start(); err != nil {
		_ = client.Stop()
		return nil, fmt.Errorf("assistant %d Start: %w", num, err)
	}

	me := client.Me()
	if me == nil || me.Bot {
		_ = client.Stop()
		return nil, fmt.Errorf("assistant %d is invalid or a bot", num)
	}

	if _, err := client.SendMessage(cfg.LoggerID, "Assistant Started"); err != nil {
		slog.Warn("Assistant failed to send startup message in LOGGER_ID", "num", num, "error", err)
	}

	slog.Info("Assistant started", "num", num, "id", me.ID, "username", me.Username)

	// Warm up in-memory peer cache so existing supergroups resolve immediately on /play.
	go func() {
		_, _ = client.GetDialogs()
	}()

	return &Assistant{
		Num:             num,
		App:             client,
		Self:            me,
		Binding:         ntgcalls.NTgCalls(),
		inputGroupCalls: make(map[int64]tg.InputGroupCall),
		waitConnect:     make(map[int64]chan error),
	}, nil
}

// FetchCachedMedia implements youtube.CacheStorage using the MTProto assistant (supports >20MB files).
func (m *Manager) FetchCachedMedia(ctx context.Context, cacheChatID, msgID int64, fileID, destPath string) error {
	acc := m.primaryAssistant()
	if acc == nil {
		return fmt.Errorf("no assistant available")
	}
	msgs, err := acc.App.GetMessages(cacheChatID, &tg.SearchOption{
		IDs:     []int32{int32(msgID)},
		Context: ctx,
	})
	if err != nil || len(msgs) == 0 {
		return fmt.Errorf("fetch cache msg %d: %w", msgID, err)
	}
	_, err = msgs[0].Download(&tg.DownloadOptions{
		FileName: destPath,
		Threads:  4,
	})
	return err
}

// UploadCachedMedia implements youtube.CacheStorage by uploading downloaded media to CACHE_ID.
func (m *Manager) UploadCachedMedia(ctx context.Context, cacheChatID int64, videoID, filePath string, video bool) (string, int64, error) {
	acc := m.primaryAssistant()
	if acc == nil {
		return "", 0, fmt.Errorf("no assistant available")
	}
	sent, err := acc.App.SendMedia(cacheChatID, filePath, &tg.MediaOptions{
		Caption:       "Cached: " + videoID,
		ForceDocument: !video && strings.HasSuffix(filePath, ".webm"),
	})
	if err != nil || sent == nil {
		return "", 0, err
	}
	var fileID string
	if sent.Media() != nil {
		fileID = sent.File.FileID
	}
	return fileID, int64(sent.ID), nil
}

func (a *Assistant) JoinChat(target any) error {
	_, err := a.App.JoinChannel(target)
	if err != nil && strings.Contains(err.Error(), "USER_ALREADY_PARTICIPANT") {
		return nil
	}
	return err
}

func (a *Assistant) LeaveChat(chatID int64) error {
	return a.App.LeaveChannel(chatID)
}

func (a *Assistant) ResolveChat(chatID int64) error {
	if _, err := a.App.ResolvePeer(chatID); err == nil {
		return nil
	}
	_, _ = a.App.GetDialogs()
	_, err := a.App.ResolvePeer(chatID)
	return err
}

func (a *Assistant) GetGroupParticipantsCount(chatID int64) (int, error) {
	a.mu.RLock()
	call := a.inputGroupCalls[chatID]
	a.mu.RUnlock()
	if call == nil {
		return 0, fmt.Errorf("no active group call")
	}
	res, err := a.App.PhoneGetGroupParticipants(call, nil, nil, "", 10)
	if err != nil {
		return 0, err
	}
	return int(res.Count), nil
}
