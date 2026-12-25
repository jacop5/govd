package instagram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"

	"github.com/bytedance/sonic"
	"github.com/titanous/json5"
)

const (
	// logged-out post query on /api/graphql (PolarisLoggedOutDesktopWWWPostRootContentQuery)
	polarisEndpoint     = "https://www.instagram.com/api/graphql"
	polarisFriendlyName = "PolarisLoggedOutDesktopWWWPostRootContentQuery"
	polarisDocID        = "27130156389949648"
	polarisAppID        = "936619743392459"

	igramHostname = "api-wh.igram.world"
	igramAPIBase  = "api.igram.world"
	igramHMACKey  = "75f2d70d3724f98e4a7d1ffd0ba9cfd907f3ae2632ee159980e2c521bff62358"
	igramStaticTS = 1771418815381 // parseInt("mls10xp1", 36)
)

var (
	embedPattern = regexp.MustCompile(
		`new ServerJS\(\)\);s\.handle\(({.*})\);requireLazy`)

	// chromeUA must stay consistent with the sec-ch-ua brands below:
	// Instagram's logged-out API rejects requests without a full set of
	// browser headers (sec-ch-ua, sec-fetch-*, ...).
	chromeUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36"

	webHeaders = map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		"Accept-Language":           "en-GB,en;q=0.9",
		"Cache-Control":             "max-age=0",
		"Dnt":                       "1",
		"Priority":                  "u=0, i",
		"Sec-Ch-Ua":                 `Chromium";v="124", "Google Chrome";v="124", "Not-A.Brand";v="99`,
		"Sec-Ch-Ua-Mobile":          "?0",
		"Sec-Ch-Ua-Platform":        "macOS",
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Upgrade-Insecure-Requests": "1",
	}

	igramHeaders = map[string]string{
		"Referer": "https://igram.world/",
	}
)

func ParseGQLMedia(ctx *models.ExtractorContext, data *Media) (*models.Media, error) {
	var caption string
	if data.EdgeMediaToCaption != nil && len(data.EdgeMediaToCaption.Edges) > 0 {
		caption = data.EdgeMediaToCaption.Edges[0].Node.Text
	}

	media := ctx.NewMedia()
	media.SetCaption(caption)

	if data.Owner != nil && data.Owner.Username != "" {
		media.AuthorName = data.Owner.Username
		media.AuthorURL = "https://www.instagram.com/" + data.Owner.Username + "/"
	}
	if data.TakenAtTimestamp > 0 {
		media.PublishedAt = int64(data.TakenAtTimestamp)
	}
	if data.Shortcode != "" {
		media.ContentURL = "https://www.instagram.com/p/" + data.Shortcode + "/"
	}

	switch data.Typename {
	case "GraphVideo", "XDTGraphVideo":
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID:     "video",
			Type:         database.MediaTypeVideo,
			VideoCodec:   database.MediaCodecAvc,
			AudioCodec:   database.MediaCodecAac,
			URL:          []string{data.VideoURL},
			ThumbnailURL: []string{data.DisplayURL},
			Width:        data.Dimensions.Width,
			Height:       data.Dimensions.Height,
		})
	case "GraphImage", "XDTGraphImage":
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID: "image",
			Type:     database.MediaTypePhoto,
			URL:      []string{data.DisplayURL},
		})
	case "GraphSidecar", "XDTGraphSidecar":
		if data.EdgeSidecarToChildren != nil && len(data.EdgeSidecarToChildren.Edges) > 0 {
			edges := data.EdgeSidecarToChildren.Edges

			for i := range edges {
				item := media.NewItem()
				node := edges[i].Node

				switch node.Typename {
				case "GraphVideo", "XDTGraphVideo":
					item.AddFormats(&models.MediaFormat{
						FormatID:     "video",
						Type:         database.MediaTypeVideo,
						VideoCodec:   database.MediaCodecAvc,
						AudioCodec:   database.MediaCodecAac,
						URL:          []string{node.VideoURL},
						ThumbnailURL: []string{node.DisplayURL},
						Width:        node.Dimensions.Width,
						Height:       node.Dimensions.Height,
					})

				case "GraphImage", "XDTGraphImage":
					item.AddFormats(&models.MediaFormat{
						FormatID: "image",
						Type:     database.MediaTypePhoto,
						URL:      []string{node.DisplayURL},
					})
				}
			}
		}
	}

	return media, nil
}

