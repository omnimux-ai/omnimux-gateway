package monid

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/tidwall/gjson"
)

const (
	ModelWebReaderV1     = "web-reader-v1"
	ModelJinaReaderV1    = "jina-reader-v1"
	ModelFirecrawlScrape = "firecrawl-scrape"
	ModelAnyAPIWebScrape = "anyapi-web-scrape"

	ModelFacebookPagePosts = "facebook-page-posts"
	ModelFacebookReel      = "facebook-reel"
	ModelRedditSearch      = "reddit-search"
	ModelRedditPost        = "reddit-post"
	ModelThreadsProfile    = "threads-profile"
	ModelPinterestSearch   = "pinterest-search"
	ModelPinterestPin      = "pinterest-pin"
	ModelAmazonProduct     = "amazon-product"
	ModelAmazonSearch      = "amazon-search"
	ModelShopifyProducts   = "shopify-products"
	ModelWeChatOASearch    = "wechat-oa-search"
)

var ModelList = []string{
	ModelWebReaderV1,
	ModelJinaReaderV1,
	ModelFacebookPagePosts,
	ModelFacebookReel,
	ModelRedditSearch,
	ModelRedditPost,
	ModelThreadsProfile,
	ModelPinterestSearch,
	ModelPinterestPin,
	ModelAmazonProduct,
	ModelAmazonSearch,
	ModelShopifyProducts,
	ModelWeChatOASearch,
}

type readerProviderKind string

const (
	readerProviderFirecrawl readerProviderKind = "firecrawl"
	readerProviderAnyAPI    readerProviderKind = "anyapi"
)

// ExecutionPlan carries a validated primary Monid run plus an optional deterministic fallback run.
type ExecutionPlan struct {
	Model          string
	Primary        RunRequest
	PrimaryOpts    RunOptions
	Fallback       *RunRequest
	FallbackOpts   *RunOptions
	FallbackOnCode map[int]bool
	ReaderKind     readerProviderKind
	ReaderFormat   string
	ReaderURL      string
}

var (
	amazonASINRe     = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	amazonURLASINRe  = regexp.MustCompile(`(?i)/(?:dp|gp/product|product)/([A-Z0-9]{10})(?:[/?#]|$)`)
	shopifySlugRe    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	shopifyDomainRe  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
	numericDigitsRe  = regexp.MustCompile(`^[0-9]+$`)
	pinterestPinRe   = regexp.MustCompile(`^https?://(?:[a-z0-9-]+\.)?pinterest\.[a-z]{2,3}(?:\.[a-z]{2})?/pin/(?:[^/?#]*--)?([0-9]+)/?(?:[?#].*)?$`)
	redditPostPathRe = regexp.MustCompile(`^/r/[^/]+/comments/[^/]+`)
	singleLineRe     = regexp.MustCompile(`[\r\n]+`)

	allowedAmazonDomains = map[string]bool{
		"amazon.com": true, "amazon.co.uk": true, "amazon.de": true, "amazon.fr": true,
		"amazon.it": true, "amazon.es": true, "amazon.co.jp": true, "amazon.ca": true,
		"amazon.com.au": true, "amazon.com.mx": true, "amazon.com.br": true, "amazon.in": true,
		"amazon.sg": true, "amazon.nl": true, "amazon.se": true, "amazon.pl": true,
		"amazon.ae": true, "amazon.sa": true, "amazon.com.be": true, "amazon.com.tr": true,
	}

	// Longest multi-part suffixes first so ".co.uk" strips before ".uk".
	shopifyTLDSuffixes = []string{
		".myshopify.com",
		".com.au", ".co.uk", ".co.jp", ".co.nz", ".co.kr", ".com.br", ".com.mx", ".com.sg",
		".com", ".net", ".org", ".io", ".co", ".shop", ".store", ".app", ".ai", ".us", ".uk", ".de", ".fr", ".ca", ".jp", ".au", ".sg",
	}
)

