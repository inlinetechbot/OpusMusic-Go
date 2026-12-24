package db

import (
	"context"
	"math/rand"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

type SavedTrack struct {
	ID          string `bson:"id"`
	Title       string `bson:"title"`
	URL         string `bson:"url"`
	Duration    string `bson:"duration"`
	DurationSec int    `bson:"duration_sec"`
	Video       bool   `bson:"video"`
}

type SongCacheEntry struct {
	ID        string `bson:"_id"`
	FileID    string `bson:"file_id"`
	MessageID int64  `bson:"message_id"`
	Ext       string `bson:"ext"`
}

type Database struct {
	client *mongo.Client
	db     *mongo.Database

	mu           sync.RWMutex
	activeCalls  map[int64]bool // true = playing, false = paused
	loop         map[int64]int
	adminList    map[int64][]int64
	auth         map[int64]map[int64]bool
	assistant    map[int64]int
	langCache    map[int64]string
	chats        map[int64]bool
	users        map[int64]bool
	sudoers      map[int64]bool
	blChats      map[int64]bool
	blUsers      map[int64]bool
	cmdDelete    map[int64]bool
	adminPlay    map[int64]bool
	autoplay     map[int64]bool
	welcome      map[int64]bool
	loggerActive bool
	defaultLang  string
}

func Connect(ctx context.Context, uri, defaultLang string, owners []int64) (*Database, error) {
	clientOpts := options.Client().ApplyURI(uri).SetServerSelectionTimeout(12 * time.Second)
	client, err := mongo.Connect(clientOpts)
	if err != nil {
		return nil, err
	}
	if err := client.Ping(ctx, nil); err != nil {
		_ = client.Disconnect(ctx)
		return nil, err
	}

	d := &Database{
		client:      client,
		db:          client.Database("Anon"),
		activeCalls: make(map[int64]bool),
		loop:        make(map[int64]int),
		adminList:   make(map[int64][]int64),
		auth:        make(map[int64]map[int64]bool),
		assistant:   make(map[int64]int),
		langCache:   make(map[int64]string),
		chats:       make(map[int64]bool),
		users:       make(map[int64]bool),
		sudoers:     make(map[int64]bool),
		blChats:     make(map[int64]bool),
		blUsers:     make(map[int64]bool),
		cmdDelete:   make(map[int64]bool),
		adminPlay:   make(map[int64]bool),
		autoplay:    make(map[int64]bool),
		welcome:     make(map[int64]bool),
		defaultLang: defaultLang,
	}
	for _, owner := range owners {
		d.sudoers[owner] = true
	}
	if err := d.loadCache(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *Database) Close(ctx context.Context) error {
	return d.client.Disconnect(ctx)
}

func (d *Database) loadCache(ctx context.Context) error {
	cur, err := d.db.Collection("chats").Find(ctx, bson.M{})
	if err == nil {
		defer cur.Close(ctx)
		for cur.Next(ctx) {
			var doc struct {
				ID        int64 `bson:"_id"`
				CmdDelete bool  `bson:"cmd_delete"`
				AdminPlay bool  `bson:"admin_play"`
			}
			if err := cur.Decode(&doc); err == nil && doc.ID != 0 {
				d.chats[doc.ID] = true
				if doc.CmdDelete {
					d.cmdDelete[doc.ID] = true
				}
				if doc.AdminPlay {
					d.adminPlay[doc.ID] = true
				}
			}
		}
	}

	ucur, err := d.db.Collection("users").Find(ctx, bson.M{})
	if err == nil {
		defer ucur.Close(ctx)
		for ucur.Next(ctx) {
			var doc struct {
				ID int64 `bson:"_id"`
			}
			if err := ucur.Decode(&doc); err == nil && doc.ID != 0 {
				d.users[doc.ID] = true
			}
		}
	}

	var sudoDoc struct {
		UserIDs []int64 `bson:"user_ids"`
	}
	if err := d.db.Collection("cache").FindOne(ctx, bson.M{"_id": "sudoers"}).Decode(&sudoDoc); err == nil {
		for _, id := range sudoDoc.UserIDs {
			d.sudoers[id] = true
		}
	}

	var blChatsDoc struct {
		ChatIDs []int64 `bson:"chat_ids"`
	}
	if err := d.db.Collection("cache").FindOne(ctx, bson.M{"_id": "bl_chats"}).Decode(&blChatsDoc); err == nil {
		for _, id := range blChatsDoc.ChatIDs {
			d.blChats[id] = true
		}
	}

	var blUsersDoc struct {
		UserIDs []int64 `bson:"user_ids"`
	}
	if err := d.db.Collection("cache").FindOne(ctx, bson.M{"_id": "bl_users"}).Decode(&blUsersDoc); err == nil {
		for _, id := range blUsersDoc.UserIDs {
			d.blUsers[id] = true
		}
	}

	var logDoc struct {
		Status bool `bson:"status"`
	}
	if err := d.db.Collection("cache").FindOne(ctx, bson.M{"_id": "logger"}).Decode(&logDoc); err == nil {
		d.loggerActive = logDoc.Status
	}

	return nil
}

// Active calls / playback state

func (d *Database) GetCall(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	_, ok := d.activeCalls[chatID]
	return ok
}

func (d *Database) AddCall(chatID int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.activeCalls[chatID] = true
}

func (d *Database) RemoveCall(chatID int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.activeCalls, chatID)
}

func (d *Database) SetPlaying(chatID int64, playing bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.activeCalls[chatID] = playing
}

func (d *Database) IsPlaying(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.activeCalls[chatID]
}

func (d *Database) ActiveCallIDs() []int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	ids := make([]int64, 0, len(d.activeCalls))
	for id := range d.activeCalls {
		ids = append(ids, id)
	}
	return ids
}

