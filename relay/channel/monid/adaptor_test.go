package monid

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newTestGinContext(method, path string, body []byte) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	if len(body) > 0 {
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	return c, w
}

func TestReaderFirecrawlMarkdownAndJSON(t *testing.T) {
	var seenBody map[string]any
	var seenPrefer string
	var seenIdem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/run", r.URL.Path)
		require.Equal(t, "inline", r.URL.Query().Get("output"))
		require.Equal(t, "Bearer test-secret", r.Header.Get("Authorization"))
		seenPrefer = r.Header.Get("Prefer")
		seenIdem = r.Header.Get("Idempotency-Key")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&seenBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"runId": "01RUN",
			"status": "COMPLETED",
			"providerResponse": {"httpStatus": 200},
			"cost": {"value": 0.001},
			"output": {"success": true, "data": {"markdown": "# Hello\nBody", "metadata": {"title": "Line1\nLine2", "sourceURL": "https://example.com/final"}}}
		}`))
	}))
	defer srv.Close()

	// Markdown format (legacy jina-reader-v1 transparent routing)
	c, w := newTestGinContext(http.MethodPost, "/v1/reader", nil)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeReader,
		OriginModelName: ModelJinaReaderV1,
		Request:         &dto.ReaderRequest{Model: ModelJinaReaderV1, Url: "https://example.com", NoCache: true, TargetSelector: "main"},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    srv.URL,
			ApiKey:            "test-secret",
			ChannelType:       constant.ChannelTypeMonid,
			UpstreamModelName: ModelFirecrawlScrape,
		},
	}
	a := &Adaptor{httpClient: srv.Client()}
	respAny, err := a.DoRequest(c, info, nil)
	require.NoError(t, err)
	resp := respAny.(*http.Response)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "wait=18", seenPrefer)
	require.NotEmpty(t, seenIdem)
	require.Equal(t, "firecrawl", seenBody["provider"])
	require.Equal(t, "/scrape", seenBody["endpoint"])
	usage, apiErr := a.DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	require.Equal(t, 1, usage.(*dto.Usage).TotalTokens)
	require.Equal(t, "text/markdown; charset=utf-8", w.Header().Get("Content-Type"))
	require.Equal(t, "Title: Line1 Line2\nURL Source: https://example.com/final\nMarkdown Content:\n# Hello\nBody", w.Body.String())

	// JSON format
	c2, w2 := newTestGinContext(http.MethodPost, "/v1/reader", nil)
	info.Request = &dto.ReaderRequest{Model: ModelWebReaderV1, Url: "https://example.com", ReturnFormat: "json"}
	respAny2, err := a.DoRequest(c2, info, nil)
	require.NoError(t, err)
	_, apiErr2 := a.DoResponse(c2, respAny2.(*http.Response), info)
	require.Nil(t, apiErr2)
	require.Contains(t, w2.Body.String(), `"content":"# Hello\nBody"`)
	require.Contains(t, w2.Body.String(), `"title":"Line1 Line2"`)
}

func TestReaderAnyAPIFoundFalseAndPolling(t *testing.T) {
	t.Run("anyapi found false returns 404", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"runId": "01RUN404",
				"status": "COMPLETED",
				"providerResponse": {"httpStatus": 200},
				"cost": {"value": 0},
				"output": {"found": false, "data": null, "reason": "not_found"}
			}`))
		}))
		defer srv.Close()

		c, _ := newTestGinContext(http.MethodPost, "/v1/reader", nil)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeReader,
			Request:   &dto.ReaderRequest{Url: "https://httpbin.org/status/404"},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    srv.URL,
				ApiKey:            "k",
				UpstreamModelName: ModelAnyAPIWebScrape,
			},
		}
		a := &Adaptor{httpClient: srv.Client()}
		respAny, err := a.DoRequest(c, info, nil)
		require.NoError(t, err)
		resp := respAny.(*http.Response)
		require.Equal(t, http.StatusNotFound, resp.StatusCode)
		body, _ := io.ReadAll(resp.Body)
		require.NotContains(t, strings.ToLower(string(body)), "monid")
		var parsed struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(body, &parsed))
		require.Equal(t, "not_found_error", parsed.Error.Type)
	})

	t.Run("202 async then COMPLETED on follow-up poll", func(t *testing.T) {
		var polls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"runId":"01ASYNC","status":"RUNNING"}`))
				return
			}
			atomic.AddInt32(&polls, 1)
			require.Equal(t, "/v1/runs/01ASYNC", r.URL.Path)
			_, _ = w.Write([]byte(`{
				"runId": "01ASYNC",
				"status": "COMPLETED",
				"providerResponse": {"httpStatus": 200},
				"cost": {"value": 0.001},
				"output": {"data": {"markdown": "# Polled", "title": "Async"}}
			}`))
		}))
		defer srv.Close()

		c, w := newTestGinContext(http.MethodPost, "/v1/reader", nil)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeReader,
			Request:   &dto.ReaderRequest{Url: "https://example.com"},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    srv.URL,
				ApiKey:            "k",
				UpstreamModelName: ModelAnyAPIWebScrape,
			},
		}
		a := &Adaptor{httpClient: srv.Client()}
		respAny, err := a.DoRequest(c, info, nil)
		require.NoError(t, err)
		require.Equal(t, int32(1), atomic.LoadInt32(&polls))
		resp := respAny.(*http.Response)
		require.Equal(t, http.StatusOK, resp.StatusCode)
		_, apiErr := a.DoResponse(c, resp, info)
		require.Nil(t, apiErr)
		require.Contains(t, w.Body.String(), "# Polled")
	})

	t.Run("blocked and 402 hide wallet internals and return 503", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"runId":"01BLK","status":"BLOCKED","controls":[{"controlType":"WORKSPACE_WALLET_BALANCE"}]}`))
		}))
		defer srv.Close()

		c, _ := newTestGinContext(http.MethodPost, "/v1/reader", nil)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeReader,
			Request:   &dto.ReaderRequest{Url: "https://example.com"},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    srv.URL,
				ApiKey:            "monid_live_secret_do_not_leak",
				UpstreamModelName: ModelFirecrawlScrape,
			},
		}
		a := &Adaptor{httpClient: srv.Client()}
		respAny, err := a.DoRequest(c, info, nil)
		require.NoError(t, err)
		resp := respAny.(*http.Response)
		require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
		body, _ := io.ReadAll(resp.Body)
		require.NotContains(t, strings.ToLower(string(body)), "wallet")
		require.NotContains(t, strings.ToLower(string(body)), "monid")
		require.NotContains(t, string(body), "monid_live_secret_do_not_leak")
		var parsed struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(body, &parsed))
		require.Equal(t, "server_error", parsed.Error.Type)
	})

	t.Run("empty firecrawl markdown returns 502", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"runId":"01E","status":"COMPLETED","providerResponse":{"httpStatus":200},"output":{"success":true,"data":{"markdown":"   "}}}`))
		}))
		defer srv.Close()

		c, _ := newTestGinContext(http.MethodPost, "/v1/reader", nil)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeReader,
			Request:   &dto.ReaderRequest{Url: "https://example.com"},
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    srv.URL,
				ApiKey:            "k",
				UpstreamModelName: ModelFirecrawlScrape,
			},
		}
		a := &Adaptor{httpClient: srv.Client()}
		respAny, err := a.DoRequest(c, info, nil)
		require.NoError(t, err)
		resp := respAny.(*http.Response)
		require.Equal(t, http.StatusBadGateway, resp.StatusCode)
		body, _ := io.ReadAll(resp.Body)
		require.NotContains(t, strings.ToLower(string(body)), "monid")
		var parsed struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(body, &parsed))
		require.Equal(t, "server_error", parsed.Error.Type)
	})
}

func TestShopifySuffixNormalizationAndFallback(t *testing.T) {
	slug, domain := normalizeShopifyStore("https://www.allbirds.com/collections/all?ref=1")
	require.Equal(t, "allbirds", slug)
	require.Equal(t, "allbirds.com", domain)

	slug2, domain2 := normalizeShopifyStore("demo-shop.myshopify.com")
	require.Equal(t, "demo-shop", slug2)
	require.Equal(t, "demo-shop.myshopify.com", domain2)

	slug3, domain3 := normalizeShopifyStore("shop.brand.co.uk")
	require.Equal(t, "", slug3)
	require.Equal(t, "shop.brand.co.uk", domain3)

	// Verify automatic fallback from litescrape 404 to anyapi /shopify.products
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req RunRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		calls = append(calls, req.Provider+req.Endpoint)
		w.Header().Set("Content-Type", "application/json")
		if req.Provider == "litescrape" {
			_, _ = w.Write([]byte(`{"runId":"01S1","status":"COMPLETED","providerResponse":{"httpStatus":404},"output":null}`))
			return
		}
		require.Equal(t, "allbirds.com", req.Input.Body["store"])
		_, _ = w.Write([]byte(`{"runId":"01S2","status":"COMPLETED","providerResponse":{"httpStatus":200},"output":{"data":{"products":[{"id":1}]}}}`))
	}))
	defer srv.Close()

	raw := []byte(`{"model":"shopify-products","messages":[{"role":"user","content":"products"}],"store":"https://www.allbirds.com/"}`)
	c, w := newTestGinContext(http.MethodPost, "/v1/chat/completions", raw)
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeChatCompletions,
		OriginModelName: ModelShopifyProducts,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    srv.URL,
			ApiKey:            "k",
			UpstreamModelName: ModelShopifyProducts,
		},
	}
	a := &Adaptor{httpClient: srv.Client()}
	_, convErr := a.ConvertOpenAIRequest(c, info, &dto.GeneralOpenAIRequest{Model: ModelShopifyProducts})
	require.NoError(t, convErr)
	respAny, err := a.DoRequest(c, info, nil)
	require.NoError(t, err)
	resp := respAny.(*http.Response)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, []string{"litescrape/shopify/products", "anyapi/shopify.products"}, calls)
	_, apiErr := a.DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	require.Contains(t, w.Body.String(), `"code":200`)
	require.Contains(t, w.Body.String(), `"products"`)
}

func TestSocialRoutesAllowlistAndNormalizers(t *testing.T) {
	// Reddit post routes to everyinfra /reddit/post_detail
	plan, err := buildSocialPlan(ModelRedditPost, []byte(`{"url":"https://www.reddit.com/r/LocalLLaMA/comments/abc123/test/"}`))
	require.Nil(t, err)
	require.Equal(t, "everyinfra", plan.Primary.Provider)
	require.Equal(t, "/reddit/post_detail", plan.Primary.Endpoint)

	// Invalid reddit post rejected
	_, err = buildSocialPlan(ModelRedditPost, []byte(`{"url":"https://evil.example.com/r/test/comments/1/"}`))
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)

	// Amazon extracts ASIN + domain from URL
	plan, err = buildSocialPlan(ModelAmazonProduct, []byte(`{"url":"https://www.amazon.co.uk/dp/B0CHWRXH8B?th=1"}`))
	require.Nil(t, err)
	require.Equal(t, "B0CHWRXH8B", plan.Primary.Input.QueryParams["asin"])
	require.Equal(t, "amazon.co.uk", plan.Primary.Input.QueryParams["amazon_domain"])

	// Facebook & Threads handle stripping
	plan, err = buildSocialPlan(ModelFacebookPagePosts, []byte(`{"url":"https://www.facebook.com/@openai/"}`))
	require.Nil(t, err)
	require.Equal(t, "openai", plan.Primary.Input.QueryParams["handle"])

	plan, err = buildSocialPlan(ModelThreadsProfile, []byte(`{"username":"https://www.threads.net/@zuck"}`))
	require.Nil(t, err)
	require.Equal(t, "zuck", plan.Primary.Input.Body["username"])

	// WeChat OA clamps limit to 10 and caps maxCost at 0.025
	plan, err = buildSocialPlan(ModelWeChatOASearch, []byte(`{"keyword":"AI","limit":99}`))
	require.Nil(t, err)
	require.Equal(t, 10, plan.Primary.Input.Body["limit"])
	require.Equal(t, 0.025, plan.Primary.MaxCost)

	// Unknown model strictly rejected (zero arbitrary passthrough)
	_, err = buildSocialPlan("arbitrary-model", []byte(`{"provider":"apify","endpoint":"/anything"}`))
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)

	// Remaining allowlisted models all build cleanly
	cases := []struct {
		model string
		body  string
	}{
		{ModelFacebookReel, `{"url":"https://www.facebook.com/reel/123456"}`},
		{ModelRedditSearch, `{"query":"ai editor","limit":3}`},
		{ModelPinterestSearch, `{"query":"desk setup","limit":5}`},
		{ModelPinterestPin, `{"pin_id":"101049585382283341"}`},
		{ModelAmazonSearch, `{"query":"standing desk"}`},
	}
	for _, tc := range cases {
		p, e := buildSocialPlan(tc.model, []byte(tc.body))
		require.Nil(t, e, "model=%s", tc.model)
		require.NotEmpty(t, p.Primary.Provider)
		require.NotEmpty(t, p.Primary.Endpoint)
	}
}

func TestMonidErrorMappingsAndInvalidReaderInputs(t *testing.T) {
	// Invalid reader URL and unsupported return_format rejected with 400
	_, err := buildReaderPlan(ModelWebReaderV1, &dto.ReaderRequest{Url: "ftp://example.com"})
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)

	_, err = buildReaderPlan(ModelWebReaderV1, &dto.ReaderRequest{Url: "https://example.com", ReturnFormat: "xml"})
	require.NotNil(t, err)
	require.Equal(t, http.StatusBadRequest, err.StatusCode)

	// HTTP 402 from upstream hides wallet details and returns retryable 503
	e402 := mapMonidHTTPError(http.StatusPaymentRequired, []byte(`{"message":"wallet balance too low"}`))
	require.Equal(t, http.StatusServiceUnavailable, e402.StatusCode)
	require.NotContains(t, strings.ToLower(e402.Message), "wallet")

	// HTTP 429 stays 429
	e429 := mapMonidHTTPError(http.StatusTooManyRequests, []byte(`{"message":"rate limited"}`))
	require.Equal(t, http.StatusTooManyRequests, e429.StatusCode)

	// Terminal TIMED_OUT -> 504
	_, eTimeout := validateTerminalRun("01T", "TIMED_OUT", []byte(`{"runId":"01T","status":"TIMED_OUT"}`))
	require.NotNil(t, eTimeout)
	require.Equal(t, http.StatusGatewayTimeout, eTimeout.StatusCode)

	// Terminal COMPLETED with provider HTTP 503 -> 503
	_, e503 := validateTerminalRun("01U", "COMPLETED", []byte(`{"runId":"01U","status":"COMPLETED","providerResponse":{"httpStatus":503},"output":null}`))
	require.NotNil(t, e503)
	require.Equal(t, http.StatusServiceUnavailable, e503.StatusCode)

	// Terminal COMPLETED with Firecrawl success:false -> 502
	_, eFail := validateTerminalRun("01F", "COMPLETED", []byte(`{"runId":"01F","status":"COMPLETED","providerResponse":{"httpStatus":200},"output":{"success":false}}`))
	require.NotNil(t, eFail)
	require.Equal(t, http.StatusBadGateway, eFail.StatusCode)

	// Empty string and empty object output rejected as 502
	for _, raw := range []string{`{"runId":"01S","status":"COMPLETED","providerResponse":{"httpStatus":200},"output":""}`, `{"runId":"01O","status":"COMPLETED","providerResponse":{"httpStatus":200},"output":{}}`} {
		_, eEmpty := validateTerminalRun("01E", "COMPLETED", []byte(raw))
		require.NotNil(t, eEmpty)
		require.Equal(t, http.StatusBadGateway, eEmpty.StatusCode)
	}

	// Non-passthrough ConvertOpenAIRequest defers invalid social input to DoRequest -> HTTP 400 (never 500)
	cBad, _ := newTestGinContext(http.MethodPost, "/v1/chat/completions", []byte(`{"model":"reddit-post","url":"https://evil.example.com/nope"}`))
	infoBad := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeChatCompletions,
		OriginModelName: ModelRedditPost,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "http://127.0.0.1:1", ApiKey: "k", UpstreamModelName: ModelRedditPost},
	}
	aBad := &Adaptor{}
	_, convErr := aBad.ConvertOpenAIRequest(cBad, infoBad, &dto.GeneralOpenAIRequest{Model: ModelRedditPost})
	require.NoError(t, convErr)
	respBad, doErr := aBad.DoRequest(cBad, infoBad, nil)
	require.NoError(t, doErr)
	require.Equal(t, http.StatusBadRequest, respBad.(*http.Response).StatusCode)

	// Final follow-up poll returning HTTP 429 propagates 429 instead of 504
	srv429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"runId":"01P429","status":"RUNNING"}`))
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"message":"rate limited"}`))
	}))
	defer srv429.Close()
	_, poll429Err := ExecuteRun(t.Context(), srv429.Client(), srv429.URL, "k", RunRequest{Provider: "anyapi", Endpoint: "/web.scrape"}, RunOptions{WaitSec: 1, FollowUpWaitSec: 1, MaxFollowUps: 1})
	require.NotNil(t, poll429Err)
	require.Equal(t, http.StatusTooManyRequests, poll429Err.StatusCode)

	// Path-traversal runId rejected before follow-up poll
	srvTrav := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"runId":"..","status":"RUNNING"}`))
	}))
	defer srvTrav.Close()
	_, travErr := ExecuteRun(t.Context(), srvTrav.Client(), srvTrav.URL, "k", RunRequest{Provider: "anyapi", Endpoint: "/web.scrape"}, RunOptions{WaitSec: 1, FollowUpWaitSec: 1, MaxFollowUps: 1})
	require.NotNil(t, travErr)
	require.Equal(t, http.StatusBadGateway, travErr.StatusCode)

	// Malformed Amazon, Shopify, and Reader sourceURL newline sanitization
	_, amzErr := buildSocialPlan(ModelAmazonProduct, []byte(`{"asin":"B0CHWRXH8B","amazon_domain":"amazon.evil.com"}`))
	require.NotNil(t, amzErr)
	slugFtp, domFtp := normalizeShopifyStore("ftp://bad.myshopify.com")
	require.Empty(t, slugFtp)
	require.Empty(t, domFtp)
	require.Equal(t, "", normalizeHandle("https://facebook.com/profile.php?id=123", "facebook.com"))
	require.Equal(t, "", normalizeHandle("https://evil.example.com/openai", "facebook.com"))
	_, formatted, fmtErr := formatReaderOutput(&ExecutionPlan{ReaderKind: readerProviderFirecrawl, ReaderFormat: "markdown", ReaderURL: "https://example.com"}, []byte(`{"data":{"markdown":"ok","metadata":{"title":"T","sourceURL":"https://example.com\nInjected: yes"}}}`))
	require.Nil(t, fmtErr)
	require.NotContains(t, string(formatted), "\nInjected:")
	require.NotContains(t, ModelList, ModelFirecrawlScrape)
	require.NotContains(t, ModelList, ModelAnyAPIWebScrape)
}

