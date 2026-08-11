// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

func requestCacheKey(parts ...string) string {
	hash := sha256.New()
	for _, part := range parts {
		hash.Write([]byte(strings.TrimSpace(part)))
		hash.Write([]byte{0})
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func cacheNow() time.Time { return time.Now().UTC() }

func (s *Service) cachedRequest(key string, now time.Time) (string, bool, bool) {
	if s.store == nil {
		return "", false, false
	}
	return s.store.CachedRequest(key, now)
}

func (s *Service) cacheRequestSuccess(key, value string) error {
	if s.store == nil {
		return nil
	}
	return s.store.CacheRequestSuccess(key, value)
}

func (s *Service) cacheRequestFailure(key string, now time.Time) error {
	if s.store == nil {
		return nil
	}
	return s.store.CacheRequestFailure(key, now)
}
