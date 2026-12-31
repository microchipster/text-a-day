// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"textaday/internal/archive"
	"textaday/internal/config"
	"textaday/internal/feeds"
	"textaday/internal/management"
	"textaday/internal/model"
	"textaday/internal/poster"
	"textaday/internal/scheduler"
	"textaday/internal/selection"
	"textaday/internal/store"
	"textaday/internal/textadayfeed"
)

type PreviewResult struct {
	Spec      model.StreamSpec
	Candidate model.Candidate
	Decision  selection.Decision
}

type Service struct {
	logger           *log.Logger
	config           config.Config
	store            *store.Store
	poster           poster.Poster
	quoteJudgeClient *http.Client
	selector         *selection.Engine
	feeds            map[string]feeds.Source
	textADay         *textadayfeed.Engine
	archive          *archive.Store
	gutenbergPool    string
	manager          *management.Handler
	location         *time.Location
	configPath       string
	runMu            sync.Mutex
}

// lockRun serializes state-mutating stream operations (selection, posting,
// history updates) so concurrent commands and scheduled runs cannot pick or
// post the same candidate twice or interleave selection state.
func (s *Service) lockRun() func() {
	s.runMu.Lock()
	return s.runMu.Unlock
}

func (s *Service) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Printf(format, args...)
	}
}

func New(ctx context.Context, configPath string, logger *log.Logger) (*Service, error) {
	if logger == nil {
		logger = log.New(os.Stdout, "textaday: ", log.LstdFlags|log.LUTC)
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		return nil, err
	}
	statePath := filepath.Join(cfg.DataDir, "state.json")
	st, err := store.Open(statePath)
	if err != nil {
		return nil, err
	}
	seed := time.Now().UTC().UnixNano()
	selector := selection.New(seed)
	loc, err := cfg.Location()
	if err != nil {
		return nil, err
	}
	textADay, err := textadayfeed.New(filepath.Join(cfg.DataDir, "text-a-day"), textADayURL(cfg), textadayfeed.Options{
		APIKey:  cfg.TextADayAIAPIKey,
		Models:  cfg.TextADayModels(),
		APIURLs: cfg.TextADayURLs(),
	}, nil, logger)
	if err != nil {
		return nil, err
	}
	archivePath := strings.TrimSpace(cfg.ArchivePath)
	if archivePath == "" {
		archivePath = filepath.Join(cfg.DataDir, "history.db")
	}
	var archiveStore *archive.Store
	if _, statErr := os.Stat(archivePath); statErr == nil {
		if opened, openErr := archive.Open(archivePath); openErr == nil {
			archiveStore = opened
		} else {
			logger.Printf("archive unavailable at %s: %v", archivePath, openErr)
		}
	}
	gutenbergPoolPath := strings.TrimSpace(cfg.GutenbergPoolPath)
	if gutenbergPoolPath == "" {
		gutenbergPoolPath = filepath.Join(cfg.DataDir, "text_pool.db")
	}
	svc := &Service{
		logger:           logger,
		config:           cfg,
		store:            st,
		quoteJudgeClient: &http.Client{Timeout: 20 * time.Second},
		selector:         selector,
		feeds:            map[string]feeds.Source{},
		textADay:         textADay,
		archive:          archiveStore,
		gutenbergPool:    gutenbergPoolPath,
		location:         loc,
		configPath:       configPath,
	}
	if cfg.MatrixEnabled() {
		matrixPoster, err := poster.NewMatrixPoster(ctx, cfg.MatrixHomeserver, cfg.MatrixAccessToken, cfg.MatrixUserID, cfg.MatrixCryptoPickleKey, cfg.ManagementRoom, cfg.DataDir, logger)
		if err != nil {
			return nil, err
		}
		svc.poster = matrixPoster
	} else {
		svc.poster = poster.NewMemoryPoster()
	}
	svc.manager = management.New(svc)
	if matrixPoster, ok := svc.poster.(interface {
		SetCommandHandler(func(context.Context, string) (string, error))
	}); ok {
		matrixPoster.SetCommandHandler(svc.FormatCommand)
	}
	if matrixPoster, ok := svc.poster.(interface {
		SetCommandStreamHandler(func(context.Context, string, func(string) error) error)
	}); ok {
		matrixPoster.SetCommandStreamHandler(svc.StreamCommand)
	}
	if matrixPoster, ok := svc.poster.(interface {
		SetDMCommandHandler(func(context.Context, string, string) (string, error))
	}); ok {
		matrixPoster.SetDMCommandHandler(svc.FormatDMCommand)
	}
	if matrixPoster, ok := svc.poster.(interface {
		SetDMCommandStreamHandler(func(context.Context, string, string, func(string) error) error)
	}); ok {
		matrixPoster.SetDMCommandStreamHandler(svc.StreamDMCommand)
	}
	if matrixPoster, ok := svc.poster.(interface{ SetPublicAdminUserIDs([]string) }); ok {
		matrixPoster.SetPublicAdminUserIDs(cfg.MatrixPublicAdminUserIDs)
	}
	if matrixPoster, ok := svc.poster.(interface{ SetDMAdminUserIDs([]string) }); ok {
		matrixPoster.SetDMAdminUserIDs(cfg.MatrixPublicAdminUserIDs)
	}
	if matrixPoster, ok := svc.poster.(interface{ SetDMRoomHandler(func(string, string)) }); ok {
		matrixPoster.SetDMRoomHandler(func(roomID, userID string) {
			_ = svc.store.SetDMRoom(model.DMRoomState{RoomID: roomID, UserID: userID, CreatedAt: time.Now().UTC()})
		})
	}
	if registry, ok := svc.poster.(poster.DMRoomRegistry); ok {
		for userID, room := range svc.store.DMRooms() {
			registry.RegisterDMRoom(room.RoomID, userID)
		}
	}
	if starter, ok := svc.poster.(interface{ Start(context.Context) error }); ok {
		if err := starter.Start(ctx); err != nil {
			return nil, err
		}
	}
	if err := svc.ensureAdminDMRooms(ctx); err != nil {
		return nil, err
	}
	if err := svc.registerConfiguredStreams(ctx); err != nil {
		return nil, err
	}
	return svc, nil
}

func (s *Service) ensureAdminDMRooms(ctx context.Context) error {
	if !s.config.MatrixEnabled() {
		s.logger.Printf("admin onboarding skipped: Matrix integration is disabled")
		return nil
	}
	manager, ok := s.poster.(interface {
		EnsureDMRoom(context.Context, string) (string, error)
	})
	if !ok {
		return fmt.Errorf("matrix poster does not support admin DMs")
	}
	registry, ok := s.poster.(poster.DMRoomRegistry)
	if !ok {
		return fmt.Errorf("matrix poster does not support DM room registration")
	}
	botUserID := strings.TrimSpace(s.config.MatrixUserID)
	adminUserIDs := make([]string, 0, len(s.config.MatrixPublicAdminUserIDs))
	seen := make(map[string]struct{}, len(s.config.MatrixPublicAdminUserIDs))
	for _, configuredUserID := range s.config.MatrixPublicAdminUserIDs {
		userID := strings.TrimSpace(configuredUserID)
		if userID == "" || userID == botUserID {
			continue
		}
		if _, ok := seen[userID]; ok {
			continue
		}
		seen[userID] = struct{}{}
		adminUserIDs = append(adminUserIDs, userID)
	}
	if len(adminUserIDs) == 0 {
		s.logger.Printf("admin onboarding skipped: no human administrators configured (public admin count: %d)", len(s.config.MatrixPublicAdminUserIDs))
		return nil
	}

	spaceID, err := s.ensureSpace(ctx)
	if err != nil {
		return fmt.Errorf("ensure shared space for admin onboarding: %w", err)
	}
	s.logger.Printf("admin onboarding: shared space %q is %s; administrators: %s", s.config.SharedSpaceDisplayName, spaceID, strings.Join(adminUserIDs, ", "))
	for _, userID := range adminUserIDs {
		inSpace, err := s.poster.UserInRoom(ctx, spaceID, userID)
		if err != nil {
			return fmt.Errorf("check admin %s in shared space: %w", userID, err)
		}
		if !inSpace {
			s.logger.Printf("admin onboarding: inviting %s to shared space %s", userID, spaceID)
			if err := s.poster.InviteUserToSpace(ctx, spaceID, userID); err != nil {
				return fmt.Errorf("invite admin %s to shared space: %w", userID, err)
			}
		} else {
			s.logger.Printf("admin onboarding: %s already joined shared space %s", userID, spaceID)
		}
		if room, ok := s.store.DMRoom(userID); ok && strings.TrimSpace(room.RoomID) != "" {
			roomID, err := manager.EnsureDMRoom(ctx, userID)
			if err != nil {
				return fmt.Errorf("reconcile admin DM for %s: %w", userID, err)
			}
			registry.RegisterDMRoom(roomID, userID)
			s.logger.Printf("admin onboarding: reusing DM %s for %s", roomID, userID)
			continue
		}
		roomID, err := manager.EnsureDMRoom(ctx, userID)
		if err != nil {
			return fmt.Errorf("create admin DM for %s: %w", userID, err)
		}
		s.logger.Printf("admin onboarding: created DM %s for %s", roomID, userID)
	}
	return nil
}

func (s *Service) registerConfiguredStreams(ctx context.Context) error {
	for _, spec := range s.config.Streams {
		if !spec.Deployed() {
			continue
		}
		if err := s.RegisterStream(ctx, spec); err != nil {
			return err
		}
		if _, err := s.ensureRoom(ctx, spec); err != nil {
			return fmt.Errorf("ensure room for stream %q: %w", spec.ID, err)
		}
	}
	return nil
}

