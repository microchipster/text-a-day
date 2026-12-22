// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package management

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"textaday/internal/model"
)

type ControlPlane interface {
	Status() model.Status
	RunStream(ctx context.Context, streamID string, now time.Time) (string, error)
	RepeatStream(ctx context.Context, streamID string, now time.Time) (string, error)
	NextStream(ctx context.Context, streamID string, now time.Time) (string, error)
	RecentSelections(streamID string, limit int) []model.SelectionRecord
	RecentFeedback(streamID string, limit int) []model.FeedbackRecord
	Streams() []model.StreamSpec
	ConfiguredStream(streamID string) (model.StreamSpec, bool)
	RegisterStream(ctx context.Context, spec model.StreamSpec) error
	UpdateStreamSource(ctx context.Context, streamID string, source model.SourceSpec) error
	DeployStream(ctx context.Context, streamID string) error
	RemoveStream(ctx context.Context, streamID string) error
	Uninstall(ctx context.Context) error
	EnsureRoom(ctx context.Context, spec model.StreamSpec) (string, error)
	RoomState(streamID string) (model.RoomState, bool)
	SetRoom(ctx context.Context, streamID, roomID, spaceID string) error
	InviteUser(ctx context.Context, streamID, userID string) error
	InviteUserToSpace(ctx context.Context, spaceID, userID string) error
	UserInRoom(ctx context.Context, roomID, userID string) (bool, error)
	RecordFeedback(ctx context.Context, rec model.FeedbackRecord) error
}

type Handler struct {
	cp ControlPlane
}

func New(cp ControlPlane) *Handler { return &Handler{cp: cp} }

func (h *Handler) Handle(ctx context.Context, input string, now time.Time) (string, error) {
	return h.HandleStream(ctx, input, now, nil)
}

