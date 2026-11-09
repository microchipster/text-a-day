// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"textaday/internal/config"
)

func TestCLIStreamsWorksWithoutMatrixTag(t *testing.T) {
	repoRoot := filepath.Clean(filepath.Join("..", ".."))
	configPath := filepath.Join(t.TempDir(), "textaday.json")
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	quotePath := filepath.Join(cfg.DataDir, "quotes.csv")
	if err := os.WriteFile(quotePath, []byte("quote,author\nA test quote.,Tester\n"), 0o600); err != nil {
		t.Fatalf("write quote fixture: %v", err)
	}
	cfg.Streams[1].Source.Path = quotePath
	if err := cfg.Save(configPath); err != nil {
		t.Fatalf("save config: %v", err)
	}

	for _, args := range [][]string{{"run", "./cmd/textaday", "-c", configPath, "streams"}} {
		cmd := exec.Command("go", args...)
		cmd.Dir = repoRoot
		cmd.Env = append(os.Environ(), "GOFLAGS=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %v failed: %v\n%s", args, err, string(out))
		}
		output := string(out)
		for _, want := range []string{"text-a-day", "quote-of-the-day", "word-of-the-day"} {
			if !strings.Contains(output, want) {
				t.Fatalf("go %v missing %q in output:\n%s", args, want, output)
			}
		}
	}
}
