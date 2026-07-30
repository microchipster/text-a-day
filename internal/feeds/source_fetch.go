package feeds

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var sourceFetchClient = &http.Client{Timeout: 30 * time.Second}

func readSourceBytes(ctx context.Context, location string) ([]byte, error) {
	if isHTTPURL(location) {
		path, err := cacheRemoteSource(ctx, location)
		if err != nil {
			return nil, err
		}
		return os.ReadFile(path)
	}
	return os.ReadFile(location)
}

func resolveSourcePath(ctx context.Context, location string) (string, error) {
	if isHTTPURL(location) {
		return cacheRemoteSource(ctx, location)
	}
	return location, nil
}

func isHTTPURL(location string) bool {
	parsed, err := url.Parse(strings.TrimSpace(location))
	if err != nil {
		return false
	}
	switch parsed.Scheme {
	case "http", "https":
		return true
	default:
		return false
	}
}

func cacheRemoteSource(ctx context.Context, sourceURL string) (string, error) {
	cacheDir, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheDir) == "" {
		cacheDir = os.TempDir()
	}
	cacheDir = filepath.Join(cacheDir, "textaday", "sources")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	parsed, err := url.Parse(sourceURL)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(sourceURL))
	base := filepath.Base(parsed.Path)
	if base == "." || base == string(filepath.Separator) || base == "" {
		base = hex.EncodeToString(hash[:])
	}
	cachePath := filepath.Join(cacheDir, fmt.Sprintf("%s%s", hex.EncodeToString(hash[:]), filepath.Ext(base)))
	if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 {
		return cachePath, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := sourceFetchClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch %s: %s", sourceURL, resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	tmp := cachePath + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, cachePath); err != nil {
		_ = os.Remove(tmp)
		if _, statErr := os.Stat(cachePath); statErr == nil {
			return cachePath, nil
		}
		return "", err
	}
	return cachePath, nil
}
