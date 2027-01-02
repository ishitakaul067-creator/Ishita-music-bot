
package store

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func dbName() string {
	if v := os.Getenv("MONGO_DB"); v != "" {
		return v
	}
	return "ishitamusic"
}

type Store struct {
	client            *mongo.Client
	playlists         *mongo.Collection
	broadcastChats    *mongo.Collection
	broadcastState    *mongo.Collection
	broadcastMessages *mongo.Collection
	sayMessages       *mongo.Collection // NEW
	stateBackup       *mongo.Collection
	queueBackups      *mongo.Collection
	cloneBots         *mongo.Collection
	knownUsers        *mongo.Collection
	additionalOwners  *mongo.Collection
	joinBanners       *mongo.Collection
	joinRequests      *mongo.Collection
	chatSafety        *mongo.Collection
	auditLogs         *mongo.Collection
	welcomes          *mongo.Collection
	appSettings       *mongo.Collection
}
func Connect(uri string) (*Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		return nil, err
	}

	if err := client.Ping(ctx, nil); err != nil {
		return nil, err
	}

	db := client.Database(dbName())
	playlists := db.Collection("playlists")

	// Playlist commands are on the hot path. Index the user lookup and the
	// duplicate-check fields so /playlist and Add to Playlist do not scan the
	// entire collection as it grows. These indexes are non-unique to preserve
	// any existing entries, including historical duplicates.
	_, _ = playlists.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "chat_id", Value: 1}, {Key: "song_title", Value: 1}}},
	})

	return &Store{
		client:            client,
		playlists:         playlists,
		broadcastChats:    db.Collection("broadcast"),
		broadcastState:    db.Collection("broadcast_state"),
		broadcastMessages: db.Collection("broadcast_messages"),
		stateBackup:       db.Collection("state_backup"),
		queueBackups:      db.Collection("queue_backups"),
		cloneBots:         db.Collection("clone_bots"),
		knownUsers:        db.Collection("known_users"),
		additionalOwners:  db.Collection("additional_owners"),
		joinBanners:       db.Collection("join_request_banners"),
		joinRequests:      db.Collection("join_requests"),
		chatSafety:        db.Collection("chat_safety_settings"),
		auditLogs:         db.Collection("audit_logs"),
		welcomes:          db.Collection("group_welcomes"),
		appSettings:       db.Collection("app_settings"),
		sayMessages:       db.Collection("say_messages"),
	}, nil
}

// --- Cloned bots ---

type CloneBot struct {
	Token     string `bson:"_id"`
	BotID     int64  `bson:"bot_id"`
	Username  string `bson:"username"`
	OwnerID   int64  `bson:"owner_id"`
	CreatedAt int64  `bson:"created_at"`
}

func (s *Store) SaveCloneBot(ctx context.Context, b CloneBot) error {
	_, err := s.cloneBots.UpdateOne(ctx,
		bson.M{"_id": b.Token},
		bson.M{
			"$set": bson.M{
				"bot_id":   b.BotID,
				"username": b.Username,
				"owner_id": b.OwnerID,
			},
			"$setOnInsert": bson.M{"created_at": b.CreatedAt},
		},
		options.Update().SetUpsert(true),
	)
	return err
}

func (s *Store) GetCloneBot(ctx context.Context, token string) (*CloneBot, error) {
	var b CloneBot
	err := s.cloneBots.FindOne(ctx, bson.M{"_id": token}).Decode(&b)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *Store) ListCloneBots(ctx context.Context) ([]CloneBot, error) {
	cur, err := s.cloneBots.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var out []CloneBot
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) RemoveCloneBot(ctx context.Context, token string) error {
	_, err := s.cloneBots.DeleteOne(ctx, bson.M{"_id": token})
	return err
}

// --- Playlists ---

type PlaylistEntry struct {
	ID        primitive.ObjectID `bson:"_id,omitempty"`
	ChatID    int64              `bson:"chat_id"`
	UserID    int64              `bson:"user_id"`
	SongTitle string             `bson:"song_title"`
	URL       string             `bson:"url"`
	Duration  string             `bson:"duration"`
	Timestamp float64            `bson:"timestamp"`
}

func (s *Store) AddToPlaylist(ctx context.Context, e PlaylistEntry) (bool, error) {
	existing := s.playlists.FindOne(ctx, bson.M{
		"chat_id":    e.ChatID,
		"user_id":    e.UserID,
		"song_title": e.SongTitle,
	})
	if existing.Err() == nil {
		return false, nil
	}

	e.Timestamp = float64(time.Now().Unix())
	_, err := s.playlists.InsertOne(ctx, e)
	return err == nil, err
}

