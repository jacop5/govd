package threads

import (
	"fmt"
	"io"
	"net/http"
	"regexp"

	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
)

var ShortExtractor = &models.Extractor{
	ID:          "threads",
	DisplayName: "Threads (Short)",

	URLPattern: regexp.MustCompile(`https?://(?:www\.)?threads\.(?:net|com)/t/(?P<id>[a-zA-Z0-9_-]+)`),
	Host:       []string{"threads"},

	Redirect: true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		finalURL, err := ctx.FetchLocation(
			ctx.ContentURL,
			&networking.RequestParams{
				Headers: map[string]string{"User-Agent": "facebookexternalhit/1.1"},
			},
		)
		if err != nil {
			return nil, fmt.Errorf("failed to follow short url: %w", err)
		}
		if !Extractor.URLPattern.MatchString(finalURL) {
			return nil, fmt.Errorf("short url did not redirect to a post")
		}
		return &models.ExtractorResponse{URL: finalURL}, nil
	},
}

var Extractor = &models.Extractor{
	ID:          "threads",
	DisplayName: "Threads",

	URLPattern: regexp.MustCompile(`https:\/\/(www\.)?threads\.[^\/]+\/(?:(?:@[^\/]+)\/)?p(?:ost)?\/(?P<id>[a-zA-Z0-9_-]+)`),
	Host:       []string{"threads"},

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		media, err := GetEmbedMedia(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to get media: %w", err)
		}
		return &models.ExtractorResponse{Media: media}, nil
	},
}

func GetEmbedMedia(ctx *models.ExtractorContext) (*models.Media, error) {
	embedURL := fmt.Sprintf(
		"https://www.threads.net/@_/post/%s/embed",
		ctx.ContentID,
	)
	resp, err := ctx.Fetch(
		http.MethodGet,
		embedURL,
		&networking.RequestParams{
			Headers: headers,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("threads_embed", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get embed media: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	media, err := ParseEmbedMedia(ctx, body)
	if err != nil {
		return nil, err
	}
	if err := addPostMetadata(ctx, media); err != nil {
		// The embed already contains all media; exact metadata is best-effort.
		ctx.Debugf("failed to enrich post metadata: %v", err)
	}
	return media, nil
}