func buildReaderPlan(mappedModel string, req *dto.ReaderRequest) (*ExecutionPlan, *CallError) {
	if req == nil {
		return nil, newCallError(400, "invalid_request", "missing reader request")
	}
	targetURL := strings.TrimSpace(req.Url)
	if !isValidHTTPURL(targetURL) {
		return nil, newCallError(400, "invalid_request", "a valid http(s) url is required")
	}
	format := strings.ToLower(strings.TrimSpace(req.ReturnFormat))
	if format == "" {
		format = "markdown"
	}
	if format != "markdown" && format != "json" {
		return nil, newCallError(400, "invalid_request", "unsupported return_format; expected markdown or json")
	}

	model := strings.TrimSpace(mappedModel)
	switch model {
	case "", ModelWebReaderV1, ModelJinaReaderV1, ModelFirecrawlScrape:
		body := map[string]any{
			"url":             targetURL,
			"formats":         []string{"markdown"},
			"onlyMainContent": true,
		}
		if sel := strings.TrimSpace(req.TargetSelector); sel != "" {
			body["includeTags"] = []string{sel}
		}
		if sel := strings.TrimSpace(req.RemoveSelector); sel != "" {
			body["excludeTags"] = []string{sel}
		}
		if req.NoCache {
			body["maxAge"] = 0
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "firecrawl",
				Endpoint: "/scrape",
				MaxCost:  0.005,
				Input:    RunInput{Body: body},
			},
			PrimaryOpts: RunOptions{
				WaitSec:         18,
				FollowUpWaitSec: 8,
				MaxFollowUps:    1,
				MaxBodyBytes:    maxReaderBodyBytes,
			},
			ReaderKind:   readerProviderFirecrawl,
			ReaderFormat: format,
			ReaderURL:    targetURL,
		}, nil

	case ModelAnyAPIWebScrape:
		body := map[string]any{
			"url":             targetURL,
			"formats":         []string{"markdown"},
			"onlyMainContent": true,
			"max_cost_usd":    0.002,
		}
		if sel := strings.TrimSpace(req.TargetSelector); sel != "" {
			body["includeTags"] = []string{sel}
		}
		if sel := strings.TrimSpace(req.RemoveSelector); sel != "" {
			body["excludeTags"] = []string{sel}
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "anyapi",
				Endpoint: "/web.scrape",
				MaxCost:  0.005,
				Input:    RunInput{Body: body},
			},
			PrimaryOpts: RunOptions{
				WaitSec:         15,
				FollowUpWaitSec: 8,
				MaxFollowUps:    1,
				MaxBodyBytes:    maxReaderBodyBytes,
			},
			ReaderKind:   readerProviderAnyAPI,
			ReaderFormat: format,
			ReaderURL:    targetURL,
		}, nil

	default:
		return nil, newCallError(400, "invalid_request", "unsupported reader model")
	}
}

func formatReaderOutput(plan *ExecutionPlan, outputRaw []byte) (string, []byte, *CallError) {
	var markdown, title, sourceURL string
	switch plan.ReaderKind {
	case readerProviderFirecrawl:
		markdown = gjson.GetBytes(outputRaw, "data.markdown").String()
		title = gjson.GetBytes(outputRaw, "data.metadata.title").String()
		sourceURL = gjson.GetBytes(outputRaw, "data.metadata.sourceURL").String()
		if sourceURL == "" {
			sourceURL = gjson.GetBytes(outputRaw, "data.metadata.url").String()
		}
	case readerProviderAnyAPI:
		markdown = gjson.GetBytes(outputRaw, "data.markdown").String()
		title = gjson.GetBytes(outputRaw, "data.title").String()
		sourceURL = gjson.GetBytes(outputRaw, "data.url").String()
	default:
		return "", nil, newCallError(500, "internal_error", "unknown reader provider kind")
	}
	if strings.TrimSpace(markdown) == "" {
		return "", nil, newCallError(502, "empty_response", "upstream reader returned empty markdown")
	}
	title = strings.TrimSpace(singleLineRe.ReplaceAllString(title, " "))
	sourceURL = strings.TrimSpace(singleLineRe.ReplaceAllString(sourceURL, ""))
	if sourceURL == "" {
		sourceURL = strings.TrimSpace(singleLineRe.ReplaceAllString(plan.ReaderURL, ""))
	}

	if plan.ReaderFormat == "json" {
		envelope := map[string]any{
			"code":   200,
			"status": 20000,
			"data": map[string]any{
				"title":   title,
				"url":     sourceURL,
				"content": markdown,
			},
		}
		encoded, err := json.Marshal(envelope)
		if err != nil {
			return "", nil, newCallError(500, "marshal_error", "failed to encode reader json response")
		}
		return "application/json; charset=utf-8", encoded, nil
	}

	var b strings.Builder
	if title != "" {
		b.WriteString("Title: ")
		b.WriteString(title)
		b.WriteString("\n")
	}
	b.WriteString("URL Source: ")
	b.WriteString(sourceURL)
	b.WriteString("\nMarkdown Content:\n")
	b.WriteString(markdown)
	return "text/markdown; charset=utf-8", []byte(b.String()), nil
}

