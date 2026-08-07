//go:build matrix
// +build matrix

package poster

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/sqlstatestore"
	_ "modernc.org/sqlite"

	"textaday/internal/model"
)

type MatrixPoster struct {
	client         *mautrix.Client
	cryptoHelper   *matrixCryptoHelper
	crypto         *crypto.OlmMachine
	stateStore     *sqlstatestore.SQLStateStore
	cryptoStore    *crypto.SQLCryptoStore
	db             *dbutil.Database
	logger         *log.Logger
	managementRoom string
	commandHandler func(context.Context, string) (string, error)
	dmHandler      func(context.Context, string, string) (string, error)
	dmRoomHandler  func(string, string)
	publicAdmins   []id.UserID
	dmAdmins       map[id.UserID]struct{}

	mu          sync.Mutex
	roomNames   map[id.RoomID]string
	roomAliases map[id.RoomID]string
	spaceIDs    map[string]string
	roomIDs     map[string]string
	dmUsers     map[id.RoomID]string

	startOnce sync.Once
	stopOnce  sync.Once
	syncCtx   context.Context
	syncStop  context.CancelFunc
	syncDone  chan struct{}
}

func NewMatrixPoster(ctx context.Context, homeserver, accessToken, userID, pickleKey, managementRoom, dataDir string, logger *log.Logger) (*MatrixPoster, error) {
	if logger == nil {
		logger = log.New(os.Stdout, "textaday: ", log.LstdFlags|log.LUTC)
	}
	if strings.TrimSpace(homeserver) == "" {
		return nil, fmt.Errorf("matrix homeserver is required")
	}
	if strings.TrimSpace(accessToken) == "" {
		return nil, fmt.Errorf("matrix access token is required")
	}
	if strings.TrimSpace(userID) == "" {
		return nil, fmt.Errorf("matrix user id is required")
	}
	if strings.TrimSpace(pickleKey) == "" {
		return nil, fmt.Errorf("matrix crypto pickle key is required")
	}
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "data"
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}

	client, err := mautrix.NewClient(homeserver, id.UserID(userID), accessToken)
	if err != nil {
		return nil, err
	}

	if client.Syncer == nil {
		client.Syncer = mautrix.NewDefaultSyncer()
	}

	resp, err := client.Whoami(ctx)
	if err != nil {
		return nil, err
	}
	if resp.UserID != "" {
		client.UserID = resp.UserID
	}
	if resp.DeviceID == "" {
		return nil, fmt.Errorf("matrix whoami returned no device id")
	}
	client.DeviceID = resp.DeviceID

	dbPath := filepath.Join(dataDir, "matrix.db")
	rawDB, err := sql.Open("sqlite", sqliteDSN(dbPath))
	if err != nil {
		return nil, err
	}
	rawDB.SetMaxOpenConns(1)
	if err := rawDB.PingContext(ctx); err != nil {
		rawDB.Close()
		return nil, err
	}

	db, err := dbutil.NewWithDB(rawDB, "sqlite")
	if err != nil {
		rawDB.Close()
		return nil, err
	}
	zeroLog := zerolog.New(os.Stdout).Level(zerolog.WarnLevel)
	dbLogger := dbutil.ZeroLoggerPtr(&zeroLog)
	stateStore := sqlstatestore.NewSQLStateStore(db, dbLogger, false)
	cryptoStore := crypto.NewSQLCryptoStore(db, dbLogger, string(client.UserID), client.DeviceID, []byte(pickleKey))
	if err := stateStore.Database.Upgrade(ctx); err != nil {
		rawDB.Close()
		return nil, err
	}
	if err := cryptoStore.DB.Upgrade(ctx); err != nil {
		rawDB.Close()
		return nil, err
	}
	machine := crypto.NewOlmMachine(client, &zeroLog, cryptoStore, stateStore)
	client.StateStore = stateStore
	client.Store = cryptoStore
	helper := &matrixCryptoHelper{machine: machine}
	client.Crypto = helper

	poster := &MatrixPoster{
		client:         client,
		cryptoHelper:   helper,
		crypto:         machine,
		stateStore:     stateStore,
		cryptoStore:    cryptoStore,
		db:             db,
		logger:         logger,
		managementRoom: strings.TrimSpace(managementRoom),
		roomNames:      map[id.RoomID]string{},
		roomAliases:    map[id.RoomID]string{},
		spaceIDs:       map[string]string{},
		roomIDs:        map[string]string{},
		dmUsers:        map[id.RoomID]string{},
		dmAdmins:       map[id.UserID]struct{}{},
	}

	return poster, nil
}

