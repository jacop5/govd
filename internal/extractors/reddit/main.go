package reddit

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/util"

	"github.com/bytedance/sonic"
)

var baseHost = []string{"reddit", "redditmedia"}

var ShortExtractor = &models.Extractor{
	ID:          "reddit",
	DisplayName: "Reddit (Short)",

	URLPattern: regexp.MustCompile(`https?://(?P<host>(?:\w+\.)?reddit(?:media)?\.com)/(?P<slug>(?:(?:r|user)/[^/]+/)?s/(?P<id>[^/?#&]+))`),
	Host:       baseHost,

	Redirect: true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		resp, err := ctx.Fetch(
			http.MethodGet,
			ctx.ContentURL,
			nil,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to send request: %w", err)
		}
		defer resp.Body.Close()

		location := resp.Request.URL.String()

		return &models.ExtractorResponse{
			URL: location,
		}, nil
	},
}

var ReddItShortExtractor = &models.Extractor{
	ID:          "reddit",
	DisplayName: "Reddit (redd.it)",

	URLPattern: regexp.MustCompile(`https?://redd\.it/(?P<id>[a-zA-Z0-9]+)`),
	Host:       []string{"redd"},
	Redirect:   true,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		return &models.ExtractorResponse{
			URL: "https://www.reddit.com/comments/" + ctx.ContentID,
		}, nil
	},
}

var Extractor = &models.Extractor{
	ID:          "reddit",
	DisplayName: "Reddit",

	URLPattern: regexp.MustCompile(`https?://(?P<host>(?:\w+\.)?reddit(?:media)?\.com)/(?P<slug>(?:(?:r|user)/[^/]+/)?comments/(?P<id>[^/?#&]+))`),
	Host:       baseHost,

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		media, err := MediaFromAPI(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to get media: %w", err)
		}
		return &models.ExtractorResponse{
			Media: media,
		}, nil
	},
}

// MediaFromAPI uses Reddit's logged-out embed page and retains the legacy
// JSON API as a fallback for responses the embed parser cannot handle.
func MediaFromAPI(ctx *models.ExtractorContext) (*models.Media, error) {
	media, embedErr := mediaFromEmbed(ctx)
	if embedErr == nil {
		return media, nil
	}
	ctx.Debugf("reddit embed extraction failed, trying legacy API: %v", embedErr)
	media, legacyErr := mediaFromLegacyAPI(ctx)
	if legacyErr != nil {
		return nil, fmt.Errorf("reddit embed failed: %v; legacy API failed: %w", embedErr, legacyErr)
	}
	return media, nil
}

func mediaFromLegacyAPI(ctx *models.ExtractorContext) (*models.Media, error) {
	host := ctx.MatchGroups["host"]
	slug := ctx.MatchGroups["slug"]

	manifest, err := GetRedditData(ctx, host, slug, false)
	if err != nil {
		return nil, err
	}

	if len(manifest) == 0 || len(manifest[0].Data.Children) == 0 {
		return nil, fmt.Errorf("no data found in reddit response")
	}

	data := manifest[0].Data.Children[0].Data
	title := data.Title
	isNsfw := data.Over18

	media := ctx.NewMedia()
	if isNsfw {
		media.SetNSFW()
	}
	media.SetCaption(title)

	// caption metadata; missing fields are simply left unset
	if data.Author != "" {
		media.AuthorName = data.Author
		media.AuthorURL = "https://www.reddit.com/user/" + data.Author + "/"
	}
	if data.CreatedUTC > 0 {
		media.PublishedAt = int64(data.CreatedUTC)
	}
	if canonical := redditPermalinkURL(data.Permalink); canonical != "" {
		media.ContentURL = canonical
	}

	if !data.IsVideo {
		// check for single photo
		if data.Preview != nil && len(data.Preview.Images) > 0 {
			item := media.NewItem()
			image := data.Preview.Images[0]

			if data.Preview.VideoPreview != nil {
				formats, err := GetHLSFormats(
					ctx,
					data.Preview.VideoPreview.FallbackURL,
					data.Preview.VideoPreview.Duration,
				)
				if err != nil {
					return nil, err
				}
				item.AddFormats(formats...)

				return media, nil
			}

			// check for MP4 variant (animated GIF)
			if image.Variants.MP4 != nil {
				item.AddFormats(&models.MediaFormat{
					FormatID:   "gif",
					Type:       database.MediaTypeVideo,
					VideoCodec: database.MediaCodecAvc,
					AudioCodec: database.MediaCodecAac,
					URL:        []string{util.UnescapeURL(image.Variants.MP4.Source.URL)},
				})

				return media, nil
			}

			// regular photo
			item.AddFormats(&models.MediaFormat{
				FormatID: "photo",
				Type:     database.MediaTypePhoto,
				URL:      []string{util.UnescapeURL(image.Source.URL)},
			})

			return media, nil
		}

		// check for gallery/collection
		if len(data.MediaMetadata) > 0 {
			// known issue: collection is unordered
			collection := data.MediaMetadata

			for _, obj := range collection {
				item := media.NewItem()

				switch obj.Type {
				case "Image":
					item.AddFormats(&models.MediaFormat{
						FormatID: "photo",
						Type:     database.MediaTypePhoto,
						URL:      []string{util.UnescapeURL(obj.Media.URL)},
					})
				case "AnimatedImage":
					item.AddFormats(&models.MediaFormat{
						FormatID:   "video",
						Type:       database.MediaTypeVideo,
						VideoCodec: database.MediaCodecAvc,
						AudioCodec: database.MediaCodecAac,
						URL:        []string{util.UnescapeURL(obj.Media.MP4)},
					})
				}
			}

			return media, nil
		}
	} else {
		item := media.NewItem()
		var redditVideo *Video

		if data.Media != nil && data.Media.Video != nil {
			redditVideo = data.Media.Video
		} else if data.SecureMedia != nil && data.SecureMedia.Video != nil {
			redditVideo = data.SecureMedia.Video
		}

		if redditVideo != nil {
			formats, err := GetHLSFormats(
				ctx,
				redditVideo.FallbackURL,
				redditVideo.Duration,
			)
			if err != nil {
				return nil, err
			}
			item.AddFormats(formats...)

			return media, nil
		}
	}

	// no media found
	return nil, nil
}

func GetRedditData(
	ctx *models.ExtractorContext,
	host string,
	slug string,
	raise bool,
) (Response, error) {
	url := fmt.Sprintf("https://%s/%s/.json", host, slug)

	resp, err := ctx.Fetch(
		http.MethodGet,
		url, nil,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if raise {
			return nil, fmt.Errorf("failed to get reddit data: %s", resp.Status)
		}
		// try with alternative domain
		altHost := "old.reddit.com"
		if host == "old.reddit.com" {
			altHost = "www.reddit.com"
		}

		return GetRedditData(ctx, altHost, slug, true)
	}

	// debugging
	logger.WriteFile("reddit_api_response", resp)

	var response Response
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	err = decoder.Decode(&response)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return response, nil
}

// redditPermalinkURL turns a legacy API permalink (usually a relative path)
// into a canonical absolute post URL without query parameters or fragments.
func redditPermalinkURL(permalink string) string {
	permalink = util.UnescapeURL(strings.TrimSpace(permalink))
	if permalink == "" {
		return ""
	}
	if strings.HasPrefix(permalink, "/") {
		permalink = "https://www.reddit.com" + permalink
	}
	parsed, err := url.Parse(permalink)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}
