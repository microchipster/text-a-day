// SPDX-FileCopyrightText: 2026 Slavi Pantaleev
//
// SPDX-License-Identifier: AGPL-3.0-or-later

package feeds

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"textaday/internal/model"
)

const (
	defaultAPODURL      = "https://science.nasa.gov/apod/"
	defaultNASAImageURL = "https://www.nasa.gov/image-of-the-day/"
	maxFeedPageSize     = 8 << 20
	feedUserAgent       = "text-a-day-bot/1.0 (+https://github.com/microchipster/text-a-day)"
)

var (
	tagPattern       = regexp.MustCompile(`(?s)<[^>]+>`)
	metaPropertyPat  = regexp.MustCompile(`(?is)<meta[^>]+(?:property|name)=["']([^"']+)["'][^>]+content=["']([^"']*)["']`)
	apodTitlePattern = regexp.MustCompile(`(?is)<h2[^>]*class=["'][^"']*display-48[^"']*["'][^>]*>(.*?)</h2>`)
	apodDescPattern  = regexp.MustCompile(`(?is)<p[^>]*class=["'][^"']*media-detail-hero__description[^"']*["'][^>]*>(.*?)</p>`)
	imgSrcPattern    = regexp.MustCompile(`(?is)<img[^>]+src=["']([^"']+)["']`)
	anchorPattern    = regexp.MustCompile(`(?is)<a[^>]+class=["'][^"']*hds-gallery-item-link[^"']*["'][^>]+href=["']([^"']+)["'][^>]*>(.*?)</a>`)
	captionPattern   = regexp.MustCompile(`(?is)<div[^>]*class=["'][^"']*hds-gallery-image-caption[^"']*["'][^>]*>(.*?)</div>`)
	altPattern       = regexp.MustCompile(`(?i)alt=["']([^"']*)["']`)
)

type APODSource struct {
	Spec model.SourceSpec
}

func (a *APODSource) Describe() string {
	if strings.EqualFold(strings.TrimSpace(a.Spec.Format), "nasa_image_of_day") || strings.EqualFold(strings.TrimSpace(a.Spec.Kind), "nasa_image_of_day") {
		return "nasa_image_of_day"
	}
	return "apod"
}

func (a *APODSource) Candidates(ctx context.Context, state model.StreamState) ([]model.Candidate, model.StreamState, error) {
	if a.Describe() == "nasa_image_of_day" {
		candidate, err := fetchNASAImageOfDay(ctx, a.Spec.URL)
		return candidateOrError(candidate, state, err)
	}
	candidate, err := fetchAPOD(ctx, a.Spec.URL)
	return candidateOrError(candidate, state, err)
}

func candidateOrError(candidate model.Candidate, state model.StreamState, err error) ([]model.Candidate, model.StreamState, error) {
	if err != nil {
		return nil, state, err
	}
	return []model.Candidate{candidate}, state, nil
}

func fetchFeedPage(ctx context.Context, rawURL string, fallback string) (string, string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		rawURL = fallback
	}
	client := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", rawURL, err
	}
	req.Header.Set("User-Agent", feedUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return "", rawURL, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", rawURL, fmt.Errorf("fetch %s: %s", rawURL, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFeedPageSize))
	if err != nil {
		return "", rawURL, err
	}
	return string(body), resp.Request.URL.String(), nil
}

func apodCleanHTML(value string) string {
	value = tagPattern.ReplaceAllString(value, " ")
	value = html.UnescapeString(value)
	return strings.Join(strings.Fields(value), " ")
}

func metaValue(page, key string) string {
	for _, match := range metaPropertyPat.FindAllStringSubmatch(page, -1) {
		if strings.EqualFold(strings.TrimSpace(match[1]), key) {
			return strings.TrimSpace(html.UnescapeString(match[2]))
		}
	}
	return ""
}

func absoluteURL(base, relative string) string {
	relative = strings.TrimSpace(html.UnescapeString(relative))
	if relative == "" {
		return ""
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return relative
	}
	ref, err := url.Parse(relative)
	if err != nil {
		return relative
	}
	return baseURL.ResolveReference(ref).String()
}

