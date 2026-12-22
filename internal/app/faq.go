// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import "strings"

// faqReply provides lightweight free-form helpfulness in management rooms and
// DMs. It is deterministic and never runs in daily stream rooms.
func faqReply(input string) (string, bool) {
	text := strings.ToLower(strings.TrimSpace(input))
	if text == "" {
		return "", false
	}
	first := strings.Fields(text)[0]
	switch first {
	case "help", "status", "streams", "run", "repeat", "next", "schedule", "history", "feedback", "feedbacks", "create", "source", "invite", "join", "deploy", "undeploy", "uninstall", "histogram", "submit":
		return "", false
	}
	has := func(phrases ...string) bool {
		for _, phrase := range phrases {
			if strings.Contains(text, phrase) {
				return true
			}
		}
		return false
	}
	switch {
	case has("hello", "hi ", "hey", "good morning", "good evening"):
		return "Hello! I post daily streams and manage configured rooms. Send help for commands, or ask about streams, quotes, words, APOD, NASA images, or history.", true
	case has("who are you", "what are you", "your name"):
		return "I am the text-a-day Matrix bot. I post curated daily streams and manage stream rooms. Send help for commands.", true
	case has("what can you do", "how do you work", "available commands", "commands"):
		return "Send help to see commands. Users can create private streams, submit quotes with submit <quote> — <author>, and ask for help here or in a DM. Admins can run, repeat, next, schedule, history, and manage public streams.", true
	case has("how do i create", "create a stream", "own stream", "new stream", "private stream"):
		return "In a DM with me send: create private <id> <name...>. You will be charged as owner and invited to the room; then use source <id> <kind> <path> or ask an admin for a public stream. Send help for the full command list.", true
	case has("submit quote", "add a quote", "send a quote", "suggest a quote"):
		return "Send: submit <quote text> — <author> in a DM. I store it for review.", true
	case has("repost", "repeat", "force post", "run now"):
		return "Admins can use repeat <stream-id> to repost the latest item, next <stream-id> to advance, or run <stream-id> to run now. Example: repeat apod.", true
	case has("stream list", "which streams", "what streams", "list streams", "room"):
		return "Send streams to list configured streams. The daily rooms are listed in the shared space; the bot ignores chat messages in daily stream rooms.", true
	case has("quote of", "quotes"):
		return "Quote of the Day is a fresh curated quote stream; historical quotes are never reposted and are used as a rejection filter.", true
	case has("word of", "vocabulary", "definition"):
		return "Word of the Day posts a word, pronunciation, meaning, sentence, and rhymes when available. Send help for stream commands.", true
	case has("apod", "astronomy picture"):
		return "Astronomy Picture of the Day posts daily from NASA APOD. Admins: repeat apod or next apod.", true
	case has("nasa image", "image of the day"):
		return "NASA Image of the Day posts daily from NASA's gallery. Admins: repeat nasa-image-of-the-day or next nasa-image-of-the-day.", true
	case has("history", "today in history"):
		return "Today in History is occasional: events must pass an interest + trend-relevance + LLM-judge threshold, so many days skip. Admins: repeat today-in-history or run today-in-history.", true
	case has("not working", "broken", "error", "problem", "help"):
		return "Send help for the command list. For a failed stream, an admin can send status and history <stream-id>, or repeat <stream-id> to try again.", true
	}
	return "", false
}