func (d *Database) ActiveCallsCount() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.activeCalls)
}

// Loop

func (d *Database) GetLoop(chatID int64) int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.loop[chatID]
}

func (d *Database) SetLoop(chatID int64, count int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if count <= 0 {
		delete(d.loop, chatID)
	} else {
		d.loop[chatID] = count
	}
}

// Admins cache

func (d *Database) GetCachedAdmins(chatID int64) ([]int64, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	list, ok := d.adminList[chatID]
	return list, ok
}

func (d *Database) SetCachedAdmins(chatID int64, list []int64) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.adminList[chatID] = list
}

// Auth users

func (d *Database) getAuthSet(ctx context.Context, chatID int64) map[int64]bool {
	d.mu.RLock()
	set, ok := d.auth[chatID]
	d.mu.RUnlock()
	if ok {
		return set
	}

	var doc struct {
		UserIDs []int64 `bson:"user_ids"`
	}
	_ = d.db.Collection("auth").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc)
	set = make(map[int64]bool, len(doc.UserIDs))
	for _, id := range doc.UserIDs {
		set[id] = true
	}
	d.mu.Lock()
	d.auth[chatID] = set
	d.mu.Unlock()
	return set
}

func (d *Database) IsAuth(ctx context.Context, chatID, userID int64) bool {
	set := d.getAuthSet(ctx, chatID)
	d.mu.RLock()
	defer d.mu.RUnlock()
	return set[userID]
}

func (d *Database) ListAuth(ctx context.Context, chatID int64) []int64 {
	set := d.getAuthSet(ctx, chatID)
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	return out
}

func (d *Database) AddAuth(ctx context.Context, chatID, userID int64) {
	set := d.getAuthSet(ctx, chatID)
	d.mu.Lock()
	exists := set[userID]
	set[userID] = true
	d.mu.Unlock()
	if !exists {
		_, _ = d.db.Collection("auth").UpdateOne(
			ctx,
			bson.M{"_id": chatID},
			bson.M{"$addToSet": bson.M{"user_ids": userID}},
			options.UpdateOne().SetUpsert(true),
		)
	}
}

