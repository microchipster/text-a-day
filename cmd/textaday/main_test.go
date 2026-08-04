package main

import (
	"strings"
	"testing"

	"textaday/internal/config"
)

func TestRootHelpMentionsCompletionAndTextADay(t *testing.T) {
	help := rootHelp()
	for _, want := range []string{"completion", "list", "text-a-day", "next", config.DefaultConfigPath()} {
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
	for _, want := range []string{"complete -F _textaday_complete textaday", "text-a-day", "completion", "list"} {
		if !strings.Contains(script, want) {
			t.Fatalf("completion missing %q: %s", want, script)
		}
	}
}

func TestCommandHelpListAliasesStreams(t *testing.T) {
	if got := commandHelp("list"); !strings.Contains(got, "textaday streams") {
		t.Fatalf("list help should reuse streams help: %s", got)
	}
}

func TestCommandNamesIncludesList(t *testing.T) {
	var seen bool
	for _, name := range commandNames() {
		if name == "list" {
			seen = true
		}
	}
	if !seen {
		t.Fatalf("command names did not include list: %v", commandNames())
	}
}