func (p *MatrixPoster) Start(ctx context.Context) error {
	var startErr error
	p.startOnce.Do(func() {
		if p == nil || p.client == nil || p.crypto == nil {
			startErr = fmt.Errorf("matrix poster is not initialized")
			return
		}
		if err := p.crypto.Load(ctx); err != nil {
			startErr = err
			return
		}
		if err := p.crypto.ShareKeys(ctx, 0); err != nil {
			p.logger.Printf("matrix key upload: %v", err)
		}
		syncer, ok := p.client.Syncer.(mautrix.ExtensibleSyncer)
		if !ok {
			startErr = fmt.Errorf("matrix syncer does not support event hooks")
			return
		}
		syncer.OnSync(p.client.DontProcessOldEvents)
		syncer.OnEvent(p.client.StateStoreSyncHandler)
		syncer.OnSync(p.crypto.ProcessSyncResponse)
		syncer.OnEventType(event.StateRoomName, p.handleRoomNameEvent)
		syncer.OnEventType(event.StateCanonicalAlias, p.handleRoomAliasEvent)
		syncer.OnEventType(event.EventMessage, p.handleMessageEvent)

		p.syncCtx, p.syncStop = context.WithCancel(ctx)
		p.syncDone = make(chan struct{})
		go p.runSyncLoop()
	})
	return startErr
}

func (p *MatrixPoster) runSyncLoop() {
	defer func() {
		if p.syncDone != nil {
			close(p.syncDone)
		}
	}()
	if p.syncCtx == nil || p.client == nil {
		return
	}
	for {
		if err := p.client.SyncWithContext(p.syncCtx); err != nil && !errors.Is(err, context.Canceled) {
			p.logger.Printf("matrix sync stopped: %v", err)
		}
		if p.syncCtx.Err() != nil {
			return
		}
		time.Sleep(10 * time.Second)
	}
}

func (p *MatrixPoster) Close() error {
	if p == nil {
		return nil
	}
	p.stopOnce.Do(func() {
		if p.syncStop != nil {
			p.syncStop()
		}
		if p.client != nil {
			p.client.StopSync()
		}
		if p.crypto != nil {
			p.crypto.Destroy()
		}
		if p.db != nil {
			_ = p.db.Close()
		}
		if p.syncDone != nil {
			<-p.syncDone
		}
	})
	return nil
}

func (p *MatrixPoster) EnsureSpace(ctx context.Context, name, displayName string) (string, error) {
	if name == "" {
		return "", fmt.Errorf("space name is required")
	}
	if displayName == "" {
		displayName = name
	}
	p.mu.Lock()
	id, cached := p.spaceIDs[name]
	p.mu.Unlock()
	if cached {
		if err := p.reconcilePublicSpace(ctx, id, p.publicAlias("space-"+name), displayName); err != nil {
			if !errors.Is(err, mautrix.MNotFound) {
				return "", err
			}
			p.mu.Lock()
			delete(p.spaceIDs, name)
			p.mu.Unlock()
		} else {
			return id, nil
		}
	}
	alias := p.publicAlias("space-" + name)
	if resolved, err := p.client.ResolveAlias(ctx, alias); err == nil {
		roomID := resolved.RoomID.String()
		if err := p.reconcilePublicSpace(ctx, roomID, alias, displayName); err != nil {
			if !errors.Is(err, mautrix.MNotFound) {
				return "", err
			}
			if _, deleteErr := p.client.DeleteAlias(ctx, alias); deleteErr != nil && !errors.Is(deleteErr, mautrix.MNotFound) {
				return "", fmt.Errorf("remove stale public space alias %s: %w", alias, deleteErr)
			}
		} else {
			p.mu.Lock()
			p.spaceIDs[name] = roomID
			p.mu.Unlock()
			return roomID, nil
		}
	}
	roomID, err := p.client.CreateRoom(ctx, p.publicRoomRequest(displayName, "m.space", publicAliasLocalpart(alias)))
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	p.spaceIDs[name] = roomID.RoomID.String()
	p.mu.Unlock()
	if _, err := p.client.SendStateEvent(ctx, roomID.RoomID, event.StateCanonicalAlias, "", &event.CanonicalAliasEventContent{Alias: alias}); err != nil {
		return "", err
	}
	return roomID.RoomID.String(), nil
}

