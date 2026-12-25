package instagram

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"

	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
)

var instagramHost = []string{"instagram", "ddinstagram"}

var Extractor = &models.Extractor{
	ID:          "instagram",
	DisplayName: "Instagram",

	URLPattern: regexp.MustCompile(`https:\/\/(www\.)?(?:dd)?instagram\.com\/(reels?|p|tv)\/(?P<id>[a-zA-Z0-9_-]+)`),
	Host:       instagramHost,
	Redirect:   false,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		// method 1: get media from GQL web API
		media, err1 := GetGQLMedia(ctx)
		if err1 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		// method 2: get media from embed page
		media, err2 := GetEmbedMedia(ctx)
		if err2 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		// method 3: get media from the canonical public page
		media, err3 := GetPageMedia(ctx)
		if err3 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		// method 4: get media from 3rd party service (unlikely)
		media, err4 := GetIGramPost(ctx)
		if err4 == nil {
			return &models.ExtractorResponse{
				Media: media,
			}, nil
		}
		return nil, fmt.Errorf("all methods failed: %w; %w; %w; %w", err1, err2, err3, err4)
	},
}

var StoriesExtractor = &models.Extractor{
	ID:          "instagram",
	DisplayName: "Instagram Stories",

	URLPattern: regexp.MustCompile(`https:\/\/(www\.)?(?:dd)?instagram\.com\/stories\/[a-zA-Z0-9._]+\/(?P<id>\d+)`),
	Host:       instagramHost,
	Hidden:     true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		media, err := GetIGramStory(ctx)
		return &models.ExtractorResponse{
			Media: media,
		}, err
	},
}

var ShareURLExtractor = &models.Extractor{
	ID:          "instagram",
	DisplayName: "Instagram (Share)",

	URLPattern: regexp.MustCompile(`https?:\/\/(www\.)?(?:dd)?instagram\.com\/share\/((reels?|video|s|p)\/)?(?P<id>[^\/\?]+)`),
	Host:       instagramHost,

	Redirect: true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		// Instagram only issues the 302 redirect to the canonical post URL
		// for crawler user agents; browser UAs get the app shell HTML instead
		// (which does not contain the target URL). Try a few crawler UAs and
		// keep the first that resolves to a canonical post URL.
		var lastErr error
		for _, ua := range shareRedirectUAs {
			redirectURL, err := ctx.FetchLocation(ctx.ContentURL, &networking.RequestParams{
				Headers: map[string]string{"User-Agent": ua},
			})
			if err != nil {
				lastErr = err
				continue
			}
			if canonicalPostPattern.MatchString(redirectURL) {
				return &models.ExtractorResponse{URL: redirectURL}, nil
			}
		}
		if lastErr != nil {
			return nil, fmt.Errorf("failed to get url location: %w", lastErr)
		}
		return nil, fmt.Errorf("share url did not redirect to a post")
	},
}

// shareRedirectUAs are crawler user agents that make Instagram answer share
// links with a 302 redirect to the canonical post URL.
var shareRedirectUAs = []string{
	"facebookexternalhit/1.1",
	"WhatsApp/2.0",
	"Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)",
	"Discordbot/2.0; +https://discordapp.com",
}

var canonicalPostPattern = regexp.MustCompile(`https?:\/\/(www\.)?instagram\.com\/(reels?|p|tv)\/[a-zA-Z0-9_-]+`)

func GetGQLMedia(ctx *models.ExtractorContext) (*models.Media, error) {
	polarisMedia, err := GetPolarisData(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get graph data: %w", err)
	}
	return parsePolarisResponse(ctx, polarisMedia)
}

func parsePolarisResponse(ctx *models.ExtractorContext, polarisMedia *PolarisMedia) (*models.Media, error) {
	if polarisMedia == nil {
		return nil, util.ErrUnavailable
	}
	if polarisMedia.Info == nil {
		if polarisMedia.GatingRuling != nil && polarisMedia.GatingRuling.Title != "" {
			return nil, fmt.Errorf("%s: %s", polarisMedia.GatingRuling.Title, polarisMedia.GatingRuling.Description)
		}
		return nil, util.ErrUnavailable
	}
	return ParsePolarisMedia(ctx, polarisMedia.Info)
}

