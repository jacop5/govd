package twitter

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
)

const fxTwitterAPIBase = "https://api.fxtwitter.com"

func mediaFromFxTwitter(ctx *models.ExtractorContext) (*models.Media, error) {
	tweet, err := getFxTwitterTweet(ctx)
	if err != nil {
		return nil, err
	}
	return parseFxTwitterMedia(ctx, tweet), nil
}

func getFxTwitterTweet(ctx *models.ExtractorContext) (*FxTwitterTweet, error) {
	username := strings.TrimPrefix(ctx.MatchGroups["user"], "@")
	if username == "" {
		return nil, fmt.Errorf("twitter username not found in URL")
	}
	endpoint := fmt.Sprintf(
		"%s/%s/status/%s",
		fxTwitterAPIBase,
		url.PathEscape(username),
		url.PathEscape(ctx.ContentID),
	)
	resp, err := ctx.Fetch(
		http.MethodGet,
		endpoint,
		&networking.RequestParams{
			Headers: map[string]string{"Accept": "application/json"},
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch fxtwitter: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("fxtwitter_api_response", resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fxtwitter returned %s", resp.Status)
	}

	var response FxTwitterResponse
	if err := sonic.ConfigFastest.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to parse fxtwitter response: %w", err)
	}
	if response.Code != 0 && response.Code != http.StatusOK {
		return nil, fmt.Errorf("fxtwitter error %d: %s", response.Code, response.Message)
	}
	if response.Tweet == nil {
		return nil, util.ErrUnavailable
	}
	return response.Tweet, nil
}

func parseFxTwitterMedia(ctx *models.ExtractorContext, tweet *FxTwitterTweet) *models.Media {
	if tweet == nil || tweet.Media == nil {
		return nil
	}

	items := tweet.Media.All
	if len(items) == 0 {
		items = make([]*FxTwitterMediaItem, 0, len(tweet.Media.Photos)+len(tweet.Media.Videos))
		items = append(items, tweet.Media.Photos...)
		items = append(items, tweet.Media.Videos...)
	}
	if len(items) == 0 {
		return nil
	}

	media := ctx.NewMedia()
	media.SetCaption(SanitizeCaption(tweet.Text))
	if tweet.PossiblySensitive {
		media.SetNSFW()
	}

	if tweet.URL != "" {
		media.ContentURL = tweet.URL
	}
	if tweet.CreatedTimestamp > 0 {
		media.PublishedAt = tweet.CreatedTimestamp
	}
	if tweet.Author != nil {
		// prefer the username, fall back to the display name
		authorName := tweet.Author.ScreenName
		if authorName == "" {
			authorName = tweet.Author.Name
		}
		if authorName != "" {
			media.AuthorName = authorName
		}
		if tweet.Author.URL != "" {
			media.AuthorURL = tweet.Author.URL
		} else if tweet.Author.ScreenName != "" {
			media.AuthorURL = "https://x.com/" + tweet.Author.ScreenName
		}
	}

	for _, item := range items {
		if item == nil {
			continue
		}
		switch item.Type {
		case "photo":
			if item.URL == "" {
				continue
			}
			mediaItem := media.NewItem()
			mediaItem.AddFormats(&models.MediaFormat{
				Type:     database.MediaTypePhoto,
				FormatID: "photo",
				URL:      []string{item.URL},
				Width:    item.Width,
				Height:   item.Height,
			})
		case "video", "gif", "animated_gif":
			formats := fxTwitterVideoFormats(item)
			if len(formats) == 0 {
				continue
			}
			mediaItem := media.NewItem()
			mediaItem.AddFormats(formats...)
		}
	}

	if len(media.Items) == 0 {
		return nil
	}
	return media
}

func fxTwitterVideoFormats(item *FxTwitterMediaItem) []*models.MediaFormat {
	variants := item.Variants
	if len(variants) == 0 && item.URL != "" {
		variants = []Variant{{URL: item.URL, ContentType: item.Format}}
	}

	formats := make([]*models.MediaFormat, 0, len(variants))
	for _, variant := range variants {
		if variant.URL == "" || !strings.HasPrefix(variant.ContentType, "video/mp4") {
			continue
		}
		formats = append(formats, newFxTwitterVideoFormat(item, variant))
	}
	if len(formats) == 0 && item.URL != "" && strings.HasPrefix(item.Format, "video/mp4") {
		formats = append(formats, newFxTwitterVideoFormat(item, Variant{
			URL:         item.URL,
			ContentType: item.Format,
		}))
	}
	return formats
}

func newFxTwitterVideoFormat(item *FxTwitterMediaItem, variant Variant) *models.MediaFormat {
	width, height := ResolutionFromURL(variant.URL)
	if width == 0 {
		width = item.Width
	}
	if height == 0 {
		height = item.Height
	}

	format := &models.MediaFormat{
		Type:       database.MediaTypeVideo,
		FormatID:   fmt.Sprintf("mp4_%d", variant.Bitrate),
		URL:        []string{variant.URL},
		VideoCodec: database.MediaCodecAvc,
		Duration:   int32(math.Round(item.Duration)),
		Width:      width,
		Height:     height,
		Bitrate:    variant.Bitrate,
	}
	if item.Type == "video" {
		format.AudioCodec = database.MediaCodecAac
	}
	if item.ThumbnailURL != "" {
		format.ThumbnailURL = []string{item.ThumbnailURL}
	}
	return format
}