func (s *Service) Run(ctx context.Context) error {
	if err := s.HealthCheck(ctx); err != nil {
		s.logf("startup AI health check failed: %v", err)
		return err
	}
	healthDay := s.localDay(time.Now())
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	if _, err := s.RunDue(ctx, time.Now().UTC()); err != nil {
		return fmt.Errorf("startup run: %w", err)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			now = now.UTC()
			if day := s.localDay(now); day != healthDay {
				healthDay = day
				if err := s.HealthCheck(ctx); err != nil {
					s.logf("daily AI health check failed day=%s: %v", day, err)
				} else {
					s.logf("daily AI health check passed day=%s", day)
				}
			}
			if _, err := s.RunDue(ctx, now); err != nil {
				return fmt.Errorf("scheduled run: %w", err)
			}
		}
	}
}

func (s *Service) RunOnce(ctx context.Context, now time.Time) error {
	if err := s.HealthCheck(ctx); err != nil {
		return err
	}
	_, err := s.RunDue(ctx, now)
	return err
}

func (s *Service) HealthCheck(ctx context.Context) error {
	s.logf("AI health check starting")
	textHealthRequired := false
	for _, spec := range s.config.Streams {
		if !spec.Deployed() {
			continue
		}
		if s.isTextADay(spec) || (s.isWordSource(spec) && strings.TrimSpace(s.config.TextADayAIAPIKey) != "") {
			textHealthRequired = true
			break
		}
	}
	if textHealthRequired {
		if err := s.textADay.HealthCheck(ctx); err != nil {
			s.logf("Text A Day AI health check failed: %v", err)
			return err
		}
	}
	if err := s.quoteJudgeHealthCheck(ctx); err != nil {
		s.logf("quote judge AI health check failed: %v", err)
		return err
	}
	s.logf("AI health check passed")
	return nil
}

func (s *Service) localDay(now time.Time) string {
	location := s.location
	if location == nil {
		location = time.UTC
	}
	return now.In(location).Format("2006-01-02")
}

func (s *Service) RunDue(ctx context.Context, now time.Time) ([]string, error) {
	outputs := []string{}
	streams := s.Streams()
	sort.Slice(streams, func(i, j int) bool { return streams[i].ID < streams[j].ID })
	for _, spec := range streams {
		state := s.store.StreamState(spec.ID)
		due, planned, err := scheduler.Due(spec, state, now, s.location)
		if err != nil {
			return outputs, err
		}
		if !due {
			_ = planned
			continue
		}
		claimed, err := s.store.ClaimScheduledRun(spec.ID, scheduler.ScheduleDay(spec, now, s.location))
		if err != nil {
			return outputs, err
		}
		if !claimed {
			continue
		}
		output, err := s.RunStream(ctx, spec.ID, now)
		if err != nil {
			return outputs, fmt.Errorf("stream %q failed: %w", spec.ID, err)
		}
		outputs = append(outputs, output)
	}
	return outputs, nil
}

func (s *Service) RunStream(ctx context.Context, streamID string, now time.Time) (string, error) {
	defer s.lockRun()()
	s.logger.Printf("stream %s: run initiated (time=%s)", streamID, now.Format(time.RFC3339))
	start := time.Now()
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return "", fmt.Errorf("unknown stream %q", streamID)
	}
	var res string
	var err error
	if s.isTextADay(spec) {
		res, err = s.runTextADay(ctx, spec, now)
	} else if s.isTodayInHistory(spec) {
		res, err = s.runTodayInHistory(ctx, spec, now)
	} else {
		res, err = s.runStream(ctx, spec, now)
	}
	if err != nil && s.isTextADay(spec) {
		if fallbackRes, fallbackErr := s.runGutenbergPoolFallback(ctx, spec, now); fallbackErr == nil {
			s.logger.Printf("stream %s: primary run failed (%v); used Gutenberg pool fallback", streamID, err)
			return fallbackRes, nil
		} else {
			s.logger.Printf("stream %s: Gutenberg pool fallback failed: %v", streamID, fallbackErr)
		}
	}
	if err != nil && s.archive != nil && s.supportsArchiveFallback(spec) {
		if fallbackRes, fallbackErr := s.runArchiveFallback(ctx, spec, now); fallbackErr == nil {
			s.logger.Printf("stream %s: primary run failed (%v); used archive fallback", streamID, err)
			return fallbackRes, nil
		} else {
			s.logger.Printf("stream %s: archive fallback failed: %v", streamID, fallbackErr)
		}
	}
	if err != nil {
		s.logger.Printf("stream %s: run failed in %v: %v", streamID, time.Since(start), err)
	} else {
		s.logger.Printf("stream %s: run completed in %v: %s", streamID, time.Since(start), res)
	}
	return res, err
}

func (s *Service) RepeatStream(ctx context.Context, streamID string, now time.Time) (string, error) {
	defer s.lockRun()()
	s.logger.Printf("stream %s: repeat initiated (time=%s)", streamID, now.Format(time.RFC3339))
	start := time.Now()
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return "", fmt.Errorf("unknown stream %q", streamID)
	}
	rec, ok := s.store.LastShown(streamID)
	if !ok {
		return "", fmt.Errorf("stream %q has no item to repeat", streamID)
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		return "", err
	}
	choice := candidateFromRecord(spec, rec)
	if s.isWordSource(spec) {
		choice, err = s.refreshWordCandidate(ctx, spec, choice)
		if err != nil {
			return "", fmt.Errorf("repeat stream %q: %w", streamID, err)
		}
	}
	post := renderCandidate(spec, choice, now).AsPost(streamID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		s.logger.Printf("stream %s: repeat post failed in %v: %v", streamID, time.Since(start), err)
		return "", err
	}
	s.logger.Printf("stream %s: repeated %s to %s in %v", streamID, rec.ItemID, roomID, time.Since(start))
	return fmt.Sprintf("repeated %s to %s (%s)", streamID, roomID, rec.ItemID), nil
}

func (s *Service) refreshWordCandidate(ctx context.Context, spec model.StreamSpec, cached model.Candidate) (model.Candidate, error) {
	source, err := s.sourceFor(spec)
	if err != nil {
		return model.Candidate{}, fmt.Errorf("load Word source: %w", err)
	}
	candidates, _, err := source.Candidates(ctx, s.store.StreamState(spec.ID))
	if err != nil {
		return model.Candidate{}, fmt.Errorf("refresh Word source: %w", err)
	}
	word := normalizeWordTitle(cached.Title)
	for _, current := range candidates {
		if current.ItemID != cached.ItemID && normalizeWordTitle(current.Title) != word {
			continue
		}
		metadata := mergeRefreshedWordMetadata(current.Metadata, cached.Metadata)
		cached.Metadata = metadata
		if meaning := firstWordMetadata(metadata, "meaning", "definition"); meaning != "" || strings.TrimSpace(metadata["sentence"]) != "" {
			parts := make([]string, 0, 2)
			if meaning != "" {
				parts = append(parts, meaning)
			}
			if sentence := strings.TrimSpace(metadata["sentence"]); sentence != "" {
				parts = append(parts, sentence)
			}
			cached.Body = strings.Join(parts, "\n\n")
		}
		return cached, nil
	}
	return model.Candidate{}, fmt.Errorf("Word item %q is no longer present in source", cached.ItemID)
}

func mergeRefreshedWordMetadata(current, cached map[string]string) map[string]string {
	metadata := cloneMetadata(current)
	for key, value := range cached {
		if strings.TrimSpace(value) != "" {
			metadata[key] = value
		}
	}
	// Source examples may have been repaired since the item was first posted.
	// Never let an incomplete cached example hide a complete fresh one.
	currentSentence := strings.TrimSpace(current["sentence"])
	if currentSentence != "" && wordSentenceLooksComplete(currentSentence) && !wordSentenceLooksComplete(metadata["sentence"]) {
		metadata["sentence"] = currentSentence
		if source := strings.TrimSpace(current["example_source"]); source != "" {
			metadata["example_source"] = source
		}
	}
	return metadata
}

func normalizeWordTitle(value string) string {
	value = strings.TrimSpace(strings.TrimPrefix(value, "🔤 "))
	return strings.ToLower(value)
}

