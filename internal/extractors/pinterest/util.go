package pinterest

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/util/parser/m3u8"

	"github.com/bytedance/sonic"
)

// pinterestURL is the canonical Pinterest base URL, used to build
// canonical pin and profile links.
const pinterestURL = "https://www.pinterest.com"

var headers = map[string]string{
	// fix 403 error
	"X-Pinterest-Pws-Handler": "www/[username].js",
}

// pinCreatedAtLayouts are the created_at formats returned by the
// PinResource API, e.g. "Sat, 24 Aug 2013 11:34:43 +0000".
// The second layout covers a non-zero-padded day of month.
var pinCreatedAtLayouts = []string{
	time.RFC1123Z,
	"Mon, 2 Jan 2006 15:04:05 -0700",
}

// ParsePinCreatedAt parses a pin's created_at timestamp into Unix seconds.
// It returns 0 for empty or unparseable input.
func ParsePinCreatedAt(createdAt string) int64 {
	for _, layout := range pinCreatedAtLayouts {
		if t, err := time.Parse(layout, createdAt); err == nil {
			return t.Unix()
		}
	}
	return 0
}

func ParseVideoObject(ctx *models.ExtractorContext, videoObj *Videos) ([]*models.MediaFormat, error) {
	var formats []*models.MediaFormat

	for key, video := range videoObj.VideoList {
		if !strings.Contains(key, "HLS") {
			formats = append(formats, &models.MediaFormat{
				FormatID:     key,
				URL:          []string{video.URL},
				Type:         database.MediaTypeVideo,
				VideoCodec:   database.MediaCodecAvc,
				AudioCodec:   database.MediaCodecAac,
				Width:        video.Width,
				Height:       video.Height,
				Duration:     video.Duration / 1000,
				ThumbnailURL: []string{video.Thumbnail},
			})
		} else {
			hlsFormats, err := m3u8.ParseM3U8FromURL(ctx, video.URL, nil)
			if err != nil {
				return nil, fmt.Errorf("failed to extract hls formats: %w", err)
			}

			formats = make([]*models.MediaFormat, 0, len(hlsFormats))
			for _, hlsFormat := range hlsFormats {
				hlsFormat.Duration = video.Duration / 1000
				hlsFormat.ThumbnailURL = []string{video.Thumbnail}
				formats = append(formats, hlsFormat)
			}
		}
	}

	return formats, nil
}

func BuildPinRequestParams(pinID string) string {
	options := map[string]any{
		"options": map[string]any{
			"field_set_key": "unauth_react_main_pin",
			"id":            pinID,
		},
	}
	jsonData, _ := sonic.ConfigFastest.Marshal(options)
	params := map[string]string{
		"data": string(jsonData),
	}
	values := url.Values{}
	for key, value := range params {
		values.Set(key, value)
	}
	return values.Encode()
}