func TestStandardErrorTypeAndSupplierRedaction(t *testing.T) {
	cases := []struct {
		name       string
		callErr    *CallError
		wantStatus int
		wantType   string
		wantCode   string
		wantMsg    string
		checkNoBan bool
	}{
		{name: "400 invalid request", callErr: newCallError(http.StatusBadRequest, "invalid_request", "bad input"), wantStatus: http.StatusBadRequest, wantType: "invalid_request_error", wantCode: "invalid_request", wantMsg: "bad input", checkNoBan: true},
		{name: "422 unprocessable entity", callErr: newCallError(http.StatusUnprocessableEntity, "invalid_request", "unprocessable"), wantStatus: http.StatusUnprocessableEntity, wantType: "invalid_request_error", wantCode: "invalid_request", wantMsg: "unprocessable"},
		{name: "401 unauthorized", callErr: newCallError(http.StatusUnauthorized, "unauthorized", "invalid api key"), wantStatus: http.StatusUnauthorized, wantType: "authentication_error", wantCode: "unauthorized", wantMsg: "invalid api key"},
		{name: "402 payment required", callErr: newCallError(http.StatusPaymentRequired, "insufficient_quota", "insufficient quota"), wantStatus: http.StatusPaymentRequired, wantType: "insufficient_quota", wantCode: "insufficient_quota", wantMsg: "insufficient quota"},
		{name: "403 forbidden", callErr: newCallError(http.StatusForbidden, "forbidden", "forbidden"), wantStatus: http.StatusForbidden, wantType: "permission_error", wantCode: "forbidden", wantMsg: "forbidden"},
		{name: "404 not found", callErr: newCallError(http.StatusNotFound, "not_found", "requested resource not found"), wantStatus: http.StatusNotFound, wantType: "not_found_error", wantCode: "not_found", wantMsg: "requested resource not found", checkNoBan: true},
		{name: "429 rate limited", callErr: newCallError(http.StatusTooManyRequests, "rate_limited", "rate limit exceeded"), wantStatus: http.StatusTooManyRequests, wantType: "rate_limit_error", wantCode: "rate_limited", wantMsg: "rate limit exceeded"},
		{name: "500 internal error", callErr: newCallError(http.StatusInternalServerError, "marshal_error", "encode failed"), wantStatus: http.StatusInternalServerError, wantType: "server_error", wantCode: "marshal_error", wantMsg: "encode failed"},
		{name: "502 bad gateway", callErr: newCallError(http.StatusBadGateway, "upstream_error", "upstream failed"), wantStatus: http.StatusBadGateway, wantType: "server_error", wantCode: "upstream_error", wantMsg: "upstream failed"},
		{name: "503 unavailable", callErr: newCallError(http.StatusServiceUnavailable, "channel_unavailable", "temporarily unavailable"), wantStatus: http.StatusServiceUnavailable, wantType: "server_error", wantCode: "channel_unavailable", wantMsg: "temporarily unavailable", checkNoBan: true},
		{name: "504 timeout", callErr: newCallError(http.StatusGatewayTimeout, "upstream_timeout", "timed out"), wantStatus: http.StatusGatewayTimeout, wantType: "server_error", wantCode: "upstream_timeout", wantMsg: "timed out"},
		{name: "zero status defaults to 500", callErr: newCallError(0, "unknown_error", "unexpected"), wantStatus: http.StatusInternalServerError, wantType: "server_error", wantCode: "unknown_error", wantMsg: "unexpected"},
		{name: "nil callErr defaults to 500", callErr: nil, wantStatus: http.StatusInternalServerError, wantType: "server_error", wantCode: "server_error", wantMsg: "internal data channel error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := syntheticErrorResponse(tc.callErr)
			require.Equal(t, tc.wantStatus, resp.StatusCode)
			raw, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.NotContains(t, strings.ToLower(string(raw)), "monid")

			var envelope struct {
				Error struct {
					Message string `json:"message"`
					Type    string `json:"type"`
					Code    string `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(raw, &envelope))
			require.Equal(t, tc.wantType, envelope.Error.Type)
			require.Equal(t, tc.wantCode, envelope.Error.Code)
			require.Equal(t, tc.wantMsg, envelope.Error.Message)

			resp.Body = io.NopCloser(bytes.NewReader(raw))
			apiErr := service.RelayErrorHandler(t.Context(), resp, false)
			require.NotNil(t, apiErr)
			require.Equal(t, tc.wantStatus, apiErr.StatusCode)
			oaiErr := apiErr.ToOpenAIError()
			require.Equal(t, tc.wantType, oaiErr.Type)
			require.Equal(t, tc.wantCode, oaiErr.Code)
			require.Equal(t, tc.wantMsg, oaiErr.Message)
			if tc.checkNoBan {
				prevAutoDisable := common.AutomaticDisableChannelEnabled
				common.AutomaticDisableChannelEnabled = true
				t.Cleanup(func() {
					common.AutomaticDisableChannelEnabled = prevAutoDisable
				})
				require.False(t, service.ShouldDisableChannel(apiErr))
			}
		})
	}

	a := &Adaptor{}
	c, _ := newTestGinContext(http.MethodPost, "/v1/test", nil)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "http://127.0.0.1:1", ApiKey: "k"},
	}

	_, err := a.ConvertRerankRequest(c, relayconstant.RelayModeRerank, dto.RerankRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertEmbeddingRequest(c, info, dto.EmbeddingRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertAudioRequest(c, info, dto.AudioRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertImageRequest(c, info, dto.ImageRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertOpenAIResponsesRequest(c, info, dto.OpenAIResponsesRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertClaudeRequest(c, info, &dto.ClaudeRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	_, err = a.ConvertGeminiRequest(c, info, &dto.GeminiChatRequest{})
	require.Error(t, err)
	require.NotContains(t, strings.ToLower(err.Error()), "monid")

	infoUnsupported := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeRerank,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "http://127.0.0.1:1", ApiKey: "k"},
	}
	respAny, doErr := a.DoRequest(c, infoUnsupported, nil)
	require.NoError(t, doErr)
	respUnsupported := respAny.(*http.Response)
	require.Equal(t, http.StatusBadRequest, respUnsupported.StatusCode)
	rawUnsupported, readErr := io.ReadAll(respUnsupported.Body)
	require.NoError(t, readErr)
	require.NotContains(t, strings.ToLower(string(rawUnsupported)), "monid")
	var parsedUnsupported struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rawUnsupported, &parsedUnsupported))
	require.Equal(t, "invalid_request_error", parsedUnsupported.Error.Type)

	_, planErr := buildSocialPlan("unknown-model", []byte("{}"))
	require.NotNil(t, planErr)
	require.Equal(t, http.StatusBadRequest, planErr.StatusCode)
	require.NotContains(t, strings.ToLower(planErr.Message), "monid")

	require.Equal(t, "invalid request", sanitizeErrorMessage("Monid API rejected url", "invalid request"))
	mapped := mapMonidHTTPError(http.StatusBadRequest, []byte(`{"message":"Monid upstream rejected input"}`))
	require.Equal(t, http.StatusBadRequest, mapped.StatusCode)
	require.Equal(t, "invalid request for data endpoint", mapped.Message)
	require.NotContains(t, strings.ToLower(mapped.Message), "monid")
}