func (s *Service) NextStream(ctx context.Context, streamID string, now time.Time) (string, error) {
	defer s.lockRun()()
	s.logger.Printf("stream %s: next initiated (time=%s)", streamID, now.Format(time.RFC3339))
	start := time.Now()
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return "", fmt.Errorf("unknown stream %q", streamID)
	}
	if s.isTextADay(spec) {
		state := s.store.StreamState(streamID)
		if day := state.Progress["day_key"]; day != "" {
			if parsed, err := time.Parse("2006-01-02", day); err == nil {
				next := parsed.AddDate(0, 0, 1)
				if s.localDay(next) > s.localDay(now) {
					err := fmt.Errorf("%s has no newer text yet: the latest day %s is already posted and the source publishes one entry per day; try again after %s", spec.ID, s.localDay(now), s.localDay(next))
					s.logger.Printf("stream %s: %v", streamID, err)
					return "", err
				}
				now = next
			}
		}
	}
	last, hasLast := s.store.LastShown(streamID)
	if s.isTodayInHistory(spec) {
		res, err := s.runTodayInHistory(ctx, spec, now)
		if err != nil {
			s.logger.Printf("stream %s: next failed in %v: %v", streamID, time.Since(start), err)
		} else {
			s.logger.Printf("stream %s: next completed in %v: %s", streamID, time.Since(start), res)
		}
		return res, err
	}
	if s.isTextADay(spec) {
		res, err := s.runTextADay(ctx, spec, now)
		if err != nil {
			s.logger.Printf("stream %s: next failed in %v: %v", streamID, time.Since(start), err)
		} else {
			s.logger.Printf("stream %s: next completed in %v: %s", streamID, time.Since(start), res)
		}
		return res, err
	}
	src, err := s.sourceFor(spec)
	if err != nil {
		s.logger.Printf("stream %s: next load source failed in %v: %v", streamID, time.Since(start), err)
		return "", err
	}
	state := s.store.StreamState(streamID)
	state.StreamID = streamID
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	if cursor := last.Metadata["cursor"]; hasLast && cursor != "" {
		if value, parseErr := strconv.Atoi(cursor); parseErr == nil {
			state.Progress["cursor"] = strconv.Itoa(value + 1)
		}
	}
	candidates, nextState, err := src.Candidates(ctx, state)
	if err != nil {
		s.logger.Printf("stream %s: next candidates fetch failed in %v: %v", streamID, time.Since(start), err)
		return "", err
	}
	if s.isQuoteSource(spec) {
		candidates = attributableQuotes(candidates)
		candidates = s.filterArchivedQuotes(ctx, candidates)
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("stream %q has no candidates", streamID)
	}
	excludedID, excludedFingerprint := "", ""
	if hasLast {
		excludedID, excludedFingerprint = last.ItemID, last.ContentFingerprint
	}
	choice := model.Candidate{}
	decision := selection.Decision{}
	selected := false
	if s.isQuoteDBSource(spec) {
		choice, decision, err = s.pickNextQuoteDB(ctx, now, spec, candidates, state)
		if err != nil {
			return "", err
		}
		selected = true
	} else if s.isQuoteSource(spec) {
		for attempts := 0; attempts < len(candidates); attempts++ {
			choice, decision, err = s.selector.PickNext(now, streamID, s.selectionRoomID(spec), candidates, s.store, excludedID, excludedFingerprint)
			if err != nil {
				break
			}
			reject, reason, judged, judgeErr := s.shouldSkipQuoteCandidate(ctx, spec, choice)
			if judgeErr != nil {
				s.logger.Printf("stream %s: judge quote error for %s in %v: %v", streamID, choice.ItemID, time.Since(start), judgeErr)
				return "", fmt.Errorf("judge quote %q for stream %q: %w", choice.ItemID, spec.ID, judgeErr)
			}
			if !judged || !reject {
				selected = true
				break
			}
			if reason == "" {
				reason = "quote rejected by AI judge"
			}
			if err := s.store.MarkNeverShow(choice.ItemID, reason); err != nil {
				s.logger.Printf("quote judge rejected %s but failed to mark never-show: %v", choice.ItemID, err)
				break
			}
			s.logger.Printf("quote judge rejected %s: %s", choice.ItemID, reason)
		}
		if !selected {
			err := fmt.Errorf("all quote candidates were rejected by AI for stream %q", spec.ID)
			s.logger.Printf("stream %s: %v", streamID, err)
			return "", err
		}
	} else {
		choice, decision, err = s.selector.PickNext(now, streamID, s.selectionRoomID(spec), candidates, s.store, excludedID, excludedFingerprint)
		if err != nil {
			s.logger.Printf("stream %s: pick candidate failed in %v: %v", streamID, time.Since(start), err)
			return "", err
		}
		selected = true
	}
	s.logger.Printf("stream %s: selected next candidate %s (%q, weight=%.2f, reason=%s)", spec.ID, choice.ItemID, choice.Title, choice.Weight, decision.Reason)
	if s.isWordSource(spec) {
		if boosted, changed, boostErr := s.boostWordCandidate(ctx, spec, choice); boostErr != nil {
			s.logf("word sentence boost hard failure stream=%q word=%q item=%q error=%v", spec.ID, choice.Title, choice.ItemID, boostErr)
			return "", fmt.Errorf("word sentence boost for %s: %w", spec.ID, boostErr)
		} else if changed {
			choice = boosted
		}
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		s.logger.Printf("stream %s: ensure room failed in %v: %v", streamID, time.Since(start), err)
		return "", err
	}
	rendered := renderCandidate(spec, choice, now)
	post := rendered.AsPost(streamID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		s.logger.Printf("stream %s: post failed in %v: %v", streamID, time.Since(start), err)
		return "", err
	}
	raw := rawCandidate(spec, choice)
	if err := s.store.RecordSelection(model.SelectionRecord{StreamID: streamID, RoomID: roomID, SourceID: raw.SourceID, ItemID: raw.ItemID, ContentFingerprint: raw.Fingerprint(), Title: raw.Title, Body: raw.Body, Messages: append([]string(nil), raw.Messages...), Status: "shown", Reason: "manual next: " + decision.Reason, SelectedAt: now.UTC(), ShownAt: now.UTC(), Weight: raw.Weight, Metadata: raw.Metadata}); err != nil {
		return "", err
	}
	state.LastRunAt, state.LastItemID, state.RoomID, state.SpaceID, state.Progress = now.UTC(), raw.ItemID, roomID, spec.Room.SpaceID, nextState.Progress
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	s.logger.Printf("stream %s: next posted %s to %s (%s) in %v", streamID, raw.ItemID, roomID, raw.Title, time.Since(start))
	return fmt.Sprintf("posted %s to %s (%s)", streamID, roomID, raw.ItemID), nil
}

func (s *Service) pickStreamCandidate(ctx context.Context, now time.Time, spec model.StreamSpec, candidates []model.Candidate, state model.StreamState, useTrends bool) (model.Candidate, selection.Decision, []string, bool, error) {
	if s.isQuoteDBSource(spec) {
		return s.pickQuoteDBCandidate(ctx, now, spec, candidates, state, useTrends)
	}
	if s.isWordSource(spec) {
		if strings.TrimSpace(s.config.TextADayAIAPIKey) == "" {
			candidates = candidatesWithExamples(candidates)
		}
		if useTrends && s.trendsConfigured() {
			return s.pickTrendingWordCandidate(ctx, now, spec, candidates, state)
		}
		choice, decision, err := s.selector.PickForward(now, spec.ID, s.selectionRoomID(spec), candidates, s.store, spec.Selection.FreshFirst, repeatDelay(spec), state.LastItemID)
		return choice, decision, state.Pending, true, err
	}
	choice, decision, err := s.selector.Pick(now, spec.ID, s.selectionRoomID(spec), candidates, s.store, spec.Selection.FreshFirst, repeatDelay(spec))
	return choice, decision, state.Pending, true, err
}

func candidatesWithExamples(candidates []model.Candidate) []model.Candidate {
	filtered := make([]model.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if strings.TrimSpace(candidate.Metadata["sentence"]) != "" {
			filtered = append(filtered, candidate)
		}
	}
	if len(filtered) == 0 {
		return candidates
	}
	return filtered
}

func (s *Service) PreviewStream(ctx context.Context, streamID string, now time.Time) (PreviewResult, error) {
	defer s.lockRun()()
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return PreviewResult{}, fmt.Errorf("unknown stream %q", streamID)
	}
	if s.isTextADay(spec) {
		return s.previewTextADay(ctx, spec, now)
	}
	src, err := s.sourceFor(spec)
	if err != nil {
		return PreviewResult{}, err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	candidates, _, err := src.Candidates(ctx, state)
	if err != nil {
		return PreviewResult{}, err
	}
	if s.isQuoteSource(spec) {
		candidates = attributableQuotes(candidates)
		if len(candidates) == 0 {
			return PreviewResult{}, fmt.Errorf("quote stream %q has no attributable quotes", spec.ID)
		}
	}
	choice := model.Candidate{}
	decision := selection.Decision{}
	selected := false
	if s.isQuoteSource(spec) {
		for attempts := 0; attempts < len(candidates); attempts++ {
			choice, decision, err = s.selector.Pick(now, spec.ID, s.selectionRoomID(spec), candidates, s.store, spec.Selection.FreshFirst, repeatDelay(spec))
			if err != nil {
				break
			}
			reject, reason, judged, judgeErr := s.shouldSkipQuoteCandidate(ctx, spec, choice)
			if judgeErr != nil {
				return PreviewResult{}, fmt.Errorf("judge quote %q for stream %q: %w", choice.ItemID, spec.ID, judgeErr)
			}
			if !judged || !reject {
				selected = true
				break
			}
			if reason == "" {
				reason = "quote rejected by AI judge"
			}
			if err := s.store.MarkNeverShow(choice.ItemID, reason); err != nil {
				s.logger.Printf("quote judge rejected %s but failed to mark never-show: %v", choice.ItemID, err)
				break
			}
			s.logger.Printf("quote judge rejected %s: %s", choice.ItemID, reason)
		}
		if !selected {
			return PreviewResult{}, fmt.Errorf("all quote candidates were rejected by AI for stream %q", spec.ID)
		}
	} else {
		choice, decision, _, _, err = s.pickStreamCandidate(ctx, now, spec, candidates, state, true)
		if err != nil {
			return PreviewResult{}, err
		}
		selected = true
	}
	if s.isWordSource(spec) {
		if boosted, changed, err := s.boostWordCandidate(ctx, spec, choice); err != nil {
			s.logf("word sentence boost hard failure stream=%q word=%q item=%q error=%v", spec.ID, choice.Title, choice.ItemID, err)
			return PreviewResult{}, fmt.Errorf("word sentence boost for %s: %w", spec.ID, err)
		} else if changed {
			choice = boosted
		}
	}
	return PreviewResult{Spec: spec, Candidate: choice, Decision: decision}, nil
}

