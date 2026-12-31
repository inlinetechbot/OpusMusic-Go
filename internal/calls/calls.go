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
	connectTimeout     = 20 * time.Second
	cleanupDelay       = 30 * time.Minute
	minStreamAgeForEnd = 1500 * time.Millisecond
)

type StreamEndHandler func(chatID int64)
type CallDroppedHandler func(chatID int64)

type FilterPreset struct {
	Key       string
	Label     string
	ShortName string
	FFmpegArg string
}

var FilterPresets = []FilterPreset{
	{Key: "normal", Label: "🎛 Normal (Off)", ShortName: "Normal", FFmpegArg: ""},
	{Key: "bassboost", Label: "🔊 Bass Boost", ShortName: "Bass Boost", FFmpegArg: "bass=g=8:f=110:w=0.6"},
	{Key: "8d", Label: "🎧 8D Audio", ShortName: "8D Audio", FFmpegArg: "apulsator=hz=0.125"},
	{Key: "nightcore", Label: "⚡ Nightcore", ShortName: "Nightcore", FFmpegArg: "aresample=48000,asetrate=48000*1.25,aresample=48000"},
	{Key: "slowed", Label: "🌙 Slowed + Reverb", ShortName: "Slowed", FFmpegArg: "aresample=48000,asetrate=48000*0.85,aresample=48000,aecho=0.8:0.88:60:0.4"},
	{Key: "vaporwave", Label: "🌊 Vaporwave", ShortName: "Vaporwave", FFmpegArg: "aresample=48000,asetrate=48000*0.8,aresample=48000"},
	{Key: "treble", Label: "✨ Treble Boost", ShortName: "Treble", FFmpegArg: "treble=g=6:f=3000:w=0.5"},
	{Key: "karaoke", Label: "🎤 Karaoke", ShortName: "Karaoke", FFmpegArg: "stereotools=mlev=0.015625"},
	{Key: "loud", Label: "🔥 Super Loud", ShortName: "Super Loud", FFmpegArg: "acompressor=threshold=-12dB:ratio=4:makeup=6dB,bass=g=5:f=100"},
}

func FindFilter(key string) (FilterPreset, bool) {
	key = strings.ToLower(strings.TrimSpace(key))
	for _, f := range FilterPresets {
		if f.Key == key {
			return f, true
		}
	}
	return FilterPreset{}, false
}

type Manager struct {
	cfg        *config.Config
	db         *db.Database
	queue      *queue.Manager
	assistants []*Assistant

	mu            sync.RWMutex
	onStreamEnd   StreamEndHandler
	onCallDropped CallDroppedHandler
	chatLocks     map[int64]*sync.Mutex
	switching     map[int64]bool
	switchSeq     map[int64]uint64
	streamStarted map[int64]time.Time
	filters       map[int64]string
}

func NewManager(cfg *config.Config, database *db.Database, q *queue.Manager) *Manager {
	return &Manager{
		cfg:           cfg,
		db:            database,
		queue:         q,
		chatLocks:     make(map[int64]*sync.Mutex),
		switching:     make(map[int64]bool),
		switchSeq:     make(map[int64]uint64),
		streamStarted: make(map[int64]time.Time),
		filters:       make(map[int64]string),
	}
}

func (m *Manager) chatMu(chatID int64) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	lk, ok := m.chatLocks[chatID]
	if !ok {
		lk = &sync.Mutex{}
		m.chatLocks[chatID] = lk
	}
	return lk
}

func (m *Manager) SetStreamEndHandler(fn StreamEndHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStreamEnd = fn
}

func (m *Manager) SetCallDroppedHandler(fn CallDroppedHandler) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onCallDropped = fn
}

func (m *Manager) GetFilter(chatID int64) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	f := m.filters[chatID]
	if f == "" {
		return "normal"
	}
	return f
}

func (m *Manager) SetFilter(chatID int64, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if key == "" || key == "normal" {
		delete(m.filters, chatID)
	} else {
		m.filters[chatID] = key
	}
}

func (m *Manager) InvalidateGroupCall(chatID int64) {
	for _, acc := range m.assistants {
		acc.mu.Lock()
		delete(acc.inputGroupCalls, chatID)
		acc.mu.Unlock()
	}
}

