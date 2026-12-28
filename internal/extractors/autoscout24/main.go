package autoscout24

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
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

var headers = map[string]string{
	"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,*/*;q=0.8",
	"Accept-Language": "en-GB,en;q=0.9",
	"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36",
}

var (
	htmlBreakPattern = regexp.MustCompile(`(?i)<br\s*/?>|</(?:p|li|ul|div)>`)
	htmlTagPattern   = regexp.MustCompile(`<[^>]+>`)
)

var Extractor = &models.Extractor{
	ID:             "autoscout24",
	DisplayName:    "AutoScout24",
	CaptionVersion: 2,

	// Modern listing URLs end in a UUID. Keeping it as the content ID also
	// keeps cache keys short and independent of share/query parameters.
	URLPattern: regexp.MustCompile(`https?://(?:www\.)?autoscout24\.[^/]+/annunci/(?:[^/?#]*-)?(?P<id>[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`),
	Host:       []string{"autoscout24"},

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

	logger.WriteFile("autoscout24_listing", resp)
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		return nil, util.ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to get listing: %s", resp.Status)
	}
	// AutoScout24 redirects removed listings to model search pages. Never
	// extract those results as though they were the requested vehicle.
	if !isExpectedListingResponse(resp, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}
	details, err := parseListingDetails(body)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(details.ID, ctx.ContentID) {
		return nil, util.ErrUnavailable
	}
	if details.Status != "" && !strings.EqualFold(details.Status, "Active") {
		return nil, util.ErrUnavailable
	}
	return buildMedia(ctx, details)
}

func isExpectedListingResponse(resp *http.Response, contentID string) bool {
	if resp.Request == nil || resp.Request.URL == nil {
		return true
	}
	path := strings.ToLower(resp.Request.URL.Path)
	return strings.Contains(path, "/annunci/") && strings.Contains(path, strings.ToLower(contentID))
}

func parseListingDetails(body []byte) (*listingDetails, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("failed to parse listing HTML: %w", err)
	}

	var details *listingDetails
	doc.Find("script#__NEXT_DATA__").EachWithBreak(func(_ int, selection *goquery.Selection) bool {
		var data nextData
		if err := sonic.ConfigFastest.Unmarshal([]byte(selection.Text()), &data); err != nil {
			return true
		}
		if data.Props.PageProps.ListingDetails != nil {
			details = data.Props.PageProps.ListingDetails
			return false
		}
		return true
	})
	if details == nil {
		return nil, fmt.Errorf("listing details not found")
	}
	return details, nil
}

func buildMedia(ctx *models.ExtractorContext, details *listingDetails) (*models.Media, error) {
	if details == nil {
		return nil, fmt.Errorf("listing details are nil")
	}

	media := ctx.NewMedia()
	media.ContentURL = details.WebPage
	if media.ContentURL == "" {
		media.ContentURL = ctx.ContentURL
	}

	title := strings.TrimSpace(details.Title)
	if title == "" {
		title = strings.TrimSpace(details.ImgAltText)
	}
	caption := title
	if details.Price != nil && strings.TrimSpace(details.Price.Formatted) != "" {
		if caption != "" {
			caption += " - "
		}
		caption += strings.TrimSpace(details.Price.Formatted)
	}
	if caption != "" {
		caption += "\n\n"
	}
	caption += vehicleDetailsCaption(details)
	if details.Location != nil {
		location := strings.TrimSpace(details.Location.City)
		if details.Location.CountryCode != "" {
			if location != "" {
				location += ", "
			}
			location += details.Location.CountryCode
		}
		if location != "" {
			if caption != "" {
				caption += "\n"
			}
			caption += location
		}
	}
	if description := cleanListingText(details.Description); description != "" {
		if caption != "" {
			caption += "\n\n"
		}
		caption += description
	}
	media.SetCaption(caption)

	if details.Seller != nil {
		author := strings.TrimSpace(details.Seller.CompanyName)
		if author == "" {
			author = strings.TrimSpace(details.Seller.ContactName)
		}
		if author != "" {
			media.AuthorName = author
			media.AuthorURL = details.Seller.Links.InfoPage
			if media.AuthorURL == "" {
				media.AuthorURL = details.Seller.Dealer.HomepageURL
			}
		}
	}
	if details.CreatedTimestampWithOffset != "" {
		if publishedAt, err := time.Parse(time.RFC3339Nano, details.CreatedTimestampWithOffset); err == nil {
			media.PublishedAt = publishedAt.Unix()
		}
	}

	for _, imageURL := range details.Images {
		imageURL = strings.TrimSpace(imageURL)
		if imageURL == "" {
			continue
		}
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID: "photo",
			Type:     database.MediaTypePhoto,
			URL:      []string{imageURL},
		})
	}
	if len(media.Items) == 0 && strings.TrimSpace(details.HeaderImage) != "" {
		item := media.NewItem()
		item.AddFormats(&models.MediaFormat{
			FormatID: "photo",
			Type:     database.MediaTypePhoto,
			URL:      []string{strings.TrimSpace(details.HeaderImage)},
		})
	}
	if len(media.Items) == 0 {
		return nil, fmt.Errorf("no images found for listing %s", details.ID)
	}
	return media, nil
}

func vehicleDetailsCaption(details *listingDetails) string {
	mileage := "-"
	transmission := "-"
	year := "-"
	fuel := "-"
	power := "-"
	seller := "-"

	if details != nil && details.Vehicle != nil {
		vehicle := details.Vehicle
		mileage = listingValueOrDash(vehicle.MileageInKM)
		transmission = listingValueOrDash(vehicle.TransmissionType)
		year = listingValueOrDash(vehicle.FirstRegistrationDate)
		if vehicle.FuelCategory != nil {
			fuel = listingValueOrDash(vehicle.FuelCategory.Formatted)
		}
		power = listingValueOrDash(vehicle.PowerInKW)
		if horsepower := strings.TrimSpace(vehicle.PowerInHP); horsepower != "" {
			if power == "-" {
				power = horsepower
			} else {
				power += " (" + horsepower + ")"
			}
		}
	}
	if details != nil && details.Seller != nil {
		seller = listingSellerType(details.Seller)
	}

	return strings.Join([]string{
		"Chilometraggio: " + mileage,
		"Tipo di cambio: " + transmission,
		"Anno: " + year,
		"Carburante: " + fuel,
		"Potenza: " + power,
		"Venditore: " + seller,
	}, "\n")
}

func listingValueOrDash(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

func listingSellerType(seller *listingSeller) string {
	if seller == nil {
		return "-"
	}
	if seller.IsDealer || strings.EqualFold(seller.Type, "Dealer") {
		return "Rivenditore"
	}
	if strings.EqualFold(seller.Type, "PrivateSeller") {
		return "Privato"
	}
	return listingValueOrDash(seller.Type)
}

func cleanListingText(value string) string {
	value = htmlBreakPattern.ReplaceAllString(value, " ")
	value = htmlTagPattern.ReplaceAllString(value, " ")
	return strings.Join(strings.Fields(html.UnescapeString(value)), " ")
}
