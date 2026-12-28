package autoscout24

type nextData struct {
	Props struct {
		PageProps struct {
			ListingDetails *listingDetails `json:"listingDetails"`
		} `json:"pageProps"`
	} `json:"props"`
}

type listingDetails struct {
	ID                         string           `json:"id"`
	Status                     string           `json:"status"`
	Title                      string           `json:"title"`
	Description                string           `json:"description"`
	Images                     []string         `json:"images"`
	HeaderImage                string           `json:"headerImage"`
	WebPage                    string           `json:"webPage"`
	CreatedTimestampWithOffset string           `json:"createdTimestampWithOffset"`
	ImgAltText                 string           `json:"imgAltText"`
	Price                      *listingPrice    `json:"price"`
	Seller                     *listingSeller   `json:"seller"`
	Location                   *listingLocation `json:"location"`
	Vehicle                    *listingVehicle  `json:"vehicle"`
}

type listingPrice struct {
	Formatted string `json:"priceFormatted"`
}

type listingSeller struct {
	CompanyName string `json:"companyName"`
	ContactName string `json:"contactName"`
	IsDealer    bool   `json:"isDealer"`
	Type        string `json:"type"`
	Links       struct {
		InfoPage string `json:"infoPage"`
	} `json:"links"`
	Dealer struct {
		HomepageURL string `json:"homepageUrl"`
	} `json:"dealer"`
}

type listingLocation struct {
	City        string `json:"city"`
	CountryCode string `json:"countryCode"`
}

type listingVehicle struct {
	MileageInKM           string                 `json:"mileageInKm"`
	TransmissionType      string                 `json:"transmissionType"`
	FirstRegistrationDate string                 `json:"firstRegistrationDate"`
	FuelCategory          *listingFormattedValue `json:"fuelCategory"`
	PowerInKW             string                 `json:"powerInKw"`
	PowerInHP             string                 `json:"powerInHp"`
}

type listingFormattedValue struct {
	Formatted string `json:"formatted"`
}
