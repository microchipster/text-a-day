// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package management

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"textaday/internal/model"
)

type fakeControlPlane struct {
	streams []model.StreamSpec
	status  model.Status
	runIDs  *[]string
}

func (f fakeControlPlane) Status() model.Status { return f.status }
func (f fakeControlPlane) RunStream(_ context.Context, streamID string, _ time.Time) (string, error) {
	if f.runIDs != nil {
		*f.runIDs = append(*f.runIDs, streamID)
	}
	return "ran", nil
}
func (f fakeControlPlane) RepeatStream(_ context.Context, streamID string, _ time.Time) (string, error) {
	if f.runIDs != nil {
		*f.runIDs = append(*f.runIDs, "repeat:"+streamID)
	}
	return "repeated", nil
}
func (f fakeControlPlane) NextStream(_ context.Context, streamID string, _ time.Time) (string, error) {
	if f.runIDs != nil {
		*f.runIDs = append(*f.runIDs, "next:"+streamID)
	}
	return "next", nil
}
func (f fakeControlPlane) RecentSelections(string, int) []model.SelectionRecord { return nil }
func (f fakeControlPlane) RecentFeedback(string, int) []model.FeedbackRecord    { return nil }
func (f fakeControlPlane) Streams() []model.StreamSpec                          { return f.streams }
func (f fakeControlPlane) ConfiguredStream(id string) (model.StreamSpec, bool) {
	for _, stream := range f.streams {
		if stream.ID == id {
			return stream, true
		}
	}
	return model.StreamSpec{}, false
}
func (f fakeControlPlane) RegisterStream(context.Context, model.StreamSpec) error { return nil }
func (f fakeControlPlane) UpdateStreamSource(context.Context, string, model.SourceSpec) error {
	return nil
}
func (f fakeControlPlane) DeployStream(context.Context, string) error { return nil }
func (f fakeControlPlane) RemoveStream(context.Context, string) error { return nil }
func (f fakeControlPlane) Uninstall(context.Context) error            { return nil }
func (f fakeControlPlane) EnsureRoom(context.Context, model.StreamSpec) (string, error) {
	return "!room", nil
}
func (f fakeControlPlane) RoomState(string) (model.RoomState, bool)                   { return model.RoomState{}, false }
func (f fakeControlPlane) SetRoom(context.Context, string, string, string) error      { return nil }
func (f fakeControlPlane) InviteUser(context.Context, string, string) error           { return nil }
func (f fakeControlPlane) UserInRoom(context.Context, string, string) (bool, error)   { return true, nil }
func (f fakeControlPlane) InviteUserToSpace(context.Context, string, string) error    { return nil }
func (f fakeControlPlane) RecordFeedback(context.Context, model.FeedbackRecord) error { return nil }

type mirrorControlPlane struct {
	fakeControlPlane
	registered []model.StreamSpec
}

type joinControlPlane struct {
	fakeControlPlane
	ensured    bool
	room       model.RoomState
	roomUsers  []string
	spaceUsers []string
}

func (f *joinControlPlane) EnsureRoom(_ context.Context, _ model.StreamSpec) (string, error) {
	f.ensured = true
	f.room = model.RoomState{StreamID: "quote-of-the-day", RoomID: "!room:example.com", SpaceID: "!space:example.com"}
	return f.room.RoomID, nil
}

func (f *joinControlPlane) RoomState(string) (model.RoomState, bool) {
	return f.room, f.room.RoomID != ""
}

func (f *joinControlPlane) InviteUser(_ context.Context, _, userID string) error {
	f.roomUsers = append(f.roomUsers, userID)
	return nil
}

func (f *joinControlPlane) InviteUserToSpace(_ context.Context, _, userID string) error {
	f.spaceUsers = append(f.spaceUsers, userID)
	return nil
}

func (f *mirrorControlPlane) RegisterStream(_ context.Context, spec model.StreamSpec) error {
	f.registered = append(f.registered, spec)
	return nil
}

type failingControlPlane struct {
	fakeControlPlane
	failOn map[string]bool
}

func (f failingControlPlane) NextStream(ctx context.Context, streamID string, _ time.Time) (string, error) {
	if f.failOn[streamID] {
		return "", errors.New("no candidates for " + streamID)
	}
	return f.fakeControlPlane.NextStream(ctx, streamID, time.Now())
}