func buildSocialPlan(mappedModel string, rawBody []byte) (*ExecutionPlan, *CallError) {
	model := strings.TrimSpace(mappedModel)
	getStr := func(keys ...string) string {
		for _, k := range keys {
			if v := gjson.GetBytes(rawBody, k); v.Exists() && v.Type != gjson.Null {
				if s := strings.TrimSpace(v.String()); s != "" {
					return s
				}
			}
		}
		return ""
	}
	getInt := func(keys ...string) (int, bool) {
		for _, k := range keys {
			if v := gjson.GetBytes(rawBody, k); v.Exists() && v.Type == gjson.Number {
				return int(v.Int()), true
			}
		}
		return 0, false
	}

	switch model {
	case ModelFacebookPagePosts:
		handle := normalizeHandle(getStr("handle", "username", "url", "id"), "facebook.com", "fb.com")
		if handle == "" {
			return nil, newCallError(400, "invalid_request", "facebook handle or page url is required")
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/facebook/page-posts",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: map[string]any{"handle": handle, "timeout": 20}},
			},
			PrimaryOpts: RunOptions{WaitSec: 20, FollowUpWaitSec: 10, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelFacebookReel:
		reelURL := getStr("url", "id")
		if !isValidHostURL(reelURL, "facebook.com", "fb.watch") {
			return nil, newCallError(400, "invalid_request", "a valid facebook reel url is required")
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/facebook/reel",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: map[string]any{"url": reelURL, "timeout": 15}},
			},
			PrimaryOpts: RunOptions{WaitSec: 15, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelRedditSearch:
		q := getStr("query", "keyword", "q")
		if q == "" {
			return nil, newCallError(400, "invalid_request", "query is required for reddit-search")
		}
		limitVal, hasLimit := getInt("limit")
		qp := map[string]any{
			"q":       q,
			"limit":   clampInt(limitVal, hasLimit, 1, 20, 10),
			"timeout": 15,
		}
		if sort := getStr("sort"); sort != "" {
			qp["sort"] = sort
		}
		if t := getStr("time"); t != "" {
			qp["time"] = t
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/reddit/search",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: qp},
			},
			PrimaryOpts: RunOptions{WaitSec: 15, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelRedditPost:
		postURL := getStr("url", "id")
		if !isValidRedditPostURL(postURL) {
			return nil, newCallError(400, "invalid_request", "a valid reddit post url containing /r/<subreddit>/comments/<id>/ is required")
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "everyinfra",
				Endpoint: "/reddit/post_detail",
				MaxCost:  0.005,
				Input:    RunInput{Body: map[string]any{"url": postURL}},
			},
			PrimaryOpts: RunOptions{WaitSec: 15, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelThreadsProfile:
		username := normalizeHandle(getStr("username", "handle", "url", "id"), "threads.net", "threads.com")
		if username == "" {
			return nil, newCallError(400, "invalid_request", "threads username or profile url is required")
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "anyapi",
				Endpoint: "/threads.profile",
				MaxCost:  0.005,
				Input:    RunInput{Body: map[string]any{"username": username, "max_cost_usd": 0.002}},
			},
			PrimaryOpts: RunOptions{WaitSec: 12, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelPinterestSearch:
		q := getStr("query", "keyword", "q")
		if q == "" {
			return nil, newCallError(400, "invalid_request", "query is required for pinterest-search")
		}
		limitVal, hasLimit := getInt("limit")
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "anyapi",
				Endpoint: "/pinterest.search",
				MaxCost:  0.005,
				Input: RunInput{Body: map[string]any{
					"query":        q,
					"limit":        clampInt(limitVal, hasLimit, 1, 20, 10),
					"max_cost_usd": 0.002,
				}},
			},
			PrimaryOpts: RunOptions{WaitSec: 12, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelPinterestPin:
		rawURL := getStr("url")
		rawPinID := getStr("pinId", "pin_id", "id")
		body := map[string]any{"max_cost_usd": 0.002}
		if rawURL != "" && pinterestPinRe.MatchString(rawURL) {
			body["url"] = rawURL
		} else if rawPinID != "" && numericDigitsRe.MatchString(rawPinID) {
			body["pinId"] = rawPinID
		} else {
			return nil, newCallError(400, "invalid_request", "a valid pinterest pin url or numeric pinId is required")
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "anyapi",
				Endpoint: "/pinterest.pin",
				MaxCost:  0.005,
				Input:    RunInput{Body: body},
			},
			PrimaryOpts: RunOptions{WaitSec: 12, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelAmazonProduct:
		rawInput := getStr("asin", "url", "id")
		asin := normalizeAmazonASIN(rawInput)
		if asin == "" {
			return nil, newCallError(400, "invalid_request", "a valid 10-character amazon ASIN or product url is required")
		}
		domain := strings.ToLower(strings.TrimPrefix(getStr("amazon_domain", "domain"), "www."))
		if domain == "" {
			domain = inferAmazonDomain(rawInput)
		}
		if domain == "" {
			domain = "amazon.com"
		}
		if !allowedAmazonDomains[domain] {
			return nil, newCallError(400, "invalid_request", "invalid amazon_domain")
		}
		qp := map[string]any{"asin": asin, "amazon_domain": domain, "timeout": 20}
		if lang := getStr("language"); lang != "" {
			qp["language"] = lang
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/amazon/product",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: qp},
			},
			PrimaryOpts: RunOptions{WaitSec: 20, FollowUpWaitSec: 10, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelAmazonSearch:
		q := getStr("query", "keyword", "k")
		if q == "" {
			return nil, newCallError(400, "invalid_request", "query is required for amazon-search")
		}
		domain := strings.ToLower(strings.TrimPrefix(getStr("amazon_domain", "domain"), "www."))
		if domain == "" {
			domain = "amazon.com"
		}
		if !allowedAmazonDomains[domain] {
			return nil, newCallError(400, "invalid_request", "invalid amazon_domain")
		}
		qp := map[string]any{"k": q, "amazon_domain": domain, "timeout": 20}
		if pageVal, hasPage := getInt("page"); hasPage && pageVal > 0 {
			qp["page"] = pageVal
		}
		if sort := getStr("s", "sort"); sort != "" {
			qp["s"] = sort
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/amazon/search",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: qp},
			},
			PrimaryOpts: RunOptions{WaitSec: 20, FollowUpWaitSec: 10, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	case ModelShopifyProducts:
		rawStore := getStr("store", "domain", "url")
		slug, domain := normalizeShopifyStore(rawStore)
		if slug == "" && domain == "" {
			return nil, newCallError(400, "invalid_request", "a valid shopify store name or domain is required")
		}
		limitVal, hasLimit := getInt("limit")
		limit := clampInt(limitVal, hasLimit, 1, 20, 10)
		opts := RunOptions{WaitSec: 15, FollowUpWaitSec: 8, MaxFollowUps: 1, MaxBodyBytes: maxSocialBodyBytes}
		if slug == "" {
			// Custom multi-label domain (e.g. shop.brand.co.uk): route straight to AnyAPI domain endpoint.
			return &ExecutionPlan{
				Model: model,
				Primary: RunRequest{
					Provider: "anyapi",
					Endpoint: "/shopify.products",
					MaxCost:  0.005,
					Input:    RunInput{Body: map[string]any{"store": domain, "max_cost_usd": 0.002}},
				},
				PrimaryOpts: opts,
			}, nil
		}
		qp := map[string]any{"store": slug, "limit": limit, "timeout": 15}
		if pageVal, hasPage := getInt("page"); hasPage && pageVal > 0 {
			qp["page"] = pageVal
		}
		var fallback *RunRequest
		var fallbackOpts *RunOptions
		var fallbackCodes map[int]bool
		if domain != "" && strings.Contains(domain, ".") {
			fbOpts := opts
			fallback = &RunRequest{
				Provider: "anyapi",
				Endpoint: "/shopify.products",
				MaxCost:  0.005,
				Input:    RunInput{Body: map[string]any{"store": domain, "max_cost_usd": 0.002}},
			}
			fallbackOpts = &fbOpts
			fallbackCodes = map[int]bool{400: true, 404: true}
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "litescrape",
				Endpoint: "/shopify/products",
				MaxCost:  0.005,
				Input:    RunInput{QueryParams: qp},
			},
			PrimaryOpts:    opts,
			Fallback:       fallback,
			FallbackOpts:   fallbackOpts,
			FallbackOnCode: fallbackCodes,
		}, nil

	case ModelWeChatOASearch:
		kw := getStr("keyword", "query", "q")
		if kw == "" {
			return nil, newCallError(400, "invalid_request", "keyword is required for wechat-oa-search")
		}
		limitVal, hasLimit := getInt("limit")
		body := map[string]any{
			"keyword": kw,
			"limit":   clampInt(limitVal, hasLimit, 1, 10, 5),
		}
		if cat := getStr("category"); cat != "" {
			body["category"] = cat
		}
		if dr := getStr("date_range"); dr != "" {
			body["date_range"] = dr
		}
		return &ExecutionPlan{
			Model: model,
			Primary: RunRequest{
				Provider: "everyinfra",
				Endpoint: "/wechat_oa/article_search",
				MaxCost:  0.025,
				Input:    RunInput{Body: body},
			},
			PrimaryOpts: RunOptions{WaitSec: 25, FollowUpWaitSec: 12, MaxFollowUps: 2, MaxBodyBytes: maxSocialBodyBytes},
		}, nil

	default:
		return nil, newCallError(400, "invalid_request", "unsupported monid model")
	}
}

func isValidHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

func isValidHostURL(raw string, allowedDomains ...string) bool {
	if !isValidHTTPURL(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, d := range allowedDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

func isValidRedditPostURL(raw string) bool {
	if !isValidHostURL(raw, "reddit.com") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return redditPostPathRe.MatchString(u.Path)
}

func normalizeHandle(raw string, knownDomains ...string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if !isValidHostURL(s, knownDomains...) {
			return ""
		}
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = strings.Trim(u.Path, "/")
		if idx := strings.IndexByte(s, '/'); idx >= 0 {
			s = s[:idx]
		}
	} else {
		lower := strings.ToLower(s)
		for _, d := range knownDomains {
			for _, prefix := range []string{"www." + d + "/", d + "/"} {
				if strings.HasPrefix(lower, prefix) {
					s = s[len(prefix):]
					lower = strings.ToLower(s)
				}
			}
		}
		if idx := strings.IndexAny(s, "?#"); idx >= 0 {
			s = s[:idx]
		}
		s = strings.Trim(s, "/")
		if idx := strings.IndexByte(s, '/'); idx >= 0 {
			s = s[:idx]
		}
	}
	cleaned := strings.TrimSpace(strings.TrimPrefix(s, "@"))
	if strings.EqualFold(cleaned, "profile.php") {
		return ""
	}
	return cleaned
}

func normalizeAmazonASIN(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	upper := strings.ToUpper(s)
	if amazonASINRe.MatchString(upper) {
		return upper
	}
	if m := amazonURLASINRe.FindStringSubmatch(s); len(m) == 2 {
		return strings.ToUpper(m[1])
	}
	return ""
}

func inferAmazonDomain(raw string) string {
	if !strings.Contains(raw, "://") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if allowedAmazonDomains[host] {
		return host
	}
	return ""
}

// normalizeShopifyStore derives a bare Litescrape slug (no TLD/path) and clean
// hostname for optional AnyAPI fallback. Multi-label custom domains return an
// empty slug so callers skip Litescrape and use AnyAPI directly.
func normalizeShopifyStore(raw string) (slug, domain string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	if strings.Contains(s, "://") {
		if !isValidHTTPURL(s) {
			return "", ""
		}
		u, err := url.Parse(s)
		if err != nil || u.Hostname() == "" {
			return "", ""
		}
		s = u.Hostname()
	} else {
		if idx := strings.IndexAny(s, "/?#"); idx >= 0 {
			s = s[:idx]
		}
	}
	host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "www.")
	if host == "" {
		return "", ""
	}
	candidate := host
	for _, suffix := range shopifyTLDSuffixes {
		if strings.HasSuffix(candidate, suffix) {
			candidate = strings.TrimSuffix(candidate, suffix)
			break
		}
	}
	if shopifySlugRe.MatchString(candidate) && (host == candidate || shopifyDomainRe.MatchString(host)) {
		return candidate, host
	}
	if shopifyDomainRe.MatchString(host) {
		return "", host
	}
	return "", ""
}

func clampInt(val int, present bool, minVal, maxVal, fallback int) int {
	if !present {
		return fallback
	}
	if val < minVal {
		return minVal
	}
	if val > maxVal {
		return maxVal
	}
	return val
}
