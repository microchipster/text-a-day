// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"textaday/internal/app"
	"textaday/internal/config"
	"textaday/internal/textadayfeed"
)

func main() {
	var configPath string
	var registrationPath string
	var exampleConfig bool
	var generateRegistration bool
	var runOnce bool
	var uninstall bool
	var verbose bool

	defaultConfigPath := config.DefaultConfigPath()
	flag.StringVar(&configPath, "c", defaultConfigPath, "path to the bot config file")
	flag.StringVar(&configPath, "config", defaultConfigPath, "path to the bot config file")
	flag.StringVar(&registrationPath, "r", "registration.yaml", "path to the registration file")
	flag.BoolVar(&exampleConfig, "e", false, "generate example config file and exit")
	flag.BoolVar(&generateRegistration, "g", false, "generate registration file and exit")
	flag.BoolVar(&runOnce, "once", false, "run due jobs once and exit")
	flag.BoolVar(&uninstall, "uninstall", false, "clean up Matrix rooms, spaces, and runtime state, then exit")
	flag.BoolVar(&verbose, "v", false, "enable verbose logging")
	flag.Usage = func() { printHelp(os.Stdout, rootHelp()) }
	flag.Parse()
	args := flag.Args()

	ctx := context.Background()
	logger := log.New(os.Stdout, "textaday: ", log.LstdFlags|log.LUTC)
	if verbose {
		logger.SetFlags(log.LstdFlags | log.Lshortfile | log.LUTC)
	}

	if exampleConfig {
		if err := writeExampleConfig(configPath); err != nil {
			logger.Fatalf("write config: %v", err)
		}
		fmt.Printf("Copied default config file to %s\n", configPath)
		return
	}

	if generateRegistration {
		if err := writeRegistration(registrationPath); err != nil {
			logger.Fatalf("write registration: %v", err)
		}
		fmt.Printf("Generated registration file at %s\n", registrationPath)
		return
	}

	if len(args) > 0 && isHelpRequest(args) {
		if len(args) > 1 {
			printHelp(os.Stdout, commandHelp(args[1]))
		} else {
			printHelp(os.Stdout, rootHelp())
		}
		return
	}

	if len(args) > 0 {
		switch args[0] {
		case "completion":
			if err := runCompletion(os.Stdout, firstArg(args[1:])); err != nil {
				logger.Fatalf("completion: %v", err)
			}
			return
		case "text-a-day":
			if err := runTextADay(ctx, logger, configPath, args[1:]); err != nil {
				logger.Fatalf("text-a-day: %v", err)
			}
			return
		case "next":
			if err := runNext(ctx, logger, previewConfigPath(configPath), args[1:]); err != nil {
				logger.Fatalf("next: %v", err)
			}
			return
		case "repeat":
			if len(args) < 2 {
				logger.Fatalf("usage: textaday -c config repeat <stream-id>")
			}
			service, err := app.New(ctx, absoluteConfigOrDefault(configPath), logger)
			if err != nil {
				logger.Fatalf("initialize repeat: %v", err)
			}
			out, err := service.RepeatStream(ctx, args[1], time.Now().UTC())
			if err != nil {
				logger.Fatalf("repeat: %v", err)
			}
			fmt.Println(out)
			return
		case "streams":
			if err := runStreams(ctx, logger, previewConfigPath(configPath)); err != nil {
				logger.Fatalf("streams: %v", err)
			}
			return
		case "health":
			service, err := app.New(ctx, absoluteConfigOrDefault(configPath), logger)
			if err != nil {
				logger.Fatalf("initialize health check: %v", err)
			}
			if err := service.HealthCheck(ctx); err != nil {
				logger.Fatalf("health check: %v", err)
			}
			fmt.Println("AI-compatible API health check: ok")
			return
		case "help":
			if len(args) > 1 {
				printHelp(os.Stdout, commandHelp(args[1]))
			} else {
				printHelp(os.Stdout, rootHelp())
			}
			return
		}
		logger.Fatalf("%v", usageError(fmt.Sprintf("unknown command %q", args[0]), rootHelp()))
	}

	absoluteConfig := absoluteConfigOrDefault(configPath)

	service, err := app.New(ctx, absoluteConfig, logger)
	if err != nil {
		logger.Fatalf("initialize bot: %v", err)
	}

	if uninstall {
		if err := service.Uninstall(ctx); err != nil {
			logger.Fatalf("uninstall: %v", err)
		}
		return
	}

	if runOnce {
		if err := service.RunOnce(ctx, time.Now().UTC()); err != nil {
			logger.Fatalf("run jobs: %v", err)
		}
		return
	}

	if err := service.Run(ctx); err != nil {
		logger.Fatalf("run service: %v", err)
	}

	fmt.Println("textaday exited cleanly")
}

