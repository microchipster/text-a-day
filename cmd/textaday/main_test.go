// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"strings"
	"testing"

	"textaday/internal/config"
)

func TestRootHelpMentionsCompletionAndTextADay(t *testing.T) {
	help := rootHelp()
	for _, want := range []string{"completion", "streams", "text-a-day", "next", config.DefaultConfigPath()} {
		if !strings.Contains(help, want) {
			t.Fatalf("root help missing %q: %s", want, help)
		}
	}
}

func TestTextADayHelpMentionsCommands(t *testing.T) {
	help := textADayHelp()
	for _, want := range []string{"inspect", "render", "fetch", "cache", "clear-cache"} {
		if !strings.Contains(help, want) {
			t.Fatalf("text-a-day help missing %q: %s", want, help)
		}
	}
}

func TestCompletionScriptIncludesCommands(t *testing.T) {
	script, err := completionScript("bash")
	if err != nil {
		t.Fatalf("completion: %v", err)
	}
	for _, want := range []string{"complete -F _textaday_complete textaday", "text-a-day", "completion", "streams"} {
		if !strings.Contains(script, want) {
			t.Fatalf("completion missing %q: %s", want, script)
		}
	}
}
