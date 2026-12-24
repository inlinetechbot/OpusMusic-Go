package calls

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	tg "github.com/xAmarnath/gogram/telegram"
	"opusmusic-go/internal/config"
	"opusmusic-go/internal/db"
	"opusmusic-go/internal/queue"
	"opusmusic-go/ntgcalls"
)

const (
	connectTimeout = 20 * time.Second
	cleanupDelay   = 30 * time.Minute
)

type StreamEndHandler func(chatID int64)

type Manager struct {
	cfg        *config.Config
	db         *db.Database
	queue      *queue.Manager
	assistants []*Assistant

	mu           sync.RWMutex
	onStreamEnd  StreamEndHandler
	streamActive map[int64]bool
}

func NewManager(cfg *config.Config, database *db.Database, q *queue.Manager) *Manager {
	return &Manager{
		cfg:          cfg,
		db:           database,
		queue:        q,
		streamActive: make(map[int64]bool),
	}
}

func (m *Manager) SetStreamEndHandler(fn StreamEndHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStreamEnd = fn
}

func (m *Manager) Boot() error {
	sessions := []string{m.cfg.Session1, m.cfg.Session2, m.cfg.Session3}
	for i, s := range sessions {
		if strings.TrimSpace(s) == "" {
			continue
		}
		acc, err := startAssistant(i+1, m.cfg, s)
		if err != nil {
			return err
		}
		m.registerBindings(acc)
		m.assistants = append(m.assistants, acc)
	}
	if len(m.assistants) == 0 {
		return fmt.Errorf("no assistants started")
	}
	slog.Info("NTgCalls assistants ready", "count", len(m.assistants))
	return nil
}

func (m *Manager) Close() {
	for _, acc := range m.assistants {
		if acc.Binding != nil {
			acc.Binding.Free()
		}
		if acc.App != nil {
			_ = acc.App.Stop()
		}
	}
}

func (m *Manager) AssistantsCount() int {
	return len(m.assistants)
}

func (m *Manager) Assistants() []*Assistant {
	return m.assistants
}

func (m *Manager) primaryAssistant() *Assistant {
	if len(m.assistants) == 0 {
		return nil
	}
	return m.assistants[0]
}

func (m *Manager) GetAssistant(ctx context.Context, chatID int64) (*Assistant, error) {
	if len(m.assistants) == 0 {
		return nil, fmt.Errorf("no assistants available")
	}
	num := m.db.GetAssistantNum(ctx, chatID, len(m.assistants))
	return m.assistants[num-1], nil
}

func (m *Manager) registerBindings(acc *Assistant) {
	acc.App.AddRawHandler(&tg.UpdateGroupCall{}, func(u tg.Update, _ *tg.Client) error {
		upd, ok := u.(*tg.UpdateGroupCall)
		if !ok {
			return nil
		}
		var chatID int64
		switch p := upd.Peer.(type) {
		case *tg.PeerChannel:
			chatID = -1000000000000 - p.ChannelID
		case *tg.PeerChat:
			chatID = -p.ChatID
		case *tg.PeerUser:
			chatID = p.UserID
		}
		if chatID == 0 {
			return nil
		}
		switch gc := upd.Call.(type) {
		case *tg.GroupCallObj:
			acc.mu.Lock()
			acc.inputGroupCalls[chatID] = &tg.InputGroupCallObj{
				ID:         gc.ID,
				AccessHash: gc.AccessHash,
			}
			acc.mu.Unlock()
		case *tg.GroupCallDiscarded:
			acc.mu.Lock()
			delete(acc.inputGroupCalls, chatID)
			acc.mu.Unlock()
			_ = acc.Binding.Stop(chatID)
		}
		return nil
	})

	acc.Binding.OnConnectionChange(func(chatID int64, info ntgcalls.NetworkInfo) {
		acc.mu.RLock()
		ch := acc.waitConnect[chatID]
		acc.mu.RUnlock()
		if ch == nil {
			return
		}
		switch info.State {
		case ntgcalls.Connected:
			select {
			case ch <- nil:
			default:
			}
		case ntgcalls.Failed, ntgcalls.Timeout, ntgcalls.Closed:
			select {
			case ch <- fmt.Errorf("connection state: %v", info.State):
			default:
			}
		}
	})

	acc.Binding.OnUpgrade(func(chatID int64, state ntgcalls.MediaState) {
		acc.mu.RLock()
		call := acc.inputGroupCalls[chatID]
		acc.mu.RUnlock()
		if call != nil && acc.Self != nil {
			_, _ = acc.App.PhoneEditGroupCallParticipant(&tg.PhoneEditGroupCallParticipantParams{
				Call: call,
				Participant: &tg.InputPeerUser{
					UserID:     acc.Self.ID,
					AccessHash: acc.Self.AccessHash,
				},
				Muted:              state.Muted,
				VideoPaused:        state.VideoPaused,
				VideoStopped:       state.VideoStopped,
				PresentationPaused: state.PresentationPaused,
			})
		}
	})

	acc.Binding.OnStreamEnd(func(chatID int64, streamType ntgcalls.StreamType, _ ntgcalls.StreamDevice) {
		if streamType == ntgcalls.VideoStream {
			return
		}
		m.mu.RLock()
		handler := m.onStreamEnd
		m.mu.RUnlock()
		if handler != nil {
			go handler(chatID)
		}
	})
}

