// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build matrix
// +build matrix

package poster

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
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
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/sqlstatestore"
	_ "modernc.org/sqlite"

	"textaday/internal/model"
)

type MatrixPoster struct {
	client               *mautrix.Client
	cryptoHelper         *matrixCryptoHelper
	crypto               *crypto.OlmMachine
	stateStore           *sqlstatestore.SQLStateStore
	cryptoStore          *crypto.SQLCryptoStore
	db                   *dbutil.Database
	logger               *log.Logger
	managementRoom       string
	commandHandler       func(context.Context, string) (string, error)
	commandStreamHandler func(context.Context, string, func(string) error) error
	dmHandler            func(context.Context, string, string) (string, error)
	dmStreamHandler      func(context.Context, string, string, func(string) error) error
	dmRoomHandler        func(string, string)
	httpClient           *http.Client
	publicAdmins         []id.UserID
	dmAdmins             map[id.UserID]struct{}

	mu                   sync.Mutex
	managementMu         sync.Mutex
	managementRoomCached id.RoomID
	roomNames            map[id.RoomID]string
	roomAliases          map[id.RoomID]string
	spaceIDs             map[string]string
	roomIDs              map[string]string
	dmUsers              map[id.RoomID]string
	dmCandidates         map[id.RoomID]id.UserID
	dmJoins              map[id.RoomID]struct{}
	dmRecovery           map[id.RoomID]id.RoomID
	roomKeyRequests      map[string]pendingRoomKeyRequest
	olmRepairMu          sync.Mutex
	lastOlmRepair        time.Time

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
	client.DefaultHTTPRetries = 4
	client.DefaultHTTPBackoff = 2 * time.Second
	client.MaxHTTPBackoff = 30 * time.Second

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
	helper := &matrixCryptoHelper{machine: machine, stateStore: stateStore}
	client.Crypto = helper

	poster := &MatrixPoster{
		client:          client,
		cryptoHelper:    helper,
		crypto:          machine,
		stateStore:      stateStore,
		cryptoStore:     cryptoStore,
		db:              db,
		logger:          logger,
		managementRoom:  strings.TrimSpace(managementRoom),
		roomNames:       map[id.RoomID]string{},
		roomAliases:     map[id.RoomID]string{},
		spaceIDs:        map[string]string{},
		roomIDs:         map[string]string{},
		dmUsers:         map[id.RoomID]string{},
		dmCandidates:    map[id.RoomID]id.UserID{},
		dmJoins:         map[id.RoomID]struct{}{},
		dmRecovery:      map[id.RoomID]id.RoomID{},
		roomKeyRequests: map[string]pendingRoomKeyRequest{},
		dmAdmins:        map[id.UserID]struct{}{},
		httpClient:      &http.Client{Timeout: 45 * time.Second},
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
		if err := p.ensureOwnDeviceKeys(ctx); err != nil {
			p.logger.Printf("matrix device-key verification failed: %v", err)
		}
		if err := p.ensureCrossSigning(ctx); err != nil {
			p.logger.Printf("matrix cross-signing setup failed: %v", err)
		}
		if err := p.crypto.ShareKeys(ctx, -1); err != nil {
			p.logger.Printf("matrix key upload: %v", err)
			go p.retryKeyUpload(ctx)
		}
		syncer, ok := p.client.Syncer.(mautrix.ExtensibleSyncer)
		if !ok {
			startErr = fmt.Errorf("matrix syncer does not support event hooks")
			return
		}
		syncer.OnSync(p.client.DontProcessOldEvents)
		syncer.OnEvent(p.client.StateStoreSyncHandler)
		syncer.OnSync(p.processCryptoSyncResponse)
		syncer.OnEventType(event.StateRoomName, p.handleRoomNameEvent)
		syncer.OnEventType(event.StateCanonicalAlias, p.handleRoomAliasEvent)
		syncer.OnEventType(event.StateMember, p.handleRoomMemberEvent)
		syncer.OnEventType(event.EventMessage, p.handleMessageEvent)
		syncer.OnEventType(event.EventEncrypted, p.handleEncryptedMessageEvent)

		p.syncCtx, p.syncStop = context.WithCancel(ctx)
		p.syncDone = make(chan struct{})
		go p.runSyncLoop()
	})
	return startErr
}

