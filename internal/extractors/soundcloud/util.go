package soundcloud

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
)

var clientIDPattern = regexp.MustCompile(`"clientId"\s*:\s*"([0-9a-zA-Z]{32})"`)

// createdAtLayout is the timestamp layout used by the public SoundCloud
// API for fields like "created_at", e.g. "2024/05/21 12:33:45 +0000".
const createdAtLayout = "2006/01/02 15:04:05 -0700"

// ParseCreatedAt parses a SoundCloud "created_at" timestamp into Unix
// seconds. It returns 0 for empty or unparseable values so that missing
// or invalid metadata never breaks extraction.
func ParseCreatedAt(createdAt string) int64 {
	if createdAt == "" {
		return 0
	}
	if t, err := time.Parse(createdAtLayout, createdAt); err == nil {
		return t.Unix()
	}
	// some API responses return RFC3339/ISO8601 timestamps instead
	if t, err := time.Parse(time.RFC3339, createdAt); err == nil {
		return t.Unix()
	}
	return 0
}

func ResolveURL(targetURL string) string {
	return apiHostname +
		"resolve?url=" +
		url.PathEscape(targetURL)
}

func GetThumbnailURL(thumbnailURL string) string {
	if thumbnailURL == "" {
		return ""
	}
	return strings.Replace(
		thumbnailURL,
		"-large", "-original", 1,
	)
}

func GetClientID(ctx *models.ExtractorContext) (string, error) {
	resp, err := ctx.Fetch(
		http.MethodGet,
		baseURL, nil,
	)
	if err != nil {
		return "", fmt.Errorf("failed to get main page: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("soundcloud_main_page", resp)

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to read response body: %w", err)
	}

	clientMatch := clientIDPattern.FindSubmatch(body)
	if clientMatch != nil {
		clientID := string(clientMatch[1])
		return clientID, nil
	}

	return "", fmt.Errorf("client ID not found")
}
