package main

import (
	"fmt"
	"io"
	"strings"

	"textaday/internal/config"
)

var rootCommands = []struct {
	name    string
	summary string
}{
	{name: "help", summary: "show command help"},
	{name: "completion", summary: "print a shell completion script"},
	{name: "list", summary: "alias for streams"},
	{name: "next", summary: "preview the next item for a stream"},
	{name: "streams", summary: "list configured streams"},
	{name: "health", summary: "check configured OpenRouter services"},
	{name: "text-a-day", summary: "inspect or refresh the legacy text-a-day feed"},
}

func rootHelp() string {
	lines := []string{
		"textaday - Matrix bot and local stream inspector",
		"",
		"Usage:",
		"  textaday [flags]",
		"  textaday help [command]",
		"  textaday completion <bash|zsh>",
		"  textaday list",
		"  textaday next [--json] [stream-id]",
		"  textaday streams",
		"  textaday health",
		"  textaday text-a-day <inspect|render|fetch|cache|clear-cache> [date]",
		"",
		"Flags:",
		fmt.Sprintf("  -c, -config string   path to the bot config file (default %q)", config.DefaultConfigPath()),
		"  -r string            path to the registration file (default \"registration.yaml\")",
		"  -e                   generate example config file and exit",
		"  -g                   generate registration file and exit",
		"  -once                run due jobs once and exit",
		"  -uninstall           clean up Matrix rooms, spaces, and runtime state, then exit",
		"  -v                   enable verbose logging",
		"",
		"Commands:",
	}
	for _, cmd := range rootCommands {
		lines = append(lines, fmt.Sprintf("  %-12s %s", cmd.name, cmd.summary))
	}
	lines = append(lines,
		"",
		"Examples:",
		"  textaday help next",
		"  textaday completion bash > /etc/bash_completion.d/textaday",
		"  textaday list",
		"  textaday next text-a-day",
		"  textaday text-a-day inspect 2026-07-07",
	)
	return strings.Join(lines, "\n")
}

func nextHelp() string {
	return strings.Join([]string{
		"textaday next - preview the next item for a stream",
		"",
		"Usage:",
		"  textaday next [--json] [stream-id]",
		"",
		"Flags:",
		"  -json   print the selected item as JSON",
		"",
		"Notes:",
		"  With no stream id, lists the configured streams.",
	}, "\n")
}

func streamsHelp() string {
	return strings.Join([]string{
		"textaday streams - list configured streams",
		"",
		"Usage:",
		"  textaday streams",
		"  textaday list",
	}, "\n")
}

func textADayHelp() string {
	return strings.Join([]string{
		"textaday text-a-day - inspect or refresh the legacy text-a-day feed",
		"",
		"Usage:",
		"  textaday text-a-day <inspect|render|fetch|cache|clear-cache> [date]",
		"",
		"Commands:",
		"  inspect [date]      show the rendered sections for a day",
		"  render [date]       render the same output as inspect",
		"  fetch [date]        force a fresh fetch into cache",
		"  cache               list cached days",
		"  clear-cache         clear the sqlite cache and cached html files",
		"",
		"Date formats:",
		"  YYYY-MM-DD or YYYYMMDD",
	}, "\n")
}

func completionHelp() string {
	return strings.Join([]string{
		"textaday completion - print a shell completion script",
		"",
		"Usage:",
		"  textaday completion <bash|zsh>",
	}, "\n")
}

func completionScript(shell string) (string, error) {
	switch shell {
	case "bash":
		return bashCompletionScript(), nil
	case "zsh":
		return zshCompletionScript(), nil
	default:
		return "", fmt.Errorf("unsupported shell %q", shell)
	}
}

func bashCompletionScript() string {
	return strings.Join([]string{
		"_textaday_complete() {",
		"  local cur prev words cword",
		"  _init_completion || return",
		"  case \"${COMP_WORDS[1]}\" in",
		"    help)",
		"      COMPREPLY=( $(compgen -W \"help completion list next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    completion)",
		"      COMPREPLY=( $(compgen -W \"bash zsh\" -- \"$cur\") )",
		"      ;;",
		"    list)",
		"      COMPREPLY=( $(compgen -W \"help next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    next)",
		"      COMPREPLY=( $(compgen -W \"--json help text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    text-a-day)",
		"      COMPREPLY=( $(compgen -W \"inspect render fetch cache clear-cache help\" -- \"$cur\") )",
		"      ;;",
		"    *)",
		"      COMPREPLY=( $(compgen -W \"help completion list next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"  esac",
		"}",
		"complete -F _textaday_complete textaday",
	}, "\n")
}

func zshCompletionScript() string {
	return strings.Join([]string{
		"#compdef textaday",
		"autoload -U +X bashcompinit && bashcompinit",
		"_textaday_complete() {",
		"  local cur prev words cword",
		"  _init_completion || return",
		"  case \"${COMP_WORDS[1]}\" in",
		"    help)",
		"      COMPREPLY=( $(compgen -W \"help completion list next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    completion)",
		"      COMPREPLY=( $(compgen -W \"bash zsh\" -- \"$cur\") )",
		"      ;;",
		"    list)",
		"      COMPREPLY=( $(compgen -W \"help next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    next)",
		"      COMPREPLY=( $(compgen -W \"--json help text-a-day\" -- \"$cur\") )",
		"      ;;",
		"    text-a-day)",
		"      COMPREPLY=( $(compgen -W \"inspect render fetch cache clear-cache help\" -- \"$cur\") )",
		"      ;;",
		"    *)",
		"      COMPREPLY=( $(compgen -W \"help completion list next streams text-a-day\" -- \"$cur\") )",
		"      ;;",
		"  esac",
		"}",
		"complete -F _textaday_complete textaday",
	}, "\n")
}

func commandHelp(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "next":
		return nextHelp()
	case "streams", "list":
		return streamsHelp()
	case "text-a-day", "textadayfeed", "textaday":
		return textADayHelp()
	case "completion":
		return completionHelp()
	default:
		return rootHelp()
	}
}

func usageError(message string, help string) error {
	if help == "" {
		help = rootHelp()
	}
	return fmt.Errorf("%s\n\n%s", message, help)
}

func isHelpRequest(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(args[0])) {
	case "help", "-h", "--help":
		return true
	default:
		return false
	}
}

func runCompletion(stdout io.Writer, shell string) error {
	if strings.TrimSpace(shell) == "" {
		_, _ = fmt.Fprintln(stdout, completionHelp())
		return nil
	}
	script, err := completionScript(shell)
	if err != nil {
		return usageError(err.Error(), completionHelp())
	}
	_, err = fmt.Fprintln(stdout, script)
	return err
}

func printHelp(stdout io.Writer, help string) {
	_, _ = fmt.Fprintln(stdout, help)
}

func commandNames() []string {
	values := make([]string, 0, len(rootCommands))
	for _, cmd := range rootCommands {
		values = append(values, cmd.name)
	}
	return values
}