func buildMediaDesc(filePath string, video bool, seekSec int) ntgcalls.MediaDescription {
	seekArg := ""
	if seekSec > 1 {
		seekArg = fmt.Sprintf("-ss %d ", seekSec)
	}
	reconnect := ""
	if strings.HasPrefix(filePath, "http://") || strings.HasPrefix(filePath, "https://") {
		reconnect = "-reconnect 1 -reconnect_at_eof 1 -reconnect_streamed 1 -reconnect_delay_max 2 "
	}

	audioCmd := fmt.Sprintf(
		"ffmpeg %s%s-i %q -f s16le -ac 2 -ar 48000 -v quiet pipe:1",
		reconnect, seekArg, filePath,
	)
	desc := ntgcalls.MediaDescription{
		Microphone: &ntgcalls.AudioDescription{
			MediaSource:  ntgcalls.MediaSourceShell,
			Input:        audioCmd,
			SampleRate:   48000,
			ChannelCount: 2,
		},
	}

	if video {
		videoCmd := fmt.Sprintf(
			"ffmpeg %s%s-i %q -f rawvideo -r 30 -pix_fmt yuv420p -vf scale=1280:720:force_original_aspect_ratio=decrease,pad=1280:720:(ow-iw)/2:(oh-ih)/2 -v quiet pipe:1",
			reconnect, seekArg, filePath,
		)
		desc.Camera = &ntgcalls.VideoDescription{
			MediaSource: ntgcalls.MediaSourceShell,
			Input:       videoCmd,
			Width:       1280,
			Height:      720,
			Fps:         30,
		}
	}
	return desc
}

func (m *Manager) getInputGroupCall(acc *Assistant, chatID int64) (tg.InputGroupCall, error) {
	acc.mu.RLock()
	call := acc.inputGroupCalls[chatID]
	acc.mu.RUnlock()
	if call != nil {
		return call, nil
	}

	peer, err := acc.App.ResolvePeer(chatID)
	if err != nil {
		return nil, err
	}
	switch p := peer.(type) {
	case *tg.InputPeerChannel:
		full, err := acc.App.ChannelsGetFullChannel(&tg.InputChannelObj{
			ChannelID:  p.ChannelID,
			AccessHash: p.AccessHash,
		})
		if err != nil {
			return nil, err
		}
		if cf, ok := full.FullChat.(*tg.ChannelFull); ok && cf.Call != nil {
			acc.mu.Lock()
			acc.inputGroupCalls[chatID] = cf.Call
			acc.mu.Unlock()
			return cf.Call, nil
		}
	case *tg.InputPeerChat:
		full, err := acc.App.MessagesGetFullChat(p.ChatID)
		if err != nil {
			return nil, err
		}
		if cf, ok := full.FullChat.(*tg.ChatFullObj); ok && cf.Call != nil {
			acc.mu.Lock()
			acc.inputGroupCalls[chatID] = cf.Call
			acc.mu.Unlock()
			return cf.Call, nil
		}
	}
	return nil, errors.New("NO_ACTIVE_CALL")
}

