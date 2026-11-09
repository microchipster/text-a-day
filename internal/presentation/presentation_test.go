// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package presentation

import "testing"

func TestRenderMultipleChoice(t *testing.T) {
	lines := Render(Card{Front: "Question?", Back: "Answer", Choices: []string{"One", "Two"}, Mode: ModeMultipleChoice})
	if len(lines) < 4 {
		t.Fatalf("expected multiple lines, got %d", len(lines))
	}
	if lines[1] != "A) One" {
		t.Fatalf("unexpected first choice line: %q", lines[1])
	}
}