func ParseEmbedGQL(body []byte) (*Media, error) {
	match := embedPattern.FindSubmatch(body)
	if len(match) < 2 {
		return nil, fmt.Errorf("gql json not found")
	}
	jsonData := match[1]

	var data map[string]any
	if err := json5.Unmarshal(jsonData, &data); err != nil {
		return nil, fmt.Errorf("failed to unmarshal JSON: %w", err)
	}
	igCtx := util.TraverseJSON(data, "contextJSON")
	if igCtx == nil {
		return nil, fmt.Errorf("contextJSON not found")
	}
	var ctxJSON ContextJSON
	switch v := igCtx.(type) {
	case string:
		if err := json5.Unmarshal([]byte(v), &ctxJSON); err != nil {
			return nil, fmt.Errorf("failed to unmarshal contextJSON: %w", err)
		}
	default:
		return nil, fmt.Errorf("unexpected type for contextJSON: %T", v)
	}
	if ctxJSON.GqlData == nil {
		return nil, fmt.Errorf("gql_data not found")
	}
	if ctxJSON.GqlData.ShortcodeMedia == nil {
		return nil, fmt.Errorf("shortcode_media not found")
	}
	return ctxJSON.GqlData.ShortcodeMedia, nil
}

func IGramBodyFromURL(contentURL string) (io.Reader, error) {
	return igramBuildPayload(map[string]string{
		"target_url": contentURL,
	})
}

func IGramBodyFromParams(params map[string]string) (io.Reader, error) {
	return igramBuildPayload(params)
}

func igramBuildPayload(urlParams map[string]string) (io.Reader, error) {
	nowMs := time.Now().UnixMilli()
	serverMs := getIGramServerTime()

	drift := serverMs - nowMs
	var correction int64
	if drift >= 60000 || drift <= -60000 {
		correction = drift
	}
	ts := nowMs + correction

	// partial payload fields that get signed
	partial := map[string]any{
		"_sc": 0,
		"_ef": 0,
		"_df": 0,
	}
	for k, v := range urlParams {
		partial[k] = v
	}

	sig, err := igramSign(partial, ts)
	if err != nil {
		return nil, err
	}

	// assemble final payload
	final := make(map[string]any, len(partial)+5)
	for k, v := range partial {
		final[k] = v
	}
	final["ts"] = ts
	final["_ts"] = igramStaticTS
	final["_tsc"] = correction
	final["_sv"] = 2
	final["_s"] = sig

	jsonBytes, err := sonic.ConfigFastest.Marshal(final)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %w", err)
	}

	return strings.NewReader(string(jsonBytes)), nil
}