// ParsePolarisMedia converts a logged-out polaris media info into govd media.
func ParsePolarisMedia(ctx *models.ExtractorContext, info *PolarisMediaInfo) (*models.Media, error) {
	media := ctx.NewMedia()
	if info.Caption != nil {
		media.SetCaption(info.Caption.Text)
	}

	if info.User != nil && info.User.Username != "" {
		media.AuthorName = info.User.Username
		media.AuthorURL = "https://www.instagram.com/" + info.User.Username + "/"
	}
	if info.TakenAt > 0 {
		media.PublishedAt = info.TakenAt
	}
	if info.Code != "" {
		media.ContentURL = "https://www.instagram.com/p/" + info.Code + "/"
	}

	if info.MediaType == 8 && len(info.CarouselMedia) > 0 {
		for _, child := range info.CarouselMedia {
			if err := addPolarisItem(media, child); err != nil {
				return nil, err
			}
		}
	} else if err := addPolarisItem(media, info); err != nil {
		return nil, err
	}

	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no media found")
	}
	return media, nil
}

func addPolarisItem(media *models.Media, info *PolarisMediaInfo) error {
	item := media.NewItem()
	if info.MediaType == 2 && len(info.VideoVersions) > 0 {
		// video versions carry no dimensions; the highest type is the
		// best quality (they are identical when number_of_qualities is 1)
		best := info.VideoVersions[0]
		for _, v := range info.VideoVersions {
			if v.Type > best.Type {
				best = v
			}
		}
		format := &models.MediaFormat{
			FormatID:   "video",
			Type:       database.MediaTypeVideo,
			VideoCodec: database.MediaCodecAvc,
			URL:        []string{best.URL},
			Width:      info.OriginalWidth,
			Height:     info.OriginalHeight,
		}
		if info.HasAudio == nil || *info.HasAudio {
			format.AudioCodec = database.MediaCodecAac
		}
		if thumb := bestPolarisImage(info); thumb != "" {
			format.ThumbnailURL = []string{thumb}
		}
		item.AddFormats(format)
		return nil
	}

	imageURL := bestPolarisImage(info)
	if imageURL == "" {
		return fmt.Errorf("no media url found")
	}
	item.AddFormats(&models.MediaFormat{
		FormatID: "image",
		Type:     database.MediaTypePhoto,
		URL:      []string{imageURL},
		Width:    info.OriginalWidth,
		Height:   info.OriginalHeight,
	})
	return nil
}

// bestPolarisImage returns the full-size image URL: the first candidate is
// the original size, later ones are progressively smaller thumbnails.
func bestPolarisImage(info *PolarisMediaInfo) string {
	if info.ImageVersions != nil && len(info.ImageVersions.Candidates) > 0 {
		return info.ImageVersions.Candidates[0].URL
	}
	return info.DisplayURI
}

// GetPageMedia reads the Polaris data embedded in the canonical public page.
// It is useful when the GraphQL API is rate-limited or an embed page only
// exposes a thumbnail (for example, copyright-limited reels).
func GetPageMedia(ctx *models.ExtractorContext) (*models.Media, error) {
	pageURL := fmt.Sprintf("https://www.instagram.com/p/%s/", ctx.ContentID)
	headers := maps.Clone(webHeaders)
	headers["User-Agent"] = chromeUA
	resp, err := ctx.Fetch(
		http.MethodGet,
		pageURL,
		&networking.RequestParams{Headers: headers},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_page_response", resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get public page: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	polarisMedia, err := ParsePolarisPage(body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse public page: %w", err)
	}
	if polarisMedia.Code != "" && polarisMedia.Code != ctx.ContentID {
		return nil, fmt.Errorf("public page shortcode mismatch")
	}
	if polarisMedia.Info != nil && polarisMedia.Info.Code != "" && polarisMedia.Info.Code != ctx.ContentID {
		return nil, fmt.Errorf("public page media shortcode mismatch")
	}
	return parsePolarisResponse(ctx, polarisMedia)
}