func (f failingControlPlane) RepeatStream(ctx context.Context, streamID string, _ time.Time) (string, error) {
	if f.failOn[streamID] {
		return "", errors.New("no candidates for " + streamID)
	}
	return f.fakeControlPlane.RepeatStream(ctx, streamID, time.Now())
}

func TestHandleHelp(t *testing.T) {
	h := New(fakeControlPlane{})
	output, err := h.Handle(context.Background(), "help", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output == "" {
		t.Fatal("expected help output")
	}
}

func TestHandleUsesFirstCommandPart(t *testing.T) {
	h := New(fakeControlPlane{})
	want, err := h.Handle(context.Background(), "help", time.Now())
	if err != nil {
		t.Fatalf("handle baseline: %v", err)
	}
	for _, input := range []string{"HELP"} {
		got, err := h.Handle(context.Background(), input, time.Now())
		if err != nil {
			t.Fatalf("handle %q: %v", input, err)
		}
		if got != want {
			t.Fatalf("help output for %q differs: got %q want %q", input, got, want)
		}
	}
}

func TestHandleReportsExtraArguments(t *testing.T) {
	h := New(fakeControlPlane{})
	output, err := h.Handle(context.Background(), "help extra", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output != "usage: help" {
		t.Fatalf("unexpected output: %q", output)
	}
}

func TestHandleInvite(t *testing.T) {
	h := New(fakeControlPlane{streams: []model.StreamSpec{{ID: "book"}}})
	output, err := h.Handle(context.Background(), "invite book @person:example.com", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output == "" {
		t.Fatal("expected invite output")
	}
}

func TestHandleRejectsRemovedCommandAlias(t *testing.T) {
	h := New(fakeControlPlane{})
	output, err := h.Handle(context.Background(), "again quote-of-the-day", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output != `unknown command "again"; send help for available commands` {
		t.Fatalf("unexpected output: %q", output)
	}
}

func TestHandleReportsMalformedCommand(t *testing.T) {
	h := New(fakeControlPlane{})
	output, err := h.Handle(context.Background(), "next", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output != "usage: next <stream-id>" {
		t.Fatalf("unexpected output: %q", output)
	}

	output, err = h.Handle(context.Background(), "not-a-command", time.Now())
	if err != nil {
		t.Fatalf("handle unknown: %v", err)
	}
	if output != `unknown command "not-a-command"; send help for available commands` {
		t.Fatalf("unexpected unknown output: %q", output)
	}
}

func TestHandleAllStreamsSendsLinkedRepliesIndividually(t *testing.T) {
	streams := []model.StreamSpec{
		{ID: "text-a-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!text:example.com"}},
		{ID: "quote-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!quote:example.com"}},
		{ID: "word-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!word:example.com"}},
	}
	runIDs := []string{}
	h := New(fakeControlPlane{streams: streams, runIDs: &runIDs})
	for _, command := range []string{"repeat all", "next all"} {
		replies := []string{}
		output, err := h.HandleStream(context.Background(), command, time.Now(), func(reply string) error {
			replies = append(replies, reply)
			return nil
		})
		if err != nil || output != "" {
			t.Fatalf("%s: output=%q err=%v", command, output, err)
		}
		expectedReplies := len(streams) + 1 + len(streams) + 1 // initial ACK + per-stream progress + per-stream result + finish ACK
		if len(replies) != expectedReplies {
			t.Fatalf("%s: got %d replies, want %d: %#v", command, len(replies), expectedReplies, replies)
		}
		foundLinks := 0
		for _, reply := range replies {
			if strings.Contains(reply, "https://matrix.to/#/") {
				foundLinks++
			}
		}
		if foundLinks != len(streams) {
			t.Fatalf("%s: expected %d link replies, got %d", command, len(streams), foundLinks)
		}
	}
	if len(runIDs) != len(streams)*2 {
		t.Fatalf("unexpected stream execution order: %#v", runIDs)
	}
}

func TestHandleJoinInvitesPublicRoomAndSpace(t *testing.T) {
	fake := fakeControlPlane{streams: []model.StreamSpec{{ID: "quote-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{SpaceID: "!space:example.com"}}}}
	h := New(fake)
	got, err := h.Handle(context.Background(), "join quote-of-the-day @alice:example.com", time.Now())
	if err != nil || got != "invited @alice:example.com to quote-of-the-day" {
		t.Fatalf("got %q, err=%v", got, err)
	}
}

func TestHandleJoinCreatesRoomAndInvitesSharedSpace(t *testing.T) {
	fake := &joinControlPlane{fakeControlPlane: fakeControlPlane{streams: []model.StreamSpec{{ID: "quote-of-the-day", Kind: model.StreamKindPublic}}}}
	h := New(fake)
	got, err := h.Handle(context.Background(), "join quote-of-the-day @alice:example.com", time.Now())
	if err != nil || got != "invited @alice:example.com to quote-of-the-day" {
		t.Fatalf("got %q, err=%v", got, err)
	}
	if !fake.ensured || len(fake.roomUsers) != 1 || len(fake.spaceUsers) != 1 {
		t.Fatalf("ensured=%v room_users=%v space_users=%v", fake.ensured, fake.roomUsers, fake.spaceUsers)
	}
}

func TestCreatePrivateMirrorCopiesPublicRules(t *testing.T) {
	fake := &mirrorControlPlane{fakeControlPlane: fakeControlPlane{streams: []model.StreamSpec{{ID: "public", Kind: model.StreamKindPublic, Source: model.SourceSpec{Kind: "quote_text", Path: "quotes.csv"}, Schedule: model.ScheduleSpec{DailyAt: "10:00", Timezone: "UTC"}}}}}
	h := New(fake)
	_, err := h.Handle(context.Background(), "create private private Private --force --mirror public", time.Now())
	if err != nil || len(fake.registered) != 1 || fake.registered[0].Source.Path != "quotes.csv" || fake.registered[0].Schedule.DailyAt != "10:00" {
		t.Fatalf("registered=%#v err=%v", fake.registered, err)
	}
}

func TestHandleSchedule(t *testing.T) {
	h := New(fakeControlPlane{streams: []model.StreamSpec{{ID: "quote-of-the-day", Schedule: model.ScheduleSpec{Timezone: "UTC"}}}})
	output, err := h.Handle(context.Background(), "schedule quote-of-the-day 10:30 America/New_York", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output != "scheduled quote-of-the-day at 10:30 (America/New_York)" {
		t.Fatalf("unexpected output: %q", output)
	}
	output, err = h.Handle(context.Background(), "schedule quote-of-the-day noon", time.Now())
	if err != nil || output != "invalid daily time; use HH:MM" {
		t.Fatalf("unexpected invalid-time result: %q, %v", output, err)
	}
}

func TestPrivateCreateRequiresForceWhenPublicRoomExists(t *testing.T) {
	h := New(fakeControlPlane{streams: []model.StreamSpec{{ID: "word-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!public:example.com"}}}})
	output, err := h.Handle(context.Background(), "create private word-of-the-day-private Private Word Room", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output != "a corresponding public stream exists; retry with --force to create a duplicate private room" {
		t.Fatalf("unexpected output: %q", output)
	}
}

func TestHandleUndeploy(t *testing.T) {
	h := New(fakeControlPlane{streams: []model.StreamSpec{{ID: "book"}}})
	output, err := h.Handle(context.Background(), "undeploy book", time.Now())
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if output == "" {
		t.Fatal("expected undeploy output")
	}
}

func TestHandleStreamFeedbackUpdates(t *testing.T) {
	runIDs := []string{}
	h := New(fakeControlPlane{
		streams: []model.StreamSpec{
			{ID: "quote-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!quote:example.com"}},
			{ID: "word-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!word:example.com"}},
		},
		runIDs: &runIDs,
	})

	messages := []string{}
	send := func(msg string) error {
		messages = append(messages, msg)
		return nil
	}

	out, err := h.HandleStream(context.Background(), "next all", time.Now(), send)
	if err != nil {
		t.Fatalf("HandleStream next all: %v", err)
	}
	if out != "" {
		t.Fatalf("expected empty final return string when send callback used, got %q", out)
	}
	if len(messages) < 4 {
		t.Fatalf("expected at least 4 streamed messages (start ack, per stream progress & posts, finish ack), got %d: %#v", len(messages), messages)
	}
	if !strings.Contains(messages[0], "⏳ Advancing \"next all\" across 2 public stream(s)...") {
		t.Fatalf("unexpected initial ACK: %q", messages[0])
	}
	if !strings.Contains(messages[len(messages)-1], "✅ Finished \"next all\"") {
		t.Fatalf("unexpected completion message: %q", messages[len(messages)-1])
	}

	singleMessages := []string{}
	singleSend := func(msg string) error {
		singleMessages = append(singleMessages, msg)
		return nil
	}
	singleOut, err := h.HandleStream(context.Background(), "next quote-of-the-day", time.Now(), singleSend)
	if err != nil {
		t.Fatalf("HandleStream next single: %v", err)
	}
	if !strings.Contains(singleOut, "next") {
		t.Fatalf("expected single return output containing next, got %q", singleOut)
	}
	if len(singleMessages) != 1 || !strings.Contains(singleMessages[0], "⏳ Advancing stream quote-of-the-day...") {
		t.Fatalf("expected single stream ACK, got %#v", singleMessages)
	}
}

func TestHandleStreamAllContinuesAcrossStreamFailure(t *testing.T) {
	runIDs := []string{}
	h := New(failingControlPlane{
		fakeControlPlane: fakeControlPlane{
			streams: []model.StreamSpec{
				{ID: "quote-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!quote:example.com"}},
				{ID: "word-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!word:example.com"}},
			},
			runIDs: &runIDs,
		},
		failOn: map[string]bool{"quote-of-the-day": true},
	})

	messages := []string{}
	send := func(msg string) error {
		messages = append(messages, msg)
		return nil
	}

	out, err := h.HandleStream(context.Background(), "next all", time.Now(), send)
	if err == nil || !strings.Contains(err.Error(), "quote-of-the-day") {
		t.Fatalf("expected aggregated error mentioning failing stream, got: %v", err)
	}
	if out != "" {
		t.Fatalf("expected empty final return string when send callback used, got %q", out)
	}
	joined := strings.Join(messages, "\n")
	if !strings.Contains(joined, "quote-of-the-day failed") {
		t.Fatalf("expected a failure notice for the failing stream: %#v", messages)
	}
	if !strings.Contains(joined, "next:word-of-the-day") && !strings.Contains(joined, "word-of-the-day") {
		t.Fatalf("expected healthy stream to still advance: %#v", messages)
	}
	if !strings.Contains(joined, "⚠️ Finished \"next all\" with 1 failure(s)") {
		t.Fatalf("expected failure-aware finish notice: %#v", messages)
	}
	foundLinks := 0
	for _, reply := range messages {
		if strings.Contains(reply, "https://matrix.to/#/") {
			foundLinks++
		}
	}
	if foundLinks != 1 {
		t.Fatalf("expected exactly 1 room link (healthy stream result), got %d", foundLinks)
	}
}

type upToDateControlPlane struct {
	fakeControlPlane
}

func (u upToDateControlPlane) NextStream(ctx context.Context, streamID string, now time.Time) (string, error) {
	if streamID == "text-a-day" {
		return "", fmt.Errorf("text-a-day has no newer text yet: the latest day 2026-08-23 is already posted and the source publishes one entry per day; try again after 2026-08-24")
	}
	return u.fakeControlPlane.NextStream(ctx, streamID, now)
}

func TestHandleStreamAllDistinguishesUpToDateDailyStream(t *testing.T) {
	runIDs := []string{}
	h := New(upToDateControlPlane{
		fakeControlPlane: fakeControlPlane{
			streams: []model.StreamSpec{
				{ID: "text-a-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!text:example.com"}},
				{ID: "word-of-the-day", Kind: model.StreamKindPublic, Room: model.RoomSpec{RoomID: "!word:example.com"}},
			},
			runIDs: &runIDs,
		},
	})

	messages := []string{}
	send := func(msg string) error {
		messages = append(messages, msg)
		return nil
	}

	out, err := h.HandleStream(context.Background(), "next all", time.Now(), send)
	if err != nil {
		t.Fatalf("expected nil error when streams are successful or up-to-date, got: %v", err)
	}
	if out != "" {
		t.Fatalf("expected empty final return string when send callback used, got %q", out)
	}
	joined := strings.Join(messages, "\n")
	if !strings.Contains(joined, "ℹ️ [1/2] text-a-day: text-a-day has no newer text yet") {
		t.Fatalf("expected informational notice for up-to-date stream: %#v", messages)
	}
	if !strings.Contains(joined, "!word:example.com") {
		t.Fatalf("expected healthy stream to advance: %#v", messages)
	}
	if !strings.Contains(joined, "✅ Finished \"next all\" (1 posted, 1 up-to-date)") {
		t.Fatalf("expected up-to-date aware finish notice: %#v", messages)
	}
}
