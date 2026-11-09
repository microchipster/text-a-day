// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package presentation

import "strings"

type Mode string

const (
	ModeReveal         Mode = "reveal"
	ModeEmojiVote      Mode = "emoji_vote"
	ModeMultipleChoice Mode = "multiple_choice"
	ModeFreeText       Mode = "free_text"
)

type Card struct {
	Front   string
	Back    string
	Choices []string
	Mode    Mode
}

func Render(card Card) []string {
	mode := normalize(card.Mode)
	front := strings.TrimSpace(card.Front)
	back := strings.TrimSpace(card.Back)
	switch mode {
	case ModeEmojiVote:
		return []string{front, "Vote with 👍 for correct, 👎 for incorrect, or ❓ if unsure.", revealLine(back)}
	case ModeMultipleChoice:
		lines := []string{front}
		for i, choice := range card.Choices {
			lines = append(lines, letter(i)+") "+strings.TrimSpace(choice))
		}
		lines = append(lines, "Reply with the letter of your answer.", revealLine(back))
		return lines
	case ModeFreeText:
		return []string{front, "Reply with your answer in plain text.", revealLine(back)}
	default:
		return []string{front, revealLine(back)}
	}
}

func normalize(mode Mode) Mode {
	mode = Mode(strings.ToLower(strings.TrimSpace(string(mode))))
	if mode == "" {
		return ModeReveal
	}
	return mode
}

func revealLine(back string) string {
	if back == "" {
		return "Answer: <missing>"
	}
	return "Answer: " + back
}

func letter(index int) string {
	if index < 0 {
		return "?"
	}
	return string(rune('A' + index))
}