// CountPlaylist returns the number of saved entries for a Telegram user.
func (s *Store) CountPlaylist(ctx context.Context, userID int64) (int64, error) {
	return s.playlists.CountDocuments(ctx, bson.M{"user_id": userID})
}

// TransferPlaylist moves all saved entries from one Telegram user ID to another.
// It intentionally keeps each entry's original chat ID, title, URL and timestamp.
func (s *Store) TransferPlaylist(ctx context.Context, fromUserID, toUserID int64) (int64, error) {
	result, err := s.playlists.UpdateMany(
		ctx,
		bson.M{"user_id": fromUserID},
		bson.M{"$set": bson.M{"user_id": toUserID}},
	)
	if err != nil {
		return 0, err
	}
	return result.ModifiedCount, nil
}

func (s *Store) ListPlaylist(ctx context.Context, userID int64) ([]PlaylistEntry, error) {
	cur, err := s.playlists.Find(ctx, bson.M{"user_id": userID})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var out []PlaylistEntry
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) RemoveFromPlaylist(ctx context.Context, id primitive.ObjectID) error {
	_, err := s.playlists.DeleteOne(ctx, bson.M{"_id": id})
	return err
}

func (s *Store) GetPlaylistEntry(ctx context.Context, id primitive.ObjectID) (*PlaylistEntry, error) {
	var e PlaylistEntry
	if err := s.playlists.FindOne(ctx, bson.M{"_id": id}).Decode(&e); err != nil {
		return nil, err
	}
	return &e, nil
}

// --- Premium users ---

func (s *Store) LoadPremiumUsers(ctx context.Context) (map[int64]bool, error) {
	var doc struct {
		State struct {
			PremiumUsers map[string]any `bson:"premium_users"`
		} `bson:"state"`
	}

	err := s.stateBackup.FindOne(ctx, bson.M{"_id": "singleton"}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return map[int64]bool{}, nil
	}
	if err != nil {
		return nil, err
	}

	out := make(map[int64]bool, len(doc.State.PremiumUsers))
	for k := range doc.State.PremiumUsers {
		if id, err := strconv.ParseInt(k, 10, 64); err == nil {
			out[id] = true
		}
	}
	return out, nil
}

func (s *Store) SavePremiumUser(ctx context.Context, userID, addedBy int64) error {
	key := strconv.FormatInt(userID, 10)
	_, err := s.stateBackup.UpdateOne(ctx,
		bson.M{"_id": "singleton"},
		bson.M{"$set": bson.M{
			"state.premium_users." + key: bson.M{
				"added_by":  addedBy,
				"timestamp": time.Now().Unix(),
			},
		}},
		options.Update().SetUpsert(true),
	)
	return err
}

func (s *Store) RemovePremiumUser(ctx context.Context, userID int64) error {
	key := strconv.FormatInt(userID, 10)

	_, err := s.stateBackup.UpdateOne(
		ctx,
		bson.M{"_id": "singleton"},
		bson.M{
			"$unset": bson.M{
				"state.premium_users." + key: "",
			},
		},
	)
	return err
}

func (s *Store) ListPremiumUsers(ctx context.Context) ([]int64, error) {
	users, err := s.LoadPremiumUsers(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]int64, 0, len(users))
	for id := range users {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool {
		return ids[i] < ids[j]
	})

	return ids, nil
}
// --- Broadcast chat registry ---

func chatIDForms(chatID int64) []any {
	return []any{chatID, int32(chatID), strconv.FormatInt(chatID, 10)}
}

func (s *Store) RegisterBroadcastChat(ctx context.Context, chatID int64, kind string) error {
	existing := s.broadcastChats.FindOne(ctx, bson.M{
		"chat_id": bson.M{"$in": chatIDForms(chatID)},
	})
	if existing.Err() == nil {
		return nil
	}
	_, err := s.broadcastChats.InsertOne(ctx, bson.M{
		"chat_id": chatID,
		"type":    kind,
	})
	return err
}

