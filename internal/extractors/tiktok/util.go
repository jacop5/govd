package tiktok

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/config"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
)

const videoURLBase = "https://www.tiktok.com/@_/video/"

var (
	universalDataPattern = regexp.MustCompile(`<script[^>]+\bid="__UNIVERSAL_DATA_FOR_REHYDRATION__"[^>]*>(.*?)<\/script>`)

	webHeaders = map[string]string{
		"Host":            "www.tiktok.com",
		"Connection":      "keep-alive",
		"User-Agent":      "Mozilla/5.0",
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-us,en;q=0.5",
		"Sec-Fetch-Mode":  "navigate",
	}
)

// withSessionCookie adds the optional TikTok session only to TikTok web requests.
// It is deliberately not added to the shared HTTP client, which also downloads from media CDNs.
func withSessionCookie(params *networking.RequestParams) *networking.RequestParams {
	if params == nil {
		params = &networking.RequestParams{}
	}
	if config.Env == nil {
		return params
	}

	sessionID := strings.TrimSpace(config.Env.TikTokSessionID)
	if sessionID == "" {
		return params
	}
	params.Cookies = append(params.Cookies, &http.Cookie{
		Name:   "sessionid",
		Value:  sessionID,
		Domain: ".tiktok.com",
		Path:   "/",
		Secure: true,
	})
	return params
}

// scopeResponseCookies binds cookies set by TikTok to the response's known
// origin before they are reused for media downloads. This is different from
// accepting an arbitrary empty-domain cookie: here the originating host and
// default path are known from the response request.
func scopeResponseCookies(resp *http.Response) []*http.Cookie {
	if resp == nil || resp.Request == nil || resp.Request.URL == nil {
		return nil
	}
	host := resp.Request.URL.Hostname()
	if host == "" {
		return nil
	}
	path := resp.Request.URL.Path
	if path == "" || path[0] != '/' {
		path = "/"
	} else if slash := strings.LastIndex(path, "/"); slash > 0 {
		path = path[:slash]
	} else {
		path = "/"
	}

	cookies := resp.Cookies()
	for _, cookie := range cookies {
		if strings.TrimSpace(cookie.Domain) == "" {
			cookie.Domain = host
		}
		if cookie.Path == "" {
			cookie.Path = path
		}
	}
	return cookies
}

func parseUnixTimestamp(value any) int64 {
	switch typed := value.(type) {
	case int:
		return int64(typed)
	case int64:
		return typed
	case float64:
		return int64(typed)
	case string:
		timestamp, _ := strconv.ParseInt(typed, 10, 64)
		return timestamp
	default:
		return 0
	}
}

func GetVideoWeb(ctx *models.ExtractorContext) (*WebItemStruct, []*http.Cookie, error) {
	awemeID := ctx.ContentID

	resp, err := ctx.Fetch(
		http.MethodGet,
		videoURLBase+awemeID,
		withSessionCookie(&networking.RequestParams{
			Headers: webHeaders,
		}),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.Request.URL.Path == "/login" {
		return nil, nil, util.ErrAuthenticationNeeded
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read response body: %w", err)
	}

	itemStruct, err := ParseUniversalData(body)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to parse universal data: %w", err)
	}
	return itemStruct, scopeResponseCookies(resp), nil
}

func ParseUniversalData(body []byte) (*WebItemStruct, error) {
	matches := universalDataPattern.FindSubmatch(body)
	if len(matches) < 2 {
		return nil, fmt.Errorf("universal data not found")
	}

	var data any
	err := sonic.ConfigFastest.Unmarshal(matches[1], &data)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal universal data: %w", err)
	}
	logger.WriteFile("tt_universal_data", data)

	defaultScope := util.TraverseJSON(data, "__DEFAULT_SCOPE__")
	if defaultScope == nil {
		return nil, fmt.Errorf("default scope not found")
	}
	logger.WriteFile("tt_default_scope", defaultScope)

	itemStruct := util.TraverseJSON(defaultScope, "itemStruct")
	if itemStruct == nil {
		return nil, util.ErrUnavailable
	}
	logger.WriteFile("tt_item_struct", itemStruct)

	itemStructBytes, err := sonic.ConfigFastest.Marshal(itemStruct)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal item struct: %w", err)
	}

	var webItem WebItemStruct
	err = sonic.ConfigFastest.Unmarshal(itemStructBytes, &webItem)
	if err != nil {
		return nil, fmt.Errorf("failed to unmarshal item struct: %w", err)
	}
	return &webItem, nil
}
