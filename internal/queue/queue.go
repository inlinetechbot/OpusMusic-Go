package queue

import "sync"

type Item struct {
	mu          sync.RWMutex
	ID          string
	ChannelName string
	Duration    string
	DurationSec int
	Title       string
	URL         string
	FilePath    string
	MessageID   int64
	Time        int
	Thumbnail   string
	User        string
	ViewCount   string
	Video       bool
	IsStream    bool
}

func (it *Item) GetFilePath() string {
	if it == nil {
		return ""
	}
	it.mu.RLock()
	defer it.mu.RUnlock()
	return it.FilePath
}

func (it *Item) SetFilePath(p string) {
	if it == nil {
		return
	}
	it.mu.Lock()
	it.FilePath = p
	it.mu.Unlock()
}

func (it *Item) Clone() *Item {
	if it == nil {
		return nil
	}
	it.mu.RLock()
	defer it.mu.RUnlock()
	return &Item{
		ID:          it.ID,
		ChannelName: it.ChannelName,
		Duration:    it.Duration,
		DurationSec: it.DurationSec,
		Title:       it.Title,
		URL:         it.URL,
		FilePath:    it.FilePath,
		MessageID:   it.MessageID,
		Time:        it.Time,
		Thumbnail:   it.Thumbnail,
		User:        it.User,
		ViewCount:   it.ViewCount,
		Video:       it.Video,
		IsStream:    it.IsStream,
	}
}

type Manager struct {
	mu     sync.RWMutex
	queues map[int64][]*Item
}

func New() *Manager {
	return &Manager{
		queues: make(map[int64][]*Item),
	}
}

func (m *Manager) Add(chatID int64, item *Item) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queues[chatID] = append(m.queues[chatID], item)
	return len(m.queues[chatID]) - 1
}

func (m *Manager) CheckItem(chatID int64, itemID string) (int, *Item) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i, item := range m.queues[chatID] {
		if item.ID == itemID {
			return i, item
		}
	}
	return -1, nil
}

func (m *Manager) ForceAdd(chatID int64, item *Item, removeIdx int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := m.queues[chatID]
	if removeIdx > 0 && removeIdx < len(q) {
		q = append(q[:removeIdx], q[removeIdx+1:]...)
	}
	if len(q) > 0 {
		q = q[1:]
	}
	m.queues[chatID] = append([]*Item{item}, q...)
}

func (m *Manager) GetCurrent(chatID int64) *Item {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := m.queues[chatID]
	if len(q) == 0 {
		return nil
	}
	return q[0]
}

func (m *Manager) PeekNext(chatID int64) *Item {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := m.queues[chatID]
	if len(q) <= 1 {
		return nil
	}
	return q[1]
}

func (m *Manager) PopNext(chatID int64) *Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := m.queues[chatID]
	if len(q) == 0 {
		return nil
	}
	q = q[1:]
	if len(q) == 0 {
		delete(m.queues, chatID)
		return nil
	}
	m.queues[chatID] = q
	return q[0]
}

func (m *Manager) RemoveCurrent(chatID int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := m.queues[chatID]
	if len(q) > 1 {
		m.queues[chatID] = q[1:]
	} else {
		delete(m.queues, chatID)
	}
}

func (m *Manager) List(chatID int64) []*Item {
	m.mu.RLock()
	defer m.mu.RUnlock()
	q := m.queues[chatID]
	out := make([]*Item, len(q))
	copy(out, q)
	return out
}

func (m *Manager) Len(chatID int64) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.queues[chatID])
}

func (m *Manager) Clear(chatID int64) []*Item {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.queues[chatID]
	delete(m.queues, chatID)
	return old
}