func (m *Manager) markCallDropped(acc *Assistant, chatID int64) {
	acc.mu.Lock()
	delete(acc.inputGroupCalls, chatID)
	acc.mu.Unlock()
	_ = acc.Binding.Stop(chatID)

	m.mu.Lock()
	delete(m.streamStarted, chatID)
	delete(m.filters, chatID)
	fn := m.onCallDropped
	m.mu.Unlock()

	m.db.RemoveCall(chatID)
	m.db.SetLoop(chatID, 0)
	if fn != nil {
		go fn(chatID)
	}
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
			m.markCallDropped(acc, chatID)
		}
		return nil
	})

	acc.App.AddRawHandler(&tg.UpdateGroupCallParticipants{}, func(u tg.Update, _ *tg.Client) error {
		upd, ok := u.(*tg.UpdateGroupCallParticipants)
		if !ok || acc.Self == nil || upd.Call == nil {
			return nil
		}
		updCallObj, ok := upd.Call.(*tg.InputGroupCallObj)
		if !ok {
			return nil
		}
		selfLeft := false
		for _, p := range upd.Participants {
			if p == nil || !p.Left {
				continue
			}
			if p.Self {
				selfLeft = true
				break
			}
			if pu, ok := p.Peer.(*tg.PeerUser); ok && pu.UserID == acc.Self.ID {
				selfLeft = true
				break
			}
		}
		if !selfLeft {
			return nil
		}
		var targetChat int64
		acc.mu.RLock()
		for cid, c := range acc.inputGroupCalls {
			if obj, ok := c.(*tg.InputGroupCallObj); ok && obj.ID == updCallObj.ID {
				targetChat = cid
				break
			}
		}
		acc.mu.RUnlock()
		if targetChat != 0 {
			m.mu.RLock()
			isSwitching := m.switching[targetChat]
			m.mu.RUnlock()
			if !isSwitching {
				slog.Warn("Assistant removed/left group call", "chat_id", targetChat)
				m.markCallDropped(acc, targetChat)
			}
		}
		return nil
	})

	acc.Binding.OnConnectionChange(func(chatID int64, info ntgcalls.NetworkInfo) {
		acc.mu.RLock()
		ch := acc.waitConnect[chatID]
		acc.mu.RUnlock()
		if ch != nil {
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
			return
		}
		// Post-connect drop: clear stale call state so future /play doesn't queue on a dead VC.
		if info.State == ntgcalls.Failed || info.State == ntgcalls.Timeout || info.State == ntgcalls.Closed {
			m.mu.RLock()
			isSwitching := m.switching[chatID]
			m.mu.RUnlock()
			if !isSwitching && m.db.GetCall(chatID) {
				slog.Warn("VC connection dropped", "chat_id", chatID, "state", info.State)
				m.markCallDropped(acc, chatID)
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
		isSwitching := m.switching[chatID]
		startedAt := m.streamStarted[chatID]
		handler := m.onStreamEnd
		m.mu.RUnlock()

		// Ignore spurious OnStreamEnd emitted while switching streams or right at startup.
		if isSwitching || startedAt.IsZero() || time.Since(startedAt) < minStreamAgeForEnd {
			return
		}
		if handler != nil {
			go handler(chatID)
		}
	})
}

func buildMediaDesc(filePath string, video bool, seekSec int, filterKey string) ntgcalls.MediaDescription {
	seekArg := ""
	if seekSec > 1 {
		seekArg = fmt.Sprintf("-ss %d ", seekSec)
	}
	isURL := strings.HasPrefix(filePath, "http://") || strings.HasPrefix(filePath, "https://")
	streamFlags := ""
	if isURL {
		streamFlags = "-reconnect 1 -reconnect_at_eof 1 -reconnect_streamed 1 -reconnect_delay_max 2 -fflags +nobuffer "
	} else if abs, err := filepath.Abs(filePath); err == nil {
		filePath = abs
	}
	afArg := ""
	if preset, ok := FindFilter(filterKey); ok && preset.FFmpegArg != "" {
		afArg = fmt.Sprintf("-af %q ", preset.FFmpegArg)
	}

	audioCmd := fmt.Sprintf(
		"ffmpeg -nostdin %s%s-i %q -vn -sn -dn %s-f s16le -ac 2 -ar 48000 -v quiet pipe:1",
		streamFlags, seekArg, filePath, afArg,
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
			"ffmpeg -nostdin %s%s-i %q -an -sn -dn -f rawvideo -r 30 -pix_fmt yuv420p -vf scale=1280:720:force_original_aspect_ratio=decrease,pad=1280:720:(ow-iw)/2:(oh-ih)/2 -v quiet pipe:1",
			streamFlags, seekArg, filePath,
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

func (m *Manager) getInputGroupCall(acc *Assistant, chatID int64, forceRefresh bool) (tg.InputGroupCall, error) {
	if !forceRefresh {
		acc.mu.RLock()
		call := acc.inputGroupCalls[chatID]
		acc.mu.RUnlock()
		if call != nil {
			return call, nil
		}
	} else {
		acc.mu.Lock()
		delete(acc.inputGroupCalls, chatID)
		acc.mu.Unlock()
	}

	peer, err := acc.App.ResolvePeer(chatID)
	if err != nil {
		// Refresh dialogs once in case MemorySession cache doesn't have this supergroup yet.
		_, _ = acc.App.GetDialogs()
		peer, err = acc.App.ResolvePeer(chatID)
		if err != nil {
			slog.Warn("ResolvePeer failed for group call", "chat_id", chatID, "error", err)
			return nil, err
		}
	}
	switch p := peer.(type) {
	case *tg.InputPeerChannel:
		full, err := acc.App.ChannelsGetFullChannel(&tg.InputChannelObj{
			ChannelID:  p.ChannelID,
			AccessHash: p.AccessHash,
		})
		if err != nil {
			slog.Warn("ChannelsGetFullChannel failed", "chat_id", chatID, "error", err)
			return nil, err
		}
		if cf, ok := full.FullChat.(*tg.ChannelFull); ok && cf.Call != nil {
			if obj, ok := cf.Call.(*tg.InputGroupCallObj); !ok || obj == nil || obj.ID == 0 {
				return nil, errors.New("NO_ACTIVE_CALL")
			}
			acc.mu.Lock()
			acc.inputGroupCalls[chatID] = cf.Call
			acc.mu.Unlock()
			return cf.Call, nil
		}
	case *tg.InputPeerChat:
		full, err := acc.App.MessagesGetFullChat(p.ChatID)
		if err != nil {
			slog.Warn("MessagesGetFullChat failed", "chat_id", chatID, "error", err)
			return nil, err
		}
		if cf, ok := full.FullChat.(*tg.ChatFullObj); ok && cf.Call != nil {
			if obj, ok := cf.Call.(*tg.InputGroupCallObj); !ok || obj == nil || obj.ID == 0 {
				return nil, errors.New("NO_ACTIVE_CALL")
			}
			acc.mu.Lock()
			acc.inputGroupCalls[chatID] = cf.Call
			acc.mu.Unlock()
			return cf.Call, nil
		}
	}
	slog.Warn("No active group call on chat", "chat_id", chatID)
	return nil, errors.New("NO_ACTIVE_CALL")
}

func (m *Manager) PlayStream(ctx context.Context, chatID int64, filePath string, video bool, seekSec int) error {
	if !strings.HasPrefix(filePath, "http://") && !strings.HasPrefix(filePath, "https://") {
		st, err := os.Stat(filePath)
		if err != nil || st.Size() == 0 {
			return fmt.Errorf("media file missing or empty: %s", filePath)
		}
	}

	lk := m.chatMu(chatID)
	lk.Lock()
	defer lk.Unlock()

	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.switching[chatID] = true
	m.switchSeq[chatID]++
	mySeq := m.switchSeq[chatID]
	filterKey := m.filters[chatID]
	m.mu.Unlock()

	defer func() {
		go func(cid int64, seq uint64) {
			time.Sleep(400 * time.Millisecond)
			m.mu.Lock()
			if m.switchSeq[cid] == seq {
				m.switching[cid] = false
			}
			m.mu.Unlock()
		}(chatID, mySeq)
	}()

	desc := buildMediaDesc(filePath, video, seekSec, filterKey)
	active, err := acc.Binding.Calls()
	if err == nil {
		if _, ok := active[chatID]; ok {
			acc.mu.RLock()
			existingCall := acc.inputGroupCalls[chatID]
			acc.mu.RUnlock()

			if existingCall != nil {
				if err := acc.Binding.SetStreamSources(chatID, ntgcalls.CaptureStream, desc); err == nil {
					_, _ = acc.Binding.Resume(chatID)
					m.mu.Lock()
					m.streamStarted[chatID] = time.Now()
					m.mu.Unlock()
					m.db.AddCall(chatID)

					if acc.Self != nil {
						go func(c tg.InputGroupCall, vid bool) {
							_, _ = acc.App.PhoneEditGroupCallParticipant(&tg.PhoneEditGroupCallParticipantParams{
								Call: c,
								Participant: &tg.InputPeerUser{
									UserID:     acc.Self.ID,
									AccessHash: acc.Self.AccessHash,
								},
								Muted:        false,
								VideoStopped: !vid,
							})
						}(existingCall, video)
					}
					return nil
				}
			}

			// Existing local call was stale or SetStreamSources failed: leave cleanly before rejoining.
			_ = acc.Binding.Stop(chatID)
			if existingCall != nil {
				_, _ = acc.App.PhoneLeaveGroupCall(existingCall, 0)
				time.Sleep(150 * time.Millisecond)
			}
			acc.mu.Lock()
			delete(acc.inputGroupCalls, chatID)
			acc.mu.Unlock()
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

	inputCall, err := m.getInputGroupCall(acc, chatID, false)
	if err != nil {
		_ = acc.Binding.Stop(chatID)
		return err
	}

	joinCall := func(call tg.InputGroupCall, joinAs tg.InputPeer) (tg.Updates, error) {
		return acc.App.PhoneJoinGroupCall(&tg.PhoneJoinGroupCallParams{
			Muted:        false,
			VideoStopped: !video,
			Call:         call,
			JoinAs:       joinAs,
			Params:       &tg.DataJson{Data: jsonParams},
		})
	}

	updates, err := joinCall(inputCall, &tg.InputPeerSelf{})
	if err != nil && (strings.Contains(err.Error(), "GROUPCALL_INVALID") || strings.Contains(err.Error(), "GROUPCALL_JOIN_MISSING") || strings.Contains(err.Error(), "GROUPCALL_ANONYMOUS_FORBIDDEN")) {
		if freshCall, refreshErr := m.getInputGroupCall(acc, chatID, true); refreshErr == nil {
			updates, err = joinCall(freshCall, &tg.InputPeerSelf{})
		}
	}
	if err != nil && acc.Self != nil && (strings.Contains(err.Error(), "JOIN_AS") || strings.Contains(err.Error(), "PEER_ID_INVALID")) {
		if freshCall, refreshErr := m.getInputGroupCall(acc, chatID, false); refreshErr == nil {
			updates, err = joinCall(freshCall, &tg.InputPeerUser{
				UserID:     acc.Self.ID,
				AccessHash: acc.Self.AccessHash,
			})
		}
	}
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

	m.mu.Lock()
	m.streamStarted[chatID] = time.Now()
	m.mu.Unlock()
	m.db.AddCall(chatID)
	return nil
}

func (m *Manager) Pause(ctx context.Context, chatID int64) (bool, error) {
	lk := m.chatMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return false, err
	}
	m.db.SetPlaying(chatID, false)
	return acc.Binding.Pause(chatID)
}

func (m *Manager) Resume(ctx context.Context, chatID int64) (bool, error) {
	lk := m.chatMu(chatID)
	lk.Lock()
	defer lk.Unlock()
	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return false, err
	}
	m.db.SetPlaying(chatID, true)
	return acc.Binding.Resume(chatID)
}

func (m *Manager) Stop(ctx context.Context, chatID int64) {
	lk := m.chatMu(chatID)
	lk.Lock()
	defer lk.Unlock()

	m.mu.Lock()
	m.switching[chatID] = true
	m.switchSeq[chatID]++
	seq := m.switchSeq[chatID]
	delete(m.streamStarted, chatID)
	delete(m.filters, chatID)
	m.mu.Unlock()

	oldQueue := m.queue.Clear(chatID)
	for _, it := range oldQueue {
		if it != nil {
			if p := it.GetFilePath(); p != "" {
				ScheduleCleanup(p)
			}
		}
	}
	m.db.RemoveCall(chatID)
	m.db.SetLoop(chatID, 0)

	acc, err := m.GetAssistant(ctx, chatID)
	if err != nil {
		return
	}
	_ = acc.Binding.Stop(chatID)

	acc.mu.Lock()
	call := acc.inputGroupCalls[chatID]
	delete(acc.inputGroupCalls, chatID)
	acc.mu.Unlock()

	if call != nil {
		_, _ = acc.App.PhoneLeaveGroupCall(call, 0)
	}

	go func(cid int64, s uint64) {
		time.Sleep(400 * time.Millisecond)
		m.mu.Lock()
		if m.switchSeq[cid] == s {
			m.switching[cid] = false
		}
		m.mu.Unlock()
	}(chatID, seq)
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
