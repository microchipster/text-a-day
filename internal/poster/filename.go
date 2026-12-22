// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package poster

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// shortImageFilename returns a deterministic, filesystem-safe download name.
// Matrix clients often derive downloaded filenames from media event metadata;
// using long captions as filenames fails with ENAMETOOLONG.
func shortImageFilename(imageURL, mimeType string) string {
	ext := "img"
	switch strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0])) {
	case "image/jpeg", "image/jpg":
		ext = "jpg"
	case "image/png":
		ext = "png"
	case "image/gif":
		ext = "gif"
	case "image/webp":
		ext = "webp"
	case "image/svg+xml":
		ext = "svg"
	case "image/avif":
		ext = "avif"
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(imageURL)))
	return "image-" + hex.EncodeToString(sum[:6]) + "." + ext
}