func (h *Handler) HandleStream(ctx context.Context, input string, now time.Time, send func(string) error) (string, error) {
	fields := strings.Fields(strings.TrimSpace(input))
	if len(fields) == 0 {
		return h.help(), nil
	}
	switch strings.ToLower(fields[0]) {
	case "help":
		if len(fields) != 1 {
			return "usage: help", nil
		}
		return h.help(), nil
	case "status":
		if len(fields) != 1 {
			return "usage: status", nil
		}
		return h.status(), nil
	case "streams":
		if len(fields) != 1 {
			return "usage: streams", nil
		}
		return h.streams(), nil
	case "run":
		if len(fields) != 2 {
			return "usage: run <stream-id>", nil
		}
		if send != nil {
			_ = send(fmt.Sprintf("⏳ Running stream %s...", fields[1]))
		}
		return h.cp.RunStream(ctx, fields[1], now)
	case "repeat":
		if len(fields) != 2 {
			return "usage: repeat <stream-id>", nil
		}
		if fields[1] == "all" {
			return h.all(ctx, now, "repeat", send)
		}
		if send != nil {
			_ = send(fmt.Sprintf("⏳ Repeating stream %s...", fields[1]))
		}
		output, err := h.cp.RepeatStream(ctx, fields[1], now)
		return h.withRoomLink(fields[1], output), err
	case "next":
		if len(fields) != 2 {
			return "usage: next <stream-id>", nil
		}
		if fields[1] == "all" {
			return h.all(ctx, now, "next", send)
		}
		if send != nil {
			_ = send(fmt.Sprintf("⏳ Advancing stream %s...", fields[1]))
		}
		output, err := h.cp.NextStream(ctx, fields[1], now)
		return h.withRoomLink(fields[1], output), err
	case "schedule":
		if len(fields) < 3 || len(fields) > 4 {
			return "usage: schedule <stream-id> <HH:MM> [timezone]", nil
		}
		return h.schedule(ctx, fields[1:], now)
	case "history":
		if len(fields) < 2 || len(fields) > 3 {
			return "usage: history <stream-id> [limit]", nil
		}
		limit := 10
		if len(fields) > 2 {
			if parsed, err := strconv.Atoi(fields[2]); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		return formatHistory(fields[1], h.cp.RecentSelections(fields[1], limit)), nil
	case "feedback":
		if len(fields) < 5 {
			return "usage: feedback <stream-id> <item-id> <score> <note...>", nil
		}
		score, err := strconv.ParseFloat(fields[3], 64)
		if err != nil {
			return "invalid score", nil
		}
		note := strings.Join(fields[4:], " ")
		rec := model.FeedbackRecord{StreamID: fields[1], ItemID: fields[2], Score: score, Note: note, Kind: "manual", At: now}
		if err := h.cp.RecordFeedback(ctx, rec); err != nil {
			return "record feedback: " + err.Error(), nil
		}
		return "feedback recorded", nil
	case "feedbacks":
		if len(fields) < 2 || len(fields) > 3 {
			return "usage: feedbacks <stream-id> [limit]", nil
		}
		limit := 10
		if len(fields) > 2 {
			if parsed, err := strconv.Atoi(fields[2]); err == nil && parsed > 0 {
				limit = parsed
			}
		}
		return formatFeedback(fields[1], h.cp.RecentFeedback(fields[1], limit)), nil
	case "create":
		return h.create(ctx, fields[1:], now)
	case "source":
		return h.attachSource(ctx, fields[1:], now)
	case "invite":
		return h.invite(ctx, fields[1:], now)
	case "join":
		return h.join(ctx, fields[1:])
	case "deploy":
		if len(fields) != 2 {
			return "usage: deploy <stream-id>", nil
		}
		return h.deploy(ctx, fields[1], now)
	case "undeploy":
		if len(fields) != 2 {
			return "usage: undeploy <stream-id>", nil
		}
		return h.undeploy(ctx, fields[1], now)
	case "uninstall":
		if len(fields) != 1 {
			return "usage: uninstall", nil
		}
		return h.uninstall(ctx, now)
	default:
		return fmt.Sprintf("unknown command %q; send help for available commands", fields[0]), nil
	}
}

func (h *Handler) all(ctx context.Context, now time.Time, action string, send func(string) error) (string, error) {
	specs := make([]model.StreamSpec, 0)
	for _, spec := range h.cp.Streams() {
		if spec.Deployed() && spec.Kind == model.StreamKindPublic {
			specs = append(specs, spec)
		}
	}
	if len(specs) == 0 {
		return "no public streams configured", nil
	}
	if send != nil {
		actionVerb := "Processing"
		switch action {
		case "next":
			actionVerb = "Advancing"
		case "repeat":
			actionVerb = "Repeating"
		}
		_ = send(fmt.Sprintf("⏳ %s \"%s all\" across %d public stream(s)...", actionVerb, action, len(specs)))
	}
	results := make([]string, 0, len(specs))
	upToDate := make([]string, 0, len(specs))
	failed := make([]string, 0, len(specs))
	succeeded := 0
	for i, spec := range specs {
		if send != nil {
			actionVerb := "processing"
			switch action {
			case "next":
				actionVerb = "advancing"
			case "repeat":
				actionVerb = "repeating"
			}
			_ = send(fmt.Sprintf("⏳ [%d/%d] %s %s...", i+1, len(specs), actionVerb, spec.ID))
		}
		var (
			output string
			err    error
		)
		switch action {
		case "repeat":
			output, err = h.cp.RepeatStream(ctx, spec.ID, now)
		case "next":
			output, err = h.cp.NextStream(ctx, spec.ID, now)
		default:
			return "", fmt.Errorf("unsupported all-stream action %q", action)
		}
		if err != nil {
			if strings.Contains(err.Error(), "has no newer text yet") || strings.Contains(err.Error(), "already posted") {
				upToDate = append(upToDate, fmt.Sprintf("%s: %v", spec.ID, err))
				if send != nil {
					_ = send(fmt.Sprintf("ℹ️ [%d/%d] %s: %v", i+1, len(specs), spec.ID, err))
				}
			} else {
				failed = append(failed, fmt.Sprintf("%s: %v", spec.ID, err))
				if send != nil {
					_ = send(fmt.Sprintf("❌ [%d/%d] %s failed: %v", i+1, len(specs), spec.ID, err))
				}
			}
			continue
		}
		succeeded++
		output = h.withRoomLink(spec.ID, output)
		if send != nil {
			if err := send(output); err != nil {
				return "", err
			}
		} else {
			results = append(results, output)
		}
	}
	if send != nil {
		if len(failed) > 0 {
			_ = send(fmt.Sprintf("⚠️ Finished \"%s all\" with %d failure(s)", action, len(failed)))
			return "", fmt.Errorf("%d of %d stream(s) failed: %s", len(failed), len(specs), strings.Join(failed, "; "))
		}
		if len(upToDate) > 0 {
			_ = send(fmt.Sprintf("✅ Finished \"%s all\" (%d posted, %d up-to-date)", action, succeeded, len(upToDate)))
			return "", nil
		}
		_ = send(fmt.Sprintf("✅ Finished \"%s all\"", action))
		return "", nil
	}
	if len(failed) > 0 {
		return strings.Join(results, "\n\n"), fmt.Errorf("%d of %d stream(s) failed: %s", len(failed), len(specs), strings.Join(failed, "; "))
	}
	if len(results) == 0 && len(upToDate) > 0 {
		return strings.Join(upToDate, "\n\n"), nil
	}
	return strings.Join(results, "\n\n"), nil
}

func (h *Handler) withRoomLink(streamID, output string) string {
	roomID := ""
	if state, ok := h.cp.RoomState(streamID); ok {
		roomID = state.RoomID
	}
	if roomID == "" {
		if spec, ok := h.cp.ConfiguredStream(streamID); ok {
			roomID = spec.Room.RoomID
		}
	}
	if roomID == "" {
		return output
	}
	return strings.TrimSpace(output) + "\nhttps://matrix.to/#/" + roomID
}

func (h *Handler) help() string {
	return strings.Join([]string{
		"help - show this message",
		"status - show bot status",
		"streams - list stream ids",
		"run <stream-id> - run a single stream immediately",
		"repeat <stream-id|all> - repost exact latest item",
		"next <stream-id|all> - advance to another item",
		"schedule <stream-id> <HH:MM> [timezone] - update a stream schedule",
		"history <stream-id> [limit] - show recent selections",
		"feedback <stream-id> <item-id> <score> <note...> - record feedback",
		"feedbacks <stream-id> [limit] - show recent feedback",
		"create public <id> <name...> - create a public stream shell",
		"create private <id> <name...> [--force] [--mirror <public-id>] - create a private stream",
		"deploy <id> - enable and deploy a configured stream",
		"undeploy <id> - remove a stream from config and state",
		"uninstall - clean up rooms and remove all config/state",
		"invite <id> <user-id> - invite a user to a stream room",
		"join <id> <user-id> - invite a user to a public stream and its shared space",
		"histogram <path> - set the histogram for your private word stream (DM only)",
		"source <id> <kind> <path> - attach or replace a source for a stream",
		"submit <quote> — <author> - submit a quote for review (DM)",
	}, "\n")
}

func (h *Handler) schedule(ctx context.Context, args []string, now time.Time) (string, error) {
	if len(args) < 2 {
		return "usage: schedule <stream-id> <HH:MM> [timezone]", nil
	}
	spec, ok := h.cp.ConfiguredStream(args[0])
	if !ok {
		return "unknown stream", nil
	}
	if _, err := time.Parse("15:04", args[1]); err != nil {
		return "invalid daily time; use HH:MM", nil
	}
	timezone := spec.Schedule.Timezone
	if len(args) > 2 {
		timezone = args[2]
	}
	if timezone == "" {
		timezone = "UTC"
	}
	if _, err := time.LoadLocation(timezone); err != nil {
		return "invalid timezone", nil
	}
	spec.Schedule.DailyAt = args[1]
	spec.Schedule.Timezone = timezone
	spec.UpdatedAt = now
	if err := h.cp.RegisterStream(ctx, spec); err != nil {
		return "schedule: " + err.Error(), nil
	}
	return fmt.Sprintf("scheduled %s at %s (%s)", spec.ID, spec.Schedule.DailyAt, spec.Schedule.Timezone), nil
}

func (h *Handler) status() string {
	status := h.cp.Status()
	lines := []string{fmt.Sprintf("streams: %d rooms: %d selections: %d feedback: %d", len(status.Streams), len(status.Rooms), status.Selections, status.Feedback)}
	for _, stream := range status.Streams {
		lines = append(lines, fmt.Sprintf("%s room=%s last=%s next=%s due=%v", stream.ID, stream.RoomID, stream.LastRunAt.Format(time.RFC3339), stream.NextRunAt.Format(time.RFC3339), stream.Due))
	}
	return strings.Join(lines, "\n")
}

func (h *Handler) streams() string {
	streams := h.cp.Streams()
	if len(streams) == 0 {
		return "no streams configured"
	}
	lines := make([]string, 0, len(streams))
	for _, stream := range streams {
		lines = append(lines, fmt.Sprintf("%s - %s", stream.ID, stream.Name))
	}
	return strings.Join(lines, "\n")
}

func (h *Handler) create(ctx context.Context, args []string, now time.Time) (string, error) {
	if len(args) < 3 {
		return "usage: create <public|private> <id> <name...> [--force]", nil
	}
	kind := strings.ToLower(args[0])
	streamID := args[1]
	force := false
	userID := ""
	mirrorID := ""
	nameArgs := make([]string, 0, len(args)-2)
	for i := 2; i < len(args); i++ {
		arg := args[i]
		if arg == "--force" {
			force = true
			continue
		}
		if arg == "--user" && i+1 < len(args) {
			userID = args[i+1]
			i++
			continue
		}
		if arg == "--mirror" && i+1 < len(args) {
			mirrorID = args[i+1]
			i++
			continue
		}
		nameArgs = append(nameArgs, arg)
	}
	name := strings.Join(nameArgs, " ")
	if streamID == "" || name == "" {
		return "stream id and name are required", nil
	}
	if kind != string(model.StreamKindPublic) && kind != string(model.StreamKindPrivate) {
		return "stream kind must be public or private", nil
	}
	if kind == string(model.StreamKindPrivate) && !force {
		duplicate, err := h.hasCorrespondingPublicRoom(ctx, streamID, userID)
		if err != nil {
			return "check public room membership: " + err.Error(), nil
		}
		if duplicate {
			if userID == "" {
				return "a corresponding public stream exists; retry with --force to create a duplicate private room", nil
			}
			return "a corresponding public room already includes this user; retry with --force to create a duplicate private room", nil
		}
	}
	stream := model.StreamSpec{ID: streamID, Name: name, Owner: userID, Kind: model.StreamKind(kind), Room: model.RoomSpec{Name: name, Kind: kind}, Schedule: model.ScheduleSpec{DailyAt: "09:00", Timezone: "UTC"}, Selection: model.SelectionSpec{FreshFirst: true, RepeatDelayDays: 3650, MaxCandidates: 128}, CreatedAt: now, UpdatedAt: now}
	if mirrorID != "" {
		if kind != string(model.StreamKindPrivate) {
			return "--mirror is only valid for private streams", nil
		}
		mirrored, ok := h.cp.ConfiguredStream(mirrorID)
		if !ok || mirrored.Kind != model.StreamKindPublic {
			return "unknown public stream to mirror", nil
		}
		stream.Source = mirrored.Source
		stream.Schedule = mirrored.Schedule
		stream.Selection = mirrored.Selection
	}
	stream.Enabled = model.BoolPtr(true)
	if err := h.cp.RegisterStream(ctx, stream); err != nil {
		return "register stream: " + err.Error(), nil
	}
	roomID, err := h.cp.EnsureRoom(ctx, stream)
	if err != nil {
		return "ensure room: " + err.Error(), nil
	}
	if err := h.cp.SetRoom(ctx, streamID, roomID, ""); err != nil {
		return "set room: " + err.Error(), nil
	}
	if kind == string(model.StreamKindPrivate) && userID != "" {
		if err := h.cp.InviteUser(ctx, streamID, userID); err != nil {
			return fmt.Sprintf("created private stream %s room=%s, but invite failed: %v", streamID, roomID, err), nil
		}
	}
	return fmt.Sprintf("created %s stream %s room=%s", kind, streamID, roomID), nil
}

func (h *Handler) hasCorrespondingPublicRoom(ctx context.Context, streamID, userID string) (bool, error) {
	for _, stream := range h.cp.Streams() {
		if stream.Kind != model.StreamKindPublic || stream.Room.RoomID == "" {
			continue
		}
		if stream.ID == streamID || stream.ID+"-private" == streamID {
			if userID == "" {
				return true, nil
			}
			return h.cp.UserInRoom(ctx, stream.Room.RoomID, userID)
		}
	}
	return false, nil
}

func (h *Handler) attachSource(ctx context.Context, args []string, now time.Time) (string, error) {
	if len(args) < 3 {
		return "usage: source <stream-id> <kind> <path>", nil
	}
	streamID := args[0]
	kind := strings.ToLower(args[1])
	path := args[2]
	spec, ok := h.cp.ConfiguredStream(streamID)
	if !ok {
		return "unknown stream", nil
	}
	spec.Source = model.SourceSpec{Kind: kind, Path: path}
	spec.UpdatedAt = now
	if err := h.cp.UpdateStreamSource(ctx, streamID, spec.Source); err != nil {
		return "attach source: " + err.Error(), nil
	}
	return fmt.Sprintf("attached %s source to %s", kind, streamID), nil
}

func (h *Handler) deploy(ctx context.Context, streamID string, now time.Time) (string, error) {
	if err := h.cp.DeployStream(ctx, streamID); err != nil {
		return "deploy: " + err.Error(), nil
	}
	return "deployed " + streamID, nil
}

func (h *Handler) undeploy(ctx context.Context, streamID string, now time.Time) (string, error) {
	if err := h.cp.RemoveStream(ctx, streamID); err != nil {
		return "undeploy: " + err.Error(), nil
	}
	return "undeployed " + streamID, nil
}

func (h *Handler) uninstall(ctx context.Context, now time.Time) (string, error) {
	if err := h.cp.Uninstall(ctx); err != nil {
		return "uninstall: " + err.Error(), nil
	}
	return "uninstalled all streams", nil
}

func (h *Handler) invite(ctx context.Context, args []string, now time.Time) (string, error) {
	if len(args) < 2 {
		return "usage: invite <stream-id> <user-id>", nil
	}
	if err := h.cp.InviteUser(ctx, args[0], args[1]); err != nil {
		return "invite: " + err.Error(), nil
	}
	return fmt.Sprintf("invited %s to %s", args[1], args[0]), nil
}

func (h *Handler) join(ctx context.Context, args []string) (string, error) {
	if len(args) < 2 {
		return "usage: join <stream-id> <user-id>", nil
	}
	spec, ok := h.cp.ConfiguredStream(args[0])
	if !ok || spec.Kind != model.StreamKindPublic {
		return "unknown public stream", nil
	}
	if _, err := h.cp.EnsureRoom(ctx, spec); err != nil {
		return "join room: " + err.Error(), nil
	}
	spaceID := spec.Room.SpaceID
	if room, ok := h.cp.RoomState(args[0]); ok {
		spaceID = room.SpaceID
	}
	if err := h.cp.InviteUser(ctx, args[0], args[1]); err != nil {
		return "join room: " + err.Error(), nil
	}
	if spaceID != "" {
		if err := h.cp.InviteUserToSpace(ctx, spaceID, args[1]); err != nil {
			return "join space: " + err.Error(), nil
		}
	}
	return fmt.Sprintf("invited %s to %s", args[1], args[0]), nil
}

func formatHistory(streamID string, records []model.SelectionRecord) string {
	if len(records) == 0 {
		return "no history"
	}
	lines := make([]string, 0, len(records))
	for _, rec := range records {
		lines = append(lines, fmt.Sprintf("%s %s %s %s", rec.SelectedAt.Format(time.RFC3339), rec.StreamID, rec.ItemID, rec.Status))
	}
	return strings.Join(lines, "\n")
}

func formatFeedback(streamID string, records []model.FeedbackRecord) string {
	if len(records) == 0 {
		return "no feedback"
	}
	lines := make([]string, 0, len(records))
	for _, rec := range records {
		lines = append(lines, fmt.Sprintf("%s %s %s %.2f %s", rec.At.Format(time.RFC3339), rec.StreamID, rec.ItemID, rec.Score, rec.Note))
	}
	return strings.Join(lines, "\n")
}
