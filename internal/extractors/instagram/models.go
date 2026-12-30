package instagram

// PolarisResponse is the response of the logged-out post query
// (PolarisLoggedOutDesktopWWWPostRootContentQuery) on /api/graphql.
type PolarisResponse struct {
	Data *PolarisData `json:"data"`
}

type PolarisData struct {
	Media *PolarisMedia `json:"xig_polaris_media"`
}

type PolarisMedia struct {
	Typename     string               `json:"__typename"`
	Pk           string               `json:"pk"`
	Code         string               `json:"code"`
	Info         *PolarisMediaInfo    `json:"if_not_gated_logged_out"`
	GatingRuling *PolarisGatingRuling `json:"gating_ruling"`
}

// PolarisShortcodeWebInfo is the authenticated/public-page shape used by
// xdt_api__v1__media__shortcode__web_info. Its items use the same media fields
// as PolarisMediaInfo, but are not wrapped in if_not_gated_logged_out.
type PolarisShortcodeWebInfo struct {
	Items []*PolarisMediaInfo `json:"items"`
}

type PolarisGatingRuling struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

// PolarisMediaInfo describes a single media item (post, reel or carousel
// entry). MediaType is 1 for images, 2 for videos and 8 for carousels.
type PolarisMediaInfo struct {
	Typename       string                 `json:"__typename"`
	Pk             string                 `json:"pk"`
	Code           string                 `json:"code"`
	MediaType      int                    `json:"media_type"`
	Caption        *PolarisCaption        `json:"caption"`
	User           *PolarisUser           `json:"user"`
	TakenAt        int64                  `json:"taken_at"`
	OriginalWidth  int32                  `json:"original_width"`
	OriginalHeight int32                  `json:"original_height"`
	DisplayURI     string                 `json:"display_uri"`
	ImageVersions  *PolarisImageVersions  `json:"image_versions2"`
	VideoVersions  []*PolarisVideoVersion `json:"video_versions"`
	HasAudio       *bool                  `json:"has_audio"`
	CarouselMedia  []*PolarisMediaInfo    `json:"carousel_media"`
}

type PolarisCaption struct {
	Text string `json:"text"`
}

type PolarisUser struct {
	Username string `json:"username"`
}

type PolarisImageVersions struct {
	Candidates []*PolarisImageCandidate `json:"candidates"`
}

type PolarisImageCandidate struct {
	URL string `json:"url"`
}

type PolarisVideoVersion struct {
	Type int    `json:"type"`
	URL  string `json:"url"`
}

type ContextJSON struct {
	Context *Context `json:"context"`
	GqlData *GqlData `json:"gql_data"`
}

type GqlData struct {
	ShortcodeMedia *Media `json:"shortcode_media"`
}

type EdgeMediaToCaption struct {
	Edges []*Edges `json:"edges"`
}

type EdgeNode struct {
	Node *Media `json:"node"`
}

type EdgeSidecarToChildren struct {
	Edges []*EdgeNode `json:"edges"`
}

type Dimensions struct {
	Height int32 `json:"height"`
	Width  int32 `json:"width"`
}

type DisplayResources struct {
	ConfigHeight int32  `json:"config_height"`
	ConfigWidth  int32  `json:"config_width"`
	Src          string `json:"src"`
}

type Node struct {
	Text string `json:"text"`
}

type Edges struct {
	Node *Node `json:"node"`
}
type Media struct {
	Typename              string                 `json:"__typename"`
	CommenterCount        int                    `json:"commenter_count"`
	Dimensions            *Dimensions            `json:"dimensions"`
	DisplayResources      []*DisplayResources    `json:"display_resources"`
	EdgeMediaToCaption    *EdgeMediaToCaption    `json:"edge_media_to_caption"`
	EdgeSidecarToChildren *EdgeSidecarToChildren `json:"edge_sidecar_to_children"`
	DisplayURL            string                 `json:"display_url"`
	ID                    string                 `json:"id"`
	Owner                 *PolarisUser           `json:"owner"`
	IsVideo               bool                   `json:"is_video"`
	MediaPreview          string                 `json:"media_preview"`
	Shortcode             string                 `json:"shortcode"`
	TakenAtTimestamp      int                    `json:"taken_at_timestamp"`
	Title                 string                 `json:"title"`
	VideoURL              string                 `json:"video_url"`
	VideoViewCount        int                    `json:"video_view_count"`
}

type Posts struct {
	Src    string `json:"src"`
	Srcset string `json:"srcset"`
}

type Context struct {
	AltText               string `json:"alt_text"`
	Caption               string `json:"caption"`
	CaptionTitleLinkified string `json:"caption_title_linkified"`
	DisplaySrc            string `json:"display_src"`
	DisplaySrcset         string `json:"display_srcset"`
	IsIgtv                bool   `json:"is_igtv"`
	LikesCount            int    `json:"likes_count"`
	Media                 *Media `json:"media"`
	MediaPermalink        string `json:"media_permalink"`
	RequestID             string `json:"request_id"`
	Shortcode             string `json:"shortcode"`
	Title                 string `json:"title"`
	Type                  string `json:"type"`
	Username              string `json:"username"`
	Verified              bool   `json:"verified"`
	VideoViews            int    `json:"video_views"`
}

type IGramResponse struct {
	Items []*IGramMedia `json:"items"`
}

type IGramMedia struct {
	URL       []*IGramMediaURL `json:"url"`
	Thumb     string           `json:"thumb"`
	Hosting   string           `json:"hosting"`
	Timestamp int              `json:"timestamp"`
	Success   *bool            `json:"success"`
}

type IGramMediaURL struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Type string `json:"type"`
	Ext  string `json:"ext"`
}

type IGramStoryResponse struct {
	Result []*Result `json:"result"`
}

type VideoVersions struct {
	URL             string `json:"url"`
	Width           int    `json:"width"`
	URLWrapped      string `json:"url_wrapped"`
	URLDownloadable string `json:"url_downloadable"`
	Height          int    `json:"height"`
	Type            int    `json:"type"`
}

type Candidates struct {
	Width           int    `json:"width"`
	URLWrapped      string `json:"url_wrapped"`
	URLDownloadable string `json:"url_downloadable"`
	Height          int    `json:"height"`
	URL             string `json:"url"`
}

type ImageVersions struct {
	Candidates []*Candidates `json:"candidates"`
}

type Result struct {
	TakenAt        int              `json:"taken_at"`
	VideoVersions  []*VideoVersions `json:"video_versions"`
	HasAudio       bool             `json:"has_audio"`
	ImageVersions  *ImageVersions   `json:"image_versions2"`
	OriginalHeight int              `json:"original_height"`
	OriginalWidth  int              `json:"original_width"`
	Pk             string           `json:"pk"`
}