func (p *MatrixPoster) ReconcilePublicSpace(ctx context.Context, roomID, name, displayName string) error {
	if roomID == "" || name == "" {
		return fmt.Errorf("public space id and name are required")
	}
	if displayName == "" {
		displayName = name
	}
	return p.reconcilePublicSpace(ctx, roomID, p.publicAlias("space-"+name), displayName)
}

func (p *MatrixPoster) reconcilePublicSpace(ctx context.Context, roomID string, alias id.RoomAlias, displayName string) error {
	if err := p.reconcilePublicRoom(ctx, roomID, alias); err != nil {
		return err
	}
	if _, err := p.client.SendStateEvent(ctx, id.RoomID(roomID), event.StateRoomName, "", &event.RoomNameEventContent{Name: displayName}); err != nil {
		return fmt.Errorf("set public space name: %w", err)
	}
	return nil
}

func (p *MatrixPoster) EnsureRoom(ctx context.Context, spec model.StreamSpec) (string, error) {
	if spec.Room.RoomID != "" {
		if spec.Kind == model.StreamKindPublic {
			if err := p.reconcilePublicRoom(ctx, spec.Room.RoomID, p.publicAlias(spec.ID)); err != nil {
				return "", err
			}
		}
		return spec.Room.RoomID, nil
	}
	p.mu.Lock()
	if id, ok := p.roomIDs[spec.ID]; ok {
		p.mu.Unlock()
		if spec.Kind == model.StreamKindPublic {
			if err := p.reconcilePublicRoom(ctx, id, p.publicAlias(spec.ID)); err != nil {
				return "", err
			}
		}
		return id, nil
	}
	p.mu.Unlock()

	preset := "private_chat"
	visibility := "private"
	if spec.Kind == model.StreamKindPublic {
		preset = "public_chat"
		visibility = "public"
	}
	alias := ""
	if spec.Kind == model.StreamKindPublic {
		alias = publicAliasLocalpart(p.publicAlias(spec.ID))
	}
	request := &mautrix.ReqCreateRoom{
		Name:            spec.Room.Name,
		Topic:           spec.Room.Topic,
		Preset:          preset,
		Visibility:      visibility,
		RoomAliasName:   alias,
		CreationContent: map[string]any{"type": "m.room"},
		InitialState: []*event.Event{{
			Type:      event.StateEncryption,
			StateKey:  stringPtr(""),
			Content:   event.Content{Parsed: &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}},
			Timestamp: 0,
		}},
	}
	if spec.Kind == model.StreamKindPublic {
		request.Visibility = "public"
		request.Preset = "public_chat"
		request.PowerLevelOverride = p.publicPowerLevels()
	}
	roomID, err := p.client.CreateRoom(ctx, request)
	if err != nil {
		return "", err
	}
	result := roomID.RoomID.String()
	p.mu.Lock()
	p.roomIDs[spec.ID] = result
	if alias != "" {
		p.roomAliases[roomID.RoomID] = alias
	}
	p.mu.Unlock()
	if spec.Kind == model.StreamKindPublic {
		if _, err := p.client.SendStateEvent(ctx, roomID.RoomID, event.StateCanonicalAlias, "", &event.CanonicalAliasEventContent{Alias: p.publicAlias(spec.ID)}); err != nil {
			return "", fmt.Errorf("set canonical alias for %s: %w", spec.ID, err)
		}
	}
	return result, nil
}

func (p *MatrixPoster) publicAlias(seed string) id.RoomAlias {
	localpart := make([]rune, 0, len(seed))
	separator := false
	for _, char := range strings.ToLower(seed) {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '.' || char == '_' || char == '=' || char == '-' || unicode.IsLetter(char) || unicode.IsDigit(char) {
			localpart = append(localpart, char)
			separator = false
		} else if !separator && len(localpart) > 0 {
			localpart = append(localpart, '-')
			separator = true
		}
	}
	value := strings.Trim(string(localpart), "-._")
	if value == "" {
		value = "textaday"
	}
	return id.RoomAlias("#" + value + ":" + p.client.UserID.Homeserver())
}