func GetEmbedMedia(ctx *models.ExtractorContext) (*models.Media, error) {
	embedURL := fmt.Sprintf(
		"https://www.instagram.com/p/%s/embed/captioned",
		ctx.ContentID,
	)
	resp, err := ctx.Fetch(
		http.MethodGet,
		embedURL,
		&networking.RequestParams{
			Headers: webHeaders,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_embed_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get embed page: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	graphData, err := ParseEmbedGQL(body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse embed page: %w", err)
	}
	return ParseGQLMedia(ctx, graphData)
}

func GetIGramPost(ctx *models.ExtractorContext) (*models.Media, error) {
	details, err := GetPostFromIGram(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get post: %w", err)
	}

	media := ctx.NewMedia()
	for _, obj := range details.Items {
		item := media.NewItem()
		if media.PublishedAt == 0 && obj.Timestamp > 0 {
			media.PublishedAt = int64(obj.Timestamp)
		}
		if len(obj.URL) == 0 {
			return nil, fmt.Errorf("no media url found")
		}
		urlObj := obj.URL[0]
		contentURL, err := GetCDNURL(urlObj.URL)
		if err != nil {
			return nil, err
		}
		thumbnailURL, err := GetCDNURL(obj.Thumb)
		if err != nil {
			return nil, err
		}
		fileExt := urlObj.Ext
		formatID := urlObj.Type
		switch fileExt {
		case "mp4":
			item.AddFormats(&models.MediaFormat{
				FormatID:     formatID,
				Type:         database.MediaTypeVideo,
				URL:          []string{contentURL},
				VideoCodec:   database.MediaCodecAvc,
				AudioCodec:   database.MediaCodecAac,
				ThumbnailURL: []string{thumbnailURL},
			},
			)
		case "jpg", "png", "webp", "heic", "jpeg":
			item.AddFormats(&models.MediaFormat{
				Type:     database.MediaTypePhoto,
				FormatID: formatID,
				URL:      []string{contentURL},
			})
		default:
			return nil, fmt.Errorf("unknown format: %s", fileExt)
		}
	}

	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no media found")
	}

	return media, nil
}

func GetIGramStory(ctx *models.ExtractorContext) (*models.Media, error) {
	details, err := GetStoryFromIGram(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get story: %w", err)
	}

	if len(details.Result) == 0 {
		return nil, util.ErrUnavailable
	}
	result := details.Result[0]
	isVideo := len(result.VideoVersions) > 0

	media := ctx.NewMedia()
	if result.TakenAt > 0 {
		media.PublishedAt = int64(result.TakenAt)
	}
	item := media.NewItem()
	if isVideo {
		video := GetBestVideoVersion(result.VideoVersions)
		item.AddFormats(&models.MediaFormat{
			FormatID:   "video",
			Type:       database.MediaTypeVideo,
			URL:        []string{video.URL},
			VideoCodec: database.MediaCodecAvc,
			AudioCodec: database.MediaCodecAac,
		})
	} else {
		image := GetBestCandidate(result.ImageVersions.Candidates)
		item.AddFormats(&models.MediaFormat{
			Type:     database.MediaTypePhoto,
			FormatID: "photo",
			URL:      []string{image.URL},
		})
	}

	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no media found")
	}

	return media, nil
}

func GetPostFromIGram(ctx *models.ExtractorContext) (*IGramResponse, error) {
	contentURL := "https://www.instagram.com/p/" + ctx.ContentID + "/"
	apiURL := fmt.Sprintf("https://%s/api/convert", igramHostname)
	payload, err := IGramBodyFromURL(contentURL)
	if err != nil {
		return nil, fmt.Errorf("failed to build signed payload: %w", err)
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	maps.Copy(headers, igramHeaders)

	resp, err := ctx.Fetch(
		http.MethodPost,
		apiURL,
		&networking.RequestParams{
			Body:    payload,
			Headers: headers,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_3party_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get response: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	response, err := ParseIGramResponse(body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return response, nil
}

func GetStoryFromIGram(ctx *models.ExtractorContext) (*IGramStoryResponse, error) {
	apiURL := fmt.Sprintf("https://%s/api/v1/instagram/story", igramHostname)
	payload, err := IGramBodyFromParams(map[string]string{
		"url": ctx.ContentURL,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to build signed payload: %w", err)
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	maps.Copy(headers, igramHeaders)

	resp, err := ctx.Fetch(
		http.MethodPost,
		apiURL,
		&networking.RequestParams{
			Body:    payload,
			Headers: headers,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_story_3party_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get response: %s", resp.Status)
	}

	var story IGramStoryResponse
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	err = decoder.Decode(&story)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &story, nil
}