func (p *MatrixPoster) ensureCrossSigning(ctx context.Context) error {
	if p == nil || p.crypto == nil {
		return nil
	}
	publicKeys, err := p.crypto.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil {
		return fmt.Errorf("query own cross-signing keys: %w", err)
	}
	if publicKeys != nil && publicKeys.MasterKey != "" {
		return nil
	}
	keys, err := p.crypto.GenerateCrossSigningKeys()
	if err != nil {
		return fmt.Errorf("generate cross-signing keys: %w", err)
	}
	err = p.crypto.PublishCrossSigningKeys(ctx, keys, func(challenge *mautrix.RespUserInteractive) interface{} {
		if challenge.HasSingleStageFlow(mautrix.AuthTypeDummy) {
			return &mautrix.BaseAuthData{Type: mautrix.AuthTypeDummy, Session: challenge.Session}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("publish cross-signing keys: %w", err)
	}
	if err := p.crypto.SignOwnDevice(ctx, p.crypto.OwnIdentity()); err != nil {
		return fmt.Errorf("sign own device: %w", err)
	}
	p.logger.Printf("matrix cross-signing keys published and device signed")
	return nil
}

type pendingRoomKeyRequest struct {
	roomID    id.RoomID
	senderKey id.SenderKey
	sessionID id.SessionID
	userID    id.UserID
	deviceID  id.DeviceID
}

func (p *MatrixPoster) processCryptoSyncResponse(ctx context.Context, resp *mautrix.RespSync, since string) bool {
	if p == nil || p.crypto == nil {
		return true
	}
	ok := p.crypto.ProcessSyncResponse(ctx, resp, since)
	for _, evt := range resp.ToDevice.Events {
		if evt == nil || evt.Type != event.ToDeviceEncrypted || evt.Sender == p.client.UserID {
			continue
		}
		go p.repairPendingRoomKeys(ctx, evt.Sender)
	}
	return ok
}

func (p *MatrixPoster) ensureOwnDeviceKeys(ctx context.Context) error {
	if p == nil || p.client == nil || p.crypto == nil {
		return fmt.Errorf("matrix crypto is not initialized")
	}
	account := p.crypto.GetAccount()
	if account == nil || account.Internal == nil {
		return fmt.Errorf("matrix Olm account is not initialized")
	}
	resp, err := p.client.QueryKeys(ctx, &mautrix.ReqQueryKeys{
		DeviceKeys: map[id.UserID]mautrix.DeviceIDList{
			p.client.UserID: {p.client.DeviceID},
		},
	})
	if err != nil {
		return fmt.Errorf("failed to query own device keys: %w", err)
	}
	device, ok := resp.DeviceKeys[p.client.UserID][p.client.DeviceID]
	if ok && device.Keys.GetEd25519(p.client.DeviceID) == account.SigningKey() && device.Keys.GetCurve25519(p.client.DeviceID) == account.IdentityKey() {
		return nil
	}

	if ok {
		p.logger.Printf("matrix device keys do not match persisted Olm account; re-uploading device keys")
	} else {
		p.logger.Printf("matrix device keys are missing; re-uploading device keys")
	}
	account.Shared = false
	if err := p.crypto.ShareKeys(ctx, -1); err != nil {
		return fmt.Errorf("failed to re-upload device keys: %w", err)
	}
	return nil
}

// permanentKeyUploadError reports whether retrying cannot help. An over-limit
// device rejects every upload until its stored one-time keys are pruned.
func permanentKeyUploadError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "M_TOO_LARGE")
}

// retryKeyUpload retries a failed startup key upload with a growing delay.
//
// ShareKeys is called with -1 so the server's own one-time-key count decides
// whether anything is generated; passing 0 makes the client assume an empty
// server and upload a fresh batch every attempt, which piles keys up.
func (p *MatrixPoster) retryKeyUpload(ctx context.Context) {
	const maxAttempts = 8
	delay := 15 * time.Second
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		err := p.crypto.ShareKeys(ctx, -1)
		if err == nil {
			p.logger.Printf("matrix key upload retry succeeded after %d attempt(s)", attempt)
			return
		}
		p.logger.Printf("matrix key upload retry %d/%d: %v", attempt, maxAttempts, err)
		if permanentKeyUploadError(err) {
			p.logger.Printf("matrix key upload: device holds more one-time keys than the server accepts; prune them server-side (matrix-surgeon workflow device-otk-reset) and restart")
			return
		}
		delay *= 2
	}
	p.logger.Printf("matrix key upload: giving up after %d attempts", maxAttempts)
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
		if err := p.ensureStreamRoomState(ctx, id.RoomID(spec.Room.RoomID)); err != nil {
			return "", err
		}
		return spec.Room.RoomID, nil
	}
	p.mu.Lock()
	if cachedID, ok := p.roomIDs[spec.ID]; ok {
		p.mu.Unlock()
		if spec.Kind == model.StreamKindPublic {
			if err := p.reconcilePublicRoom(ctx, cachedID, p.publicAlias(spec.ID)); err != nil {
				return "", err
			}
		}
		if err := p.ensureStreamRoomState(ctx, id.RoomID(cachedID)); err != nil {
			return "", err
		}
		return cachedID, nil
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
		roomAlias := p.publicAlias(spec.ID)
		resolved, err := p.client.ResolveAlias(ctx, roomAlias)
		if err == nil {
			roomID := resolved.RoomID.String()
			if reconcileErr := p.reconcilePublicRoom(ctx, roomID, roomAlias); reconcileErr != nil {
				if !errors.Is(reconcileErr, mautrix.MNotFound) {
					return "", reconcileErr
				}
				if _, deleteErr := p.client.DeleteAlias(ctx, roomAlias); deleteErr != nil && !errors.Is(deleteErr, mautrix.MNotFound) {
					return "", fmt.Errorf("remove stale public room alias %s: %w", roomAlias, deleteErr)
				}
				err = mautrix.MNotFound
			} else {
				if err := p.ensureStreamRoomState(ctx, id.RoomID(roomID)); err != nil {
					return "", err
				}
				p.mu.Lock()
				p.roomIDs[spec.ID] = roomID
				p.roomAliases[resolved.RoomID] = string(roomAlias)
				p.mu.Unlock()
				return roomID, nil
			}
		}
		if !errors.Is(err, mautrix.MNotFound) {
			return "", fmt.Errorf("resolve public room alias %s: %w", roomAlias, err)
		}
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
		}, {
			Type:      event.StateHistoryVisibility,
			StateKey:  stringPtr(""),
			Content:   event.Content{Parsed: &event.HistoryVisibilityEventContent{HistoryVisibility: event.HistoryVisibilityShared}},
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
	if err := p.stateStore.SetEncryptionEvent(ctx, roomID.RoomID, &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}); err != nil {
		return "", fmt.Errorf("save room encryption state: %w", err)
	}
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