func shortHash(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

func fetchAPOD(ctx context.Context, rawURL string) (model.Candidate, error) {
	page, finalURL, err := fetchFeedPage(ctx, rawURL, defaultAPODURL)
	if err != nil {
		return model.Candidate{}, err
	}
	title := metaValue(page, "og:title")
	if match := apodTitlePattern.FindStringSubmatch(page); len(match) > 1 {
		if parsed := strings.TrimSpace(apodCleanHTML(match[1])); parsed != "" {
			title = parsed
		}
	}
	titleIndex := strings.Index(page, apodTitlePattern.FindString(page))
	if title == "" || titleIndex < 0 {
		titleIndex = len(page)
	}
	imageURL := ""
	if matches := imgSrcPattern.FindAllStringSubmatch(page[:titleIndex], -1); len(matches) > 0 {
		imageURL = absoluteURL(finalURL, matches[len(matches)-1][1])
	}
	if imageURL == "" {
		imageURL = metaValue(page, "og:image")
	}
	if imageURL == "" {
		return model.Candidate{}, errors.New("APOD page had no image")
	}
	description := ""
	if match := apodDescPattern.FindStringSubmatch(page); len(match) > 1 {
		description = strings.TrimSpace(apodCleanHTML(match[1]))
		description = strings.TrimSpace(strings.TrimPrefix(description, "Explanation:"))
	}
	if description == "" {
		description = metaValue(page, "og:description")
		if description == "" {
			description = metaValue(page, "description")
		}
	}
	if title == "" {
		title = "Astronomy Picture of the Day"
	}
	body := description
	if body == "" {
		body = "Today's Astronomy Picture of the Day."
	}
	itemID := "apod-" + shortHash(finalURL, title, imageURL)
	return model.Candidate{
		ItemID: itemID,
		Title:  title,
		Body:   body,
		Weight: 1,
		Metadata: map[string]string{
			"image_url":   imageURL,
			"image_title": title,
			"source_url":  finalURL,
			"source":      "NASA Astronomy Picture of the Day",
		},
	}, nil
}

func fetchNASAImageOfDay(ctx context.Context, rawURL string) (model.Candidate, error) {
	page, finalURL, err := fetchFeedPage(ctx, rawURL, defaultNASAImageURL)
	if err != nil {
		return model.Candidate{}, err
	}
	match := anchorPattern.FindStringSubmatch(page)
	if len(match) < 3 {
		return model.Candidate{}, errors.New("NASA Image of the Day page had no gallery item")
	}
	articleURL := absoluteURL(finalURL, match[1])
	inner := match[2]
	caption := ""
	if cm := captionPattern.FindStringSubmatch(inner); len(cm) > 1 {
		caption = strings.TrimSpace(apodCleanHTML(cm[1]))
	}
	alt := ""
	if am := altPattern.FindStringSubmatch(inner); len(am) > 1 {
		alt = strings.TrimSpace(html.UnescapeString(am[1]))
	}
	imageURL := ""
	if im := imgSrcPattern.FindStringSubmatch(inner); len(im) > 1 {
		imageURL = absoluteURL(finalURL, im[1])
	}
	if imageURL == "" {
		return model.Candidate{}, errors.New("NASA Image of the Day had no image")
	}
	title := alt
	if title == "" {
		title = strings.TrimSuffix(caption, "...")
	}
	if title == "" {
		title = "NASA Image of the Day"
	}
	bodyParts := []string{}
	if caption != "" {
		bodyParts = append(bodyParts, caption)
	}
	if alt != "" && !strings.EqualFold(alt, caption) {
		bodyParts = append(bodyParts, alt)
	}
	if articleURL != "" {
		bodyParts = append(bodyParts, "Source: "+articleURL)
	}
	body := strings.Join(bodyParts, "\n\n")
	if body == "" {
		body = "Today's NASA Image of the Day."
	}
	itemID := "nasa-image-" + shortHash(finalURL, articleURL, imageURL)
	return model.Candidate{
		ItemID: itemID,
		Title:  title,
		Body:   body,
		Weight: 1,
		Metadata: map[string]string{
			"image_url":   imageURL,
			"image_title": title,
			"source_url":  articleURL,
			"source":      "NASA Image of the Day",
		},
	}, nil
}
