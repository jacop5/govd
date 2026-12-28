package subito

import "encoding/json"

type jsonLD struct {
	Type          string          `json:"@type"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Image         json.RawMessage `json:"image"`
	Offers        json.RawMessage `json:"offers"`
	URL           string          `json:"url"`
	ContentURL    string          `json:"contentUrl"`
	DatePublished string          `json:"datePublished"`
	Graph         []jsonLD        `json:"@graph"`
}

type listingOffer struct {
	URL           string      `json:"url"`
	PriceCurrency string      `json:"priceCurrency"`
	Price         json.Number `json:"price"`
	Availability  string      `json:"availability"`
}

type listingSpec struct {
	Label string
	Value string
}

type listingData struct {
	Title        string
	Description  string
	Price        string
	ContentURL   string
	CanonicalURL string
	Location     string
	AuthorName   string
	AuthorURL    string
	PublishedAt  string
	Offer        *listingOffer
	Images       []string
	Specs        []listingSpec
}