func (p *MatrixPoster) ensureEncryptionState(ctx context.Context, roomID id.RoomID) error {
	if p.stateStore == nil {
		return fmt.Errorf("matrix state store is not initialized")
	}
	content, err := p.stateStore.GetEncryptionEvent(ctx, roomID)
	if err != nil {
		return fmt.Errorf("read room encryption state for %s: %w", roomID, err)
	}
	if content != nil {
		return nil
	}
	content = &event.EncryptionEventContent{}
	if err := p.client.StateEvent(ctx, roomID, event.StateEncryption, "", content); err != nil {
		return fmt.Errorf("read room encryption state for %s: %w", roomID, err)
	}
	if err := p.stateStore.SetEncryptionEvent(ctx, roomID, content); err != nil {
		return fmt.Errorf("save room encryption state for %s: %w", roomID, err)
	}
	return nil
}

func (p *MatrixPoster) ensureStreamHistoryVisibility(ctx context.Context, roomID id.RoomID) error {
	visibility := &event.HistoryVisibilityEventContent{}
	err := p.client.StateEvent(ctx, roomID, event.StateHistoryVisibility, "", visibility)
	if err != nil && !errors.Is(err, mautrix.MNotFound) {
		return fmt.Errorf("read room history visibility for %s: %w", roomID, err)
	}
	if err == nil {
		switch visibility.HistoryVisibility {
		case event.HistoryVisibilityJoined, event.HistoryVisibilityInvited, event.HistoryVisibilityShared:
			return nil
		}
	}
	if _, err := p.client.SendStateEvent(ctx, roomID, event.StateHistoryVisibility, "", &event.HistoryVisibilityEventContent{HistoryVisibility: event.HistoryVisibilityShared}); err != nil {
		return fmt.Errorf("set room history visibility for %s: %w", roomID, err)
	}
	return nil
}

