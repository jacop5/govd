package threads

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/PuerkitoBio/goquery"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
)

const googlebotUserAgent = "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"

type threadsPostMetadata struct {
	authorName  string
	authorURL   string
	contentURL  string
	publishedAt int64
}

func addPostMetadata(ctx *models.ExtractorContext, media *models.Media) error {
	contentURL := media.ContentURL
	if contentURL == "" {
		contentURL = fmt.Sprintf("https://www.threads.com/@_/post/%s", ctx.ContentID)
	}
	resp, err := ctx.Fetch(
		http.MethodGet,
		contentURL,
		&networking.RequestParams{
			Headers: map[string]string{"User-Agent": googlebotUserAgent},
		},
	)
	if err != nil {
		return fmt.Errorf("failed to fetch post metadata: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("post metadata returned %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read post metadata: %w", err)
	}
	metadata, err := parsePostMetadata(body, ctx.ContentID)
	if err != nil {
		return err
	}

	if metadata.authorName != "" {
		media.AuthorName = metadata.authorName
	}
	if metadata.authorURL != "" {
		media.AuthorURL = metadata.authorURL
	}
	if metadata.contentURL != "" {
		media.ContentURL = metadata.contentURL
	}
	if metadata.publishedAt > 0 {
		media.PublishedAt = metadata.publishedAt
	}
	return nil
}

func parsePostMetadata(body []byte, contentID string) (*threadsPostMetadata, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse post metadata HTML: %w", err)
	}

	var metadata *threadsPostMetadata
	doc.Find(`script[type="application/json"]`).EachWithBreak(func(_ int, script *goquery.Selection) bool {
		var data any
		if err := json.Unmarshal([]byte(script.Text()), &data); err != nil {
			return true
		}
		post := findPostByCode(data, contentID)
		if post == nil {
			return true
		}
		metadata = metadataFromPost(post)
		return false
	})
	if metadata == nil {
		return nil, fmt.Errorf("post metadata not found for %s", contentID)
	}
	return metadata, nil
}

func findPostByCode(value any, contentID string) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		if typed["code"] == contentID && timestampValue(typed["taken_at"]) > 0 {
			return typed
		}
		for _, child := range typed {
			if post := findPostByCode(child, contentID); post != nil {
				return post
			}
		}
	case []any:
		for _, child := range typed {
			if post := findPostByCode(child, contentID); post != nil {
				return post
			}
		}
	}
	return nil
}

func metadataFromPost(post map[string]any) *threadsPostMetadata {
	metadata := &threadsPostMetadata{
		publishedAt: timestampValue(post["taken_at"]),
	}
	if user, ok := post["user"].(map[string]any); ok {
		username, _ := user["username"].(string)
		metadata.authorName = username
		if username != "" {
			metadata.authorURL = "https://www.threads.com/@" + username
		}
	}
	metadata.contentURL, _ = post["permalink"].(string)
	return metadata
}

func timestampValue(value any) int64 {
	switch typed := value.(type) {
	case float64:
		return int64(typed)
	case string:
		timestamp, _ := strconv.ParseInt(typed, 10, 64)
		return timestamp
	default:
		return 0
	}
}