func (s *Service) runStream(ctx context.Context, spec model.StreamSpec, now time.Time) (string, error) {
	if s.isTextADay(spec) {
		return s.runTextADay(ctx, spec, now)
	}
	src, err := s.sourceFor(spec)
	if err != nil {
		return "", err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	if state.Progress == nil {
		state.Progress = map[string]string{}
	}
	candidates, nextState, err := src.Candidates(ctx, state)
	if err != nil {
		return "", fmt.Errorf("load source for stream %q: %w", spec.ID, err)
	}
	choice := model.Candidate{}
	decision := selection.Decision{}
	pending := state.Pending
	advanceCursor := true
	selected := false
	if s.isQuoteSource(spec) {
		candidates = attributableQuotes(candidates)
		if len(candidates) == 0 {
			return "", fmt.Errorf("quote stream %q has no attributable quotes", spec.ID)
		}
		for attempts := 0; attempts < len(candidates); attempts++ {
			choice, decision, err = s.selector.Pick(now, spec.ID, s.selectionRoomID(spec), candidates, s.store, spec.Selection.FreshFirst, repeatDelay(spec))
			if err != nil {
				break
			}
			reject, reason, judged, judgeErr := s.shouldSkipQuoteCandidate(ctx, spec, choice)
			if judgeErr != nil {
				return "", fmt.Errorf("judge quote %q for stream %q: %w", choice.ItemID, spec.ID, judgeErr)
			}
			if !judged || !reject {
				selected = true
				break
			}
			if reason == "" {
				reason = "quote rejected by AI judge"
			}
			if err := s.store.MarkNeverShow(choice.ItemID, reason); err != nil {
				s.logger.Printf("quote judge rejected %s but failed to mark never-show: %v", choice.ItemID, err)
				break
			}
			s.logger.Printf("quote judge rejected %s: %s", choice.ItemID, reason)
		}
		if !selected {
			return "", fmt.Errorf("all quote candidates were rejected by AI for stream %q", spec.ID)
		}
	} else {
		choice, decision, pending, advanceCursor, err = s.pickStreamCandidate(ctx, now, spec, candidates, state, true)
		if err != nil {
			return "", fmt.Errorf("select candidate for stream %q: %w", spec.ID, err)
		}
		selected = true
	}
	s.logger.Printf("stream %s: selected candidate %s (%q, weight=%.2f, reason=%s)", spec.ID, choice.ItemID, choice.Title, choice.Weight, decision.Reason)
	if selected && s.isWordSource(spec) {
		if boosted, changed, err := s.boostWordCandidate(ctx, spec, choice); err != nil {
			s.logf("word sentence boost hard failure stream=%q word=%q item=%q error=%v", spec.ID, choice.Title, choice.ItemID, err)
			return "", fmt.Errorf("word sentence boost for %s: %w", spec.ID, err)
		} else if changed {
			choice = boosted
		}
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		s.logger.Printf("stream %s: ensure room failed: %v", spec.ID, err)
		return "", err
	}
	rendered := renderCandidate(spec, choice, now)
	post := rendered.AsPost(spec.ID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		s.logger.Printf("stream %s: post to room %s failed: %v", spec.ID, roomID, err)
		return "", err
	}
	raw := rawCandidate(spec, choice)
	rec := model.SelectionRecord{StreamID: spec.ID, RoomID: roomID, SourceID: raw.SourceID, ItemID: raw.ItemID, ContentFingerprint: raw.Fingerprint(), Title: raw.Title, Body: raw.Body, Messages: append([]string(nil), raw.Messages...), Status: "shown", Reason: decision.Reason, SelectedAt: now.UTC(), ShownAt: now.UTC(), Weight: raw.Weight, Metadata: raw.Metadata}
	if err := s.store.RecordSelection(rec); err != nil {
		return "", err
	}
	state.LastRunAt = now.UTC()
	if advanceCursor {
		state.LastItemID = raw.ItemID
	}
	state.Pending = pending
	state.RoomID = roomID
	state.SpaceID = spec.Room.SpaceID
	state.Progress = nextState.Progress
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	s.logger.Printf("stream %s: posted candidate %s to room %s", spec.ID, choice.ItemID, roomID)
	return fmt.Sprintf("posted %s to %s (%s)", spec.ID, roomID, choice.ItemID), nil
}

func (s *Service) runGutenbergPoolFallback(ctx context.Context, spec model.StreamSpec, now time.Time) (string, error) {
	if strings.TrimSpace(s.gutenbergPool) == "" {
		return "", fmt.Errorf("gutenberg pool path is not configured")
	}
	if _, err := os.Stat(s.gutenbergPool); err != nil {
		return "", fmt.Errorf("gutenberg pool unavailable at %s: %w", s.gutenbergPool, err)
	}
	candidates, err := feeds.LoadGutenbergPool(ctx, s.gutenbergPool)
	if err != nil {
		return "", err
	}
	recent := s.store.RecentSelections(spec.ID, 10000)
	seenItem := map[string]struct{}{}
	seenFingerprint := map[string]struct{}{}
	for _, rec := range recent {
		if rec.ItemID != "" {
			seenItem[rec.ItemID] = struct{}{}
		}
		if rec.ContentFingerprint != "" {
			seenFingerprint[rec.ContentFingerprint] = struct{}{}
		}
	}
	var choice model.Candidate
	found := false
	for _, candidate := range candidates {
		if _, ok := seenItem[candidate.ItemID]; ok {
			continue
		}
		if fp := candidate.Fingerprint(); fp != "" {
			if _, ok := seenFingerprint[fp]; ok {
				continue
			}
		}
		choice = candidate
		found = true
		break
	}
	if !found {
		return "", fmt.Errorf("no unused Gutenberg pool passage for stream %q", spec.ID)
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		return "", err
	}
	raw := rawCandidate(spec, choice)
	rendered := renderCandidate(spec, raw, now)
	post := rendered.AsPost(spec.ID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		return "", err
	}
	rec := model.SelectionRecord{
		StreamID:           spec.ID,
		RoomID:             roomID,
		SourceID:           "gutenberg-pool",
		ItemID:             raw.ItemID,
		ContentFingerprint: raw.Fingerprint(),
		Title:              raw.Title,
		Body:               raw.Body,
		Messages:           append([]string(nil), raw.Messages...),
		Status:             "shown",
		Reason:             "gutenberg pool fallback",
		SelectedAt:         now.UTC(),
		ShownAt:            now.UTC(),
		Weight:             raw.Weight,
		Metadata:           raw.Metadata,
	}
	if err := s.store.RecordSelection(rec); err != nil {
		return "", err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	state.RoomID = roomID
	state.SpaceID = spec.Room.SpaceID
	state.LastRunAt = now.UTC()
	state.LastItemID = raw.ItemID
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	return fmt.Sprintf("posted %s to %s (%s)", spec.ID, roomID, raw.ItemID), nil
}

func (s *Service) supportsArchiveFallback(spec model.StreamSpec) bool {
	return spec.ID == "text-a-day" || spec.ID == "word-of-the-day"
}

func (s *Service) runArchiveFallback(ctx context.Context, spec model.StreamSpec, now time.Time) (string, error) {
	candidates, err := s.archive.Candidates(ctx, spec.ID, now.AddDate(-1, 0, 0), 500)
	if err != nil {
		return "", err
	}
	recent := s.store.RecentSelections(spec.ID, 10000)
	seenItem := map[string]struct{}{}
	seenFingerprint := map[string]struct{}{}
	for _, rec := range recent {
		if rec.ItemID != "" {
			seenItem[rec.ItemID] = struct{}{}
		}
		if rec.ContentFingerprint != "" {
			seenFingerprint[rec.ContentFingerprint] = struct{}{}
		}
	}
	var choice model.Candidate
	found := false
	for _, candidate := range candidates {
		if _, ok := seenItem[candidate.ItemID]; ok {
			continue
		}
		if fp := candidate.Fingerprint(); fp != "" {
			if _, ok := seenFingerprint[fp]; ok {
				continue
			}
		}
		choice = candidate
		found = true
		break
	}
	if !found {
		return "", fmt.Errorf("no eligible archive item older than one year for stream %q", spec.ID)
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		return "", err
	}
	raw := rawCandidate(spec, choice)
	rendered := renderCandidate(spec, raw, now)
	post := rendered.AsPost(spec.ID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		return "", err
	}
	rec := model.SelectionRecord{
		StreamID:           spec.ID,
		RoomID:             roomID,
		SourceID:           "archive",
		ItemID:             raw.ItemID,
		ContentFingerprint: raw.Fingerprint(),
		Title:              raw.Title,
		Body:               raw.Body,
		Messages:           append([]string(nil), raw.Messages...),
		Status:             "shown",
		Reason:             "archive fallback",
		SelectedAt:         now.UTC(),
		ShownAt:            now.UTC(),
		Weight:             raw.Weight,
		Metadata:           raw.Metadata,
	}
	if err := s.store.RecordSelection(rec); err != nil {
		return "", err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	state.RoomID = roomID
	state.SpaceID = spec.Room.SpaceID
	state.LastRunAt = now.UTC()
	state.LastItemID = raw.ItemID
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	s.logger.Printf("stream %s: posted archive fallback %s (archived %s) to room %s", spec.ID, raw.ItemID, raw.Metadata["archive_posted_at"], roomID)
	return fmt.Sprintf("posted %s to %s (archive fallback %s)", spec.ID, roomID, raw.ItemID), nil
}

func (s *Service) filterArchivedQuotes(ctx context.Context, candidates []model.Candidate) []model.Candidate {
	if s.archive == nil {
		return candidates
	}
	kept := make([]model.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		quote := strings.TrimSpace(candidate.Metadata["quote"])
		author := strings.TrimSpace(candidate.Metadata["author"])
		if author == "" {
			author = strings.TrimSpace(candidate.Title)
		}
		if quote != "" {
			posted, err := s.archive.HasQuote(ctx, quote, author)
			if err != nil {
				s.logger.Printf("archive quote check failed: %v", err)
			} else if posted {
				continue
			}
		}
		kept = append(kept, candidate)
	}
	return kept
}

func candidateFromRecord(spec model.StreamSpec, rec model.SelectionRecord) model.Candidate {
	candidate := model.Candidate{StreamID: rec.StreamID, SourceID: rec.SourceID, ItemID: rec.ItemID, Title: rec.Title, Body: rec.Body, Messages: append([]string(nil), rec.Messages...), Weight: rec.Weight, Metadata: cloneMetadata(rec.Metadata)}
	if isWordKind(spec.Source.Kind) {
		if word := strings.TrimSpace(candidate.Metadata["word"]); word != "" {
			candidate.Title = word
		}
		meaning := firstWordMetadata(candidate.Metadata, "meaning", "definition")
		sentence := strings.TrimSpace(candidate.Metadata["sentence"])
		if meaning != "" || sentence != "" {
			parts := make([]string, 0, 2)
			if meaning != "" {
				parts = append(parts, meaning)
			}
			if sentence != "" {
				parts = append(parts, sentence)
			}
			candidate.Body = strings.Join(parts, "\n\n")
		}
		candidate.Messages = nil
		delete(candidate.Metadata, "fallback_warning")
	}
	if isTextADaySpec(spec) {
		candidate.Messages = withoutTextADayHeader(candidate.Messages)
		if len(candidate.Messages) > 0 {
			candidate.Body = strings.Join(candidate.Messages, "\n\n")
		} else {
			candidate.Body = withoutTextADayPrefix(candidate.Body)
		}
	}
	if isQuoteKind(spec.Source.Kind) {
		candidate.Messages = withoutLegacyQuoteTitle(candidate.Title, withoutDailyHeader(candidate.Messages))
	}
	return candidate
}

func rawCandidate(spec model.StreamSpec, candidate model.Candidate) model.Candidate {
	raw := candidate
	raw.Messages = append([]string(nil), candidate.Messages...)
	raw.Metadata = cloneMetadata(candidate.Metadata)
	if isTextADaySpec(spec) {
		raw.Messages = withoutTextADayHeader(raw.Messages)
	} else if isQuoteKind(spec.Source.Kind) {
		raw.Messages = withoutLegacyQuoteTitle(candidate.Title, withoutDailyHeader(raw.Messages))
	}
	return raw
}

func renderCandidate(spec model.StreamSpec, candidate model.Candidate, now time.Time) model.Candidate {
	rendered := candidate
	rendered.Metadata = cloneMetadata(candidate.Metadata)
	if isWordKind(spec.Source.Kind) {
		rendered.Body = formatWordBody(rendered)
		rendered.Title = boldWordTitle(rendered.Title)
	}
	if isQuoteKind(spec.Source.Kind) {
		rendered.Messages = withoutLegacyQuoteTitle(rendered.Title, withoutDailyHeader(rendered.Messages))
		if len(rendered.Messages) == 0 {
			if strings.TrimSpace(rendered.Body) != "" {
				rendered.Messages = []string{rendered.Body}
			} else {
				rendered.Messages = []string{rendered.Title}
			}
		}
		rendered.Messages = withDailyHeader(now, rendered.Messages, rendered.Title, rendered.Body)
	} else if isTextADaySpec(spec) {
		rendered.Messages = withoutTextADayHeader(rendered.Messages)
		if len(rendered.Messages) == 0 && strings.TrimSpace(rendered.Body) != "" {
			rendered.Messages = []string{withoutTextADayPrefix(rendered.Body)}
		}
		rendered.Messages = withDailyHeader(now, rendered.Messages, rendered.Title, rendered.Body)
	} else {
		rendered.Messages = withDailyHeader(now, rendered.Messages, rendered.Title, rendered.Body)
	}
	return rendered
}

func isWordKind(kind string) bool {
	kind = normalizeKind(kind)
	return kind == "vocab_csv" || kind == "vocab"
}

func isQuoteKind(kind string) bool {
	kind = normalizeKind(kind)
	return kind == "quote_csv" || kind == "quote" || kind == "quote_text" || kind == "quote_db"
}

func isTextADaySpec(spec model.StreamSpec) bool {
	return spec.ID == "text-a-day" || normalizeKind(spec.Source.Kind) == "text_a_day"
}

func cloneMetadata(in map[string]string) map[string]string {
	out := make(map[string]string, len(in)+1)
	for key, value := range in {
		out[key] = value
	}
	return out
}

func withDailyHeader(now time.Time, messages []string, title, body string) []string {
	header := fmt.Sprintf("📅 %s · %s", now.Format("Monday"), now.Format("2 January 2006"))
	if len(messages) == 0 {
		messages = []string{title, body}
	} else {
		messages = append([]string(nil), messages...)
	}
	if strings.HasPrefix(messages[0], "📅 ") {
		return messages
	}
	messages[0] = header + "\n\n" + messages[0]
	return messages
}

func withoutDailyHeader(messages []string) []string {
	messages = append([]string(nil), messages...)
	if len(messages) == 0 || !strings.HasPrefix(messages[0], "📅 ") {
		return messages
	}
	if separator := strings.Index(messages[0], "\n\n"); separator >= 0 {
		messages[0] = messages[0][separator+2:]
	} else {
		messages = messages[1:]
	}
	return messages
}

func withoutTextADayHeader(messages []string) []string {
	messages = withoutDailyHeader(messages)
	for i := 0; i < len(messages); i++ {
		if strings.HasPrefix(strings.TrimSpace(messages[i]), "📅 ") {
			messages = append(messages[:i], messages[i+1:]...)
			i--
			continue
		}
		cleaned := withoutTextADayPrefix(messages[i])
		if strings.TrimSpace(cleaned) == "" {
			messages = append(messages[:i], messages[i+1:]...)
			i--
			continue
		}
		messages[i] = cleaned
		break
	}
	return messages
}

func withoutTextADayPrefix(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	const prefix = "Text of the day:"
	if !strings.HasPrefix(trimmed, prefix) {
		return value
	}
	return strings.TrimLeft(trimmed[len(prefix):], " \t\r\n")
}

func withoutLegacyQuoteTitle(title string, messages []string) []string {
	if len(messages) < 2 || !strings.EqualFold(strings.TrimSpace(messages[0]), strings.TrimSpace(title)) {
		return messages
	}
	if strings.Contains(messages[1], "— "+strings.TrimSpace(title)) {
		return append([]string(nil), messages[1:]...)
	}
	return messages
}

func boldWordTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" || strings.HasPrefix(title, "🔤 ") {
		return title
	}
	return "🔤 " + unicodeBold(title)
}

func attributableQuotes(candidates []model.Candidate) []model.Candidate {
	filtered := make([]model.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if feeds.ValidQuoteCandidate(candidate) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered
}

func (s *Service) ensureSpace(ctx context.Context) (string, error) {
	spaceID, err := s.poster.EnsureSpace(ctx, s.config.SharedSpaceName, s.config.SharedSpaceDisplayName)
	if err != nil {
		return "", err
	}
	if avatarURL := strings.TrimSpace(s.config.SharedSpaceAvatarURL); avatarURL != "" {
		if setter, ok := s.poster.(interface {
			SetRoomAvatar(context.Context, string, string) error
		}); ok {
			if err := setter.SetRoomAvatar(ctx, spaceID, avatarURL); err != nil {
				return "", fmt.Errorf("set shared space avatar: %w", err)
			}
		}
	}
	return spaceID, nil
}

func (s *Service) ensureRoom(ctx context.Context, spec model.StreamSpec) (string, error) {
	roomID, err := s.ensureRoomCore(ctx, spec)
	if err != nil {
		return "", err
	}
	if avatarURL := strings.TrimSpace(spec.Room.AvatarURL); avatarURL != "" {
		if setter, ok := s.poster.(interface {
			SetRoomAvatar(context.Context, string, string) error
		}); ok {
			if err := setter.SetRoomAvatar(ctx, roomID, avatarURL); err != nil {
				return "", fmt.Errorf("set room avatar: %w", err)
			}
		}
	}
	return roomID, nil
}

func (s *Service) ensureRoomCore(ctx context.Context, spec model.StreamSpec) (string, error) {
	if spec.Room.RoomID != "" {
		if spec.Kind == model.StreamKindPublic {
			roomID, err := s.poster.EnsureRoom(ctx, spec)
			if err != nil {
				return "", err
			}
			spaceID := spec.Room.SpaceID
			if spaceID == "" {
				spaceID, err = s.ensureSpace(ctx)
				if err != nil {
					return "", err
				}
			} else if reconciler, ok := s.poster.(interface {
				ReconcilePublicSpace(context.Context, string, string, string) error
			}); ok {
				if err := reconciler.ReconcilePublicSpace(ctx, spaceID, s.config.SharedSpaceName, s.config.SharedSpaceDisplayName); err != nil {
					return "", err
				}
				if avatarURL := strings.TrimSpace(s.config.SharedSpaceAvatarURL); avatarURL != "" {
					if setter, ok := s.poster.(interface {
						SetRoomAvatar(context.Context, string, string) error
					}); ok {
						if err := setter.SetRoomAvatar(ctx, spaceID, avatarURL); err != nil {
							return "", fmt.Errorf("set shared space avatar: %w", err)
						}
					}
				}
			}
			if err := s.poster.AddRoomToSpace(ctx, spaceID, roomID); err != nil {
				return "", err
			}
			spec.Room.SpaceID = spaceID
		}
		if room, ok := s.store.Room(spec.ID); !ok || room.RoomID != spec.Room.RoomID || room.SpaceID != spec.Room.SpaceID || room.Name != spec.Room.Name || room.Kind != string(spec.Kind) {
			if err := s.store.SetRoom(model.RoomState{StreamID: spec.ID, RoomID: spec.Room.RoomID, SpaceID: spec.Room.SpaceID, Name: spec.Room.Name, Kind: string(spec.Kind), CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}); err != nil {
				return "", err
			}
		}
		return spec.Room.RoomID, nil
	}
	if room, ok := s.store.Room(spec.ID); ok && room.RoomID != "" {
		if spec.Kind == model.StreamKindPublic {
			spec.Room.RoomID = room.RoomID
			roomID, err := s.poster.EnsureRoom(ctx, spec)
			if err != nil {
				return "", err
			}
			spaceID := room.SpaceID
			if spaceID == "" {
				spaceID, err = s.ensureSpace(ctx)
				if err != nil {
					return "", err
				}
			} else if reconciler, ok := s.poster.(interface {
				ReconcilePublicSpace(context.Context, string, string, string) error
			}); ok {
				if err := reconciler.ReconcilePublicSpace(ctx, spaceID, s.config.SharedSpaceName, s.config.SharedSpaceDisplayName); err != nil {
					return "", err
				}
				if avatarURL := strings.TrimSpace(s.config.SharedSpaceAvatarURL); avatarURL != "" {
					if setter, ok := s.poster.(interface {
						SetRoomAvatar(context.Context, string, string) error
					}); ok {
						if err := setter.SetRoomAvatar(ctx, spaceID, avatarURL); err != nil {
							return "", fmt.Errorf("set shared space avatar: %w", err)
						}
					}
				}
			}
			if err := s.poster.AddRoomToSpace(ctx, spaceID, roomID); err != nil {
				return "", err
			}
			if room.SpaceID != spaceID {
				room.SpaceID = spaceID
				_ = s.store.SetRoom(room)
			}
		}
		return room.RoomID, nil
	}
	roomID, err := s.poster.EnsureRoom(ctx, spec)
	if err != nil {
		return "", err
	}
	spaceID := spec.Room.SpaceID
	if spec.Kind == model.StreamKindPublic {
		if spaceID == "" {
			spaceID, err = s.ensureSpace(ctx)
			if err != nil {
				return "", err
			}
		} else if reconciler, ok := s.poster.(interface {
			ReconcilePublicSpace(context.Context, string, string, string) error
		}); ok {
			if err := reconciler.ReconcilePublicSpace(ctx, spaceID, s.config.SharedSpaceName, s.config.SharedSpaceDisplayName); err != nil {
				return "", err
			}
			if avatarURL := strings.TrimSpace(s.config.SharedSpaceAvatarURL); avatarURL != "" {
				if setter, ok := s.poster.(interface {
					SetRoomAvatar(context.Context, string, string) error
				}); ok {
					if err := setter.SetRoomAvatar(ctx, spaceID, avatarURL); err != nil {
						return "", fmt.Errorf("set shared space avatar: %w", err)
					}
				}
			}
		}
		if err := s.poster.AddRoomToSpace(ctx, spaceID, roomID); err != nil {
			return "", err
		}
	}
	room := model.RoomState{StreamID: spec.ID, RoomID: roomID, SpaceID: spaceID, Name: spec.Room.Name, Kind: spec.Room.Kind, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	if err := s.store.SetRoom(room); err != nil {
		return "", err
	}
	return roomID, nil
}

func (s *Service) selectionRoomID(spec model.StreamSpec) string {
	if spec.Room.RoomID != "" {
		return spec.Room.RoomID
	}
	if room, ok := s.store.Room(spec.ID); ok {
		return room.RoomID
	}
	return ""
}

func (s *Service) RegisterStream(ctx context.Context, spec model.StreamSpec) error {
	if spec.Enabled == nil {
		spec.Enabled = model.BoolPtr(true)
	}
	if spec.Schedule.Timezone == "" {
		spec.Schedule.Timezone = s.config.Timezone
	}
	if spec.Schedule.DailyAt == "" {
		spec.Schedule.DailyAt = s.config.DefaultDailyTime
	}
	if spec.Selection.MaxCandidates == 0 {
		spec.Selection.MaxCandidates = 128
	}
	if spec.Selection.RepeatDelayDays == 0 {
		spec.Selection.RepeatDelayDays = 3650
	}
	if spec.Source.WeightBias == 0 {
		spec.Source.WeightBias = 0
	}
	if spec.CreatedAt.IsZero() {
		spec.CreatedAt = time.Now().UTC()
	}
	spec.UpdatedAt = time.Now().UTC()
	s.upsertConfigStream(spec)
	if err := s.saveConfig(); err != nil {
		return err
	}
	delete(s.feeds, spec.ID)
	if s.isTextADay(spec) || s.isTodayInHistory(spec) {
		return s.store.RegisterSpec(spec)
	}
	if err := s.store.RegisterSpec(spec); err != nil {
		return err
	}
	if spec.Source.Kind != "" {
		source, err := s.sourceFor(spec)
		if err != nil {
			return err
		}
		s.feeds[spec.ID] = source
	}
	return nil
}

func (s *Service) UpdateStreamSource(ctx context.Context, streamID string, source model.SourceSpec) error {
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return fmt.Errorf("unknown stream %q", streamID)
	}
	spec.Source = source
	spec.UpdatedAt = time.Now().UTC()
	s.upsertConfigStream(spec)
	if err := s.saveConfig(); err != nil {
		return err
	}
	delete(s.feeds, streamID)
	if s.isTextADay(spec) || s.isTodayInHistory(spec) {
		return s.store.RegisterSpec(spec)
	}
	return s.store.RegisterSpec(spec)
}

func (s *Service) sourceFor(spec model.StreamSpec) (feeds.Source, error) {
	if s.isTextADay(spec) {
		return nil, fmt.Errorf("text-a-day uses a dedicated engine")
	}
	if source, ok := s.feeds[spec.ID]; ok {
		return source, nil
	}
	var source feeds.Source
	switch feeds.NormalizeKind(spec.Source.Kind) {
	case "static":
		source = &feeds.StaticSource{Spec: spec.Source}
	case "quote_db":
		if strings.TrimSpace(spec.Source.Path) == "" {
			return nil, fmt.Errorf("quote stream %q requires source path", spec.ID)
		}
		spec.Source.Path = s.resolveDataPath(spec.Source.Path, "")
		source = &feeds.QuoteDBSource{Spec: spec.Source}
	case "csv", "quote_csv", "quote", "quote_text", "quote_plaintext", "vocab_csv", "vocab":
		if normalizeKind(spec.Source.Kind) == "quote_text" || normalizeKind(spec.Source.Kind) == "quote_plaintext" {
			if strings.TrimSpace(spec.Source.Path) == "" && strings.TrimSpace(spec.Source.URL) == "" {
				return nil, fmt.Errorf("quote stream %q requires source path or URL", spec.ID)
			}
			if strings.TrimSpace(spec.Source.Path) == "" {
				spec.Source.Path = spec.Source.URL
			}
			spec.Source.Path = s.resolveDataPath(spec.Source.Path, "")
			source = &feeds.QuoteSource{Spec: spec.Source}
			break
		}
		corpusSpec := spec.Source
		source = &feeds.CorpusSource{Spec: corpusSpec}
	case "html":
		source = &feeds.HTMLSource{Spec: spec.Source}
	case "book":
		source = &feeds.BookSource{Spec: spec.Source}
	case "json":
		source = &feeds.JSONSource{Spec: spec.Source}
	case "apod", "nasa_apod", "nasa_image_of_day":
		source = &feeds.APODSource{Spec: spec.Source}
	default:
		return nil, feeds.UnknownKindError(spec.Source.Kind)
	}
	s.feeds[spec.ID] = source
	return source, nil
}

func (s *Service) Streams() []model.StreamSpec {
	return s.storeSpecs()
}

func (s *Service) ConfiguredStreams() []model.StreamSpec {
	items := make([]model.StreamSpec, 0, len(s.config.Streams))
	for _, spec := range s.config.Streams {
		items = append(items, spec)
	}
	return items
}

func (s *Service) ConfiguredStream(streamID string) (model.StreamSpec, bool) {
	for _, spec := range s.config.Streams {
		if spec.ID == streamID {
			return spec, true
		}
	}
	return model.StreamSpec{}, false
}

func (s *Service) storeSpecs() []model.StreamSpec {
	items := s.store.Specs()
	streams := make([]model.StreamSpec, 0, len(items))
	for _, spec := range items {
		streams = append(streams, spec)
	}
	return streams
}

func (s *Service) streamSpec(streamID string) (model.StreamSpec, bool) {
	for _, spec := range s.Streams() {
		if spec.ID == streamID {
			return spec, true
		}
	}
	return model.StreamSpec{}, false
}

func repeatDelay(spec model.StreamSpec) time.Duration {
	days := spec.Selection.RepeatDelayDays
	if days <= 0 {
		days = spec.Source.RepeatDelayDays
	}
	if days <= 0 {
		days = 3650
	}
	return time.Duration(days) * 24 * time.Hour
}

func (s *Service) Status() model.Status {
	status := s.store.Status()
	for i := range status.Streams {
		if spec, ok := s.streamSpec(status.Streams[i].ID); ok {
			state := s.store.StreamState(spec.ID)
			due, nextRun, err := scheduler.Due(spec, state, time.Now().UTC(), s.location)
			if err == nil {
				status.Streams[i].Due = due
				status.Streams[i].NextRunAt = nextRun
			}
		}
	}
	return status
}

func (s *Service) RecentSelections(streamID string, limit int) []model.SelectionRecord {
	return s.store.RecentSelections(streamID, limit)
}

func (s *Service) RecordFeedback(ctx context.Context, rec model.FeedbackRecord) error {
	return s.store.RecordFeedback(rec)
}

func (s *Service) RecentFeedback(streamID string, limit int) []model.FeedbackRecord {
	return s.store.RecentFeedback(streamID, limit)
}

func (s *Service) EnsureRoom(ctx context.Context, spec model.StreamSpec) (string, error) {
	return s.ensureRoom(ctx, spec)
}

func (s *Service) RoomState(streamID string) (model.RoomState, bool) {
	return s.store.Room(streamID)
}

func (s *Service) SetRoom(ctx context.Context, streamID, roomID, spaceID string) error {
	room := model.RoomState{StreamID: streamID, RoomID: roomID, SpaceID: spaceID, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	return s.store.SetRoom(room)
}

func (s *Service) InviteUser(ctx context.Context, streamID, userID string) error {
	if userID == "" {
		return fmt.Errorf("user id is required")
	}
	spec, ok := s.streamSpec(streamID)
	if !ok {
		return fmt.Errorf("unknown stream %q", streamID)
	}
	room, ok := s.store.Room(streamID)
	if !ok || room.RoomID == "" {
		room.RoomID = spec.Room.RoomID
	}
	if room.RoomID == "" {
		return fmt.Errorf("stream %q has no room", streamID)
	}
	return s.poster.InviteUser(ctx, room.RoomID, userID)
}

func (s *Service) InviteUserToSpace(ctx context.Context, spaceID, userID string) error {
	return s.poster.InviteUserToSpace(ctx, spaceID, userID)
}

func (s *Service) UserInRoom(ctx context.Context, roomID, userID string) (bool, error) {
	return s.poster.UserInRoom(ctx, roomID, userID)
}

func (s *Service) DeployStream(ctx context.Context, streamID string) error {
	spec, ok := s.ConfiguredStream(streamID)
	if !ok {
		return fmt.Errorf("unknown stream %q", streamID)
	}
	if spec.Enabled == nil || !*spec.Enabled {
		spec.Enabled = model.BoolPtr(true)
		s.upsertConfigStream(spec)
		if err := s.saveConfig(); err != nil {
			return err
		}
	}
	if err := s.RegisterStream(ctx, spec); err != nil {
		return err
	}
	if _, err := s.ensureRoom(ctx, spec); err != nil {
		return err
	}
	return nil
}

func (s *Service) RemoveStream(ctx context.Context, streamID string) error {
	spec, ok := s.ConfiguredStream(streamID)
	if !ok {
		if active, exists := s.streamSpec(streamID); exists {
			spec = active
			ok = true
		}
	}
	if !ok {
		return fmt.Errorf("unknown stream %q", streamID)
	}
	if err := s.cleanupStream(ctx, spec); err != nil {
		return err
	}
	s.removeConfigStream(streamID)
	if err := s.saveConfig(); err != nil {
		return err
	}
	delete(s.feeds, streamID)
	return s.store.RemoveStream(streamID)
}

func (s *Service) Uninstall(ctx context.Context) error {
	if closer, ok := s.poster.(interface{ Close() error }); ok {
		if err := closer.Close(); err != nil {
			return err
		}
	}
	rooms := s.store.Status().Rooms
	spaces := map[string]struct{}{}
	for _, room := range rooms {
		if room.SpaceID != "" {
			spaces[room.SpaceID] = struct{}{}
		}
	}
	for _, spec := range s.Streams() {
		if err := s.cleanupStream(ctx, spec); err != nil {
			return err
		}
	}
	for spaceID := range spaces {
		if err := s.poster.LeaveRoom(ctx, spaceID); err != nil {
			s.logger.Printf("cleanup leave space %s: %v", spaceID, err)
		}
	}
	if err := s.store.Reset(); err != nil {
		return err
	}
	s.config.MatrixHomeserver = ""
	s.config.MatrixAccessToken = ""
	s.config.MatrixUserID = ""
	s.config.MatrixCryptoPickleKey = ""
	s.config.TextADayAIAPIKey = ""
	s.config.TextADayAIModels = nil
	s.config.TextADayAIURLs = nil
	s.config.QuoteAIAPIKey = ""
	s.config.QuoteAIModels = nil
	s.config.QuoteAIURLs = nil
	s.config.Streams = nil
	if err := s.saveConfig(); err != nil {
		return err
	}
	for k := range s.feeds {
		delete(s.feeds, k)
	}
	return nil
}

func (s *Service) cleanupStream(ctx context.Context, spec model.StreamSpec) error {
	room, _ := s.store.Room(spec.ID)
	roomID := room.RoomID
	if roomID == "" {
		roomID = spec.Room.RoomID
	}
	spaceID := room.SpaceID
	if spaceID == "" {
		spaceID = spec.Room.SpaceID
	}
	if roomID != "" && spaceID != "" {
		if err := s.poster.RemoveRoomFromSpace(ctx, spaceID, roomID); err != nil {
			s.logger.Printf("cleanup remove child %s from %s: %v", roomID, spaceID, err)
		}
	}
	if roomID != "" {
		if err := s.poster.LeaveRoom(ctx, roomID); err != nil {
			s.logger.Printf("cleanup leave room %s: %v", roomID, err)
		}
	}
	if spaceID != "" && s.spaceStillUsed(spaceID, roomID) == false {
		if err := s.poster.LeaveRoom(ctx, spaceID); err != nil {
			s.logger.Printf("cleanup leave space %s: %v", spaceID, err)
		}
	}
	return nil
}

func (s *Service) spaceStillUsed(spaceID, ignoreRoomID string) bool {
	for _, room := range s.store.Status().Rooms {
		if room.SpaceID == spaceID && room.RoomID != ignoreRoomID {
			return true
		}
	}
	for _, spec := range s.Streams() {
		if spec.Room.SpaceID == spaceID && spec.Room.RoomID != ignoreRoomID {
			return true
		}
	}
	return false
}

func (s *Service) upsertConfigStream(spec model.StreamSpec) {
	updated := false
	for i := range s.config.Streams {
		if s.config.Streams[i].ID == spec.ID {
			s.config.Streams[i] = spec
			updated = true
			break
		}
	}
	if !updated {
		s.config.Streams = append(s.config.Streams, spec)
	}
}

func (s *Service) removeConfigStream(streamID string) {
	filtered := s.config.Streams[:0]
	for _, spec := range s.config.Streams {
		if spec.ID != streamID {
			filtered = append(filtered, spec)
		}
	}
	s.config.Streams = filtered
}

func (s *Service) saveConfig() error {
	return s.config.Save(s.configPath)
}

func (s *Service) resolveDataPath(path, fallback string) string {
	if isHTTPSource(path) {
		return path
	}
	if path != "" && filepath.IsAbs(path) {
		return path
	}
	if path == "" {
		path = fallback
	}
	if filepath.IsAbs(s.config.DataDir) {
		return filepath.Join(s.config.DataDir, path)
	}
	return filepath.Join(s.config.DataDir, path)
}

func isHTTPSource(path string) bool {
	path = strings.TrimSpace(path)
	return strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://")
}

func (s *Service) isTextADay(spec model.StreamSpec) bool {
	kind := normalizeKind(spec.Source.Kind)
	return spec.ID == "text-a-day" || kind == "text_a_day"
}

func textADayURL(cfg config.Config) string {
	for _, spec := range cfg.Streams {
		if spec.ID == "text-a-day" && spec.Source.URL != "" {
			return spec.Source.URL
		}
	}
	return textadayfeed.DefaultBaseURL
}

func normalizeKind(kind string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	kind = strings.ReplaceAll(kind, "-", "_")
	return kind
}

func (s *Service) previewTextADay(ctx context.Context, spec model.StreamSpec, now time.Time) (PreviewResult, error) {
	result, err := s.textADay.Inspect(ctx, now)
	if err != nil {
		return PreviewResult{}, err
	}
	result.Candidate.StreamID = spec.ID
	return PreviewResult{
		Spec:      spec,
		Candidate: result.Candidate,
		Decision:  selection.Decision{Pool: "text-a-day", Reason: "text-a-day preview", Skipped: 0},
	}, nil
}

func (s *Service) runTextADay(ctx context.Context, spec model.StreamSpec, now time.Time) (string, error) {
	s.logger.Printf("stream %s: loading Text A Day for %s", spec.ID, now.Format("2006-01-02"))
	result, err := s.textADay.Inspect(ctx, now)
	if err != nil {
		s.logger.Printf("stream %s: inspect Text A Day failed: %v", spec.ID, err)
		return "", fmt.Errorf("load Text A Day for stream %q: %w", spec.ID, err)
	}
	roomID, err := s.ensureRoom(ctx, spec)
	if err != nil {
		s.logger.Printf("stream %s: ensure room failed: %v", spec.ID, err)
		return "", err
	}
	raw := rawCandidate(spec, result.Candidate)
	rendered := renderCandidate(spec, raw, now)
	post := rendered.AsPost(spec.ID, roomID)
	if err := s.poster.Post(ctx, post); err != nil {
		s.logger.Printf("stream %s: post to room %s failed: %v", spec.ID, roomID, err)
		return "", err
	}
	state := s.store.StreamState(spec.ID)
	state.StreamID = spec.ID
	state.RoomID = roomID
	state.SpaceID = spec.Room.SpaceID
	state.LastRunAt = now.UTC()
	state.LastItemID = raw.ItemID
	state.Progress = map[string]string{"day_key": result.Document.DayKey}
	if err := s.store.UpdateStreamState(state); err != nil {
		return "", err
	}
	rec := model.SelectionRecord{
		StreamID:           spec.ID,
		RoomID:             roomID,
		SourceID:           raw.SourceID,
		ItemID:             raw.ItemID,
		ContentFingerprint: raw.Fingerprint(),
		Title:              raw.Title,
		Body:               raw.Body,
		Messages:           append([]string(nil), raw.Messages...),
		Status:             "shown",
		Reason:             "text-a-day",
		SelectedAt:         now.UTC(),
		ShownAt:            now.UTC(),
		Weight:             raw.Weight,
		Metadata:           raw.Metadata,
	}
	if err := s.store.RecordSelection(rec); err != nil {
		return "", err
	}
	s.logger.Printf("stream %s: posted Text A Day %s (%q, day=%s) to room %s", spec.ID, result.Candidate.ItemID, result.Candidate.Title, result.Document.DayKey, roomID)
	return fmt.Sprintf("posted %s to %s (%s)", spec.ID, roomID, result.Candidate.ItemID), nil
}

func (s *Service) FormatCommand(ctx context.Context, input string) (string, error) {
	return s.manager.Handle(ctx, input, time.Now().UTC())
}

func (s *Service) FormatCommandStream(ctx context.Context, input string, send func(string) error) (string, error) {
	s.logger.Printf("control plane: handling command %q (streamed=%t)", input, send != nil)
	start := time.Now()
	if reply, ok := faqReply(input); ok && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(input)), "help") {
		if send != nil {
			_ = send(reply)
		}
		return reply, nil
	}
	out, err := s.manager.HandleStream(ctx, input, time.Now().UTC(), send)
	if err != nil {
		s.logger.Printf("control plane: command %q finished with error in %v: %v", input, time.Since(start), err)
	} else {
		s.logger.Printf("control plane: command %q completed in %v", input, time.Since(start))
	}
	return out, err
}

func (s *Service) StreamCommand(ctx context.Context, input string, send func(string) error) error {
	output, err := s.FormatCommandStream(ctx, input, send)
	if err == nil && strings.TrimSpace(output) != "" && send != nil {
		return send(output)
	}
	return err
}

func (s *Service) FormatDMCommand(ctx context.Context, userID, input string) (string, error) {
	return s.FormatDMCommandStream(ctx, userID, input, nil)
}

func (s *Service) isAdminUser(userID string) bool {
	userID = strings.TrimSpace(userID)
	for _, admin := range s.config.MatrixPublicAdminUserIDs {
		if strings.TrimSpace(admin) == userID {
			return true
		}
	}
	return false
}

func (s *Service) submitQuote(userID, input string) (string, error) {
	text := strings.TrimSpace(input)
	if len(text) < 8 {
		return "usage: submit <quote text> — <author>", nil
	}
	dir := filepath.Join(s.config.DataDir, "submissions")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "submit quote: " + err.Error(), nil
	}
	name := strings.NewReplacer(":", "_", "/", "_", "@", "", "!", "").Replace(userID)
	entry := fmt.Sprintf("%s\t%s\n", time.Now().UTC().Format(time.RFC3339), strings.ReplaceAll(strings.ReplaceAll(text, "\r", " "), "\n", " "))
	file, err := os.OpenFile(filepath.Join(dir, name+".tsv"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	if err != nil {
		return "submit quote: " + err.Error(), nil
	}
	defer file.Close()
	if _, err := file.WriteString(entry); err != nil {
		return "submit quote: " + err.Error(), nil
	}
	return "quote submitted for review", nil
}

func (s *Service) prepareNonAdminDMCommand(ctx context.Context, userID, input string) (string, string, error) {
	if s.isAdminUser(userID) {
		return input, "", nil
	}
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return input, "", nil
	}
	command := strings.ToLower(fields[0])
	switch command {
	case "help", "streams", "status":
		return input, "", nil
	case "histogram":
		return input, "", nil
	case "submit":
		rest := strings.TrimSpace(input[len(fields[0]):])
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "quote"))
		out, err := s.submitQuote(userID, rest)
		return "", out, err
	case "create":
		if len(fields) < 3 || !strings.EqualFold(fields[1], "private") {
			return "", "non-admin users may only create private streams: create private <id> <name...>", nil
		}
		hasUser := false
		for _, field := range fields {
			if field == "--user" {
				hasUser = true
				break
			}
		}
		if !hasUser {
			input = strings.TrimSpace(input) + " --user " + userID
		}
		return input, "", nil
	case "uninstall":
		return "", "permission denied: uninstall is administrator-only", nil
	}
	streamID := ""
	switch command {
	case "run", "repeat", "next", "schedule", "history", "feedback", "feedbacks", "deploy", "undeploy", "source", "invite", "join":
		if len(fields) >= 2 {
			streamID = fields[1]
		}
	default:
		return "", fmt.Sprintf("permission denied: command %q is not available in user DMs", command), nil
	}
	spec, ok := s.ConfiguredStream(streamID)
	if !ok || strings.TrimSpace(spec.Owner) != strings.TrimSpace(userID) {
		return "", fmt.Sprintf("permission denied: stream %q is not yours", streamID), nil
	}
	return input, "", nil
}

