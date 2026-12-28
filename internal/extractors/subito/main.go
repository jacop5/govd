package subito

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/govdbot/govd/internal/database"
	"github.com/govdbot/govd/internal/logger"
	"github.com/govdbot/govd/internal/models"
	"github.com/govdbot/govd/internal/networking"
	"github.com/govdbot/govd/internal/util"
)

var headers = map[string]string{
	"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8",
	"Accept-Language": "it-IT,it;q=0.9,en;q=0.8",
	"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
}

var errListingNotFound = errors.New("subito listing data not found")

var Extractor = &models.Extractor{
	ID:          "subito",
	DisplayName: "Subito",

	// Subito listing URLs end in a numeric ID followed by .htm. The ID is
	// stable across slugs and share parameters, so it is also the cache key.
	URLPattern: regexp.MustCompile(`https?://(?:www\.)?subito\.it/(?:[^/?#]+/)*[^/?#]*-(?P<id>[0-9]+)\.htm`),
	Host:       []string{"subito"},

	GetFunc: func(ctx *models.ExtractorContext) (*models.ExtractorResponse, error) {
		media, err := GetMedia(ctx)
		if err != nil {
			return nil, err
		}
		return &models.ExtractorResponse{Media: media}, nil
	},
}

func GetMedia(ctx *models.ExtractorContext) (*models.Media, error) {
	resp, err := ctx.Fetch(
		http.MethodGet,
		ctx.ContentURL,
		&networking.RequestParams{Headers: headers},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	logger.WriteFile("subito_listing", resp)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, util.ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get listing: %s", resp.Status)
	}
	if !isExpectedListingResponse(resp, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	details, err := parseListing(body, ctx.ContentURL)
	if errors.Is(err, errListingNotFound) {
		return nil, util.ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	if details.Offer != nil && isUnavailableOffer(details.Offer.Availability) {
		return nil, util.ErrUnavailable
	}
	// Never return another listing's media after a redirect or a bad
	// canonical/offer URL. The requested ID must remain in every URL used.
	if details.CanonicalURL != "" && !isSubitoListingURL(details.CanonicalURL, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}
	if details.Offer != nil && details.Offer.URL != "" && !isSubitoListingURL(details.Offer.URL, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}
	if !isSubitoListingURL(details.ContentURL, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}
	return buildMedia(ctx, details)
}

func isExpectedListingResponse(resp *http.Response, contentID string) bool {
	if resp.Request == nil || resp.Request.URL == nil {
		return true
	}
	return isSubitoListingURL(resp.Request.URL.String(), contentID)
}

func isSubitoListingURL(rawURL, contentID string) bool {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "subito.it" && !strings.HasSuffix(host, ".subito.it") {
		return false
	}
	path := strings.TrimSuffix(strings.ToLower(parsed.Path), "/")
	return strings.HasSuffix(path, "-"+strings.ToLower(contentID)+".htm")
}

func parseListing(body []byte, baseURL string) (*listingData, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse listing HTML: %w", err)
	}

	details := &listingData{ContentURL: baseURL}
	seenImages := make(map[string]struct{})
	addImage := func(rawURL string) {
		resolved := resolveURL(baseURL, rawURL)
		parsed, err := url.Parse(resolved)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return
		}
		if _, exists := seenImages[resolved]; exists {
			return
		}
		seenImages[resolved] = struct{}{}
		details.Images = append(details.Images, resolved)
	}

	var product *jsonLD
	var fallback *jsonLD
	var walkJSONLD func(*jsonLD)
	walkJSONLD = func(node *jsonLD) {
		if node == nil {
			return
		}
		if strings.EqualFold(node.Type, "Product") && product == nil {
			product = node
		}
		if strings.EqualFold(node.Type, "ImageObject") {
			addImage(node.ContentURL)
			if fallback == nil && (node.Name != "" || node.Description != "") {
				fallback = node
			}
			if details.PublishedAt == "" {
				details.PublishedAt = node.DatePublished
			}
		}
		for _, image := range parseImageValues(node.Image) {
			addImage(image)
		}
		for i := range node.Graph {
			walkJSONLD(&node.Graph[i])
		}
	}

	doc.Find("script[type='application/ld+json']").Each(func(_ int, selection *goquery.Selection) {
		var node jsonLD
		if err := json.Unmarshal([]byte(selection.Text()), &node); err == nil {
			walkJSONLD(&node)
		}
	})
	if product == nil {
		// Some categories, including real estate, expose only ImageObject
		// nodes. Their name/description still describe the listing itself.
		product = fallback
	}
	if product == nil {
		return nil, errListingNotFound
	}

	details.Title = cleanText(product.Name)
	details.Description = cleanDescription(product.Description)
	details.Offer = parseOffer(product.Offers)
	if details.PublishedAt == "" {
		details.PublishedAt = product.DatePublished
	}
	if details.Title == "" {
		details.Title = cleanText(doc.Find("h1#car-ad-title, h1[class*='title']").First().Text())
	}
	if details.Description == "" {
		details.Description = cleanDescription(doc.Find("p[class*='description']").First().Text())
	}

	details.Price = parsePrice(doc)
	if details.Price == "" {
		details.Price = formatOfferPrice(details.Offer)
	}
	details.Location = cleanText(doc.Find("p[class*='location']").First().Text())
	details.Specs = parseSpecifications(doc)
	details.AuthorName, details.AuthorURL = parseAuthor(doc, baseURL)

	if canonical, exists := doc.Find("link[rel='canonical']").First().Attr("href"); exists {
		details.CanonicalURL = resolveURL(baseURL, canonical)
	}
	if details.Offer != nil && details.Offer.URL != "" {
		details.Offer.URL = resolveURL(baseURL, details.Offer.URL)
		details.ContentURL = details.Offer.URL
	} else if details.CanonicalURL != "" {
		details.ContentURL = details.CanonicalURL
	}
	return details, nil
}