func (d *Database) RemoveAuth(ctx context.Context, chatID, userID int64) {
	set := d.getAuthSet(ctx, chatID)
	d.mu.Lock()
	exists := set[userID]
	delete(set, userID)
	d.mu.Unlock()
	if exists {
		_, _ = d.db.Collection("auth").UpdateOne(
			ctx,
			bson.M{"_id": chatID},
			bson.M{"$pull": bson.M{"user_ids": userID}},
		)
	}
}

// Assistant assignment (1-based index)

func (d *Database) GetAssistantNum(ctx context.Context, chatID int64, total int) int {
	if total <= 0 {
		return 1
	}
	d.mu.RLock()
	num, ok := d.assistant[chatID]
	d.mu.RUnlock()
	if ok && num >= 1 && num <= total {
		return num
	}

	var doc struct {
		Num int `bson:"num"`
	}
	_ = d.db.Collection("assistant").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc)
	num = doc.Num
	if num < 1 || num > total {
		num = rand.Intn(total) + 1
		_, _ = d.db.Collection("assistant").UpdateOne(
			ctx,
			bson.M{"_id": chatID},
			bson.M{"$set": bson.M{"num": num}},
			options.UpdateOne().SetUpsert(true),
		)
	}
	d.mu.Lock()
	d.assistant[chatID] = num
	d.mu.Unlock()
	return num
}

// Chats & Users

func (d *Database) IsChat(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.chats[chatID]
}

func (d *Database) AddChat(ctx context.Context, chatID int64) {
	d.mu.Lock()
	exists := d.chats[chatID]
	d.chats[chatID] = true
	d.mu.Unlock()
	if !exists {
		_, _ = d.db.Collection("chats").UpdateOne(
			ctx,
			bson.M{"_id": chatID},
			bson.M{"$setOnInsert": bson.M{"_id": chatID}},
			options.UpdateOne().SetUpsert(true),
		)
	}
}

func (d *Database) Chats() []int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]int64, 0, len(d.chats))
	for id := range d.chats {
		out = append(out, id)
	}
	return out
}

func (d *Database) IsUser(userID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.users[userID]
}

func (d *Database) AddUser(ctx context.Context, userID int64) {
	d.mu.Lock()
	exists := d.users[userID]
	d.users[userID] = true
	d.mu.Unlock()
	if !exists {
		_, _ = d.db.Collection("users").UpdateOne(
			ctx,
			bson.M{"_id": userID},
			bson.M{"$setOnInsert": bson.M{"_id": userID}},
			options.UpdateOne().SetUpsert(true),
		)
	}
}

func (d *Database) Users() []int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]int64, 0, len(d.users))
	for id := range d.users {
		out = append(out, id)
	}
	return out
}

// Settings: cmd_delete, play_mode (admin_play), lang

func (d *Database) GetCmdDelete(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.cmdDelete[chatID]
}

func (d *Database) SetCmdDelete(ctx context.Context, chatID int64, del bool) {
	d.mu.Lock()
	if del {
		d.cmdDelete[chatID] = true
	} else {
		delete(d.cmdDelete, chatID)
	}
	d.mu.Unlock()
	_, _ = d.db.Collection("chats").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"cmd_delete": del}},
		options.UpdateOne().SetUpsert(true),
	)
}

func (d *Database) GetPlayMode(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.adminPlay[chatID]
}

func (d *Database) SetPlayMode(ctx context.Context, chatID int64, adminOnly bool) {
	d.mu.Lock()
	if adminOnly {
		d.adminPlay[chatID] = true
	} else {
		delete(d.adminPlay, chatID)
	}
	d.mu.Unlock()
	_, _ = d.db.Collection("chats").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"admin_play": adminOnly}},
		options.UpdateOne().SetUpsert(true),
	)
}