func (s *Service) FormatDMCommandStream(ctx context.Context, userID, input string, send func(string) error) (string, error) {
	if userID == "" {
		return "user id is required", nil
	}
	s.logger.Printf("control plane: handling DM command %q for %s (streamed=%t)", input, userID, send != nil)
	start := time.Now()
	if reply, ok := faqReply(input); ok && !strings.HasPrefix(strings.ToLower(strings.TrimSpace(input)), "help") {
		return reply, nil
	}
	prepared, immediate, err := s.prepareNonAdminDMCommand(ctx, userID, input)
	if err != nil {
		return "", err
	}
	if immediate != "" || prepared == "" {
		return immediate, nil
	}
	input = prepared
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) > 0 && strings.EqualFold(fields[0], "histogram") {
		if len(fields) < 2 {
			return "usage: histogram <path>", nil
		}
		out, err := s.setPrivateWordHistogram(ctx, userID, fields[1])
		s.logger.Printf("control plane: DM histogram command for %s completed in %v: %v", userID, time.Since(start), err)
		return out, err
	}
	out, err := s.manager.HandleStream(ctx, input, time.Now().UTC(), send)
	if err != nil {
		s.logger.Printf("control plane: DM command %q for %s finished with error in %v: %v", input, userID, time.Since(start), err)
	} else {
		s.logger.Printf("control plane: DM command %q for %s completed in %v", input, userID, time.Since(start))
	}
	return out, err
}

