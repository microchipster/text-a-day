package main

import (
	"strings"
	"testing"
)

func TestRootHelpMentionsCompletionAndTextADay(t *testing.T) {
	help := rootHelp()
	for _, want := range []string{"completion", "text-a-day", "next"} {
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
	for _, want := range []string{"complete -F _textaday_complete textaday", "text-a-day", "completion"} {
		if !strings.Contains(script, want) {
			t.Fatalf("completion missing %q: %s", want, script)
		}
	}
}