func (d *Database) GetLang(ctx context.Context, chatID int64) string {
	d.mu.RLock()
	code, ok := d.langCache[chatID]
	d.mu.RUnlock()
	if ok {
		return code
	}
	var doc struct {
		Lang string `bson:"lang"`
	}
	code = d.defaultLang
	if err := d.db.Collection("lang").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc); err == nil && doc.Lang != "" {
		code = doc.Lang
	}
	d.mu.Lock()
	d.langCache[chatID] = code
	d.mu.Unlock()
	return code
}

func (d *Database) SetLang(ctx context.Context, chatID int64, code string) {
	d.mu.Lock()
	d.langCache[chatID] = code
	d.mu.Unlock()
	_, _ = d.db.Collection("lang").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"lang": code}},
		options.UpdateOne().SetUpsert(true),
	)
}

// Sudoers & Blacklist & Logger

func (d *Database) IsSudo(userID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.sudoers[userID]
}

func (d *Database) Sudoers() []int64 {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]int64, 0, len(d.sudoers))
	for id := range d.sudoers {
		out = append(out, id)
	}
	return out
}

func (d *Database) SudoersDB(ctx context.Context) []int64 {
	var doc struct {
		UserIDs []int64 `bson:"user_ids"`
	}
	_ = d.db.Collection("cache").FindOne(ctx, bson.M{"_id": "sudoers"}).Decode(&doc)
	return doc.UserIDs
}

func (d *Database) AddSudo(ctx context.Context, userID int64) {
	d.mu.Lock()
	d.sudoers[userID] = true
	d.mu.Unlock()
	_, _ = d.db.Collection("cache").UpdateOne(
		ctx,
		bson.M{"_id": "sudoers"},
		bson.M{"$addToSet": bson.M{"user_ids": userID}},
		options.UpdateOne().SetUpsert(true),
	)
}

func (d *Database) RemoveSudo(ctx context.Context, userID int64) {
	d.mu.Lock()
	delete(d.sudoers, userID)
	d.mu.Unlock()
	_, _ = d.db.Collection("cache").UpdateOne(
		ctx,
		bson.M{"_id": "sudoers"},
		bson.M{"$pull": bson.M{"user_ids": userID}},
	)
}

func (d *Database) IsBlacklistedChat(chatID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.blChats[chatID]
}

func (d *Database) IsBlacklistedUser(userID int64) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.blUsers[userID]
}

func (d *Database) BlacklistedCounts() (chats, users int) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.blChats), len(d.blUsers)
}

func (d *Database) AddBlacklist(ctx context.Context, id int64) {
	if id < 0 {
		d.mu.Lock()
		d.blChats[id] = true
		d.mu.Unlock()
		_, _ = d.db.Collection("cache").UpdateOne(
			ctx,
			bson.M{"_id": "bl_chats"},
			bson.M{"$addToSet": bson.M{"chat_ids": id}},
			options.UpdateOne().SetUpsert(true),
		)
		return
	}
	d.mu.Lock()
	d.blUsers[id] = true
	d.mu.Unlock()
	_, _ = d.db.Collection("cache").UpdateOne(
		ctx,
		bson.M{"_id": "bl_users"},
		bson.M{"$addToSet": bson.M{"user_ids": id}},
		options.UpdateOne().SetUpsert(true),
	)
}

func (d *Database) RemoveBlacklist(ctx context.Context, id int64) {
	if id < 0 {
		d.mu.Lock()
		delete(d.blChats, id)
		d.mu.Unlock()
		_, _ = d.db.Collection("cache").UpdateOne(
			ctx,
			bson.M{"_id": "bl_chats"},
			bson.M{"$pull": bson.M{"chat_ids": id}},
		)
		return
	}
	d.mu.Lock()
	delete(d.blUsers, id)
	d.mu.Unlock()
	_, _ = d.db.Collection("cache").UpdateOne(
		ctx,
		bson.M{"_id": "bl_users"},
		bson.M{"$pull": bson.M{"user_ids": id}},
	)
}

func (d *Database) IsLogger() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.loggerActive
}