func (s *Service) StreamDMCommand(ctx context.Context, userID, input string, send func(string) error) error {
	output, err := s.FormatDMCommandStream(ctx, userID, input, send)
	if err == nil && strings.TrimSpace(output) != "" && send != nil {
		return send(output)
	}
	return err
}

func (s *Service) setPrivateWordHistogram(ctx context.Context, userID, histogramPath string) (string, error) {
	if strings.TrimSpace(histogramPath) == "" {
		return "histogram path is required", nil
	}
	room, ok := s.store.DMRoom(userID)
	if !ok || room.RoomID == "" {
		roomID, err := s.poster.EnsureDMRoom(ctx, userID)
		if err != nil {
			return "ensure dm room: " + err.Error(), nil
		}
		if err := s.store.SetDMRoom(model.DMRoomState{UserID: userID, RoomID: roomID, CreatedAt: time.Now().UTC()}); err != nil {
			return "save dm room: " + err.Error(), nil
		}
		room = model.DMRoomState{UserID: userID, RoomID: roomID}
	}
	spec, ok := s.privateStreamForRoom(room.RoomID)
	if !ok {
		return "no private stream is linked to your DM room", nil
	}
	if !s.isWordSource(spec) {
		return "the linked private stream is not a word stream", nil
	}
	source := spec.Source
	source.HistogramPath = s.resolveDataPath(histogramPath, histogramPath)
	if err := s.UpdateStreamSource(ctx, spec.ID, source); err != nil {
		return "update histogram: " + err.Error(), nil
	}
	return fmt.Sprintf("set histogram for %s", spec.ID), nil
}

func (s *Service) privateStreamForRoom(roomID string) (model.StreamSpec, bool) {
	for _, spec := range s.ConfiguredStreams() {
		if spec.Kind != model.StreamKindPrivate {
			continue
		}
		if spec.Room.RoomID == roomID {
			return spec, true
		}
	}
	return model.StreamSpec{}, false
}