func parseImageValues(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var multiple []string
	if err := json.Unmarshal(raw, &multiple); err == nil {
		return multiple
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return []string{single}
	}
	var objects []struct {
		ContentURL string `json:"contentUrl"`
		URL        string `json:"url"`
	}
	if err := json.Unmarshal(raw, &objects); err == nil {
		values := make([]string, 0, len(objects))
		for _, object := range objects {
			if object.ContentURL != "" {
				values = append(values, object.ContentURL)
			} else if object.URL != "" {
				values = append(values, object.URL)
			}
		}
		return values
	}
	return nil
}

func parseOffer(raw json.RawMessage) *listingOffer {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var offer listingOffer
	if err := json.Unmarshal(raw, &offer); err == nil {
		return &offer
	}
	var offers []listingOffer
	if err := json.Unmarshal(raw, &offers); err == nil && len(offers) > 0 {
		return &offers[0]
	}
	return nil
}

func parsePrice(doc *goquery.Document) string {
	for _, selector := range []string{
		"p[class*='index-module_price__']",
		"div[class*='price-row'] p",
		"p[class*='price']",
	} {
		selection := doc.Find(selector).First()
		if selection.Length() == 0 {
			continue
		}
		// Price badges such as "Venduto" are not part of the price itself.
		clone := selection.Clone()
		clone.Find("[class*='badge']").Remove()
		if price := cleanText(clone.Text()); price != "" {
			return price
		}
	}
	return ""
}

func parseSpecifications(doc *goquery.Document) []listingSpec {
	specs := make([]listingSpec, 0)
	seen := make(map[string]struct{})
	addSpec := func(label, value string) {
		label = cleanText(label)
		value = cleanText(value)
		if label == "" || value == "" {
			return
		}
		if _, exists := seen[label]; exists {
			return
		}
		seen[label] = struct{}{}
		specs = append(specs, listingSpec{Label: label, Value: value})
	}

	doc.Find("dl[class*='specs'] dt").Each(func(_ int, selection *goquery.Selection) {
		addSpec(selection.Text(), selection.Parent().Find("dd").First().Text())
	})
	// Non-vehicle categories use a generic feature list instead of the
	// vehicle-oriented dl/dt/dd markup.
	doc.Find("ul[data-testid='ad-feature-list'] li").Each(func(_ int, selection *goquery.Selection) {
		addSpec(
			selection.Find("[class*='label']").First().Text(),
			selection.Find("[class*='value']").First().Text(),
		)
	})
	return specs
}