func (d *Database) SetLogger(ctx context.Context, enabled bool) {
	d.mu.Lock()
	d.loggerActive = enabled
	d.mu.Unlock()
	_, _ = d.db.Collection("cache").UpdateOne(
		ctx,
		bson.M{"_id": "logger"},
		bson.M{"$set": bson.M{"status": enabled}},
		options.UpdateOne().SetUpsert(true),
	)
}

// AutoPlay & Welcome

func (d *Database) IsAutoPlay(ctx context.Context, chatID int64) bool {
	d.mu.RLock()
	val, ok := d.autoplay[chatID]
	d.mu.RUnlock()
	if ok {
		return val
	}
	var doc struct {
		Enabled bool `bson:"enabled"`
	}
	_ = d.db.Collection("autoplay").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc)
	d.mu.Lock()
	d.autoplay[chatID] = doc.Enabled
	d.mu.Unlock()
	return doc.Enabled
}

func (d *Database) SetAutoPlay(ctx context.Context, chatID int64, enabled bool) {
	d.mu.Lock()
	d.autoplay[chatID] = enabled
	d.mu.Unlock()
	_, _ = d.db.Collection("autoplay").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"enabled": enabled}},
		options.UpdateOne().SetUpsert(true),
	)
}

func (d *Database) IsWelcome(ctx context.Context, chatID int64) bool {
	d.mu.RLock()
	val, ok := d.welcome[chatID]
	d.mu.RUnlock()
	if ok {
		return val
	}
	var doc struct {
		Enabled bool `bson:"enabled"`
	}
	enabled := true
	if err := d.db.Collection("welcome").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc); err == nil {
		enabled = doc.Enabled
	}
	d.mu.Lock()
	d.welcome[chatID] = enabled
	d.mu.Unlock()
	return enabled
}

func (d *Database) SetWelcome(ctx context.Context, chatID int64, enabled bool) {
	d.mu.Lock()
	d.welcome[chatID] = enabled
	d.mu.Unlock()
	_, _ = d.db.Collection("welcome").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"enabled": enabled}},
		options.UpdateOne().SetUpsert(true),
	)
}

// Saved Playlists

func (d *Database) GetPlaylists(ctx context.Context, chatID int64) map[string][]SavedTrack {
	var doc struct {
		Playlists map[string][]SavedTrack `bson:"playlists"`
	}
	if err := d.db.Collection("playlists").FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc); err != nil || doc.Playlists == nil {
		return map[string][]SavedTrack{}
	}
	return doc.Playlists
}

func (d *Database) SavePlaylists(ctx context.Context, chatID int64, playlists map[string][]SavedTrack) error {
	_, err := d.db.Collection("playlists").UpdateOne(
		ctx,
		bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"playlists": playlists}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

// Song Cache (Telegram CACHE_ID index)

func (d *Database) GetSongCache(ctx context.Context, key string) (*SongCacheEntry, error) {
	var entry SongCacheEntry
	err := d.db.Collection("songcache").FindOne(ctx, bson.M{"_id": key}).Decode(&entry)
	if err != nil {
		return nil, err
	}
	return &entry, nil
}

func (d *Database) PutSongCache(ctx context.Context, entry SongCacheEntry) error {
	_, err := d.db.Collection("songcache").UpdateOne(
		ctx,
		bson.M{"_id": entry.ID},
		bson.M{"$set": bson.M{
			"file_id":    entry.FileID,
			"message_id": entry.MessageID,
			"ext":        entry.Ext,
		}},
		options.UpdateOne().SetUpsert(true),
	)
	return err
}

func (d *Database) UpdateSongCacheFileID(ctx context.Context, key, fileID string) {
	_, _ = d.db.Collection("songcache").UpdateOne(
		ctx,
		bson.M{"_id": key},
		bson.M{"$set": bson.M{"file_id": fileID}},
	)
}

func (d *Database) DeleteSongCache(ctx context.Context, key string) {
	_, _ = d.db.Collection("songcache").DeleteOne(ctx, bson.M{"_id": key})
}