func publicAliasLocalpart(alias id.RoomAlias) string {
	value := strings.TrimPrefix(string(alias), "#")
	if index := strings.LastIndexByte(value, ':'); index >= 0 {
		value = value[:index]
	}
	return value
}

func (p *MatrixPoster) reconcilePublicRoom(ctx context.Context, roomID string, alias id.RoomAlias) error {
	room := id.RoomID(roomID)
	resolved, err := p.client.ResolveAlias(ctx, alias)
	if err != nil {
		if _, err = p.client.CreateAlias(ctx, alias, room); err != nil {
			return fmt.Errorf("create public alias %s: %w", alias, err)
		}
	} else if resolved.RoomID != room {
		return fmt.Errorf("public alias %s belongs to %s, expected %s", alias, resolved.RoomID, room)
	}
	if _, err := p.client.SendStateEvent(ctx, room, event.StateCanonicalAlias, "", &event.CanonicalAliasEventContent{Alias: alias}); err != nil {
		return fmt.Errorf("set canonical alias %s: %w", alias, err)
	}

	p.mu.Lock()
	admins := make([]id.UserID, 0, len(p.publicAdmins))
	for _, admin := range p.publicAdmins {
		// Matrix assigns creator power automatically and rejects creator in users.
		if admin != p.client.UserID {
			admins = append(admins, admin)
		}
	}
	p.mu.Unlock()
	if len(admins) == 0 {
		return nil
	}
	levels := &event.PowerLevelsEventContent{}
	if err := p.client.StateEvent(ctx, room, event.StatePowerLevels, "", levels); err != nil {
		return fmt.Errorf("read power levels for %s: %w", room, err)
	}
	changed := false
	for _, admin := range admins {
		if levels.Users == nil {
			levels.Users = map[id.UserID]int{}
		}
		if levels.Users[admin] < 100 {
			levels.Users[admin] = 100
			changed = true
		}
	}
	if changed {
		if _, err := p.client.SendStateEvent(ctx, room, event.StatePowerLevels, "", levels); err != nil {
			return fmt.Errorf("set public admins for %s: %w", room, err)
		}
	}
	return nil
}

func (p *MatrixPoster) SetPublicAdminUserIDs(userIDs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.publicAdmins = p.publicAdmins[:0]
	for _, userID := range userIDs {
		if strings.TrimSpace(userID) != "" {
			p.publicAdmins = append(p.publicAdmins, id.UserID(userID))
		}
	}
}

func (p *MatrixPoster) SetDMAdminUserIDs(userIDs []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dmAdmins = make(map[id.UserID]struct{}, len(userIDs))
	for _, userID := range userIDs {
		userID = strings.TrimSpace(userID)
		if userID != "" {
			p.dmAdmins[id.UserID(userID)] = struct{}{}
		}
	}
}

func (p *MatrixPoster) publicRoomRequest(name, creationType, alias string) *mautrix.ReqCreateRoom {
	return &mautrix.ReqCreateRoom{Name: name, Topic: name, Visibility: "public", RoomAliasName: alias, Preset: "public_chat", CreationContent: map[string]any{"type": creationType}, PowerLevelOverride: p.publicPowerLevels()}
}

func (p *MatrixPoster) publicPowerLevels() *event.PowerLevelsEventContent {
	p.mu.Lock()
	defer p.mu.Unlock()
	users := make(map[id.UserID]int, len(p.publicAdmins))
	for _, userID := range p.publicAdmins {
		// Matrix assigns creator power automatically and rejects creator in users.
		if userID == p.client.UserID {
			continue
		}
		users[userID] = 100
	}
	return &event.PowerLevelsEventContent{Users: users}
}

func (p *MatrixPoster) AddRoomToSpace(ctx context.Context, spaceID, roomID string) error {
	if spaceID == "" || roomID == "" {
		return fmt.Errorf("space and room ids are required")
	}
	_, err := p.client.SendStateEvent(ctx, id.RoomID(spaceID), event.StateSpaceChild, roomID, &event.SpaceChildEventContent{Via: p.viaServers(), Suggested: true})
	return err
}

func (p *MatrixPoster) RemoveRoomFromSpace(ctx context.Context, spaceID, roomID string) error {
	if spaceID == "" || roomID == "" {
		return fmt.Errorf("space and room ids are required")
	}
	path := p.client.BuildClientURL("rooms", id.RoomID(spaceID), "state", event.StateSpaceChild, roomID)
	_, err := p.client.MakeRequest(ctx, http.MethodDelete, path, nil, nil)
	return err
}