func (m *Manager) PlayStream(ctx context.Context, chatID int64, filePath string, video bool, seekSec int) error {
	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return err
	}

	desc := buildMediaDesc(filePath, video, seekSec)
	active, err := acc.Binding.Calls()
	if err == nil {
		if _, ok := active[chatID]; ok {
			if err := acc.Binding.SetStreamSources(chatID, ntgcalls.CaptureStream, desc); err == nil {
				m.db.AddCall(chatID)
				return nil
			}
			_ = acc.Binding.Stop(chatID)
		}
	}

	connectCh := make(chan error, 1)
	acc.mu.Lock()
	acc.waitConnect[chatID] = connectCh
	acc.mu.Unlock()
	defer func() {
		acc.mu.Lock()
		delete(acc.waitConnect, chatID)
		acc.mu.Unlock()
	}()

	jsonParams, err := acc.Binding.CreateCall(chatID)
	if err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	if err := acc.Binding.SetStreamSources(chatID, ntgcalls.CaptureStream, desc); err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	inputCall, err := m.getInputGroupCall(acc, chatID)
	if err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	updates, err := acc.App.PhoneJoinGroupCall(&tg.PhoneJoinGroupCallParams{
		Muted:        false,
		VideoStopped: !video,
		Call:         inputCall,
		JoinAs: &tg.InputPeerUser{
			UserID:     acc.Self.ID,
			AccessHash: acc.Self.AccessHash,
		},
		Params: &tg.DataJson{Data: jsonParams},
	})
	if err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	resultParams := `{"transport": null}`
	if updObj, ok := updates.(*tg.UpdatesObj); ok {
		for _, u := range updObj.Updates {
			if conn, ok := u.(*tg.UpdateGroupCallConnection); ok && conn.Params != nil {
				resultParams = conn.Params.Data
			}
		}
	}

	if err := acc.Binding.Connect(chatID, resultParams, false); err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	select {
	case err := <-connectCh:
		if err != nil {
			_ = acc.Binding.Stop(chatID)
			return err
		}
	case <-ctx.Done():
		_ = acc.Binding.Stop(chatID)
		return ctx.Err()
	case <-time.After(connectTimeout):
		_ = acc.Binding.Stop(chatID)
		return fmt.Errorf("voice chat connect timeout")
	}

	m.db.AddCall(chatID)
	return nil
}

func (m *Manager) Pause(ctx context.Context, chatID int64) (bool, error) {
	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return false, err
	}
	m.db.SetPlaying(chatID, false)
	return acc.Binding.Pause(chatID)
}

func (m *Manager) Resume(ctx context.Context, chatID int64) (bool, error) {
	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return false, err
	}
	m.db.SetPlaying(chatID, true)
	return acc.Binding.Resume(chatID)
}

func (m *Manager) Stop(ctx context.Context, chatID int64) {
	oldQueue := m.queue.Clear(chatID)
	for _, it := range oldQueue {
		if it != nil && it.FilePath != "" {
			ScheduleCleanup(it.FilePath)
		}
	}
	m.db.RemoveCall(chatID)
	m.db.SetLoop(chatID, 0)

	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return
	}
	_ = acc.Binding.Stop(chatID)

	acc.mu.RLock()
	call := acc.inputGroupCalls[chatID]
	acc.mu.RUnlock()
	if call != nil {
		_, _ = acc.App.PhoneLeaveGroupCall(call, 0)
	}
}

func (m *Manager) Ping() float64 {
	if len(m.assistants) == 0 {
		return 0
	}
	start := time.Now()
	_, _ = ntgcalls.Ping()
	return float64(time.Since(start).Microseconds()) / 1000.0
}

func ScheduleCleanup(filePath string) {
	if filePath == "" || strings.HasPrefix(filePath, "http") {
		return
	}
	go func(p string) {
		time.Sleep(cleanupDelay)
		absFile, err1 := filepath.Abs(p)
		absDir, err2 := filepath.Abs("downloads")
		if err1 != nil || err2 != nil {
			return
		}
		if !strings.HasPrefix(absFile, absDir+string(os.PathSeparator)) {
			return
		}
		if err := os.Remove(absFile); err == nil {
			slog.Info("Cleaned up file", "path", p)
		}
	}(filePath)
}