func igramSign(partial map[string]any, ts int64) (string, error) {
	// sonic.ConfigStd sorts map keys alphabetically, matching
	// the signing: JSON.stringify(sorted_partial) + String(ts)
	jsonBytes, err := sonic.ConfigStd.Marshal(partial)
	if err != nil {
		return "", fmt.Errorf("failed to marshal partial payload: %w", err)
	}

	data := string(jsonBytes) + strconv.FormatInt(ts, 10)

	keyBytes, err := hex.DecodeString(igramHMACKey)
	if err != nil {
		return "", fmt.Errorf("failed to decode HMAC key: %w", err)
	}

	mac := hmac.New(sha256.New, keyBytes)
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func getIGramServerTime() int64 {
	apiURL := fmt.Sprintf("https://%s/msec", igramAPIBase)
	resp, err := http.Get(apiURL)
	if err != nil {
		return time.Now().UnixMilli()
	}
	defer resp.Body.Close()

	var result struct {
		Msec float64 `json:"msec"`
	}
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	if err := decoder.Decode(&result); err != nil {
		return time.Now().UnixMilli()
	}
	return int64(result.Msec * 1000)
}

func ParseIGramResponse(body []byte) (*IGramResponse, error) {
	// try to unmarshal as a single IGramMedia and then as a slice
	var media IGramMedia

	if err := sonic.ConfigFastest.Unmarshal(body, &media); err != nil {
		// try with slice
		var mediaList []*IGramMedia
		if err := sonic.ConfigFastest.Unmarshal(body, &mediaList); err != nil {
			return nil, fmt.Errorf("failed to decode response: %w", err)
		}
		return &IGramResponse{
			Items: mediaList,
		}, nil
	}
	if media.Success != nil && !(*media.Success) {
		return nil, util.ErrUnavailable
	}
	return &IGramResponse{
		Items: []*IGramMedia{&media},
	}, nil
}

func GetCDNURL(contentURL string) (string, error) {
	parsedURL, err := url.Parse(contentURL)
	if err != nil {
		return "", fmt.Errorf("can't parse igram URL: %w", err)
	}
	queryParams, err := url.ParseQuery(parsedURL.RawQuery)
	if err != nil {
		return "", fmt.Errorf("can't unescape igram URL: %w", err)
	}
	cdnURL := queryParams.Get("uri")
	return cdnURL, nil
}

// polarisHeaders returns the header set for the logged-out GraphQL query.
// Instagram walls the API for requests that don't look like a real browser:
// the sec-ch-ua / sec-fetch-* headers are required, a bare X-IG-App-ID
// request gets a 401 or the login page HTML.
func polarisHeaders(shortcode string) map[string]string {
	return map[string]string{
		"User-Agent":                chromeUA,
		"Accept":                    "*/*",
		"Accept-Language":           "en-US,en;q=0.9",
		"sec-ch-ua":                 `"Chromium";v="133", "Not(A:Brand";v="99", "Google Chrome";v="133"`,
		"sec-ch-ua-mobile":          "?0",
		"sec-ch-ua-platform":        `"macOS"`,
		"Upgrade-Insecure-Requests": "1",
		"Sec-Fetch-Site":            "same-origin",
		"Sec-Fetch-Mode":            "cors",
		"Sec-Fetch-Dest":            "empty",
		"X-IG-App-ID":               polarisAppID,
		"X-ASBD-ID":                 "359341",
		"X-IG-WWW-Claim":            "0",
		"Origin":                    "https://www.instagram.com",
		"X-FB-Friendly-Name":        polarisFriendlyName,
		"X-Requested-With":          "XMLHttpRequest",
		"Referer":                   "https://www.instagram.com/p/" + shortcode + "/",
		"Content-Type":              "application/x-www-form-urlencoded",
	}
}

// shortcodeToMediaID converts an Instagram shortcode to the numeric media id
// (base-64 decode with the URL-safe alphabet).
func shortcodeToMediaID(shortcode string) string {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	// long shortcodes carry 28 extra characters appended to the real one
	if len(shortcode) > 28 {
		shortcode = shortcode[:len(shortcode)-28]
	}
	n := new(big.Int)
	for _, ch := range shortcode {
		idx := strings.IndexRune(alphabet, ch)
		if idx < 0 {
			continue
		}
		n.Mul(n, big.NewInt(64))
		n.Add(n, big.NewInt(int64(idx)))
	}
	return n.String()
}

// GetPolarisData queries the logged-out post endpoint for the given shortcode.
func GetPolarisData(ctx *models.ExtractorContext) (*PolarisMedia, error) {
	formData := url.Values{}
	formData.Set("fb_api_caller_class", "RelayModern")
	formData.Set("fb_api_req_friendly_name", polarisFriendlyName)
	formData.Set("server_timestamps", "true")
	formData.Set("variables", `{"media_id":"`+shortcodeToMediaID(ctx.ContentID)+`"}`)
	formData.Set("doc_id", polarisDocID)

	resp, err := ctx.Fetch(
		http.MethodPost,
		polarisEndpoint,
		&networking.RequestParams{
			Headers: polarisHeaders(ctx.ContentID),
			Body:    strings.NewReader(formData.Encode()),
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("ig_polaris_response", resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("invalid response code: %s", resp.Status)
	}
	var response PolarisResponse
	decoder := sonic.ConfigFastest.NewDecoder(resp.Body)
	if err := decoder.Decode(&response); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if response.Data == nil || response.Data.Media == nil {
		return nil, util.ErrUnavailable
	}
	return response.Data.Media, nil
}

func GetBestCandidate(candidates []*Candidates) *Candidates {
	if len(candidates) == 0 {
		return nil
	}
	best := candidates[0]
	for _, candidate := range candidates {
		if candidate.Width > best.Width {
			best = candidate
		}
	}
	return best
}

func GetBestVideoVersion(versions []*VideoVersions) *VideoVersions {
	if len(versions) == 0 {
		return nil
	}
	best := versions[0]
	for _, version := range versions {
		if version.Width > best.Width {
			best = version
		}
	}
	return best
}