func (p *MatrixPoster) LeaveRoom(ctx context.Context, roomID string) error {
	if roomID == "" {
		return fmt.Errorf("room id is required")
	}
	_, err := p.client.LeaveRoom(ctx, id.RoomID(roomID))
	if err != nil {
		return err
	}
	_, _ = p.client.ForgetRoom(ctx, id.RoomID(roomID))
	return nil
}

func (p *MatrixPoster) InviteUser(ctx context.Context, roomID, userID string) error {
	if roomID == "" || userID == "" {
		return fmt.Errorf("room and user ids are required")
	}
	_, err := p.client.InviteUser(ctx, id.RoomID(roomID), &mautrix.ReqInviteUser{UserID: id.UserID(userID)})
	return err
}

func (p *MatrixPoster) InviteUserToSpace(ctx context.Context, spaceID, userID string) error {
	if spaceID == "" || userID == "" {
		return fmt.Errorf("space and user ids are required")
	}
	_, err := p.client.InviteUser(ctx, id.RoomID(spaceID), &mautrix.ReqInviteUser{UserID: id.UserID(userID)})
	return err
}

func (p *MatrixPoster) UserInRoom(ctx context.Context, roomID, userID string) (bool, error) {
	if roomID == "" || userID == "" {
		return false, fmt.Errorf("room and user ids are required")
	}
	members, err := p.client.JoinedMembers(ctx, id.RoomID(roomID))
	if err != nil {
		return false, err
	}
	_, ok := members.Joined[id.UserID(userID)]
	return ok, nil
}

func (p *MatrixPoster) EnsureDMRoom(ctx context.Context, userID string) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("user id is required")
	}
	room, err := p.client.CreateRoom(ctx, &mautrix.ReqCreateRoom{
		Name:       "Text-a-day with " + userID,
		Preset:     "private_chat",
		Visibility: "private",
		Invite:     []id.UserID{id.UserID(userID)},
		IsDirect:   true,
		InitialState: []*event.Event{{
			Type:     event.StateEncryption,
			StateKey: stringPtr(""),
			Content:  event.Content{Parsed: &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}},
		}},
	})
	if err != nil {
		return "", err
	}
	roomID := room.RoomID.String()
	p.mu.Lock()
	p.dmUsers[room.RoomID] = userID
	if p.dmRoomHandler != nil {
		p.dmRoomHandler(string(room.RoomID), userID)
	}
	p.mu.Unlock()
	return roomID, nil
}

func (p *MatrixPoster) RegisterDMRoom(roomID, userID string) {
	if roomID == "" || userID == "" {
		return
	}
	p.mu.Lock()
	p.dmUsers[id.RoomID(roomID)] = userID
	p.mu.Unlock()
}

func (p *MatrixPoster) SetDMRoomHandler(handler func(string, string)) {
	p.mu.Lock()
	p.dmRoomHandler = handler
	p.mu.Unlock()
}

func (p *MatrixPoster) Post(ctx context.Context, post model.Post) error {
	body := strings.TrimSpace(post.Body)
	if body == "" {
		body = strings.TrimSpace(strings.Join(append([]string{post.Title}, post.Messages...), "\n\n"))
	}
	if body == "" {
		return nil
	}
	_, err := p.client.SendText(ctx, id.RoomID(post.RoomID), body)
	return err
}

func (p *MatrixPoster) PostMessages(ctx context.Context, roomID string, messages []string) error {
	for _, message := range messages {
		body := strings.TrimSpace(message)
		if body == "" {
			continue
		}
		if _, err := p.client.SendText(ctx, id.RoomID(roomID), body); err != nil {
			return err
		}
	}
	return nil
}

