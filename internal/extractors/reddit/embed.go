package reddit

import (
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/bytedance/sonic"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
)

const redditEmbedBase = "https://embed.reddit.com"

var (
	redditEmbedHeaders = map[string]string{
		"User-Agent":                "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language":           "en-US,en;q=0.9",
		"sec-ch-ua":                 `"Chromium";v="133", "Not(A:Brand";v="99", "Google Chrome";v="133"`,
		"sec-ch-ua-mobile":          "?0",
		"sec-ch-ua-platform":        `"macOS"`,
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Dest":            "document",
		"Upgrade-Insecure-Requests": "1",
	}
	redditMediaIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]+$`)
)

func mediaFromEmbed(ctx *models.ExtractorContext) (*models.Media, error) {
	slug := strings.Trim(ctx.MatchGroups["slug"], "/")
	if slug == "" {
		return nil, fmt.Errorf("reddit post slug not found")
	}
	if strings.HasPrefix(slug, "comments/") {
		slug = "user/reddit/" + slug
	}
	endpoint := fmt.Sprintf("%s/%s/?embed=true", redditEmbedBase, slug)
	resp, err := ctx.Fetch(
		http.MethodGet,
		endpoint,
		&networking.RequestParams{Headers: redditEmbedHeaders},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch reddit embed: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("reddit_embed_response", resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reddit embed returned %s", resp.Status)
	}
	doc, err := goquery.NewDocumentFromReader(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse reddit embed: %w", err)
	}
	return parseRedditEmbed(ctx, doc)
}

func parseRedditEmbed(ctx *models.ExtractorContext, doc *goquery.Document) (*models.Media, error) {
	screenview := doc.Find("shreddit-screenview-data").First()
	if screenview.Length() == 0 {
		return nil, fmt.Errorf("reddit embed post data not found")
	}
	var data EmbedScreenviewData
	if err := decodeRedditJSONAttr(screenview, "data", &data); err != nil {
		return nil, fmt.Errorf("failed to decode reddit embed post data: %w", err)
	}
	if data.Post.ID == "" || data.Post.Type == "" {
		return nil, fmt.Errorf("invalid reddit embed post data")
	}

	media := ctx.NewMedia()
	media.SetCaption(strings.TrimSpace(doc.Find("a#embed-title h1").First().Text()))
	if data.Post.NSFW {
		media.SetNSFW()
	}
	if canonical := redditCanonicalURL(doc); canonical != "" {
		media.ContentURL = canonical
	}
	applyRedditEmbedMetadata(media, doc, data.Post)

	switch data.Post.Type {
	case "image":
		imageURL := originalRedditImageURL(data.Post.URL)
		if imageURL == "" {
			return nil, fmt.Errorf("reddit image URL not found")
		}
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			Type:     database.MediaTypePhoto,
			FormatID: "photo",
			URL:      []string{imageURL},
		})
		return media, nil
	case "video", "gif", "animated_gif":
		formats, err := redditEmbedVideoFormats(ctx, doc, data.Post.URL)
		if err != nil {
			return nil, err
		}
		if len(formats) == 0 {
			return nil, fmt.Errorf("reddit video formats not found")
		}
		item := media.NewItem()
		item.AddFormats(formats...)
		return media, nil
	case "gallery":
		found := false
		doc.Find("gallery-carousel").Find("img, shreddit-player").Each(func(_ int, selection *goquery.Selection) {
			switch {
			case selection.Is("img") && selection.Closest("shreddit-player").Length() == 0:
				src, _ := selection.Attr("src")
				imageURL := originalRedditImageURL(src)
				if imageURL == "" {
					return
				}
				item := media.NewItem()
				item.AddFormats(&models.MediaFormat{
					Type:     database.MediaTypePhoto,
					FormatID: "photo",
					URL:      []string{imageURL},
				})
				found = true
			case selection.Is("shreddit-player"):
				formats, err := parseRedditPlayerFormats(ctx, selection)
				if err != nil || len(formats) == 0 {
					return
				}
				item := media.NewItem()
				item.AddFormats(formats...)
				found = true
			}
		})
		if !found {
			return nil, fmt.Errorf("reddit gallery media not found")
		}
		return media, nil
	default:
		return nil, nil
	}
}

func redditEmbedVideoFormats(ctx *models.ExtractorContext, doc *goquery.Document, postURL string) ([]*models.MediaFormat, error) {
	player := doc.Find("shreddit-player").First()
	if player.Length() > 0 {
		formats, err := parseRedditPlayerFormats(ctx, player)
		if err == nil && len(formats) > 0 {
			return formats, nil
		}
	}
	if postURL == "" {
		return nil, fmt.Errorf("reddit video URL not found")
	}
	return GetHLSFormats(ctx, util.UnescapeURL(postURL), 0)
}

func parseRedditPlayerFormats(ctx *models.ExtractorContext, player *goquery.Selection) ([]*models.MediaFormat, error) {
	var packaged PackagedMedia
	if err := decodeRedditJSONAttr(player, "packaged-media-json", &packaged); err == nil {
		if formats := packagedMediaFormats(packaged); len(formats) > 0 {
			return formats, nil
		}
	}
	src, _ := player.Attr("src")
	if src == "" {
		return nil, nil
	}
	if isDirectRedditMP4(src) {
		return []*models.MediaFormat{directRedditPlayerFormat(player, src)}, nil
	}
	return GetHLSFormats(ctx, util.UnescapeURL(src), 0)
}

func isDirectRedditMP4(rawURL string) bool {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(path.Ext(parsed.Path), ".mp4") ||
		strings.EqualFold(parsed.Query().Get("format"), "mp4")
}

func directRedditPlayerFormat(player *goquery.Selection, src string) *models.MediaFormat {
	format := &models.MediaFormat{
		Type:       database.MediaTypeVideo,
		FormatID:   "mp4_direct",
		URL:        []string{util.UnescapeURL(src)},
		VideoCodec: database.MediaCodecAvc,
	}
	if _, exists := player.Attr("gif"); exists {
		format.FormatID = "gif"
	}
	if poster, _ := player.Attr("poster"); poster != "" {
		format.ThumbnailURL = []string{util.UnescapeURL(poster)}
	}
	if parsed, err := url.Parse(src); err == nil {
		if width, err := strconv.Atoi(parsed.Query().Get("width")); err == nil {
			format.Width = int32(width)
		}
	}
	return format
}

func packagedMediaFormats(packaged PackagedMedia) []*models.MediaFormat {
	playback := packaged.PlaybackMP4s
	formats := make([]*models.MediaFormat, 0, len(playback.Permutations))
	for _, permutation := range playback.Permutations {
		source := permutation.Source
		if source.URL == "" {
			continue
		}
		formats = append(formats, &models.MediaFormat{
			Type:       database.MediaTypeVideo,
			FormatID:   fmt.Sprintf("mp4_%d", source.BitrateBps),
			URL:        []string{util.UnescapeURL(source.URL)},
			VideoCodec: packagedVideoCodec(source.VideoCodec),
			AudioCodec: packagedAudioCodec(source.AudioCodec),
			Duration:   int32(math.Round(playback.Duration)),
			Width:      source.Dimensions.Width,
			Height:     source.Dimensions.Height,
			Bitrate:    source.BitrateBps,
		})
	}
	return formats
}

func packagedVideoCodec(codec string) database.MediaCodec {
	switch strings.ToLower(codec) {
	case "hevc", "h265", "hvc1":
		return database.MediaCodecHevc
	case "vp9":
		return database.MediaCodecVp9
	case "av1":
		return database.MediaCodecAv1
	default:
		return database.MediaCodecAvc
	}
}

func packagedAudioCodec(codec string) database.MediaCodec {
	if codec == "" {
		return database.MediaCodecAac
	}
	switch strings.ToLower(codec) {
	case "none", "null":
		return ""
	case "aac", "mp4a":
		return database.MediaCodecAac
	case "opus":
		return database.MediaCodecOpus
	default:
		return database.MediaCodec(strings.ToLower(codec))
	}
}

func decodeRedditJSONAttr(selection *goquery.Selection, name string, destination any) error {
	value, exists := selection.Attr(name)
	if !exists || value == "" {
		return fmt.Errorf("attribute %s not found", name)
	}
	if err := sonic.ConfigFastest.Unmarshal([]byte(value), destination); err == nil {
		return nil
	}
	return sonic.ConfigFastest.Unmarshal([]byte(html.UnescapeString(value)), destination)
}

func originalRedditImageURL(rawURL string) string {
	rawURL = util.UnescapeURL(strings.TrimSpace(rawURL))
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Hostname() != "preview.redd.it" {
		return rawURL
	}
	filename := path.Base(parsed.Path)
	extension := path.Ext(filename)
	stem := strings.TrimSuffix(filename, extension)
	parts := strings.Split(stem, "-")
	id := parts[len(parts)-1]
	if extension == "" || !redditMediaIDPattern.MatchString(id) {
		return rawURL
	}
	return "https://i.redd.it/" + id + extension
}

func redditCanonicalURL(doc *goquery.Document) string {
	href, _ := doc.Find("a#embed-title").Attr("href")
	href = util.UnescapeURL(strings.TrimSpace(href))
	if href == "" {
		return ""
	}
	parsed, err := url.Parse(href)
	if err != nil || !strings.HasSuffix(parsed.Hostname(), "reddit.com") {
		return ""
	}
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

// applyRedditEmbedMetadata maps caption metadata from the embed page.
// Missing metadata never fails extraction; fields are simply left unset.
func applyRedditEmbedMetadata(media *models.Media, doc *goquery.Document, post EmbedPost) {
	if name, profileURL := redditEmbedAuthor(doc); name != "" {
		media.AuthorName = name
		media.AuthorURL = profileURL
	}
	if post.CreatedTimestamp > 0 {
		// created_timestamp is in milliseconds
		media.PublishedAt = post.CreatedTimestamp / 1000
	} else if published := redditEmbedTimeago(doc); published > 0 {
		media.PublishedAt = published
	}
}

// redditEmbedAuthor returns the author name and clean profile URL from the
// embed header's author anchor (the link whose href contains /user/).
func redditEmbedAuthor(doc *goquery.Document) (string, string) {
	anchor := doc.Find(`a[href*="/user/"]`).First()
	if anchor.Length() == 0 {
		return "", ""
	}
	href, _ := anchor.Attr("href")
	href = util.UnescapeURL(strings.TrimSpace(href))
	username := redditUsernameFromURL(href)
	name := strings.TrimSpace(anchor.Text())
	if name == "" {
		name = username
	}
	if username == "" {
		return name, ""
	}
	// rebuild a canonical profile URL without tracking parameters
	return name, "https://www.reddit.com/user/" + username + "/"
}

// redditUsernameFromURL extracts the <name> segment from a /user/<name>/ path.
func redditUsernameFromURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	parts := strings.Split(parsed.Path, "/")
	for i, part := range parts {
		if part == "user" && i+1 < len(parts) && parts[i+1] != "" {
			return parts[i+1]
		}
	}
	return ""
}

// redditEmbedTimeago parses the machine-readable ts attribute of the embed's
// faceplate-timeago element. It is only a fallback for when the screenview
// JSON carries no created_timestamp.
func redditEmbedTimeago(doc *goquery.Document) int64 {
	el := doc.Find("faceplate-timeago").First()
	if el.Length() == 0 {
		return 0
	}
	ts, _ := el.Attr("ts")
	ts = strings.TrimSpace(ts)
	if ts == "" {
		return 0
	}
	layouts := []string{
		"2006-01-02T15:04:05.999999999-0700",
		time.RFC3339Nano,
	}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, ts); err == nil {
			return parsed.Unix()
		}
	}
	return 0
}