func (s *Store) ListBroadcastChats(ctx context.Context) ([]int64, error) {
	// Include every registered chat (groups and private chats). Older
	// versions filtered out positive IDs, which are Telegram private-user chats.
	cur, err := s.broadcastChats.Find(ctx, bson.M{},
		options.Find().SetProjection(bson.M{"chat_id": 1}),
	)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	out := make([]int64, 0)
	seen := make(map[int64]bool)
	for cur.Next(ctx) {
		id, ok := decodeChatID(cur.Current.Lookup("chat_id"))
		if !ok || id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if err := cur.Err(); err != nil {
		return nil, err
	}

	// Also include all known private users, including users saved by /start
	// even if an older build did not register them in the broadcast collection.
	// known_users is also updated for messages inside groups. Only add a
	// user as a private broadcast recipient when their recorded chat_id is
	// their own user_id (a private chat); group-member IDs are not DM targets.
	users, err := s.knownUsers.Find(ctx, bson.M{},
		options.Find().SetProjection(bson.M{"user_id": 1, "chat_id": 1}),
	)
	if err != nil {
		return nil, err
	}
	defer users.Close(ctx)
	for users.Next(ctx) {
		id, ok := decodeChatID(users.Current.Lookup("user_id"))
		chatID, chatOK := decodeChatID(users.Current.Lookup("chat_id"))
		if !ok || !chatOK || id <= 0 || chatID != id || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if err := users.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeChatID(v bson.RawValue) (int64, bool) {
	switch v.Type {
	case bsontype.Int64:
		return v.Int64(), true
	case bsontype.Int32:
		return int64(v.Int32()), true
	case bsontype.Double:
		return int64(v.Double()), true
	case bsontype.String:
		id, err := strconv.ParseInt(strings.TrimSpace(v.StringValue()), 10, 64)
		return id, err == nil
	default:
		return 0, false
	}
}

func (s *Store) RemoveBroadcastChat(ctx context.Context, chatID int64) error {
	_, err := s.broadcastChats.DeleteMany(ctx, bson.M{
		"chat_id": bson.M{"$in": chatIDForms(chatID)},
	})
	return err
}

// --- Broadcast state ---

func (s *Store) PersistBroadcastState(ctx context.Context, state bson.M) error {
	state["_id"] = "current"
	_, err := s.broadcastState.ReplaceOne(
		ctx,
		bson.M{"_id": "current"},
		state,
		options.Replace().SetUpsert(true),
	)
	return err
}

func (s *Store) ClearBroadcastState(ctx context.Context) error {
	_, err := s.broadcastState.DeleteOne(ctx, bson.M{"_id": "current"})
	return err
}

// --- Queue persistence ---

type SavedQueue struct {
	ChatID  int64       `bson:"chat_id"`
	Songs   []SavedSong `bson:"songs"`
	SavedAt int64       `bson:"saved_at"`
}

type SavedSong struct {
	Title         string `bson:"title"`
	URL           string `bson:"url"`
	Duration      string `bson:"duration"`
	Thumbnail     string `bson:"thumbnail"`
	Query         string `bson:"query"`
	RequesterID   int64  `bson:"requester_id"`
	RequesterName string `bson:"requester_name"`
}

func (s *Store) SaveQueues(ctx context.Context, queues []SavedQueue) error {
	if _, err := s.queueBackups.DeleteMany(ctx, bson.M{}); err != nil {
		return err
	}
	if len(queues) == 0 {
		return nil
	}

	now := time.Now().Unix()
	docs := make([]any, 0, len(queues))

	for _, q := range queues {
		if len(q.Songs) == 0 {
			continue
		}
		q.SavedAt = now
		docs = append(docs, q)
	}

	if len(docs) == 0 {
		return nil
	}
	_, err := s.queueBackups.InsertMany(ctx, docs)
	return err
}

func (s *Store) LoadQueues(ctx context.Context) ([]SavedQueue, error) {
	cur, err := s.queueBackups.Find(ctx, bson.M{})
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var out []SavedQueue
	if err := cur.All(ctx, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) ClearQueues(ctx context.Context) error {
	_, err := s.queueBackups.DeleteMany(ctx, bson.M{})
	return err
}


// --- Last broadcast message tracking ---

type BroadcastMessageRef struct {
	ChatID    int64 `bson:"chat_id"`
	MessageID int   `bson:"message_id"`
}

func (s *Store) BeginBroadcastCampaign(ctx context.Context, campaignID string) error {
	_, err := s.broadcastMessages.ReplaceOne(
		ctx,
		bson.M{"_id": "last"},
		bson.M{
			"_id":         "last",
			"campaign_id": campaignID,
			"messages":    []BroadcastMessageRef{},
			"started_at":  time.Now().Unix(),
		},
		options.Replace().SetUpsert(true),
	)
	return err
}

func (s *Store) SaveBroadcastMessage(ctx context.Context, campaignID string, ref BroadcastMessageRef) error {
	_, err := s.broadcastMessages.UpdateOne(
		ctx,
		bson.M{"_id": "last", "campaign_id": campaignID},
		bson.M{"$push": bson.M{"messages": ref}},
	)
	return err
}

func (s *Store) GetLastBroadcastMessages(ctx context.Context) ([]BroadcastMessageRef, error) {
	var doc struct {
		Messages []BroadcastMessageRef `bson:"messages"`
	}

	err := s.broadcastMessages.FindOne(ctx, bson.M{"_id": "last"}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.Messages, nil
}

func (s *Store) ClearLastBroadcastCampaign(ctx context.Context) error {
	_, err := s.broadcastMessages.DeleteOne(ctx, bson.M{"_id": "last"})
	return err
}

// --- Known users for /say ---

type KnownUser struct {
	UserID    int64  `bson:"user_id"`
	FirstName string `bson:"first_name"`
	LastName  string `bson:"last_name"`
	Username  string `bson:"username"`
}

func (s *Store) SaveKnownUser(
	ctx context.Context,
	userID int64,
	chatID int64,
	firstName string,
	lastName string,
	username string,
) error {
	username = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(username, "@")))

	_, err := s.knownUsers.UpdateOne(
		ctx,
		bson.M{"user_id": userID},
		bson.M{"$set": bson.M{
			"user_id":    userID,
			"chat_id":    chatID,
			"first_name": firstName,
			"last_name":  lastName,
			"username":   username,
			"updated_at": time.Now().Unix(),
		}},
		options.Update().SetUpsert(true),
	)
	return err
}

func (s *Store) CountKnownUsers(ctx context.Context) (int64, error) {
	return s.knownUsers.CountDocuments(ctx, bson.M{})
}

func (s *Store) ListKnownUsers(ctx context.Context, skip, limit int64) ([]KnownUser, error) {
	opts := options.Find().
		SetSort(bson.D{{Key: "updated_at", Value: -1}}).
		SetSkip(skip).
		SetLimit(limit)

	cur, err := s.knownUsers.Find(ctx, bson.M{}, opts)
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)

	var users []KnownUser
	if err := cur.All(ctx, &users); err != nil {
		return nil, err
	}
	return users, nil
}

func (s *Store) FindKnownUserByUsername(ctx context.Context, username string) (int64, error) {
	username = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(username, "@")))

	var doc struct {
		UserID int64 `bson:"user_id"`
	}

	err := s.knownUsers.FindOne(ctx, bson.M{"username": username}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return 0, fmt.Errorf("user not found")
		}
		return 0, err
	}

	return doc.UserID, nil
}