func parseAuthor(doc *goquery.Document, baseURL string) (string, string) {
	var name string
	var authorURL string
	doc.Find("a[class*='shop-link'], a[class*='user-link']").EachWithBreak(func(_ int, selection *goquery.Selection) bool {
		name = cleanText(selection.Text())
		if name == "" {
			return true
		}
		authorURL, _ = selection.Attr("href")
		return false
	})
	if name == "" {
		selection := doc.Find("p[class*='user-name']").First()
		name = cleanText(selection.Text())
		if name != "" {
			authorURL, _ = selection.Closest("a").Attr("href")
		}
	}
	if name == "" {
		// Private sellers use a profile link inside a name heading rather
		// than the shop-link markup used by dealers.
		selection := doc.Find("h6[class*='name'] a[href*='/utente/']").First()
		name = cleanText(selection.Text())
		authorURL, _ = selection.Attr("href")
	}
	return name, resolveURL(baseURL, authorURL)
}

func formatOfferPrice(offer *listingOffer) string {
	if offer == nil {
		return ""
	}
	price := strings.TrimSpace(offer.Price.String())
	if price == "" {
		return ""
	}
	currency := strings.TrimSpace(offer.PriceCurrency)
	if currency == "" {
		return price
	}
	if strings.EqualFold(currency, "EUR") {
		return price + " €"
	}
	return price + " " + currency
}

func isUnavailableOffer(availability string) bool {
	availability = strings.ToLower(strings.TrimSpace(availability))
	// Sold/out-of-stock listings remain downloadable. Only explicit
	// removed or inactive offers are rejected here; HTTP and URL guards
	// continue to handle deleted listings and redirects.
	for _, status := range []string{"discontinued", "inactive", "removed"} {
		if strings.Contains(availability, status) {
			return true
		}
	}
	return false
}

func buildMedia(ctx *models.ExtractorContext, details *listingData) (*models.Media, error) {
	if details == nil {
		return nil, fmt.Errorf("listing details are nil")
	}
	media := ctx.NewMedia()
	media.ContentURL = details.ContentURL
	if media.ContentURL == "" {
		media.ContentURL = ctx.ContentURL
	}

	caption := details.Title
	if details.Price != "" {
		if caption != "" {
			caption += " - "
		}
		caption += details.Price
	}
	if len(details.Specs) > 0 {
		if caption != "" {
			caption += "\n\n"
		}
		lines := make([]string, 0, len(details.Specs))
		for _, spec := range details.Specs {
			lines = append(lines, spec.Label+": "+spec.Value)
		}
		caption += strings.Join(lines, "\n")
	}
	if details.Location != "" {
		if caption != "" {
			caption += "\n"
		}
		caption += details.Location
	}
	if details.Description != "" {
		if caption != "" {
			caption += "\n\n"
		}
		caption += details.Description
	}
	media.SetCaption(caption)
	media.AuthorName = details.AuthorName
	media.AuthorURL = details.AuthorURL
	if publishedAt := parsePublishedAt(details.PublishedAt); publishedAt > 0 {
		media.PublishedAt = publishedAt
	}

	for _, imageURL := range details.Images {
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID: "photo",
			Type:     database.MediaTypePhoto,
			URL:      []string{imageURL},
		})
	}
	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no images found for listing %s", ctx.ContentID)
	}
	return media, nil
}

func parsePublishedAt(value string) int64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return parsed.Unix()
	}
	location, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		location = time.UTC
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, value, location); err == nil {
			return parsed.Unix()
		}
	}
	return 0
}

func resolveURL(baseURL, rawURL string) string {
	rawURL = strings.TrimSpace(html.UnescapeString(rawURL))
	if rawURL == "" {
		return ""
	}
	reference, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	if reference.IsAbs() {
		return reference.String()
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	return base.ResolveReference(reference).String()
}

func cleanText(value string) string {
	return strings.Join(strings.Fields(html.UnescapeString(value)), " ")
}

func cleanDescription(value string) string {
	value = html.UnescapeString(strings.ReplaceAll(value, "\r\n", "\n"))
	value = strings.ReplaceAll(value, "\r", "\n")
	lines := strings.Split(value, "\n")
	cleaned := make([]string, 0, len(lines))
	blank := false
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			if len(cleaned) == 0 || blank {
				continue
			}
			blank = true
		} else {
			blank = false
		}
		cleaned = append(cleaned, line)
	}
	for len(cleaned) > 0 && cleaned[len(cleaned)-1] == "" {
		cleaned = cleaned[:len(cleaned)-1]
	}
	return strings.Join(cleaned, "\n")
}
