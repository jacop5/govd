package threads

import (
	"bytes"
	"fmt"
	"net/url"
	"strings"

	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/util"

	"github.com/PuerkitoBio/goquery"
)

var headers = map[string]string{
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

func ParseEmbedMedia(ctx *models.ExtractorContext, body []byte) (*models.Media, error) {
	if bytes.Contains(body, []byte("Thread not available")) {
		return nil, util.ErrUnavailable
	}

	media := ctx.NewMedia()

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed parsing HTML: %w", err)
	}

	var caption string
	doc.Find(".BodyTextContainer").Each(func(i int, c *goquery.Selection) {
		caption = c.Text()
	})
	media.SetCaption(caption)

	// Caption metadata: author and canonical post link only. The embed's
	// .PostDateContainer .Timestamp is localized text without a machine-readable
	// timezone, so PublishedAt is intentionally left unset.
	name, profileURL, username := threadsEmbedAuthor(doc)
	if name != "" {
		media.AuthorName = name
	}
	if profileURL != "" {
		media.AuthorURL = profileURL
	}
	if username != "" {
		media.ContentURL = fmt.Sprintf(
			"https://www.threads.com/@%s/post/%s",
			username,
			ctx.ContentID,
		)
	}

	doc.Find(".MediaContainer, .SoloMediaContainer").Each(func(i int, container *goquery.Selection) {
		// A single selection preserves the document order of mixed carousels.
		container.Find("video, img").Each(func(j int, el *goquery.Selection) {
			var mediaType database.MediaType
			var formatID string
			var src string
			var exists bool

			switch {
			case el.Is("video"):
				mediaType = database.MediaTypeVideo
				formatID = "video"
				src, exists = el.Find("source").First().Attr("src")
				if !exists {
					src, exists = el.Attr("src")
				}
			case el.Is("img"):
				mediaType = database.MediaTypePhoto
				formatID = "image"
				src, exists = el.Attr("src")
			default:
				return
			}
			if !exists || src == "" {
				return
			}

			item := media.NewItem()
			format := &models.MediaFormat{
				Type:     mediaType,
				FormatID: formatID,
				URL:      []string{src},
			}
			if mediaType == database.MediaTypeVideo {
				format.VideoCodec = database.MediaCodecAvc
				format.AudioCodec = database.MediaCodecAac
			}
			item.AddFormats(format)
		})
	})

	return media, nil
}

// threadsEmbedAuthor scrapes the author identity block of the embed page.
// It returns the plain username (no @), the profile URL cleaned of tracking
// query parameters, and the bare username used to build canonical post links.
// Any missing piece is returned empty and never fails extraction.
func threadsEmbedAuthor(doc *goquery.Document) (name, profileURL, username string) {
	link := doc.Find(".AuthorIdentity a.HeaderLink").First()
	if link.Length() == 0 {
		return "", "", ""
	}

	name = strings.TrimSpace(link.Text())

	href, _ := link.Attr("href")
	href = strings.TrimSpace(href)
	if href == "" {
		return name, "", ""
	}
	if strings.HasPrefix(href, "/") {
		href = "https://www.threads.com" + href
	}
	parsed, err := url.Parse(href)
	if err != nil {
		return name, "", ""
	}

	// the profile path looks like /@<username>
	segments := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	if len(segments) > 0 {
		username = strings.TrimPrefix(segments[0], "@")
	}
	if name == "" {
		name = username
	}

	// strip tracking query parameters (e.g. ?xmt=...) and fragments
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	profileURL = parsed.String()

	return name, profileURL, username
}