func (p *MatrixPoster) SetCommandHandler(handler func(context.Context, string) (string, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commandHandler = handler
}

func (p *MatrixPoster) SetDMCommandHandler(handler func(context.Context, string, string) (string, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dmHandler = handler
}

func (p *MatrixPoster) handleRoomNameEvent(ctx context.Context, evt *event.Event) {
	if evt == nil || evt.RoomID == "" {
		return
	}
	content, ok := evt.Content.Parsed.(*event.RoomNameEventContent)
	if !ok || content == nil {
		return
	}
	p.mu.Lock()
	p.roomNames[evt.RoomID] = strings.TrimSpace(content.Name)
	p.mu.Unlock()
}

func (p *MatrixPoster) handleRoomAliasEvent(ctx context.Context, evt *event.Event) {
	if evt == nil || evt.RoomID == "" {
		return
	}
	content, ok := evt.Content.Parsed.(*event.CanonicalAliasEventContent)
	if !ok || content == nil {
		return
	}
	p.mu.Lock()
	if content.Alias != "" {
		p.roomAliases[evt.RoomID] = string(content.Alias)
	}
	p.mu.Unlock()
}

func (p *MatrixPoster) handleMessageEvent(ctx context.Context, evt *event.Event) {
	if evt == nil || evt.RoomID == "" || evt.Sender == p.client.UserID {
		return
	}
	content, ok := evt.Content.Parsed.(*event.MessageEventContent)
	if !ok || content == nil {
		return
	}
	body := strings.TrimSpace(content.Body)
	if body == "" {
		return
	}
	p.mu.Lock()
	handler := p.commandHandler
	dmHandler := p.dmHandler
	dmUser, isDM := p.dmUsers[evt.RoomID]
	_, isDMAdmin := p.dmAdmins[id.UserID(dmUser)]
	p.mu.Unlock()
	if p.matchesManagementRoom(evt.RoomID) && handler != nil {
		output, err := handler(ctx, body)
		p.sendCommandReply(ctx, evt.RoomID, output, err)
		return
	}
	if isDMAdmin && handler != nil {
		output, err := handler(ctx, body)
		p.sendCommandReply(ctx, evt.RoomID, output, err)
		return
	}
	if !isDM || dmHandler == nil {
		return
	}
	output, err := dmHandler(ctx, dmUser, body)
	p.sendCommandReply(ctx, evt.RoomID, output, err)
}

func (p *MatrixPoster) sendCommandReply(ctx context.Context, roomID id.RoomID, output string, err error) {
	if err != nil {
		output = err.Error()
	}
	output = strings.TrimSpace(output)
	if output == "" {
		return
	}
	if _, err := p.client.SendText(ctx, roomID, output); err != nil {
		p.logger.Printf("matrix command reply failed: %v", err)
	}
}

func (p *MatrixPoster) matchesManagementRoom(roomID id.RoomID) bool {
	if p == nil {
		return false
	}
	configured := strings.TrimSpace(p.managementRoom)
	if configured == "" {
		return true
	}
	if string(roomID) == configured {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if name, ok := p.roomNames[roomID]; ok && strings.EqualFold(name, configured) {
		return true
	}
	if alias, ok := p.roomAliases[roomID]; ok && alias == configured {
		return true
	}
	return false
}

func (p *MatrixPoster) viaServers() []string {
	if p == nil || p.client == nil || p.client.HomeserverURL == nil {
		return nil
	}
	host := strings.TrimSpace(p.client.HomeserverURL.Host)
	if host == "" {
		return nil
	}
	return []string{host}
}

func sqliteDSN(path string) string {
	return "file:" + filepath.ToSlash(path) + "?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
}

func stringPtr(value string) *string {
	return &value
}

type matrixCryptoHelper struct {
	machine *crypto.OlmMachine
}

func (h *matrixCryptoHelper) Encrypt(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (*event.EncryptedEventContent, error) {
	return h.machine.EncryptMegolmEvent(ctx, roomID, evtType, content)
}

func (h *matrixCryptoHelper) Decrypt(ctx context.Context, evt *event.Event) (*event.Event, error) {
	decrypted, err := h.machine.DecryptMegolmEvent(ctx, evt)
	if err != nil {
		return nil, err
	}
	if decrypted == nil {
		return evt, nil
	}
	return decrypted, nil
}

func (h *matrixCryptoHelper) WaitForSession(ctx context.Context, roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID, timeout time.Duration) bool {
	return h.machine.WaitForSession(ctx, roomID, senderKey, sessionID, timeout)
}

func (h *matrixCryptoHelper) RequestSession(ctx context.Context, roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID, userID id.UserID, deviceID id.DeviceID) {
	_ = h.machine.SendRoomKeyRequest(ctx, roomID, senderKey, sessionID, "", map[id.UserID][]id.DeviceID{userID: []id.DeviceID{deviceID}})
}

func (h *matrixCryptoHelper) Init(ctx context.Context) error {
	return h.machine.Load(ctx)
}
