package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"textaday/internal/app"
	"textaday/internal/config"
)

func main() {
	var configPath string
	var registrationPath string
	var exampleConfig bool
	var generateRegistration bool
	var runOnce bool
	var verbose bool

	flag.StringVar(&configPath, "c", "config.yaml", "path to the bot config file")
	flag.StringVar(&configPath, "config", "config.yaml", "path to the bot config file")
	flag.StringVar(&registrationPath, "r", "registration.yaml", "path to the registration file")
	flag.BoolVar(&exampleConfig, "e", false, "generate example config file and exit")
	flag.BoolVar(&generateRegistration, "g", false, "generate registration file and exit")
	flag.BoolVar(&runOnce, "once", false, "run due jobs once and exit")
	flag.BoolVar(&verbose, "v", false, "enable verbose logging")
	flag.Parse()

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

	absoluteConfig := configPath
	if !filepath.IsAbs(configPath) {
		wd, err := os.Getwd()
		if err != nil {
			logger.Fatalf("get working directory: %v", err)
		}
		absoluteConfig = filepath.Join(wd, configPath)
	}

	service, err := app.New(ctx, absoluteConfig, logger)
	if err != nil {
		logger.Fatalf("initialize bot: %v", err)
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