func absoluteConfigOrDefault(configPath string) string {
	absoluteConfig := configPath
	if !filepath.IsAbs(configPath) {
		wd, err := os.Getwd()
		if err == nil {
			absoluteConfig = filepath.Join(wd, configPath)
		}
	}
	return absoluteConfig
}

func previewConfigPath(configPath string) string {
	if filepath.IsAbs(configPath) || configPath != "config.yaml" {
		return configPath
	}
	dataDir := os.Getenv("TEXTADAY_DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "textaday-preview")
	}
	return filepath.Join(dataDir, "preview", configPath)
}

func runNext(ctx context.Context, logger *log.Logger, configPath string, args []string) error {
	fs := flag.NewFlagSet("next", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { printHelp(os.Stdout, nextHelp()) }
	jsonOut := fs.Bool("json", false, "print the selected item as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	remaining := fs.Args()
	service, err := app.New(ctx, configPath, logger)
	if err != nil {
		return err
	}
	if len(remaining) == 0 {
		printConfiguredStreams(service)
		return nil
	}
	if isHelpRequest(remaining) {
		printHelp(os.Stdout, nextHelp())
		return nil
	}
	result, err := service.PreviewStream(ctx, remaining[0], time.Now().UTC())
	if err != nil {
		return usageError(fmt.Sprintf("unknown stream %q", remaining[0]), streamsSummary(service))
	}
	if *jsonOut {
		return writePreviewJSON(result)
	}
	fmt.Println(formatPreview(result))
	return nil
}

func runStreams(ctx context.Context, logger *log.Logger, configPath string) error {
	service, err := app.New(ctx, configPath, logger)
	if err != nil {
		return err
	}
	printConfiguredStreams(service)
	return nil
}

func printConfiguredStreams(service *app.Service) {
	streams := service.Streams()
	if len(streams) == 0 {
		fmt.Println("no streams configured")
		return
	}
	for _, stream := range streams {
		state := "enabled"
		if stream.Enabled != nil && !*stream.Enabled {
			state = "disabled"
		}
		fmt.Printf("%s\t%s\t%s\n", stream.ID, stream.Name, state)
	}
}

func streamsSummary(service *app.Service) string {
	lines := []string{streamsHelp(), "", "Configured streams:"}
	streams := service.Streams()
	if len(streams) == 0 {
		return strings.Join(append(lines, "  (none)"), "\n")
	}
	for _, stream := range streams {
		state := "enabled"
		if stream.Enabled != nil && !*stream.Enabled {
			state = "disabled"
		}
		lines = append(lines, fmt.Sprintf("  %s\t%s\t%s", stream.ID, stream.Name, state))
	}
	return strings.Join(lines, "\n")
}

func formatPreview(result app.PreviewResult) string {
	lines := []string{
		fmt.Sprintf("stream: %s", result.Spec.ID),
		fmt.Sprintf("name: %s", result.Spec.Name),
		fmt.Sprintf("decision: %s", result.Decision.Reason),
		fmt.Sprintf("pool: %s", result.Decision.Pool),
		fmt.Sprintf("skipped: %d", result.Decision.Skipped),
		fmt.Sprintf("item: %s", result.Candidate.ItemID),
	}
	if result.Candidate.Title != "" {
		lines = append(lines, fmt.Sprintf("title: %s", result.Candidate.Title))
	}
	if len(result.Candidate.Messages) > 0 {
		lines = append(lines, "messages:")
		for _, msg := range result.Candidate.Messages {
			lines = append(lines, "  - "+msg)
		}
	} else if result.Candidate.Body != "" {
		lines = append(lines, "body:")
		lines = append(lines, indentBlock(result.Candidate.Body, "  "))
	}
	if len(result.Candidate.Tags) > 0 {
		lines = append(lines, fmt.Sprintf("tags: %s", joinList(result.Candidate.Tags)))
	}
	if len(result.Candidate.Metadata) > 0 {
		lines = append(lines, "metadata:")
		for _, key := range sortedKeys(result.Candidate.Metadata) {
			lines = append(lines, fmt.Sprintf("  %s: %s", key, result.Candidate.Metadata[key]))
		}
	}
	return joinLines(lines)
}

func writePreviewJSON(result app.PreviewResult) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func joinList(values []string) string {
	return strings.Join(values, ", ")
}

func indentBlock(text, prefix string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n")
}

func joinLines(lines []string) string {
	return strings.Join(lines, "\n")
}

func writeExampleConfig(path string) error {
	cfg := config.Default()
	return cfg.Save(path)
}

func writeRegistration(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil && filepath.Dir(path) != "." {
		return err
	}
	data := []byte("id: textaday\nname: textaday\nurl: http://localhost:8080\nas_token: textaday-as-token\nhs_token: textaday-hs-token\nsender_localpart: textaday\nrate_limited: false\nnamespaces:\n  users: []\n  aliases: []\n  rooms: []\n")
	return os.WriteFile(path, data, 0o644)
}

func runTextADay(ctx context.Context, logger *log.Logger, configPath string, args []string) error {
	fs := flag.NewFlagSet("text-a-day", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { printHelp(os.Stdout, textADayHelp()) }
	jsonOut := fs.Bool("json", false, "print rendered output as JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	remaining := fs.Args()
	if len(remaining) == 0 || isHelpRequest(remaining) {
		printHelp(os.Stdout, textADayHelp())
		return nil
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	engine, err := textadayfeed.New(filepath.Join(cfg.DataDir, "text-a-day"), textADayURL(cfg), textadayfeed.Options{
		APIKey:  cfg.TextADayAIAPIKey,
		Models:  cfg.TextADayModels(),
		APIURLs: cfg.TextADayURLs(),
	}, nil, logger)
	if err != nil {
		return err
	}
	defer engine.Close()
	day := time.Now().UTC()
	if len(remaining) > 1 {
		parsed, err := parseDay(remaining[1])
		if err != nil {
			return usageError(err.Error(), textADayHelp())
		}
		day = parsed
	}
	switch remaining[0] {
	case "inspect", "render":
		result, err := engine.Inspect(ctx, day)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeTextADayJSON(result)
		}
		fmt.Println(formatTextADayResult(result))
		return nil
	case "fetch":
		doc, err := engine.Refresh(ctx, day)
		if err != nil {
			return err
		}
		fmt.Printf("fetched %s %s\n", doc.DayKey, doc.Cache.CachePath)
		return nil
	case "cache":
		items, err := engine.CachedDays(ctx)
		if err != nil {
			return err
		}
		for _, item := range items {
			fmt.Printf("%s\t%s\t%s\n", item.DayKey, item.FetchedAt.Format(time.RFC3339), item.Title)
		}
		return nil
	case "clear-cache":
		return engine.Clear(ctx)
	default:
		return usageError(fmt.Sprintf("unknown text-a-day command %q", remaining[0]), textADayHelp())
	}
}

func textADayURL(cfg config.Config) string {
	for _, spec := range cfg.Streams {
		if spec.ID == "text-a-day" && spec.Source.URL != "" {
			return spec.Source.URL
		}
	}
	return textadayfeed.DefaultBaseURL
}

func parseDay(value string) (time.Time, error) {
	if strings.TrimSpace(value) == "" {
		return time.Time{}, fmt.Errorf("day cannot be empty")
	}
	for _, layout := range []string{"2006-01-02", "20060102"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid day %q", value)
}

func formatTextADayResult(result textadayfeed.Rendered) string {
	lines := []string{
		fmt.Sprintf("day: %s", result.Document.DayKey),
		fmt.Sprintf("title: %s", result.Document.Fields["title"]),
		fmt.Sprintf("summary: %s", result.Document.Summary),
		"messages:",
	}
	for _, msg := range result.Messages {
		lines = append(lines, "  - "+strings.ReplaceAll(msg, "\n", "\n    "))
	}
	return strings.Join(lines, "\n")
}

func writeTextADayJSON(result textadayfeed.Rendered) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
