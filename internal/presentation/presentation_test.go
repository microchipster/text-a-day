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