func (p *MatrixPoster) ensureStreamRoomState(ctx context.Context, roomID id.RoomID) error {
	if err := p.ensureEncryptionState(ctx, roomID); err != nil {
		return err
	}
	return p.ensureStreamHistoryVisibility(ctx, roomID)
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
		if !errors.Is(err, mautrix.MNotFound) {
			return fmt.Errorf("resolve public alias %s: %w", alias, err)
		}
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
	levels := &event.PowerLevelsEventContent{}
	if err := p.client.StateEvent(ctx, room, event.StatePowerLevels, "", levels); err != nil {
		return fmt.Errorf("read power levels for %s: %w", room, err)
	}
	if len(admins) == 0 {
		return nil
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
		userID = strings.TrimSpace(userID)
		if userID != "" {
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

func (p *MatrixPoster) SetRoomAvatar(ctx context.Context, roomID, url string) error {
	if roomID == "" || strings.TrimSpace(url) == "" {
		return nil
	}
	_, err := p.client.SendStateEvent(ctx, id.RoomID(roomID), event.StateRoomAvatar, "", &event.RoomAvatarEventContent{URL: id.ContentURIString(strings.TrimSpace(url))})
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
	return p.ensureDMRoom(ctx, userID, true)
}

func (p *MatrixPoster) dmRoomName(ctx context.Context) string {
	resp, err := p.client.GetOwnDisplayName(ctx)
	if err == nil {
		if name := strings.TrimSpace(resp.DisplayName); name != "" {
			return name
		}
	}
	return "textaday"
}

func (p *MatrixPoster) ensureDMRoom(ctx context.Context, userID string, reuseExisting bool) (string, error) {
	roomName := p.dmRoomName(ctx)
	if reuseExisting {
		p.mu.Lock()
		var existingRoomID id.RoomID
		for roomID, mappedUserID := range p.dmUsers {
			if mappedUserID == userID {
				existingRoomID = roomID
				break
			}
		}
		p.mu.Unlock()
		if existingRoomID != "" {
			if !p.isPrivateTwoPersonRoom(ctx, existingRoomID, id.UserID(userID)) {
				p.retireDMRoom(ctx, existingRoomID)
			} else {
				if _, err := p.client.SendStateEvent(ctx, existingRoomID, event.StateRoomName, "", &event.RoomNameEventContent{Name: roomName}); err != nil {
					return "", err
				}
				if err := p.ensureEncryptionState(ctx, existingRoomID); err != nil {
					return "", err
				}
				return string(existingRoomID), nil
			}
		}
	}

	room, err := p.client.CreateRoom(ctx, &mautrix.ReqCreateRoom{
		Name:       roomName,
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
	if err := p.stateStore.SetEncryptionEvent(ctx, room.RoomID, &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}); err != nil {
		return "", fmt.Errorf("save DM encryption state: %w", err)
	}
	roomID := room.RoomID.String()
	p.mu.Lock()
	p.dmUsers[room.RoomID] = userID
	handler := p.dmRoomHandler
	p.mu.Unlock()
	if handler != nil {
		handler(roomID, userID)
	}
	return roomID, nil
}

func (p *MatrixPoster) retireDMRoom(ctx context.Context, roomID id.RoomID) {
	p.mu.Lock()
	delete(p.dmUsers, roomID)
	delete(p.dmCandidates, roomID)
	p.mu.Unlock()
	if _, err := p.client.LeaveRoom(ctx, roomID); err != nil {
		p.logger.Printf("matrix stale DM cleanup failed for %s: %v", roomID, err)
	}
}

func (p *MatrixPoster) RegisterDMRoom(roomID, userID string) {
	if roomID == "" || userID == "" {
		return
	}
	p.mu.Lock()
	for existingRoomID, existingUserID := range p.dmUsers {
		if existingUserID == userID && existingRoomID != id.RoomID(roomID) {
			delete(p.dmUsers, existingRoomID)
		}
	}
	p.dmUsers[id.RoomID(roomID)] = userID
	p.mu.Unlock()
}

func (p *MatrixPoster) SetDMRoomHandler(handler func(string, string)) {
	p.mu.Lock()
	p.dmRoomHandler = handler
	p.mu.Unlock()
}

func postBody(post model.Post) string {
	body := ""
	author := strings.TrimSpace(post.Metadata["author"])
	if len(post.Messages) > 0 {
		parts := make([]string, 0, len(post.Messages))
		for _, message := range post.Messages {
			if message = strings.TrimSpace(message); message != "" {
				parts = append(parts, message)
			}
		}
		if author != "" && len(parts) > 1 && strings.EqualFold(strings.TrimSpace(parts[1]), author) {
			parts = append(parts[:1], parts[2:]...)
		}
		body = strings.Join(parts, "\n\n")
	} else {
		body = strings.TrimSpace(post.Body)
	}
	if len(post.Messages) == 0 {
		if title := strings.TrimSpace(post.Title); title != "" {
			if body == "" {
				body = title
			} else if !strings.EqualFold(title, author) {
				body = title + "\n\n" + body
			}
		}
	}
	if body == "" {
		body = strings.TrimSpace(strings.Join(append([]string{post.Title}, post.Messages...), "\n\n"))
	}
	return body
}

func (p *MatrixPoster) Post(ctx context.Context, post model.Post) error {
	body := postBody(post)
	if body == "" {
		return nil
	}
	if imageURL := strings.TrimSpace(post.Metadata["image_url"]); imageURL != "" {
		if err := p.postImage(ctx, id.RoomID(post.RoomID), imageURL, body); err != nil {
			return err
		}
		return nil
	}
	_, err := p.client.SendText(ctx, id.RoomID(post.RoomID), body)
	return err
}

func (p *MatrixPoster) postImage(ctx context.Context, roomID id.RoomID, imageURL, caption string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return fmt.Errorf("fetch image: %w", err)
	}
	req.Header.Set("User-Agent", "text-a-day-bot/1.0")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("fetch image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("fetch image: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	if err != nil {
		return fmt.Errorf("read image: %w", err)
	}
	if len(data) == 0 {
		return errors.New("image is empty")
	}
	mimeType := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = http.DetectContentType(data)
	}
	if !strings.HasPrefix(mimeType, "image/") {
		return fmt.Errorf("unexpected image content type %q", mimeType)
	}
	content := &event.MessageEventContent{
		MsgType:  event.MsgImage,
		Body:     caption,
		FileName: shortImageFilename(imageURL, mimeType),
		Info:     &event.FileInfo{MimeType: mimeType, Size: len(data)},
	}
	encrypted, err := p.stateStore.IsEncrypted(ctx, roomID)
	if err != nil {
		return fmt.Errorf("check room encryption: %w", err)
	}
	uploadData := data
	uploadMime := mimeType
	if encrypted {
		file := &event.EncryptedFileInfo{EncryptedFile: *attachment.NewEncryptedFile()}
		file.EncryptInPlace(uploadData)
		uploadMime = "application/octet-stream"
		uploadResp, err := p.client.UploadBytes(ctx, uploadData, uploadMime)
		if err != nil {
			return fmt.Errorf("upload encrypted image: %w", err)
		}
		file.URL = uploadResp.ContentURI.CUString()
		content.File = file
	} else {
		uploadResp, err := p.client.UploadBytes(ctx, uploadData, uploadMime)
		if err != nil {
			return fmt.Errorf("upload image: %w", err)
		}
		content.URL = uploadResp.ContentURI.CUString()
	}
	if _, err := p.client.SendMessageEvent(ctx, roomID, event.EventMessage, content); err != nil {
		return fmt.Errorf("send image: %w", err)
	}
	return nil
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

func (p *MatrixPoster) SetCommandStreamHandler(handler func(context.Context, string, func(string) error) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.commandStreamHandler = handler
}

func (p *MatrixPoster) SetDMCommandHandler(handler func(context.Context, string, string) (string, error)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dmHandler = handler
}

func (p *MatrixPoster) SetDMCommandStreamHandler(handler func(context.Context, string, string, func(string) error) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dmStreamHandler = handler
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

func (p *MatrixPoster) handleRoomMemberEvent(ctx context.Context, evt *event.Event) {
	if evt == nil || evt.RoomID == "" {
		return
	}
	content, ok := evt.Content.Parsed.(*event.MemberEventContent)
	if !ok || content == nil {
		return
	}
	stateKey := id.UserID(evt.GetStateKey())
	candidate := id.UserID("")
	switch {
	case stateKey == p.client.UserID && evt.Sender != p.client.UserID && content.Membership == event.MembershipInvite:
		// is_direct is optional. Room membership and size provide the safety check.
		candidate = evt.Sender
	case content.IsDirect && evt.Sender == p.client.UserID && stateKey != "" && stateKey != p.client.UserID:
		candidate = stateKey
	}
	if candidate != "" {
		p.mu.Lock()
		p.dmCandidates[evt.RoomID] = candidate
		p.mu.Unlock()
		if content.Membership == event.MembershipInvite && stateKey == p.client.UserID {
			go p.joinDMRoom(evt.RoomID, candidate)
		} else {
			p.discoverDMRoom(ctx, evt.RoomID, candidate)
		}
	}
	if content.Membership.IsLeaveOrBan() {
		p.mu.Lock()
		mappedUserID := id.UserID(p.dmUsers[evt.RoomID])
		if stateKey == p.client.UserID || stateKey == mappedUserID {
			delete(p.dmCandidates, evt.RoomID)
			delete(p.dmUsers, evt.RoomID)
		}
		p.mu.Unlock()
		return
	}
	if content.Membership == event.MembershipJoin && stateKey != "" && stateKey != p.client.UserID {
		p.mu.Lock()
		if mappedUserID, mapped := p.dmUsers[evt.RoomID]; mapped && id.UserID(mappedUserID) != stateKey {
			delete(p.dmCandidates, evt.RoomID)
			delete(p.dmUsers, evt.RoomID)
		}
		p.mu.Unlock()
	}
	if content.Membership != event.MembershipJoin || p.cryptoHelper == nil {
		return
	}
	go func() {
		time.Sleep(500 * time.Millisecond)
		reshareCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := p.cryptoHelper.ShareGroupSession(reshareCtx, evt.RoomID); err != nil {
			p.logger.Printf("matrix historical key share failed in %s: %v", evt.RoomID, err)
		}
	}()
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
	p.discoverDMRoom(ctx, evt.RoomID, evt.Sender)
	p.mu.Lock()
	handler := p.commandHandler
	streamHandler := p.commandStreamHandler
	dmHandler := p.dmHandler
	dmStreamHandler := p.dmStreamHandler
	dmUser, isDM := p.dmUsers[evt.RoomID]
	p.mu.Unlock()
	if p.matchesManagementRoom(evt.RoomID) && handler != nil {
		if !p.isPublicAdmin(evt.Sender) {
			p.logger.Printf("matrix: ignored command %q from non-admin %s in management room %s", body, evt.Sender, evt.RoomID)
			return
		}
		p.logger.Printf("matrix: received management command %q from %s in room %s", body, evt.Sender, evt.RoomID)
		start := time.Now()
		if streamHandler != nil {
			go func() {
				send := func(output string) error {
					p.sendCommandReply(ctx, evt.RoomID, output, nil)
					return nil
				}
				err := streamHandler(ctx, body, send)
				if err != nil {
					p.logger.Printf("matrix: management command %q from %s finished with error in %v: %v", body, evt.Sender, time.Since(start), err)
					p.sendCommandReply(ctx, evt.RoomID, "", err)
				} else {
					p.logger.Printf("matrix: management command %q from %s completed successfully in %v", body, evt.Sender, time.Since(start))
				}
			}()
			return
		}
		go func() {
			output, err := handler(ctx, body)
			if err != nil {
				p.logger.Printf("matrix: management command %q from %s finished with error in %v: %v", body, evt.Sender, time.Since(start), err)
			} else {
				p.logger.Printf("matrix: management command %q from %s completed successfully in %v", body, evt.Sender, time.Since(start))
			}
			p.sendCommandReply(ctx, evt.RoomID, output, err)
		}()
		return
	}
	if !isDM || (dmHandler == nil && dmStreamHandler == nil) {
		return
	}
	p.logger.Printf("matrix: received DM command %q from %s in room %s", body, dmUser, evt.RoomID)
	start := time.Now()
	if dmStreamHandler != nil {
		go func() {
			send := func(output string) error {
				p.sendCommandReply(ctx, evt.RoomID, output, nil)
				return nil
			}
			err := dmStreamHandler(ctx, dmUser, body, send)
			if err != nil {
				p.logger.Printf("matrix: DM command %q from %s finished with error in %v: %v", body, dmUser, time.Since(start), err)
				p.sendCommandReply(ctx, evt.RoomID, "", err)
			} else {
				p.logger.Printf("matrix: DM command %q from %s completed successfully in %v", body, dmUser, time.Since(start))
			}
		}()
		return
	}
	go func() {
		output, err := dmHandler(ctx, dmUser, body)
		if err != nil {
			p.logger.Printf("matrix: DM command %q from %s finished with error in %v: %v", body, dmUser, time.Since(start), err)
		} else {
			p.logger.Printf("matrix: DM command %q from %s completed successfully in %v", body, dmUser, time.Since(start))
		}
		p.sendCommandReply(ctx, evt.RoomID, output, err)
	}()
}

func (p *MatrixPoster) handleEncryptedMessageEvent(ctx context.Context, evt *event.Event) {
	if evt == nil || p.cryptoHelper == nil {
		return
	}
	go p.decryptAndHandleMessage(ctx, evt)
}

func (p *MatrixPoster) decryptAndHandleMessage(ctx context.Context, evt *event.Event) {
	decrypted, err := p.cryptoHelper.Decrypt(ctx, evt)
	if errors.Is(err, crypto.ErrNoSessionFound) {
		content, ok := evt.Content.Parsed.(*event.EncryptedEventContent)
		if ok && content != nil {
			if !p.crypto.WaitForSession(ctx, evt.RoomID, content.SenderKey, content.SessionID, 3*time.Second) {
				if requestErr := p.requestRoomKey(ctx, evt.RoomID, content.SenderKey, content.SessionID, evt.Sender, content.DeviceID); requestErr != nil {
					p.logger.Printf("matrix room key request failed for %s: %v", evt.RoomID, requestErr)
				}
				if p.crypto.WaitForSession(ctx, evt.RoomID, content.SenderKey, content.SessionID, 22*time.Second) {
					decrypted, err = p.cryptoHelper.Decrypt(ctx, evt)
				}
			} else {
				decrypted, err = p.cryptoHelper.Decrypt(ctx, evt)
			}
			if errors.Is(err, crypto.ErrNoSessionFound) {
				if repairErr := p.repairOlm(ctx, evt.Sender); repairErr != nil {
					p.logger.Printf("matrix Olm repair failed for %s: %v", evt.Sender, repairErr)
				}
				if requestErr := p.requestRoomKey(ctx, evt.RoomID, content.SenderKey, content.SessionID, evt.Sender, content.DeviceID); requestErr != nil {
					p.logger.Printf("matrix room key request after Olm repair failed for %s: %v", evt.RoomID, requestErr)
				}
				if p.crypto.WaitForSession(ctx, evt.RoomID, content.SenderKey, content.SessionID, 22*time.Second) {
					decrypted, err = p.cryptoHelper.Decrypt(ctx, evt)
				}
			}
		}
	}
	if err != nil {
		p.logger.Printf("matrix message decryption failed in %s: %v", evt.RoomID, err)
		p.forgetRoomKeyRequestsForRoom(evt.RoomID)
		p.recoverDM(ctx, evt.RoomID)
		return
	}
	if decrypted != nil {
		if content, ok := evt.Content.Parsed.(*event.EncryptedEventContent); ok && content != nil {
			p.forgetRoomKeyRequest(evt.RoomID, content.SenderKey, content.SessionID)
		}
		p.handleMessageEvent(ctx, decrypted)
	}
}

func roomKeyRequestKey(roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID) string {
	return string(roomID) + "\x00" + string(senderKey) + "\x00" + string(sessionID)
}

func (p *MatrixPoster) requestRoomKey(ctx context.Context, roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID, userID id.UserID, deviceID id.DeviceID) error {
	request := pendingRoomKeyRequest{
		roomID:    roomID,
		senderKey: senderKey,
		sessionID: sessionID,
		userID:    userID,
		deviceID:  deviceID,
	}
	key := roomKeyRequestKey(roomID, senderKey, sessionID)
	p.mu.Lock()
	if p.roomKeyRequests == nil {
		p.roomKeyRequests = make(map[string]pendingRoomKeyRequest)
	}
	p.roomKeyRequests[key] = request
	p.mu.Unlock()
	return p.cryptoHelper.requestSession(ctx, roomID, senderKey, sessionID, userID, deviceID)
}

func (p *MatrixPoster) forgetRoomKeyRequest(roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID) {
	p.mu.Lock()
	delete(p.roomKeyRequests, roomKeyRequestKey(roomID, senderKey, sessionID))
	p.mu.Unlock()
}

func (p *MatrixPoster) forgetRoomKeyRequestsForRoom(roomID id.RoomID) {
	p.mu.Lock()
	for key, request := range p.roomKeyRequests {
		if request.roomID == roomID {
			delete(p.roomKeyRequests, key)
		}
	}
	p.mu.Unlock()
}

func (p *MatrixPoster) repairPendingRoomKeys(ctx context.Context, userID id.UserID) {
	p.mu.Lock()
	requests := make([]pendingRoomKeyRequest, 0)
	for _, request := range p.roomKeyRequests {
		if request.userID == userID {
			requests = append(requests, request)
		}
	}
	p.mu.Unlock()
	if len(requests) == 0 {
		return
	}
	if err := p.repairOlm(ctx, userID); err != nil {
		p.logger.Printf("matrix Olm repair after encrypted to-device event failed for %s: %v", userID, err)
	}
	for _, request := range requests {
		if err := p.cryptoHelper.requestSession(ctx, request.roomID, request.senderKey, request.sessionID, request.userID, request.deviceID); err != nil {
			p.logger.Printf("matrix room key retry after Olm repair failed for %s: %v", request.roomID, err)
		}
	}
}

func (p *MatrixPoster) repairOlm(ctx context.Context, userID id.UserID) error {
	if p == nil || p.crypto == nil {
		return fmt.Errorf("matrix crypto is not initialized")
	}

	p.olmRepairMu.Lock()
	defer p.olmRepairMu.Unlock()
	p.mu.Lock()
	if !p.lastOlmRepair.IsZero() && time.Since(p.lastOlmRepair) < time.Minute {
		p.mu.Unlock()
		return nil
	}
	p.lastOlmRepair = time.Now()
	p.mu.Unlock()

	account := p.crypto.GetAccount()
	if account == nil || account.Internal == nil {
		return fmt.Errorf("matrix Olm account is not initialized")
	}
	if err := account.Internal.GenOneTimeKeys(1); err != nil {
		return fmt.Errorf("failed to generate a fresh one-time key: %w", err)
	}
	if err := p.crypto.ShareKeys(ctx, -1); err != nil {
		return fmt.Errorf("failed to upload fresh one-time keys: %w", err)
	}
	if userID == "" {
		return nil
	}
	if _, err := p.crypto.FetchKeys(ctx, []id.UserID{userID}, true); err != nil {
		return fmt.Errorf("failed to refresh device keys for %s: %w", userID, err)
	}
	return nil
}

func (p *MatrixPoster) recoverDM(ctx context.Context, roomID id.RoomID) {
	p.mu.Lock()
	if _, alreadyRecovering := p.dmRecovery[roomID]; alreadyRecovering {
		p.mu.Unlock()
		return
	}
	userID, mapped := p.dmUsers[roomID]
	if !mapped {
		p.mu.Unlock()
		return
	}
	p.dmRecovery[roomID] = ""
	delete(p.dmUsers, roomID)
	p.mu.Unlock()

	replacement, err := p.ensureDMRoom(ctx, userID, false)
	if err != nil {
		p.mu.Lock()
		delete(p.dmRecovery, roomID)
		if _, mapped := p.dmUsers[roomID]; !mapped {
			p.dmUsers[roomID] = userID
		}
		p.mu.Unlock()
		p.logger.Printf("matrix DM recovery failed for %s (%s): %v", userID, roomID, err)
		return
	}

	p.mu.Lock()
	p.dmRecovery[roomID] = id.RoomID(replacement)
	p.mu.Unlock()
	p.logger.Printf("matrix DM %s for %s was unrecoverable; created replacement %s", roomID, userID, replacement)
}

func (p *MatrixPoster) discoverDMRoom(ctx context.Context, roomID id.RoomID, userID id.UserID) {
	if p == nil || p.client == nil || p.stateStore == nil || roomID == "" || userID == "" || userID == p.client.UserID {
		return
	}
	if strings.TrimSpace(p.managementRoom) != "" && p.matchesManagementRoom(roomID) {
		return
	}

	p.mu.Lock()
	if _, ok := p.dmUsers[roomID]; ok {
		p.mu.Unlock()
		return
	}
	candidate := p.dmCandidates[roomID]
	p.mu.Unlock()
	if candidate != "" && candidate != userID {
		return
	}
	if !p.isPrivateTwoPersonRoom(ctx, roomID, userID) {
		return
	}

	p.mu.Lock()
	if _, ok := p.dmUsers[roomID]; ok {
		p.mu.Unlock()
		return
	}
	for existingRoomID, existingUserID := range p.dmUsers {
		if existingUserID == string(userID) && existingRoomID != roomID {
			delete(p.dmUsers, existingRoomID)
		}
	}
	p.dmUsers[roomID] = string(userID)
	delete(p.dmCandidates, roomID)
	handler := p.dmRoomHandler
	p.mu.Unlock()
	if handler != nil {
		handler(string(roomID), string(userID))
	}
}

func (p *MatrixPoster) joinDMRoom(roomID id.RoomID, userID id.UserID) {
	p.mu.Lock()
	if p.dmJoins == nil {
		p.dmJoins = map[id.RoomID]struct{}{}
	}
	if _, ok := p.dmJoins[roomID]; ok {
		p.mu.Unlock()
		return
	}
	p.dmJoins[roomID] = struct{}{}
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		delete(p.dmJoins, roomID)
		p.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !p.isPrivateTwoPersonRoom(ctx, roomID, userID) {
		return
	}
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if _, err = p.client.JoinRoom(ctx, string(roomID), nil); err == nil {
			break
		}
		if attempt < 2 {
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(attempt+1) * 250 * time.Millisecond):
			}
		}
	}
	if err != nil {
		p.logger.Printf("matrix private DM join failed for %s (%s): %v", userID, roomID, err)
		return
	}
	p.discoverDMRoom(ctx, roomID, userID)
}

func (p *MatrixPoster) isPrivateTwoPersonRoom(ctx context.Context, roomID id.RoomID, userID id.UserID) bool {
	members, err := p.stateStore.GetRoomJoinedOrInvitedMembers(ctx, roomID)
	if err != nil || len(members) != 2 {
		return false
	}
	hasBot := false
	hasUser := false
	for _, member := range members {
		switch member {
		case p.client.UserID:
			hasBot = true
		case userID:
			hasUser = true
		default:
			return false
		}
	}
	if !hasBot || !hasUser {
		return false
	}
	joinRules, err := p.stateStore.GetJoinRules(ctx, roomID)
	return err == nil && (joinRules == nil || joinRules.JoinRule != event.JoinRulePublic)
}

func (p *MatrixPoster) isPublicAdmin(userID id.UserID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, admin := range p.publicAdmins {
		if admin == userID {
			return true
		}
	}
	return false
}

func (p *MatrixPoster) sendCommandReply(ctx context.Context, roomID id.RoomID, output string, err error) {
	if err != nil {
		output = err.Error()
	}
	output = strings.TrimSpace(output)
	if output == "" {
		output = "command returned no response; send help for available commands"
	}
	summary := strings.ReplaceAll(output, "\n", " ")
	if len(summary) > 60 {
		summary = summary[:60] + "..."
	}
	p.logger.Printf("matrix: sending command reply to %s (%d chars): %s", roomID, len(output), summary)
	if _, err := p.client.SendText(ctx, roomID, output); err != nil {
		p.logger.Printf("matrix: command reply failed to %s: %v", roomID, err)
	}
}

func (p *MatrixPoster) NotifyManagement(ctx context.Context, text string) error {
	roomID, err := p.managementRoomID(ctx)
	if err != nil {
		return err
	}
	_, err = p.client.SendText(ctx, roomID, text)
	return err
}

func (p *MatrixPoster) managementRoomID(ctx context.Context) (id.RoomID, error) {
	configured := strings.TrimSpace(p.managementRoom)
	if configured == "" {
		if roomID := p.adminDMRoomID(); roomID != "" {
			return roomID, nil
		}
		return "", fmt.Errorf("administrator DM room was not found")
	}
	if strings.HasPrefix(configured, "!") {
		return id.RoomID(configured), nil
	}
	p.managementMu.Lock()
	cachedRoomID := p.managementRoomCached
	p.managementMu.Unlock()
	if cachedRoomID != "" {
		return cachedRoomID, nil
	}
	if strings.HasPrefix(configured, "#") {
		alias := id.RoomAlias(configured)
		resolved, err := p.client.ResolveAlias(ctx, alias)
		if err != nil {
			return "", fmt.Errorf("resolve management room %s: %w", configured, err)
		}
		return resolved.RoomID, nil
	}
	p.mu.Lock()
	for roomID, name := range p.roomNames {
		if strings.EqualFold(strings.TrimSpace(name), configured) {
			p.mu.Unlock()
			return roomID, nil
		}
	}
	for roomID, alias := range p.roomAliases {
		if strings.EqualFold(string(alias), configured) {
			p.mu.Unlock()
			return roomID, nil
		}
	}
	p.mu.Unlock()
	if roomID := p.adminDMRoomID(); roomID != "" {
		return roomID, nil
	}
	return "", fmt.Errorf("management room %q was not found; use a full room id or alias", configured)
}

func (p *MatrixPoster) cacheManagementRoom(roomID id.RoomID) {
	p.managementMu.Lock()
	p.managementRoomCached = roomID
	p.managementMu.Unlock()
}

func (p *MatrixPoster) adminDMRoomID() id.RoomID {
	p.mu.Lock()
	defer p.mu.Unlock()
	admins := make(map[id.UserID]struct{}, len(p.dmAdmins)+len(p.publicAdmins))
	for userID := range p.dmAdmins {
		admins[userID] = struct{}{}
	}
	for _, userID := range p.publicAdmins {
		admins[userID] = struct{}{}
	}
	for roomID, userID := range p.dmUsers {
		admin := id.UserID(userID)
		if admin == p.client.UserID {
			continue
		}
		if _, ok := admins[admin]; ok {
			return roomID
		}
	}
	return ""
}

func (p *MatrixPoster) matchesManagementRoom(roomID id.RoomID) bool {
	if p == nil {
		return false
	}
	configured := strings.TrimSpace(p.managementRoom)
	if configured == "" {
		return false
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
	machine    *crypto.OlmMachine
	stateStore *sqlstatestore.SQLStateStore
}

func (h *matrixCryptoHelper) Encrypt(ctx context.Context, roomID id.RoomID, evtType event.Type, content any) (*event.EncryptedEventContent, error) {
	if err := h.ShareGroupSession(ctx, roomID); err != nil {
		return nil, err
	}
	encrypted, err := h.machine.EncryptMegolmEvent(ctx, roomID, evtType, content)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt event after sharing group session: %w", err)
	}
	return encrypted, nil
}

func (h *matrixCryptoHelper) ShareGroupSession(ctx context.Context, roomID id.RoomID) error {
	users, err := h.stateStore.GetRoomJoinedOrInvitedMembers(ctx, roomID)
	if err != nil {
		return fmt.Errorf("failed to get room member list: %w", err)
	}
	session, err := h.machine.CryptoStore.GetOutboundGroupSession(ctx, roomID)
	if err != nil {
		return fmt.Errorf("failed to get outbound group session: %w", err)
	}
	if session != nil && !session.Expired() && session.Shared {
		session.Shared = false
		if err := h.machine.CryptoStore.UpdateOutboundGroupSession(ctx, session); err != nil {
			return fmt.Errorf("failed to prepare group session resharing: %w", err)
		}
	}
	shareErr := h.machine.ShareGroupSession(ctx, roomID, users)
	if shareErr == nil {
		shareErr = h.verifyGroupSessionShared(ctx, roomID, users)
	}
	if shareErr == nil {
		return nil
	}

	// Mautrix can return nil after rejecting every claimed one-time key. Reset
	// cached device lists and reclaim keys several times, but never accept an
	// invalid OTK signature.
	for attempt := 1; attempt <= 3; attempt++ {
		if removeErr := h.machine.CryptoStore.RemoveOutboundGroupSession(ctx, roomID); removeErr != nil {
			return fmt.Errorf("failed to share group session: %w (failed to reset outbound session: %v)", shareErr, removeErr)
		}
		if refreshErr := h.refreshDeviceKeys(ctx, users); refreshErr != nil {
			shareErr = fmt.Errorf("failed to refresh device keys: %w", refreshErr)
			continue
		}
		if retryErr := h.machine.ShareGroupSession(ctx, roomID, users); retryErr != nil {
			shareErr = retryErr
			continue
		}
		if verifyErr := h.verifyGroupSessionShared(ctx, roomID, users); verifyErr == nil {
			return nil
		} else {
			shareErr = verifyErr
		}
		if attempt == 3 {
			break
		}
	}
	return fmt.Errorf("failed to share group session after device-key refresh attempts: %w", shareErr)
}

func (h *matrixCryptoHelper) refreshDeviceKeys(ctx context.Context, users []id.UserID) error {
	for _, userID := range users {
		if userID == h.machine.Client.UserID {
			continue
		}
		if err := h.machine.CryptoStore.PutDevices(ctx, userID, map[id.DeviceID]*id.Device{}); err != nil {
			return fmt.Errorf("clear cached devices for %s: %w", userID, err)
		}
	}
	if _, err := h.machine.FetchKeys(ctx, users, true); err != nil {
		return err
	}
	return nil
}

func (h *matrixCryptoHelper) verifyGroupSessionShared(ctx context.Context, roomID id.RoomID, users []id.UserID) error {
	session, err := h.machine.CryptoStore.GetOutboundGroupSession(ctx, roomID)
	if err != nil {
		return fmt.Errorf("get outbound group session after sharing: %w", err)
	}
	if session == nil {
		return fmt.Errorf("outbound group session disappeared after sharing")
	}
	for _, userID := range users {
		if userID == h.machine.Client.UserID {
			continue
		}
		devices, err := h.machine.CryptoStore.GetDevices(ctx, userID)
		if err != nil {
			return fmt.Errorf("get devices for %s after sharing: %w", userID, err)
		}
		shared := false
		for _, device := range devices {
			isShared, err := h.machine.CryptoStore.IsOutboundGroupSessionShared(ctx, userID, device.IdentityKey, session.ID())
			if err != nil {
				return fmt.Errorf("check share state for %s: %w", userID, err)
			}
			if isShared {
				shared = true
				break
			}
		}
		if !shared {
			return fmt.Errorf("no usable Olm session for %s after sharing Megolm session", userID)
		}
	}
	return nil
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
	_ = h.requestSession(ctx, roomID, senderKey, sessionID, userID, deviceID)
}

func (h *matrixCryptoHelper) requestSession(ctx context.Context, roomID id.RoomID, senderKey id.SenderKey, sessionID id.SessionID, userID id.UserID, deviceID id.DeviceID) error {
	if deviceID == "" {
		deviceID = "*"
	}
	return h.machine.SendRoomKeyRequest(ctx, roomID, senderKey, sessionID, "", map[id.UserID][]id.DeviceID{
		userID:                  {deviceID},
		h.machine.Client.UserID: {"*"},
	})
}

func (h *matrixCryptoHelper) Init(ctx context.Context) error {
	return h.machine.Load(ctx)
}