func (s *Store) FindKnownUserByID(ctx context.Context, userID int64) (*KnownUser, error) {
    var user KnownUser

    err := s.knownUsers.FindOne(
        ctx,
        bson.M{"user_id": userID},
    ).Decode(&user)

    if err == mongo.ErrNoDocuments {
        return nil, nil
    }
    if err != nil {
        return nil, err
    }

    return &user, nil
}


// --- Last /say message tracking ---

type SayMessageRef struct {
	ChatID    int64 `bson:"chat_id"`
	MessageID int   `bson:"message_id"`
}

func (s *Store) BeginSayCampaign(ctx context.Context, campaignID string) error {
	_, err := s.sayMessages.ReplaceOne(
		ctx,
		bson.M{"_id": "last"},
		bson.M{
			"_id":         "last",
			"campaign_id": campaignID,
			"messages":    []SayMessageRef{},
			"started_at":  time.Now().Unix(),
		},
		options.Replace().SetUpsert(true),
	)
	return err
}

func (s *Store) SaveSayMessage(ctx context.Context, campaignID string, ref SayMessageRef) error {
	_, err := s.sayMessages.UpdateOne(
		ctx,
		bson.M{"_id": "last", "campaign_id": campaignID},
		bson.M{"$push": bson.M{"messages": ref}},
	)
	return err
}

func (s *Store) GetLastSayMessages(ctx context.Context) ([]SayMessageRef, error) {
	var doc struct {
		Messages []SayMessageRef `bson:"messages"`
	}

	err := s.sayMessages.FindOne(ctx, bson.M{"_id": "last"}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.Messages, nil
}

func (s *Store) ClearLastSayCampaign(ctx context.Context) error {
	_, err := s.sayMessages.DeleteOne(ctx, bson.M{"_id": "last"})
	return err
}
type OwnerPermissions struct {
    Moderation   bool `bson:"moderation"`
    Say          bool `bson:"say"`
    Broadcast    bool `bson:"broadcast"`
    Premium      bool `bson:"premium"`
    Clones       bool `bson:"clones"`
    Live         bool `bson:"live"`
    Maintenance  bool `bson:"maintenance"`
    Stats        bool `bson:"stats"`
    ManageOwners bool `bson:"manage_owners"`
}

type AdditionalOwner struct {
    UserID      int64            `bson:"user_id"`
    Username    string           `bson:"username,omitempty"`
    FirstName   string           `bson:"first_name,omitempty"`
    Permissions OwnerPermissions `bson:"permissions"`
    AddedBy     int64            `bson:"added_by"`
    AddedAt     time.Time        `bson:"added_at"`
}


// --- Additional owners ---

func (s *Store) SaveAdditionalOwner(ctx context.Context, owner AdditionalOwner) error {
	if owner.AddedAt.IsZero() {
		owner.AddedAt = time.Now()
	}

	_, err := s.additionalOwners.ReplaceOne(
		ctx,
		bson.M{"user_id": owner.UserID},
		owner,
		options.Replace().SetUpsert(true),
	)
	return err
}

func (s *Store) GetAdditionalOwner(ctx context.Context, userID int64) (*AdditionalOwner, error) {
    var owner AdditionalOwner

    err := s.additionalOwners.FindOne(
        ctx,
        bson.M{"user_id": userID},
    ).Decode(&owner)

    if err == mongo.ErrNoDocuments {
        return nil, nil
    }
    if err != nil {
        return nil, err
    }

    return &owner, nil
}

func (s *Store) RemoveAdditionalOwner(ctx context.Context, userID int64) error {
    _, err := s.additionalOwners.DeleteOne(
        ctx,
        bson.M{"user_id": userID},
    )
    return err
}

func (s *Store) ListAdditionalOwners(ctx context.Context) ([]AdditionalOwner, error) {
    cursor, err := s.additionalOwners.Find(ctx, bson.M{})
    if err != nil {
        return nil, err
    }
    defer cursor.Close(ctx)

    var owners []AdditionalOwner
    if err := cursor.All(ctx, &owners); err != nil {
        return nil, err
    }

    return owners, nil
}



// --- Join-request welcome banners and verification tokens ---

type JoinRequestRecord struct {
	Token      string `bson:"_id"`
	ChatID     int64  `bson:"chat_id"`
	UserID     int64  `bson:"user_id"`
	UserChatID int64  `bson:"user_chat_id"`
	CreatedAt  int64  `bson:"created_at"`
}

func (s *Store) AddJoinBanner(ctx context.Context, fileID string) error {
	_, err := s.joinBanners.UpdateOne(ctx, bson.M{"_id": fileID},
		bson.M{"$setOnInsert": bson.M{"file_id": fileID, "created_at": time.Now().Unix()}},
		options.Update().SetUpsert(true))
	return err
}

func (s *Store) ListJoinBanners(ctx context.Context) ([]string, error) {
	cur, err := s.joinBanners.Find(ctx, bson.M{}, options.Find().SetProjection(bson.M{"file_id": 1}))
	if err != nil { return nil, err }
	defer cur.Close(ctx)
	var docs []struct { FileID string `bson:"file_id"` }
	if err := cur.All(ctx, &docs); err != nil { return nil, err }
	out := make([]string, 0, len(docs))
	for _, d := range docs { if d.FileID != "" { out = append(out, d.FileID) } }
	return out, nil
}

func (s *Store) ClearJoinBanners(ctx context.Context) (int64, error) {
	result, err := s.joinBanners.DeleteMany(ctx, bson.M{})
	if err != nil { return 0, err }
	return result.DeletedCount, nil
}

func (s *Store) SaveJoinRequest(ctx context.Context, request JoinRequestRecord) error {
	_, err := s.joinRequests.ReplaceOne(ctx, bson.M{"_id": request.Token}, request, options.Replace().SetUpsert(true))
	return err
}

func (s *Store) GetJoinRequest(ctx context.Context, token string) (*JoinRequestRecord, error) {
	var request JoinRequestRecord
	err := s.joinRequests.FindOne(ctx, bson.M{"_id": token}).Decode(&request)
	if err == mongo.ErrNoDocuments { return nil, nil }
	if err != nil { return nil, err }
	return &request, nil
}

func (s *Store) DeleteJoinRequest(ctx context.Context, token string) error {
	_, err := s.joinRequests.DeleteOne(ctx, bson.M{"_id": token})
	return err
}


// --- Per-chat safety settings ---

// NSFW filtering is enabled by default for group chats. A stored false value
// is an explicit admin opt-out; missing records therefore remain protected.
func (s *Store) SetNSFWEnabled(ctx context.Context, chatID int64, enabled bool) error {
	_, err := s.chatSafety.UpdateOne(ctx, bson.M{"_id": chatID},
		bson.M{"$set": bson.M{"nsfw_enabled": enabled, "updated_at": time.Now().Unix()}},
		options.Update().SetUpsert(true))
	return err
}

func (s *Store) GetNSFWEnabled(ctx context.Context, chatID int64) (bool, error) {
	var doc struct {
		Enabled *bool `bson:"nsfw_enabled"`
	}
	err := s.chatSafety.FindOne(ctx, bson.M{"_id": chatID}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	if doc.Enabled == nil {
		return true, nil
	}
	return *doc.Enabled, nil
}


// --- Admin and moderation audit log ---

type AuditEvent struct {
	ActorID   int64  `bson:"actor_id"`
	TargetID  int64  `bson:"target_id,omitempty"`
	ChatID    int64  `bson:"chat_id,omitempty"`
	Action    string `bson:"action"`
	CreatedAt int64  `bson:"created_at"`
}

func (s *Store) LogAuditEvent(ctx context.Context, event AuditEvent) error {
	if event.CreatedAt == 0 {
		event.CreatedAt = time.Now().Unix()
	}
	_, err := s.auditLogs.InsertOne(ctx, event)
	return err
}

func (s *Store) ListAuditEvents(ctx context.Context, limit int64) ([]AuditEvent, error) {
	if limit < 1 || limit > 50 {
		limit = 20
	}
	cur, err := s.auditLogs.Find(ctx, bson.M{}, options.Find().
		SetSort(bson.D{{Key: "created_at", Value: -1}}).
		SetLimit(limit))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var events []AuditEvent
	if err := cur.All(ctx, &events); err != nil {
		return nil, err
	}
	return events, nil
}

 
// --- Restart confirmation ---
// Keep the in-flight Telegram message reference in Mongo because the bot
// process is terminated by Railway before it can send the completion reply.
type RestartNotice struct {
	ChatID    int64 `bson:"chat_id"`
	MessageID int   `bson:"message_id"`
	CreatedAt int64 `bson:"created_at"`
}

func (s *Store) SaveRestartNotice(ctx context.Context, chatID int64, messageID int) error {
	_, err := s.stateBackup.UpdateOne(ctx, bson.M{"_id": "singleton"}, bson.M{
		"$set": bson.M{"state.restart_notice": RestartNotice{
			ChatID: chatID, MessageID: messageID, CreatedAt: time.Now().Unix(),
		}},
	}, options.Update().SetUpsert(true))
	return err
}

func (s *Store) GetRestartNotice(ctx context.Context) (*RestartNotice, error) {
	var doc struct {
		State struct {
			Notice *RestartNotice `bson:"restart_notice"`
		} `bson:"state"`
	}
	err := s.stateBackup.FindOne(ctx, bson.M{"_id": "singleton"}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return doc.State.Notice, nil
}

func (s *Store) ClearRestartNotice(ctx context.Context) error {
	_, err := s.stateBackup.UpdateOne(ctx, bson.M{"_id": "singleton"}, bson.M{
		"$unset": bson.M{"state.restart_notice": ""},
	})
	return err
}


// --- Bot command-panel settings ---

// SetAMCommandCode stores only a SHA-256 digest; the plaintext code is never persisted.
func (s *Store) SetAMCommandCode(ctx context.Context, codeHash string) error {
	_, err := s.appSettings.UpdateOne(ctx, bson.M{"_id": "amcommands"}, bson.M{
		"$set": bson.M{"owner_code_hash": codeHash, "updated_at": time.Now().Unix()},
	}, options.Update().SetUpsert(true))
	return err
}

func (s *Store) GetAMCommandCodeHash(ctx context.Context) (string, error) {
	var doc struct {
		CodeHash string `bson:"owner_code_hash"`
	}
	err := s.appSettings.FindOne(ctx, bson.M{"_id": "amcommands"}).Decode(&doc)
	if err == mongo.ErrNoDocuments {
		return "", nil
	}
	return doc.CodeHash, err
}
