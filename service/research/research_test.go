package research

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"gorm.io/gorm"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func httpTextResponse(status int, contentType, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{contentType}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func newTestService(publicRT, upstreamRT roundTripFunc) *Service {
	s := NewService()
	s.Config.RetryBackoff = 0
	s.Config.UpstreamBaseURL = "https://managed-upstream.example.invalid"
	s.Config.UpstreamAPIKey = "upstream-secret-token"
	s.Config.UpstreamUnitPriceUSD = 0.002857
	s.Config.ASRPerMinUSD = 0.006
	s.Cache = NewCaptionCache(5*time.Minute, time.Now)
	s.PublicHTTPClient = func() *http.Client {
		return &http.Client{Transport: publicRT}
	}
	if publicRT == nil {
		// Prevent offline unit tests without a mock public round-tripper from hitting public endpoints.
		s.Config.BilibiliPublicPlayURL = ""
	}
	s.UpstreamHTTPClient = func() *http.Client {
		return &http.Client{Transport: upstreamRT}
	}
	s.ResolveUpstream = func(string) (*ManagedUpstream, error) {
		return &ManagedUpstream{
			BaseURL:      "https://managed-upstream.example.invalid",
			APIKey:       "upstream-fixture-tok",
			AuthName:     "Authorization",
			AuthTemplate: "Bearer {api_key}",
		}, nil
	}
	s.ResolveASRChannel = func(string, string) (string, string, int, error) {
		return "https://asr-upstream.example.invalid", "sk-asr-fixture-01", 99, nil
	}
	s.Now = func() time.Time {
		return time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	}
	return s
}

func noopCharge() (ChargeCallback, *[]string, *[]float64) {
	events := &[]string{}
	charged := &[]float64{}
	cb := func(_ context.Context, label string, estimatedUSD float64) (ChargeCommitFunc, ChargeRefundFunc, error) {
		*events = append(*events, "reserve:"+label)
		return func(actualUSD float64) error {
				*events = append(*events, "commit:"+label)
				*charged = append(*charged, actualUSD)
				return nil
			}, func() {
				*events = append(*events, "refund:"+label)
			}, nil
	}
	return cb, events, charged
}

func TestParseWebVTTAndTruncateOpening(t *testing.T) {
	t.Run("multiline html tags and rolling dedup", func(t *testing.T) {
		raw := "\uFEFFWEBVTT\r\n\r\nNOTE ignore this block\r\n\r\n" +
			"00:00.000 --> 00:02.280\r\n<c.colorE5E5E5>Did Google just</c>\r\nkill <i>Canva</i>?\r\n\r\n" +
			"00:02.280 --> 00:05.100\r\nDid Google just kill Canva? Check this out!\r\n\r\n" +
			"00:14.999 --> 00:17.500\r\nStill inside head window.\r\n\r\n" +
			"00:15.000 --> 00:19.000\r\nOutside fifteen second cutoff.\r\n"

		segs := ParseWebVTT(raw)
		require.Len(t, segs, 4)
		assert.Equal(t, "Did Google just kill Canva?", segs[0].Text)
		assert.Equal(t, "Check this out!", segs[1].Text)
		assert.Equal(t, 0, segs[0].StartMs)
		assert.Equal(t, 2280, segs[0].EndMs)

		opening, headSegs, fullChars := TruncateOpening(segs, 15, 240)
		require.Len(t, headSegs, 3)
		assert.Contains(t, opening, "Still inside head window.")
		assert.NotContains(t, opening, "Outside fifteen second cutoff.")
		assert.Greater(t, fullChars, len([]rune(opening)))

		shortOpening, _, _ := TruncateOpening(segs, 15, 21)
		assert.Equal(t, "Did Google just kill", shortOpening)
	})

	t.Run("empty and malformed payloads tolerate safely", func(t *testing.T) {
		assert.Empty(t, ParseWebVTT(""))
		assert.Empty(t, ParseWebVTT("WEBVTT\n\nnot-a-timestamp\nhello\n\n99:99.000 --> 00:01.000\nbad"))
		assert.Empty(t, ParseYouTubeJSON3([]byte("{invalid json")))
	})

	t.Run("youtube json3 parsing", func(t *testing.T) {
		raw := []byte(`{"events":[{"tStartMs":0,"dDurationMs":2100,"segs":[{"utf8":"Hello "},{"utf8":"world"}]},{"tStartMs":16000,"dDurationMs":2000,"segs":[{"utf8":"Later line"}]}]}`)
		segs := ParseYouTubeJSON3(raw)
		require.Len(t, segs, 2)
		opening, headSegs, _ := TruncateOpening(segs, 15, 240)
		require.Len(t, headSegs, 1)
		assert.Equal(t, "Hello world", opening)
	})
}

func TestTikTokThreeTierCascade(t *testing.T) {
	videoURL := "https://www.tiktok.com/@mason.automate/video/7717060767236902158"
	signedCaptionURL := "https://v16m-default.tiktokcdn.com/subtitles/en.vtt?x-expires=1800000000&x-signature=secretSig123"
	signedMediaURL := "https://v16m-default.tiktokcdn.com/video/clip.mp4?x-expires=1800000000&x-signature=mediaSig999"

	t.Run("L1 web_direct hits HTML rehydration at zero cost and leaks no signed CDN URLs", func(t *testing.T) {
		upstreamCalls := 0
		htmlBody := `<html><head><script>var chunks=["static/js/async/captcha-ie.dda808ed.js"];</script></head><body><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":0,"itemInfo":{"itemStruct":{"id":"7717060767236902158","video":{"subtitleInfos":[{"Format":"webvtt","LanguageCodeName":"eng-US","Source":"ASR","Url":"` + signedCaptionURL + `"}]}}}}}}</script></body></html>`
		vttBody := "WEBVTT\n\n00:00.000 --> 00:02.280\nDid Google just kill Canva?\n\n00:02.280 --> 00:05.000\nCheck this out!\n"

		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "www.tiktok.com" {
				return httpTextResponse(http.StatusOK, "text/html", htmlBody), nil
			}
			if r.URL.Host == "v16m-default.tiktokcdn.com" {
				return httpTextResponse(http.StatusOK, "text/vtt", vttBody), nil
			}
			return httpTextResponse(http.StatusNotFound, "text/plain", "not found"), nil
		}, func(r *http.Request) (*http.Response, error) {
			upstreamCalls++
			return httpTextResponse(http.StatusInternalServerError, "text/plain", "should not run"), nil
		})

		charge, events, _ := noopCharge()
		res, preview, err := svc.Transcript(context.Background(), TranscriptRequest{URL: videoURL}, charge)
		require.Nil(t, err)
		require.Nil(t, preview)
		assert.Equal(t, 0, upstreamCalls)
		assert.Empty(t, *events)
		assert.True(t, res.HasCaptions)
		assert.Nil(t, res.Reason)
		assert.Equal(t, SourceTierWebDirect, res.SourceTier)
		assert.Equal(t, "eng-US", res.Language)
		assert.Equal(t, 0.0, res.CostUSD)
		assert.Equal(t, "Did Google just kill Canva? Check this out!", res.OpeningText)

		rawJSON, mErr := common.Marshal(res)
		require.NoError(t, mErr)
		assert.NotContains(t, string(rawJSON), "secretSig123")
		assert.NotContains(t, string(rawJSON), "tiktokcdn.com")
	})

	t.Run("L1 claInfo camelCase languageCodeName preserved and SlardarWAF reports upstream_blocked", func(t *testing.T) {
		tracks := extractTikTokTracksFromItemStruct(gjson.Parse(`{"video":{"claInfo":{"captionInfos":[{"captionFormat":"webvtt","languageCodeName":"eng-US","isAutoGen":true,"url":"` + signedCaptionURL + `"}]}}}`))
		require.Len(t, tracks, 1)
		assert.Equal(t, "eng-US", tracks[0].LanguageCode)
		assert.True(t, tracks[0].IsAutoGenerated)

		blockedSvc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "text/html", `<html><script id="slardar-config" type="application/json">{"slardarClient":"SlardarWAF","bid":"slardar_us_waf"}</script></html>`), nil
		}, func(r *http.Request) (*http.Response, error) {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "no L2 configured", false)
		})
		_, _, blockedErr := blockedSvc.Transcript(context.Background(), TranscriptRequest{URL: videoURL}, nil)
		require.NotNil(t, blockedErr)
		assert.Equal(t, ErrCodeUpstreamBlocked, blockedErr.Code)
	})

	t.Run("L1 blocked falls back to L2 upstream_caption", func(t *testing.T) {
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "www.tiktok.com" {
				return httpTextResponse(http.StatusForbidden, "text/html", "<html>captcha verify you are human</html>"), nil
			}
			if r.URL.Host == "v16m-default.tiktokcdn.com" {
				return httpTextResponse(http.StatusOK, "text/vtt", "WEBVTT\n\n00:00.000 --> 00:03.000\nRecovered via upstream caption\n"), nil
			}
			return httpTextResponse(http.StatusNotFound, "text/plain", ""), nil
		}, func(r *http.Request) (*http.Response, error) {
			assert.Contains(t, r.URL.Path, "fetch_one_video")
			payload := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902158","video":{"play_addr":{"url_list":["` + signedMediaURL + `"]},"cla_info":{"caption_infos":[{"language_code":"en","lang":"eng-US","caption_format":"webvtt","is_auto_generated":true,"url":"` + signedCaptionURL + `"}]}}}}}`
			return httpTextResponse(http.StatusOK, "application/json", payload), nil
		})

		charge, events, charged := noopCharge()
		res, _, err := svc.Transcript(context.Background(), TranscriptRequest{URL: videoURL}, charge)
		require.Nil(t, err)
		assert.Equal(t, SourceTierUpstreamCaption, res.SourceTier)
		assert.Equal(t, "Recovered via upstream caption", res.OpeningText)
		assert.InDelta(t, 0.002857, res.CostUSD, 1e-6)
		assert.Equal(t, []string{"reserve:tiktok-video", "commit:tiktok-video"}, *events)
		assert.Len(t, *charged, 1)
	})

	t.Run("L2 CDN 403 propagates upstream_blocked instead of no_platform_captions", func(t *testing.T) {
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "www.tiktok.com" {
				return httpTextResponse(http.StatusForbidden, "text/html", "<html>captcha verify you are human</html>"), nil
			}
			return httpTextResponse(http.StatusForbidden, "text/plain", "cdn blocked"), nil
		}, func(r *http.Request) (*http.Response, error) {
			payload := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902158","video":{"cla_info":{"caption_infos":[{"language_code":"en","caption_format":"webvtt","url":"` + signedCaptionURL + `"}]}}}}}`
			return httpTextResponse(http.StatusOK, "application/json", payload), nil
		})
		_, _, err := svc.Transcript(context.Background(), TranscriptRequest{URL: videoURL, ASRFallback: false}, nil)
		require.NotNil(t, err)
		assert.Equal(t, ErrCodeUpstreamBlocked, err.Code)
	})

	t.Run("no platform captions with asr_fallback=false skips ASR and returns zero charge", func(t *testing.T) {
		asrCalled := false
		clipperCalled := false
		htmlNoCaptions := `<html><body><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":0,"itemInfo":{"itemStruct":{"id":"7717060767236902158","video":{"playAddr":"` + signedMediaURL + `","subtitleInfos":[]}}}}}}</script></body></html>`

		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "text/html", htmlNoCaptions), nil
		}, func(r *http.Request) (*http.Response, error) {
			asrCalled = true
			return httpTextResponse(http.StatusInternalServerError, "text/plain", "no"), nil
		})
		svc.AudioClipper = func(context.Context, string, int) ([]byte, error) {
			clipperCalled = true
			return nil, errors.New("should not clip")
		}

		charge, events, _ := noopCharge()
		res, _, err := svc.Transcript(context.Background(), TranscriptRequest{URL: videoURL, ASRFallback: false}, charge)
		require.Nil(t, err)
		assert.False(t, asrCalled)
		assert.False(t, clipperCalled)
		assert.Empty(t, *events)
		assert.False(t, res.HasCaptions)
		require.NotNil(t, res.Reason)
		assert.Equal(t, ReasonNoPlatformCaptions, *res.Reason)
		assert.Equal(t, SourceTierNone, res.SourceTier)
		assert.Equal(t, "", res.OpeningText)
		assert.Equal(t, 0.0, res.CostUSD)
	})

	t.Run("no platform captions with asr_fallback=true clips only head_sec+5 seconds", func(t *testing.T) {
		var clippedSec int
		htmlNoCaptions := `<html><body><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":0,"itemInfo":{"itemStruct":{"id":"7717060767236902158","video":{"playAddr":"` + signedMediaURL + `","subtitleInfos":[]}}}}}}</script></body></html>`

		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "text/html", htmlNoCaptions), nil
		}, func(r *http.Request) (*http.Response, error) {
			assert.Contains(t, r.URL.Path, "/v1/audio/transcriptions")
			return httpTextResponse(http.StatusOK, "application/json", `{"language":"en","duration":18.5,"segments":[{"start":0.0,"end":2.4,"text":"Spoken hook line."},{"start":16.0,"end":18.5,"text":"After head cutoff."}]}`), nil
		})
		svc.AudioClipper = func(_ context.Context, mediaURL string, clipSec int) ([]byte, error) {
			assert.Equal(t, signedMediaURL, mediaURL)
			clippedSec = clipSec
			return []byte("fake-mp3-bytes"), nil
		}

		charge, events, _ := noopCharge()
		res, _, err := svc.Transcript(context.Background(), TranscriptRequest{
			URL:         videoURL,
			HeadSec:     15,
			ASRFallback: true,
		}, charge)
		require.Nil(t, err)
		assert.Equal(t, 20, clippedSec, "clipSec must strictly equal head_sec + 5")
		assert.True(t, res.HasCaptions)
		assert.Equal(t, SourceTierASRHead, res.SourceTier)
		assert.Equal(t, "Spoken hook line.", res.OpeningText)
		assert.Equal(t, []string{"reserve:whisper-1", "commit:whisper-1"}, *events)
		assert.InDelta(t, 0.002, res.CostUSD, 1e-6)
	})
}

func TestYouTubeTranscriptAndBlockTruthfulness(t *testing.T) {
	ytURL := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
	ytHTML := `<html><script>var cfg={"recaptcha_v3_sitekey":"6Le0"};var ytInitialPlayerResponse = {"videoDetails":{"videoId":"dQw4w9WgXcQ"},"playabilityStatus":{"status":"OK"},"captions":{"playerCaptionsTracklistRenderer":{"captionTracks":[{"baseUrl":"https://www.youtube.com/api/timedtext?v=dQw4w9WgXcQ&lang=en","name":{"simpleText":"English"},"languageCode":"en","kind":"asr"}]}}};</script></html>`

	svc := newTestService(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "www.youtube.com" && r.URL.Path == "/watch" {
			return httpTextResponse(http.StatusOK, "text/html", ytHTML), nil
		}
		if r.URL.Host == "www.youtube.com" && r.URL.Path == "/api/timedtext" {
			return httpTextResponse(http.StatusOK, "text/vtt", "WEBVTT\n\n00:00.000 --> 00:02.000\nNever gonna give you up\n"), nil
		}
		return httpTextResponse(http.StatusNotFound, "text/plain", ""), nil
	}, nil)

	res, _, err := svc.Transcript(context.Background(), TranscriptRequest{URL: ytURL}, nil)
	require.Nil(t, err)
	assert.Equal(t, PlatformYouTube, res.Platform)
	assert.Equal(t, SourceTierWebDirect, res.SourceTier)
	assert.Equal(t, "Never gonna give you up", res.OpeningText)
	assert.Equal(t, 0.0, res.CostUSD)

	// Verify anti-bot wall (and timedtext 403) returns upstream_blocked instead of bypassing.
	blockedSvc := newTestService(func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusOK, "text/html", "<html>Sign in to confirm you're not a bot</html>"), nil
	}, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusForbidden, "application/json", `{"code":403,"message":"captcha required"}`), nil
	})
	_, _, blockedErr := blockedSvc.Transcript(context.Background(), TranscriptRequest{URL: ytURL}, nil)
	require.NotNil(t, blockedErr)
	assert.Equal(t, ErrCodeUpstreamBlocked, blockedErr.Code)

	ttBlockedSvc := newTestService(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "www.youtube.com" && r.URL.Path == "/watch" {
			return httpTextResponse(http.StatusOK, "text/html", ytHTML), nil
		}
		return httpTextResponse(http.StatusForbidden, "text/plain", "timedtext denied"), nil
	}, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusServiceUnavailable, "text/plain", "no L2"), nil
	})
	_, _, ttBlockedErr := ttBlockedSvc.Transcript(context.Background(), TranscriptRequest{URL: ytURL}, nil)
	require.NotNil(t, ttBlockedErr)
	assert.Equal(t, ErrCodeUpstreamBlocked, ttBlockedErr.Code)

	// When L1 watch page is blocked and L2 returns captionTracks whose timedtext CDN returns 403,
	// propagate ErrCodeUpstreamBlocked rather than silently returning no_platform_captions.
	l2TrackPayload := `{"code":200,"data":{"captions":{"playerCaptionsTracklistRenderer":{"captionTracks":[{"baseUrl":"https://www.youtube.com/api/timedtext?v=dQw4w9WgXcQ&lang=en","languageCode":"en"}]}}}}`
	l2BlockedSvc := newTestService(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "www.youtube.com" && r.URL.Path == "/watch" {
			return httpTextResponse(http.StatusForbidden, "text/html", "watch blocked"), nil
		}
		return httpTextResponse(http.StatusForbidden, "text/plain", "l2 timedtext denied"), nil
	}, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusOK, "application/json", l2TrackPayload), nil
	})
	_, _, l2BlockedErr := l2BlockedSvc.Transcript(context.Background(), TranscriptRequest{URL: ytURL}, nil)
	require.NotNil(t, l2BlockedErr)
	assert.Equal(t, ErrCodeUpstreamBlocked, l2BlockedErr.Code)

	// Verify YouTube nested title.runs.0.text & comments author.name object shadowing protection.
	ytSearchPayload := `{"code":200,"data":{"videos":[{"video_id":"ytNest01","title":{"runs":[{"text":"Nested YouTube Title"}]},"ownerText":{"runs":[{"text":"Nested Owner"}]},"length_seconds":90,"view_count":5000}]}}`
	ytCommentsPayload := `{"code":200,"data":{"comments":[{"comment_id":"cNest","author":{"name":"Nested Author"},"content":"Nice!","like_count":42}]}}`
	nestSvc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "comments") {
			return httpTextResponse(http.StatusOK, "application/json", ytCommentsPayload), nil
		}
		return httpTextResponse(http.StatusOK, "application/json", ytSearchPayload), nil
	})
	nestSearch, _, nestErr := nestSvc.Search(context.Background(), SearchRequest{Platform: "yt", Query: "nested"}, nil)
	require.Nil(t, nestErr)
	require.Len(t, nestSearch.Items, 1)
	assert.Equal(t, "Nested YouTube Title", nestSearch.Items[0].Title)
	assert.Equal(t, "Nested Owner", nestSearch.Items[0].AuthorName)

	nestComments, _, ncErr := nestSvc.Comments(context.Background(), CommentsRequest{URL: ytURL, Top: 5}, nil)
	require.Nil(t, ncErr)
	assert.Equal(t, "dQw4w9WgXcQ", nestComments.TargetID)
	require.Len(t, nestComments.Comments, 1)
	assert.Equal(t, "Nested Author", nestComments.Comments[0].Author)
}

func TestSearchNormalizationAndNullViews(t *testing.T) {
	douyinPayload := `{"code":200,"data":{"data":[{"aweme_info":{"aweme_id":"7717150431624957210","desc":"Adobe坐不住了！谷歌Nano Banana 3实测","create_time":1796789100,"author":{"sec_uid":"sec_abc","nickname":"职场懒人"},"video":{"duration":95000},"statistics":{"play_count":0,"digg_count":4662,"comment_count":125,"share_count":2046,"collect_count":3541}}},{"aweme_info":{"aweme_id":"7717150431624957211","desc":"干货收藏大于点赞","create_time":1796789200,"author":{"sec_uid":"sec_def","nickname":"教程号"},"video":{"duration":60000},"statistics":{"digg_count":100,"comment_count":150,"share_count":10,"collect_count":300}}}]}}`

	svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/douyin/search/fetch_video_search_v1", r.URL.Path)
		rawBody, readErr := io.ReadAll(r.Body)
		require.NoError(t, readErr)
		var body map[string]any
		require.NoError(t, common.Unmarshal(rawBody, &body))
		assert.Equal(t, "Nano Banana", body["keyword"])
		assert.Equal(t, "1", body["sort_type"])
		assert.Equal(t, "7", body["publish_time"])
		assert.Equal(t, "1", body["content_type"])
		assert.Equal(t, float64(0), body["cursor"])
		assert.Equal(t, "0", body["filter_duration"])
		assert.Equal(t, "", body["search_id"])
		assert.Equal(t, "", body["backtrace"])
		return httpTextResponse(http.StatusOK, "application/json", douyinPayload), nil
	})

	charge, _, _ := noopCharge()
	res, _, err := svc.Search(context.Background(), SearchRequest{
		Platform: "dy",
		Query:    "Nano Banana",
		Range:    "7d",
		Sort:     "likes",
		Limit:    10,
	}, charge)
	require.Nil(t, err)
	require.Len(t, res.Items, 2)

	first := res.Items[0]
	assert.Nil(t, first.Views, "Douyin missing/zero play_count must serialize as null, not 0")
	assert.Equal(t, int64(4662), *first.Likes)
	assert.Equal(t, []string{}, first.Signals)

	second := res.Items[1]
	assert.Contains(t, second.Signals, "high_save_tutorial")
	assert.Contains(t, second.Signals, "high_debate")

	rawJSON, mErr := common.Marshal(res)
	require.NoError(t, mErr)
	assert.Contains(t, string(rawJSON), `"views":null`)

	t.Run("Douyin 30d window uses 180 upstream filter, warns, and filters stale items", func(t *testing.T) {
		fixedNow := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
		recentTS := fixedNow.AddDate(0, 0, -10).Unix()
		staleTS := fixedNow.AddDate(0, 0, -45).Unix()
		payload := fmt.Sprintf(`{"code":200,"data":{"data":[{"aweme_info":{"aweme_id":"1001","desc":"recent","create_time":%d,"author":{"sec_uid":"sec_1"},"video":{"duration":12000},"statistics":{"digg_count":20}}},{"aweme_info":{"aweme_id":"1002","desc":"stale","create_time":%d,"author":{"sec_uid":"sec_2"},"video":{"duration":15000},"statistics":{"digg_count":99}}}]}}`, recentTS, staleTS)
		dySvc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, http.MethodPost, r.Method)
			rawBody, readErr := io.ReadAll(r.Body)
			require.NoError(t, readErr)
			var body map[string]any
			require.NoError(t, common.Unmarshal(rawBody, &body))
			assert.Equal(t, "180", body["publish_time"])
			return httpTextResponse(http.StatusOK, "application/json", payload), nil
		})
		dySvc.Now = func() time.Time { return fixedNow }

		out, _, sErr := dySvc.Search(context.Background(), SearchRequest{
			Platform: "dy",
			Query:    "氛围感",
			Range:    "30d",
			Sort:     "likes",
			Limit:    10,
		}, nil)
		require.Nil(t, sErr)
		require.Len(t, out.Items, 1)
		assert.Equal(t, "1001", out.Items[0].ID)
		assert.NotEmpty(t, out.Warnings)
	})

	t.Run("Xiaohongshu search respects media_type, preserves valid xsec_token, and parses upstream fields", func(t *testing.T) {
		var seenNoteTypes []string
		xhsPayload := `{"code":200,"data":{"data":{"items":[
			{"xsec_token":"tok_entry_valid_123","note":{"id":"6b28e2b3000000001003f619","type":"video","title":"女团舞","user":{"userid":"5ab9cfd211be105c95f3033b","nickname":"Dancer"},"video_duration":14,"timestamp":1797840000,"liked_count":120,"collected_count":35,"comments_count":18,"shared_count":9}},
			{"note":{"id":"6b28e2b3000000001003f620","type":"video","title":"坏token","xsec_token":"bad token\n123","user":{"userid":"5ab9cfd211be105c95f3033c","nickname":"BadTok"},"video_info_v2":{"media":{"video":{"duration":22}}},"time":1797840100,"liked_count":10}}
		]}}}`
		xhsSvc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "/api/v1/xiaohongshu/app_v2/search_notes", r.URL.Path)
			seenNoteTypes = append(seenNoteTypes, r.URL.Query().Get("note_type"))
			return httpTextResponse(http.StatusOK, "application/json", xhsPayload), nil
		})

		videoRes, _, vErr := xhsSvc.Search(context.Background(), SearchRequest{
			Platform:  "xhs",
			Query:     "韩系 女团舞",
			Range:     "7d",
			Sort:      "views",
			MediaType: "video",
			Limit:     10,
		}, nil)
		require.Nil(t, vErr)
		require.Len(t, videoRes.Items, 2)
		assert.Equal(t, "视频笔记", seenNoteTypes[0])

		item0 := videoRes.Items[0]
		assert.Contains(t, item0.URL, "xsec_token=tok_entry_valid_123")
		parsedTarget, pErr := ParseTargetURL(item0.URL)
		require.Nil(t, pErr)
		assert.Equal(t, "tok_entry_valid_123", parsedTarget.XsecToken)
		assert.Equal(t, "https://www.xiaohongshu.com/explore/6b28e2b3000000001003f619", parsedTarget.URL)
		require.NotNil(t, item0.DurationSec)
		assert.Equal(t, 14, *item0.DurationSec)
		require.NotNil(t, item0.Comments)
		assert.Equal(t, int64(18), *item0.Comments)
		require.NotNil(t, item0.Shares)
		assert.Equal(t, int64(9), *item0.Shares)
		require.NotNil(t, item0.PublishedAt)

		item1 := videoRes.Items[1]
		assert.NotContains(t, item1.URL, "xsec_token", "invalid control/whitespace xsec_token must be dropped")
		require.NotNil(t, item1.DurationSec)
		assert.Equal(t, 22, *item1.DurationSec)

		_, _, defaultErr := xhsSvc.Search(context.Background(), SearchRequest{
			Platform: "xhs",
			Query:    "韩系 女团舞",
			Range:    "7d",
			Sort:     "views",
			Limit:    10,
		}, nil)
		require.Nil(t, defaultErr)
		assert.Equal(t, "不限", seenNoteTypes[1])

		_, _, badErr := xhsSvc.Search(context.Background(), SearchRequest{
			Platform:  "xhs",
			Query:     "韩系 女团舞",
			MediaType: "image",
		}, nil)
		require.NotNil(t, badErr)
		assert.Equal(t, ErrCodeInvalidRequest, badErr.Code)
		assert.Equal(t, http.StatusBadRequest, badErr.HTTPStatus)
	})

	t.Run("Xiaohongshu channel parses double-nested data.data.notes", func(t *testing.T) {
		chPayload := `{"code":200,"data":{"code":0,"success":true,"data":{"has_more":true,"notes":[{"id":"6795f02a000000002902d8f8","type":"video","display_title":"复古穿搭","create_time":1797840000,"likes":88,"collected_count":19,"comments_count":7,"share_count":3,"user":{"userid":"5ab9cfd211be105c95f3033b","nickname":"CreatorA"}}]}}}`
		chSvc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "/api/v1/xiaohongshu/app_v2/get_user_posted_notes", r.URL.Path)
			assert.Equal(t, "5ab9cfd211be105c95f3033b", r.URL.Query().Get("user_id"))
			return httpTextResponse(http.StatusOK, "application/json", chPayload), nil
		})
		chRes, _, chErr := chSvc.Channel(context.Background(), ChannelRequest{
			Platform: "xhs",
			Handle:   "5ab9cfd211be105c95f3033b",
			Limit:    5,
		}, nil)
		require.Nil(t, chErr)
		require.Len(t, chRes.Items, 1)
		n := chRes.Items[0]
		assert.Equal(t, "6795f02a000000002902d8f8", n.ID)
		assert.Equal(t, "复古穿搭", n.Title)
		assert.Equal(t, "5ab9cfd211be105c95f3033b", n.AuthorHandle)
		require.NotNil(t, n.Likes)
		assert.Equal(t, int64(88), *n.Likes)
		require.NotNil(t, n.Comments)
		assert.Equal(t, int64(7), *n.Comments)
		require.NotNil(t, n.Shares)
		assert.Equal(t, int64(3), *n.Shares)
		require.NotNil(t, n.PublishedAt)
	})
}

func TestChannelStatsDurationSplitOutlierAndFallbacks(t *testing.T) {
	t.Run("YouTube channel failure falls back to search with exact author_handle filter and computes duration_split", func(t *testing.T) {
		searchJSON := `{"code":200,"data":{"videos":[
			{"video_id":"v1","title":"Short 1","author_handle":"@TheoreticallyMedia","length_seconds":120,"view_count":1000},
			{"video_id":"v2","title":"Short 2","author_handle":"TheoreticallyMedia","length_seconds":200,"view_count":2000},
			{"video_id":"v3","title":"Short 3","author_handle":"@theoreticallymedia","length_seconds":350,"view_count":3000},
			{"video_id":"v4","title":"Long 1","author_handle":"@TheoreticallyMedia","length_seconds":400,"view_count":4000},
			{"video_id":"v5","title":"Long Outlier","author_handle":"@TheoreticallyMedia","length_seconds":620,"view_count":15000},
			{"video_id":"v_other","title":"Impostor Channel","author_handle":"@OtherCreator","length_seconds":180,"view_count":999999}
		]}}`

		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "get_channel_id"):
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"channel_id":"UC12345678901234567890"}}`), nil
			case strings.Contains(r.URL.Path, "get_channel_videos"):
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"videos":[]}}`), nil
			case strings.Contains(r.URL.Path, "search_video"):
				return httpTextResponse(http.StatusOK, "application/json", searchJSON), nil
			default:
				return httpTextResponse(http.StatusNotFound, "text/plain", ""), nil
			}
		})

		charge, _, _ := noopCharge()
		res, _, err := svc.Channel(context.Background(), ChannelRequest{
			Platform: "yt",
			Handle:   "@TheoreticallyMedia",
			Limit:    10,
		}, charge)
		require.Nil(t, err)
		assert.True(t, res.FallbackUsed)
		require.Len(t, res.Items, 5, "impostor channel item must be filtered out")
		assert.Equal(t, "views", res.Stats.PrimaryMetric)
		require.NotNil(t, res.Stats.MedianMetric)
		assert.Equal(t, 3000.0, *res.Stats.MedianMetric)
		require.NotNil(t, res.Stats.DurationSplit)
		assert.Equal(t, 3, res.Stats.DurationSplit.Short.Count)
		assert.Equal(t, 2000.0, *res.Stats.DurationSplit.Short.Median)
		assert.Equal(t, 2, res.Stats.DurationSplit.Long.Count)
		assert.Equal(t, 9500.0, *res.Stats.DurationSplit.Long.Median)

		outlier := res.Items[4]
		assert.Contains(t, outlier.Signals, "channel_outlier")
		require.NotNil(t, outlier.OutlierRatio)
		assert.Equal(t, 5.0, *outlier.OutlierRatio)
	})

	t.Run("X channel excludes retweets by default and includes when toggled", func(t *testing.T) {
		xJSON := `{"code":200,"data":{"timeline":[
			{"rest_id":"1","text":"Original post","views":"5000","favorites":100,"author":{"screen_name":"demo"}},
			{"rest_id":"2","text":"RT @other: Retweeted post","views":"9000","favorites":50,"retweeted_status_result":{},"author":{"screen_name":"demo"}}
		]}}`
		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", xJSON), nil
		})

		resDefault, _, err := svc.Channel(context.Background(), ChannelRequest{Platform: "x", Handle: "@demo"}, nil)
		require.Nil(t, err)
		require.Len(t, resDefault.Items, 1)
		assert.Equal(t, "1", resDefault.Items[0].ID)

		resWithRT, _, err := svc.Channel(context.Background(), ChannelRequest{Platform: "x", Handle: "@demo", IncludeRetweets: true}, nil)
		require.Nil(t, err)
		require.Len(t, resWithRT.Items, 2)
	})
}

func TestCommentsDryRunRetryAndRedaction(t *testing.T) {
	t.Run("comments sorted descending and cleaned to 300 runes", func(t *testing.T) {
		longBody := "Line1\nLine2  " + strings.Repeat("字", 320)
		commentsJSON := `{"code":200,"data":{"comments":[
			{"cid":"c1","user":{"nickname":"Low"},"text":"small","digg_count":12,"reply_comment_total":1,"create_time":1796789100},
			{"cid":"c2","user":{"nickname":"Top"},"text":` + mustJSONQuote(longBody) + `,"digg_count":880,"reply_comment_total":24,"create_time":1796789200},
			{"cid":"c3","user":{"nickname":"Mid"},"text":"mid","digg_count":200,"reply_comment_total":5,"create_time":1796789150}
		]}}`

		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", commentsJSON), nil
		})
		res, _, err := svc.Comments(context.Background(), CommentsRequest{
			URL: "https://www.tiktok.com/@mason.automate/video/7717060767236902158",
			Top: 2,
		}, nil)
		require.Nil(t, err)
		require.Len(t, res.Comments, 2)
		assert.Equal(t, "c2", res.Comments[0].CommentID)
		assert.Equal(t, int64(880), res.Comments[0].Likes)
		assert.NotContains(t, res.Comments[0].Text, "\n")
		assert.LessOrEqual(t, len([]rune(res.Comments[0].Text)), MaxCommentRunes)
		assert.Equal(t, "c3", res.Comments[1].CommentID)
	})

	t.Run("unsupported platform returns unsupported_platform", func(t *testing.T) {
		svc := newTestService(nil, nil)
		_, _, err := svc.Comments(context.Background(), CommentsRequest{URL: "https://example.com/video/123"}, nil)
		require.NotNil(t, err)
		assert.Equal(t, ErrCodeUnsupportedPlatform, err.Code)
	})

	t.Run("dry_run performs zero HTTP calls", func(t *testing.T) {
		httpCalls := 0
		svc := newTestService(func(*http.Request) (*http.Response, error) {
			httpCalls++
			return nil, errors.New("no network allowed in dry-run")
		}, func(*http.Request) (*http.Response, error) {
			httpCalls++
			return nil, errors.New("no network allowed in dry-run")
		})
		charge, events, _ := noopCharge()

		_, p1, err := svc.Transcript(context.Background(), TranscriptRequest{URL: "https://vm.tiktok.com/ZMtest/", DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p1)
		assert.Equal(t, 0.0, p1.CostUSD)

		// TikTok ASR dry-run includes worst-case L2 fallback + L3 ASR ceiling.
		_, p1ASR, err := svc.Transcript(context.Background(), TranscriptRequest{URL: "https://vm.tiktok.com/ZMtest/", HeadSec: 15, ASRFallback: true, DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p1ASR)
		assert.True(t, p1ASR.RequiresPayment)
		assert.Greater(t, p1ASR.EstimatedMaxCostUSD, 0.002857)
		assert.Contains(t, p1ASR.PlannedChannel, PlannedChannelGatewayASR)

		// YouTube ASR dry-run does not advertise unavailable gateway_asr.
		_, p1YTASR, err := svc.Transcript(context.Background(), TranscriptRequest{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", ASRFallback: true, DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p1YTASR)
		assert.False(t, p1YTASR.RequiresPayment)
		assert.NotContains(t, p1YTASR.PlannedChannel, PlannedChannelGatewayASR)

		_, p2, err := svc.Search(context.Background(), SearchRequest{Platform: "dy", Query: "AI", DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p2)
		assert.True(t, p2.RequiresPayment)

		_, p3, err := svc.Channel(context.Background(), ChannelRequest{Platform: "yt", Handle: "@test", DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p3)

		_, p4, err := svc.Comments(context.Background(), CommentsRequest{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", DryRun: true}, charge)
		require.Nil(t, err)
		require.NotNil(t, p4)

		assert.Equal(t, 0, httpCalls)
		assert.Empty(t, *events)
	})

	t.Run("single transient retry succeeds then fails with upstream_unavailable after 2 attempts", func(t *testing.T) {
		attempts := 0
		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			attempts++
			if attempts == 1 {
				return httpTextResponse(http.StatusServiceUnavailable, "text/plain", "temp"), nil
			}
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"videos":[]}}`), nil
		})
		res, _, err := svc.Search(context.Background(), SearchRequest{Platform: "yt", Query: "ai"}, nil)
		require.Nil(t, err)
		require.NotNil(t, res)
		assert.Equal(t, 2, attempts)

		attempts = 0
		failSvc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			attempts++
			return httpTextResponse(http.StatusBadGateway, "text/plain", "down"), nil
		})
		_, _, failErr := failSvc.Search(context.Background(), SearchRequest{Platform: "yt", Query: "ai"}, nil)
		require.NotNil(t, failErr)
		assert.Equal(t, 2, attempts)
		assert.Equal(t, ErrCodeUpstreamUnavailable, failErr.Code)
		assert.True(t, failErr.Retryable)
	})

	t.Run("search warms caption cache for zero-cost L1 transcript hit", func(t *testing.T) {
		captionURL := "https://v16m-default.tiktokcdn.com/subtitles/en.vtt?x-expires=1800000000&x-signature=secretSig123"
		searchJSON := `{"code":200,"data":{"search_item_list":[{"aweme_info":{"aweme_id":"7717060767236902199","desc":"Cached demo","create_time":1796789100,"author":{"unique_id":"creator","nickname":"Creator"},"video":{"duration":10000,"cla_info":{"caption_infos":[{"language_code":"en","lang":"eng-US","caption_format":"webvtt","url":"` + captionURL + `"}]}},"statistics":{"play_count":100,"digg_count":10,"comment_count":1,"share_count":1,"collect_count":2}}}]}}`
		htmlCalls := 0
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "www.tiktok.com" {
				htmlCalls++
				return httpTextResponse(http.StatusInternalServerError, "text/plain", "should not fetch html"), nil
			}
			return httpTextResponse(http.StatusOK, "text/vtt", "WEBVTT\n\n00:00.000 --> 00:02.000\nFrom cached search track\n"), nil
		}, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", searchJSON), nil
		})

		sRes, _, sErr := svc.Search(context.Background(), SearchRequest{Platform: "tt", Query: "demo"}, nil)
		require.Nil(t, sErr)
		require.Len(t, sRes.Items, 1)

		tRes, _, tErr := svc.Transcript(context.Background(), TranscriptRequest{URL: "https://www.tiktok.com/@creator/video/7717060767236902199"}, nil)
		require.Nil(t, tErr)
		assert.Equal(t, 0, htmlCalls)
		assert.Equal(t, SourceTierWebDirect, tRes.SourceTier)
		assert.Equal(t, 0.0, tRes.CostUSD)
		assert.Equal(t, "From cached search track", tRes.OpeningText)
	})

	t.Run("reddit direct JSON is zero-cost and falls back to managed upstream on 403", func(t *testing.T) {
		rdListing := `{"data":{"children":[{"kind":"t3","data":{"id":"abc12","title":"Gemini AI trick","author":"redditor","permalink":"/r/GeminiAI/comments/abc12/gemini_ai_trick/","score":420,"num_comments":35,"created_utc":1796789100}}]}}`
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			assert.Contains(t, r.URL.Path, "/r/GeminiAI/top.json")
			assert.Equal(t, "week", r.URL.Query().Get("t"))
			return httpTextResponse(http.StatusOK, "application/json", rdListing), nil
		}, nil)
		charge, events, _ := noopCharge()
		res, _, err := svc.Search(context.Background(), SearchRequest{Platform: "rd", Query: "r/GeminiAI", Range: "7d"}, charge)
		require.Nil(t, err)
		assert.Empty(t, *events)
		assert.Equal(t, 0.0, res.CostUSD)
		require.Len(t, res.Items, 1)
		assert.Nil(t, res.Items[0].Views)

		managedRD := `{"code":200,"data":{"posts":[{"id":"rd99","title":"Fallback post","author":"u1","score":99,"num_comments":10,"created_utc":1796789100}]}}`
		fbSvc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusForbidden, "text/html", "blocked"), nil
		}, func(r *http.Request) (*http.Response, error) {
			assert.Contains(t, r.URL.Path, "fetch_dynamic_search")
			return httpTextResponse(http.StatusOK, "application/json", managedRD), nil
		})
		fbCharge, fbEvents, _ := noopCharge()
		fbRes, _, fbErr := fbSvc.Search(context.Background(), SearchRequest{Platform: "rd", Query: "Gemini"}, fbCharge)
		require.Nil(t, fbErr)
		assert.Equal(t, []string{"reserve:reddit-search", "commit:reddit-search"}, *fbEvents)
		require.Len(t, fbRes.Items, 1)
		assert.InDelta(t, 0.002857, fbRes.CostUSD, 1e-6)

		// HTTP 200 anti-bot HTML interstitial on reddit.com must NOT return empty items at $0; falls back to managed upstream.
		htmlBlockSvc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "text/html", "<html>please complete the security check</html>"), nil
		}, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", managedRD), nil
		})
		htmlCharge, htmlEvents, _ := noopCharge()
		htmlRes, _, htmlErr := htmlBlockSvc.Search(context.Background(), SearchRequest{Platform: "rd", Query: "Gemini"}, htmlCharge)
		require.Nil(t, htmlErr)
		assert.Equal(t, []string{"reserve:reddit-search", "commit:reddit-search"}, *htmlEvents)
		require.Len(t, htmlRes.Items, 1)

		// HTTP 200 anti-bot HTML interstitial on reddit comments JSON must return ErrCodeUpstreamBlocked.
		rdComSvc := newTestService(func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "text/html", "<html>please complete the security check</html>"), nil
		}, nil)
		_, _, rdComErr := rdComSvc.Comments(context.Background(), CommentsRequest{URL: "https://www.reddit.com/r/GeminiAI/comments/abc12/gemini_ai_trick/", Top: 6}, nil)
		require.NotNil(t, rdComErr)
		assert.Equal(t, ErrCodeUpstreamBlocked, rdComErr.Code)
	})

	t.Run("SanitizeText scrubs sk- keys bearer tokens cookies and signed urls", func(t *testing.T) {
		dirty := "auth sk-abcdef123456 Bearer secret_tok_99\nCookie: sessionid=xyz\nurl=https://cdn.tiktokcdn.com/v.mp4?x-signature=abc&x-expires=999"
		clean := SanitizeText(dirty)
		assert.NotContains(t, clean, "sk-abcdef123456")
		assert.NotContains(t, clean, "secret_tok_99")
		assert.NotContains(t, clean, "sessionid=xyz")
		assert.NotContains(t, clean, "x-signature=abc")
		assert.Contains(t, clean, "[PRIVATE_MEDIA_URL]")
	})
}

func mustJSONQuote(s string) string {
	b, _ := common.Marshal(s)
	return string(b)
}

func TestDefaultResolveUpstreamModelScoping(t *testing.T) {
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	prevMaster := common.IsMasterNode
	prevMem, prevRedis := common.MemoryCacheEnabled, common.RedisEnabled
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.Log{}))

	model.DB = db
	model.InitLogDB()
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	t.Cleanup(func() {
		_ = sqlDB.Close()
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.IsMasterNode = prevMaster
		common.MemoryCacheEnabled = prevMem
		common.RedisEnabled = prevRedis
	})

	narrowURL := "https://narrow.example.invalid"
	fullURL := "https://full.example.invalid"
	toolURL := "https://tttool.example.invalid"

	narrowCh := model.Channel{
		Name:    "narrow-account-monitor",
		Type:    constant.ChannelTypeAdvancedCustom,
		Status:  common.ChannelStatusEnabled,
		Group:   "social-data-tikhub",
		Models:  "x-user,x-posts,tiktok-user,tiktok-posts",
		BaseURL: &narrowURL,
		Key:     "narrow-key",
	}
	fullCh := model.Channel{
		Name:          "full-youtube-research",
		Type:          constant.ChannelTypeAdvancedCustom,
		Status:        common.ChannelStatusEnabled,
		Group:         "social-data-tikhub",
		Models:        "youtube-user,youtube-posts,tiktok-comments",
		BaseURL:       &fullURL,
		Key:           "full-key",
		OtherSettings: `{"advanced_custom":{"routes":[{"models":["youtube-user"],"upstream_path":"/api/v1/youtube/web/get_channel_info"}]}}`,
	}
	ttToolCh := model.Channel{
		Name:    "tiktok-tool-only",
		Type:    constant.ChannelTypeAdvancedCustom,
		Status:  common.ChannelStatusEnabled,
		Group:   "tiktok-tool",
		Models:  "tiktok-video",
		BaseURL: &toolURL,
		Key:     "tool-key",
	}
	require.NoError(t, db.Create(&narrowCh).Error)
	require.NoError(t, db.Create(&fullCh).Error)
	require.NoError(t, db.Create(&ttToolCh).Error)
	require.NoError(t, narrowCh.AddAbilities(nil))
	require.NoError(t, fullCh.AddAbilities(nil))

	svc := NewService()
	svc.Config.DataGroup = "social-data-tikhub"
	svc.Config.UpstreamBaseURL = ""
	svc.Config.UpstreamAPIKey = ""
	t.Setenv("TIKTOK_TOOL_CHANNEL_ID", "3")

	// Unmatched models must NOT spill onto narrowed DataGroup channels or TIKTOK_TOOL_CHANNEL_ID.
	for _, blockedHint := range []string{"douyin-search", "tiktok-search", "youtube-search"} {
		_, rErr := svc.defaultResolveUpstream(blockedHint)
		require.Error(t, rErr, "expected rejection for unconfigured hint %s", blockedHint)
	}

	// Secondary endpoint hint "youtube-channel-id" resolves the YouTube channel WITHOUT colliding with youtube-user's PathOverride.
	ytResolved, rErr := svc.defaultResolveUpstream("youtube-channel-id")
	require.NoError(t, rErr)
	assert.Equal(t, fullURL, ytResolved.BaseURL)
	assert.Equal(t, "", ytResolved.PathOverride)

	// Narrowed tiktok-posts channel resolves on DataGroup.
	ttPosts, rErr := svc.defaultResolveUpstream("tiktok-posts")
	require.NoError(t, rErr)
	assert.Equal(t, narrowURL, ttPosts.BaseURL)

	// TIKTOK_TOOL_CHANNEL_ID resolves ONLY tiktok-video (and only when ch declares tiktok-video).
	ttVideo, rErr := svc.defaultResolveUpstream("tiktok-video")
	require.NoError(t, rErr)
	assert.Equal(t, toolURL, ttVideo.BaseURL)

	// Negative case: dropping tiktok-video from TIKTOK_TOOL_CHANNEL_ID.Models must reject tiktok-video.
	require.NoError(t, db.Model(&ttToolCh).Update("models", "tiktok-user").Error)
	_, rErr = svc.defaultResolveUpstream("tiktok-video")
	require.Error(t, rErr)

	// Default group fallback: live-style channel in "default,auto" resolves instagram/tiktok/youtube/x models and comments alias.
	defaultURL := "https://default-social.example.invalid"
	defaultCh := model.Channel{
		Name:    "default-social-data",
		Type:    constant.ChannelTypeAdvancedCustom,
		Status:  common.ChannelStatusEnabled,
		Group:   "default,auto",
		Models:  "tiktok-search,tiktok-video,youtube-search,youtube-video,x-search,instagram-search,instagram-posts",
		BaseURL: &defaultURL,
		Key:     "default-social-key",
	}
	require.NoError(t, db.Create(&defaultCh).Error)
	require.NoError(t, defaultCh.AddAbilities(nil))

	for _, hint := range []string{"tiktok-search", "youtube-search", "x-search", "instagram-search", "instagram-posts"} {
		resolved, resErr := svc.defaultResolveUpstream(hint)
		require.NoError(t, resErr, "expected default group resolution for %s", hint)
		assert.Equal(t, defaultURL, resolved.BaseURL)
	}
	for _, hint := range []string{"tiktok-comments", "youtube-comments"} {
		resolved, resErr := svc.defaultResolveUpstream(hint)
		require.NoError(t, resErr, "expected DataGroup priority resolution for %s", hint)
		assert.Equal(t, fullURL, resolved.BaseURL)
	}
	for _, missingHint := range []string{"douyin-search", "xiaohongshu-search"} {
		_, resErr := svc.defaultResolveUpstream(missingHint)
		require.Error(t, resErr, "expected unconfigured hint %s not to spill onto default channel", missingHint)
	}

	// Without a dedicated DataGroup, comments hints alias via tiktok-video/youtube-video on default,auto,
	// while empty modelHint must NOT match arbitrary fallback-group channels.
	svc.Config.DataGroup = ""
	for _, hint := range []string{"tiktok-comments", "youtube-comments"} {
		resolved, resErr := svc.defaultResolveUpstream(hint)
		require.NoError(t, resErr, "expected default group alias resolution for %s", hint)
		assert.Equal(t, defaultURL, resolved.BaseURL)
	}
	_, emptyHintErr := svc.defaultResolveUpstream("")
	require.Error(t, emptyHintErr, "empty modelHint must not match fallback default/auto group channels")
}

func TestInstagramSearchAndChannel(t *testing.T) {
	igSearchJSON := `{"code":200,"data":{"items":[{"pk":"33445566","code":"C9abcDEF","caption":{"text":"AI creator breakdown"},"user":{"username":"ig.builder","full_name":"IG Builder"},"like_count":150,"comment_count":20,"taken_at":1796789100}]}}`
	igPostsJSON := `{"code":200,"data":{"items":[{"pk":"998877","code":"D1xyz","caption":{"text":"Deep dive"},"user":{"username":"ig.builder"},"play_count":12000,"like_count":400,"comment_count":25,"taken_at":1796789200}]}}`
	svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "general_search") {
			assert.Equal(t, "ai agents", r.URL.Query().Get("query"))
			return httpTextResponse(http.StatusOK, "application/json", igSearchJSON), nil
		}
		assert.Equal(t, "ig.builder", r.URL.Query().Get("username"))
		return httpTextResponse(http.StatusOK, "application/json", igPostsJSON), nil
	})

	searchRes, preview, sErr := svc.Search(context.Background(), SearchRequest{Platform: "ig", Query: "ai agents", Limit: 5}, nil)
	require.Nil(t, preview)
	require.Nil(t, sErr)
	require.Len(t, searchRes.Items, 1)
	assert.Equal(t, PlatformInstagram, searchRes.Platform)
	assert.Equal(t, "https://www.instagram.com/p/C9abcDEF/", searchRes.Items[0].URL)
	assert.Nil(t, searchRes.Items[0].Views)
	assert.NotEmpty(t, searchRes.Warnings)

	_, dryRes, dErr := svc.Search(context.Background(), SearchRequest{Platform: "ig", Query: "ai agents", DryRun: true}, nil)
	require.Nil(t, dErr)
	require.NotNil(t, dryRes)
	assert.Equal(t, PlannedChannelManagedDataAPI, dryRes.PlannedChannel)

	chRes, chPreview, cErr := svc.Channel(context.Background(), ChannelRequest{Platform: "ig", Handle: "@ig.builder", Limit: 5}, nil)
	require.Nil(t, chPreview)
	require.Nil(t, cErr)
	require.Len(t, chRes.Items, 1)
	assert.NotNil(t, chRes.Items[0].Views)
	assert.EqualValues(t, 12000, *chRes.Items[0].Views)
}

func TestWeChatChannelsDecryptReaderAndContentRange(t *testing.T) {
	const testKey uint64 = 817934433
	plain := make([]byte, int(WeChatChannelsEncryptedHeadBytes)+8192)
	copy(plain, []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00})
	for i := 16; i < len(plain); i++ {
		plain[i] = byte((i*31 + 7) & 0xff)
	}

	fullKeystream := WeChatChannelsKeystream(testKey, 0, WeChatChannelsEncryptedHeadBytes)
	require.Len(t, fullKeystream, int(WeChatChannelsEncryptedHeadBytes))
	encrypted := append([]byte(nil), plain...)
	for i := range int(WeChatChannelsEncryptedHeadBytes) {
		encrypted[i] ^= fullKeystream[i]
	}
	assert.NotEqual(t, plain[:16], encrypted[:16])

	// Full stream read.
	gotFull, err := io.ReadAll(NewOffsetDecryptReader(bytes.NewReader(encrypted), testKey, 0))
	require.NoError(t, err)
	assert.Equal(t, plain, gotFull)

	// Small file (< 128 KiB) with chunked reads crossing multiple blocks.
	smallPlain := plain[:4096]
	smallEnc := encrypted[:4096]
	smallReader := NewOffsetDecryptReader(bytes.NewReader(smallEnc), testKey, 0)
	var smallOut bytes.Buffer
	buf := make([]byte, 333)
	for {
		n, readErr := smallReader.Read(buf)
		if n > 0 {
			smallOut.Write(buf[:n])
		}
		if readErr == io.EOF {
			break
		}
		require.NoError(t, readErr)
	}
	assert.Equal(t, smallPlain, smallOut.Bytes())

	// Partial range offsets: mid-head, straddling 131072, and past-head plaintext.
	for _, tc := range []struct {
		name  string
		start int64
		end   int64
	}{
		{"mid_head", 100, 2000},
		{"straddle_boundary", 131070, 132500},
		{"exact_boundary", 131072, 134000},
		{"past_boundary", 135000, int64(len(plain))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sliceEnc := encrypted[tc.start:tc.end]
			r := NewOffsetDecryptReader(bytes.NewReader(sliceEnc), testKey, tc.start)
			got, readErr := io.ReadAll(r)
			require.NoError(t, readErr)
			assert.Equal(t, plain[tc.start:tc.end], got)
		})
	}

	// Content-Range & Single-Byte Range parser validation.
	rangeCases := []struct {
		header   string
		want     int64
		wantEnd  int64
		wantTot  int64
		hasTotal bool
		ok       bool
	}{
		{"bytes 0-99/1000", 0, 99, 1000, true, true},
		{"bytes 100-199/*", 100, 199, 0, false, true},
		{"BYTES 131070-135000/200000", 131070, 135000, 200000, true, true},
		{"", 0, 0, 0, false, false},
		{"items 0-10/20", 0, 0, 0, false, false},
		{"bytes -10/100", 0, 0, 0, false, false},
		{"bytes +1-10/100", 0, 0, 0, false, false},
		{"bytes 20-10/100", 0, 0, 0, false, false},
		{"bytes 0-100/100", 0, 0, 0, false, false},
		{"bytes */100", 0, 0, 0, false, false},
	}
	for _, rc := range rangeCases {
		got, ok := ParseContentRangeStart(rc.header)
		assert.Equal(t, rc.ok, ok, rc.header)
		s, e, tot, hasTot, fullOK := ParseContentRange(rc.header)
		assert.Equal(t, rc.ok, fullOK, rc.header)
		if rc.ok {
			assert.Equal(t, rc.want, got, rc.header)
			assert.Equal(t, rc.want, s, rc.header)
			assert.Equal(t, rc.wantEnd, e, rc.header)
			assert.Equal(t, rc.hasTotal, hasTot, rc.header)
			assert.Equal(t, rc.wantTot, tot, rc.header)
		}
	}

	singleRangeCases := []struct {
		header string
		start  int64
		end    int64
		hasEnd bool
		ok     bool
	}{
		{"bytes=100-132000", 100, 132000, true, true},
		{"bytes=0-1000", 0, 1000, true, true},
		{"bytes=100-", 100, 0, false, true},
		{"BYTES=131072-", 131072, 0, false, true},
		{"bytes=-500", 0, 0, false, false},
		{"bytes=100-50", 0, 0, false, false},
		{"bytes=0-10, 20-30", 0, 0, false, false},
		{"bytes=+10-20", 0, 0, false, false},
		{"items=0-10", 0, 0, false, false},
		{"", 0, 0, false, false},
	}
	for _, sc := range singleRangeCases {
		s, e, hasEnd, ok := ParseSingleByteRange(sc.header)
		assert.Equal(t, sc.ok, ok, sc.header)
		if sc.ok {
			assert.Equal(t, sc.start, s, sc.header)
			assert.Equal(t, sc.end, e, sc.header)
			assert.Equal(t, sc.hasEnd, hasEnd, sc.header)
		}
	}
}

func TestWeChatChannelsURLAndHostValidation(t *testing.T) {
	parsed, err := ParseTargetURL("http://weixin.qq.com/sph/APtsHSVBEW/")
	require.Nil(t, err)
	assert.Equal(t, PlatformWeChatChannels, parsed.Platform)
	assert.Equal(t, "APtsHSVBEW", parsed.VideoID)
	assert.Equal(t, "https://weixin.qq.com/sph/APtsHSVBEW", parsed.URL)

	for _, bad := range []string{
		"https://weixin.qq.com/other/123",
		"https://evil.weixin.qq.com/sph/APtsHSVBEW",
		"https://weixin.qq.com/sph/ab",
	} {
		_, rErr := ParseTargetURL(bad)
		require.NotNil(t, rErr, bad)
	}

	for _, allowed := range []string{"wxapp.tc.qq.com", "finder.video.qq.com", "shzjwxsns.video.qq.com"} {
		assert.True(t, IsWeChatChannelsMediaHostAllowed(allowed), allowed)
	}
	for _, blocked := range []string{"evil.com", "wxapp.tc.qq.com.evil.com", "127.0.0.1", "localhost", ""} {
		assert.False(t, IsWeChatChannelsMediaHostAllowed(blocked), blocked)
	}
}

func TestResearchVideoWeChatChannels(t *testing.T) {
	const liveShapePayload = `{
		"code": 200,
		"data": {
			"id": "15071958256936099184",
			"username": "v2_creator_handle@finder",
			"nickname": "Creator Display",
			"createtime": 1796717435,
			"likeCount": 29,
			"commentCount": 5,
			"forwardCount": 9,
			"favCount": 54,
			"objectDesc": {
				"description": "Demo video sk-secret-should-scrub",
				"mediaType": 4,
				"media": [{
					"mediaType": 4,
					"url": "http://wxapp.tc.qq.com/251/20302/stodownload?encfilekey=abc",
					"urlToken": "&token=tok123",
					"decodeKey": "817934433",
					"coverUrl": "https://wxapp.tc.qq.com/251/20304/stodownload?encfilekey=cov",
					"coverUrlToken": "&token=covtok",
					"width": 1080,
					"height": 1920,
					"fileSize": 25255519,
					"videoPlayLen": 13,
					"spec": [
						{"fileFormat": "xWR113", "width": 720, "height": 1280, "codingFormat": "h264", "videoBitrate": 926, "levelOrder": 300, "bypass": "{\"size_ps\":1655583;\"grade\":3}"},
						{"fileFormat": "xWR111", "width": 720, "height": 1280, "codingFormat": "h264", "videoBitrate": 1609, "levelOrder": 100, "bypass": "{\"size_ps\":2772196;\"grade\":1}"}
					]
				}]
			}
		}
	}`

	var upstreamCalls int
	var lastReqBody string
	var chargeCalls, commitCalls, refundCalls int
	var lastCommittedUSD float64
	mockCharge := func(_ context.Context, modelLabel string, est float64) (ChargeCommitFunc, ChargeRefundFunc, error) {
		chargeCalls++
		assert.Equal(t, "wechat-channels-video", modelLabel)
		assert.InDelta(t, 0.01, est, 1e-6)
		return func(actual float64) error {
			commitCalls++
			lastCommittedUSD = actual
			return nil
		}, func() { refundCalls++ }, nil
	}

	svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		upstreamCalls++
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/api/v1/wechat_channels/v2/fetch_video_detail", r.URL.Path)
		rawBody, _ := io.ReadAll(r.Body)
		lastReqBody = string(rawBody)
		return httpTextResponse(http.StatusOK, "application/json", liveShapePayload), nil
	})

	// 1. Dry-run returns $0.01 estimate with zero upstream calls and zero charges.
	_, dryPreview, dErr := svc.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW", DryRun: true}, mockCharge)
	require.Nil(t, dErr)
	require.NotNil(t, dryPreview)
	assert.True(t, dryPreview.DryRun)
	assert.Equal(t, "research.video", dryPreview.Action)
	assert.Equal(t, PlatformWeChatChannels, dryPreview.Platform)
	assert.True(t, dryPreview.RequiresPayment)
	assert.InDelta(t, 0.01, dryPreview.EstimatedMaxCostUSD, 1e-6)
	assert.Equal(t, 0, upstreamCalls)
	assert.Equal(t, 0, chargeCalls)

	// 2. Highest quality picks xWR111, preserves 64-bit ID, scrubs sk- text, and settles $0.01.
	res, preview, vErr := svc.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, mockCharge)
	require.Nil(t, preview)
	require.Nil(t, vErr)
	require.NotNil(t, res)
	assert.Equal(t, 1, upstreamCalls)
	assert.Equal(t, 1, commitCalls)
	assert.Equal(t, 0, refundCalls)
	assert.InDelta(t, 0.01, lastCommittedUSD, 1e-6)
	assert.Equal(t, "15071958256936099184", res.ID)
	assert.Equal(t, "xWR111", res.SelectedQuality)
	assert.NotContains(t, res.Description, "sk-secret-should-scrub")
	assert.Contains(t, lastReqBody, `"share_url":"https://weixin.qq.com/sph/APtsHSVBEW"`)
	assert.Contains(t, lastReqBody, `"raw":true`)
	require.Len(t, res.Variants, 3)
	assert.Equal(t, "xWR111", res.Variants[0].Spec)
	assert.Equal(t, "xWR113", res.Variants[1].Spec)
	assert.Equal(t, "default", res.Variants[2].Spec)
	require.NotNil(t, res.Variants[0].FileSizeBytes)
	assert.EqualValues(t, 2772196, *res.Variants[0].FileSizeBytes)
	parsedFlagged, _ := url.Parse(res.Selected.UpstreamURL)
	assert.Equal(t, "xWR111", parsedFlagged.Query().Get("X-snsvideoflag"))
	parsedDef, _ := url.Parse(res.Variants[2].UpstreamURL)
	assert.Empty(t, parsedDef.Query().Get("X-snsvideoflag"))

	// 3. Fallback objects[0] shape + unknown spec warning fallback.
	objectsWrapped := strings.Replace(liveShapePayload, `"data": {`, `"data": {"objects": [{`, 1)
	objectsWrapped = strings.TrimSuffix(strings.TrimSpace(objectsWrapped), "}") + `]}`
	svcFallback := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusOK, "application/json", objectsWrapped), nil
	})
	res2, _, vErr2 := svcFallback.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW", Quality: "xWR999"}, mockCharge)
	require.Nil(t, vErr2)
	assert.Equal(t, "xWR111", res2.SelectedQuality)
	assert.NotEmpty(t, res2.Warnings)

	// 4. Non-video mediaType=2 refunds cleanly.
	photoPayload := strings.ReplaceAll(liveShapePayload, `"mediaType": 4`, `"mediaType": 2`)
	svcPhoto := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusOK, "application/json", photoPayload), nil
	})
	_, _, photoErr := svcPhoto.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, mockCharge)
	require.NotNil(t, photoErr)
	assert.Equal(t, http.StatusBadRequest, photoErr.HTTPStatus)
	assert.Equal(t, 1, refundCalls)

	// 5. Upstream timeout on paid POST does NOT retry and refunds once.
	timeoutCalls := 0
	svcTimeout := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		timeoutCalls++
		return nil, context.DeadlineExceeded
	})
	_, _, toErr := svcTimeout.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, mockCharge)
	require.NotNil(t, toErr)
	assert.Equal(t, 1, timeoutCalls)
	assert.Equal(t, 2, refundCalls)

	// 6. Disallowed CDN host fails closed and refunds.
	evilPayload := strings.ReplaceAll(liveShapePayload, "http://wxapp.tc.qq.com", "https://evil.example.com")
	svcEvil := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusOK, "application/json", evilPayload), nil
	})
	_, _, evilErr := svcEvil.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, mockCharge)
	require.NotNil(t, evilErr)
	assert.Equal(t, http.StatusBadGateway, evilErr.HTTPStatus)
	assert.Equal(t, 3, refundCalls)
}

func TestMultiPlatformVideoURLsHostAllowlistsAndReferers(t *testing.T) {
	type parseCase struct {
		name     string
		raw      string
		wantPlat string
		wantKind string
		wantID   string
		wantURL  string
		short    bool
		wantPage int
		wantErr  string
	}
	cases := []parseCase{
		{"tiktok_long", "https://www.tiktok.com/@creator/video/7717060767236902158", PlatformTikTok, "video", "7717060767236902158", "https://www.tiktok.com/@creator/video/7717060767236902158", false, 0, ""},
		{"tiktok_photo", "https://www.tiktok.com/@creator/photo/7717060767236902158", PlatformTikTok, "photo", "7717060767236902158", "https://www.tiktok.com/@creator/photo/7717060767236902158", false, 0, ""},
		{"tiktok_short", "https://vt.tiktok.com/ZSNk123/", PlatformTikTok, "video", "", "https://vt.tiktok.com/ZSNk123/", true, 0, ""},
		{"douyin_video", "https://www.douyin.com/video/7717150431624957210", PlatformDouyin, "video", "7717150431624957210", "https://www.douyin.com/video/7717150431624957210", false, 0, ""},
		{"douyin_ies", "https://www.iesdouyin.com/share/video/7717150431624957211/?region=CN", PlatformDouyin, "video", "7717150431624957211", "https://www.douyin.com/video/7717150431624957211", false, 0, ""},
		{"douyin_modal", "https://www.douyin.com/jingxuan?modal_id=7717150431624957212", PlatformDouyin, "video", "7717150431624957212", "https://www.douyin.com/video/7717150431624957212", false, 0, ""},
		{"douyin_short", "https://v.douyin.com/L4FJNR3/", PlatformDouyin, "video", "", "https://v.douyin.com/L4FJNR3/", true, 0, ""},
		{"xhs_explore", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308?xsec_token=abc", PlatformXiaohongshu, "video", "697c0eee000000000a03c308", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308", false, 0, ""},
		{"xhs_discovery", "https://www.xiaohongshu.com/discovery/item/697c0eee000000000a03c309", PlatformXiaohongshu, "video", "697c0eee000000000a03c309", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c309", false, 0, ""},
		{"xhs_short", "https://xhslink.com/o/697c0eeeabc", PlatformXiaohongshu, "video", "", "https://xhslink.com/o/697c0eeeabc", true, 0, ""},
		{"xhs_short_cn", "https://xhslink.cn/a/xyz123", PlatformXiaohongshu, "video", "", "https://xhslink.cn/a/xyz123", true, 0, ""},
		{"kuaishou_short_video", "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iac", PlatformKuaishou, "video", "3xhpk3xcf6e4iac", "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iac", false, 0, ""},
		{"kuaishou_fw", "https://c.kuaishou.com/fw/photo/3xhpk3xcf6e4iac", PlatformKuaishou, "video", "3xhpk3xcf6e4iac", "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iac", false, 0, ""},
		{"kuaishou_short", "https://v.kuaishou.com/GK1234", PlatformKuaishou, "video", "", "https://v.kuaishou.com/GK1234", true, 0, ""},
		{"kuaishou_f", "https://www.kuaishou.com/f/X-abc123", PlatformKuaishou, "video", "", "https://www.kuaishou.com/f/X-abc123", true, 0, ""},
		{"ig_reel", "https://www.instagram.com/reel/DUajw4YkorV/", PlatformInstagram, "video", "DUajw4YkorV", "https://www.instagram.com/reel/DUajw4YkorV/", false, 0, ""},
		{"ig_post_user", "https://www.instagram.com/some.creator/p/C9abcDEF/", PlatformInstagram, "video", "C9abcDEF", "https://www.instagram.com/p/C9abcDEF/", false, 0, ""},
		{"x_status", "https://x.com/elonmusk/status/1808168603721650364", PlatformX, "video", "1808168603721650364", "https://x.com/i/status/1808168603721650364", false, 0, ""},
		{"twitter_web", "https://twitter.com/i/web/status/1808168603721650365", PlatformX, "video", "1808168603721650365", "https://x.com/i/status/1808168603721650365", false, 0, ""},
		{"bili_bv", "https://www.bilibili.com/video/BV1xx411c7XD", PlatformBilibili, "video", "BV1xx411c7XD", "https://www.bilibili.com/video/BV1xx411c7XD", false, 1, ""},
		{"bili_bv_p2", "https://www.bilibili.com/video/BV1xx411c7XD/?p=2", PlatformBilibili, "video", "BV1xx411c7XD", "https://www.bilibili.com/video/BV1xx411c7XD?p=2", false, 2, ""},
		{"bili_av", "https://www.bilibili.com/video/AV170001", PlatformBilibili, "video", "av170001", "https://www.bilibili.com/video/av170001", false, 1, ""},
		{"bili_short", "https://b23.tv/abc123", PlatformBilibili, "video", "", "https://b23.tv/abc123", true, 0, ""},
		{"bili_bad_p", "https://www.bilibili.com/video/BV1xx411c7XD?p=0", "", "", "", "", false, 0, ErrCodeInvalidRequest},
		{"reject_userinfo", "https://user:pass@www.douyin.com/video/7717150431624957210", "", "", "", "", false, 0, ErrCodeInvalidRequest},
		{"reject_scheme", "ftp://www.douyin.com/video/7717150431624957210", "", "", "", "", false, 0, ErrCodeInvalidRequest},
		{"reject_unknown", "https://vimeo.com/123456789", "", "", "", "", false, 0, ErrCodeUnsupportedPlatform},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, rErr := ParseTargetURL(tc.raw)
			if tc.wantErr != "" {
				require.NotNil(t, rErr)
				assert.Equal(t, tc.wantErr, rErr.Code)
				return
			}
			require.Nil(t, rErr)
			assert.Equal(t, tc.wantPlat, got.Platform)
			assert.Equal(t, tc.wantKind, got.Kind)
			assert.Equal(t, tc.wantID, got.VideoID)
			assert.Equal(t, tc.wantURL, got.URL)
			assert.Equal(t, tc.short, got.IsShort)
			assert.Equal(t, tc.wantPage, got.Page)
		})
	}

	// Xiaohongshu xsec_token extraction & validation guards (never leaked into canonical URL).
	xhsTokenCases := []struct {
		name      string
		rawURL    string
		wantToken string
		wantShort bool
	}{
		{"explore_with_token", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308?xsec_token=%20ABtok_123%20", "ABtok_123", false},
		{"profile_with_token", "https://www.xiaohongshu.com/user/profile/5f123abc/697c0eee000000000a03c308?xsec_token=ProfTok", "ProfTok", false},
		{"short_link_ignores_token", "https://xhslink.com/o/697c0eeeabc?xsec_token=ShouldNotForward", "", true},
		{"overlong_token_dropped", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308?xsec_token=" + strings.Repeat("a", 257), "", false},
		{"control_char_token_dropped", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308?xsec_token=bad%00tok", "", false},
		{"internal_nbsp_token_dropped", "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308?xsec_token=bad%C2%A0tok", "", false},
	}
	for _, tc := range xhsTokenCases {
		t.Run("xhs_token_"+tc.name, func(t *testing.T) {
			got, rErr := ParseTargetURL(tc.rawURL)
			require.Nil(t, rErr)
			assert.Equal(t, tc.wantToken, got.XsecToken)
			assert.Equal(t, tc.wantShort, got.IsShort)
			assert.NotContains(t, got.URL, "xsec_token")
		})
	}

	// Short link resolution for Douyin & Bilibili (happy path + off-domain rejection).
	resolveSvc := newTestService(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "v.douyin.com":
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://www.iesdouyin.com/share/video/7717150431624957210/"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "b23.tv":
			if strings.Contains(r.URL.Path, "evil") {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://evil.example.com/phish"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://www.bilibili.com/video/BV1xx411c7XD?p=2"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		default:
			return httpTextResponse(http.StatusNotFound, "text/plain", "nope"), nil
		}
	}, nil)

	dyResolved, dyErr := resolveSvc.ResolveTargetURL(context.Background(), "https://v.douyin.com/L4FJNR3/")
	require.Nil(t, dyErr)
	assert.Equal(t, PlatformDouyin, dyResolved.Platform)
	assert.Equal(t, "7717150431624957210", dyResolved.VideoID)
	assert.False(t, dyResolved.IsShort)

	biliResolved, biliErr := resolveSvc.ResolveTargetURL(context.Background(), "https://b23.tv/abc123")
	require.Nil(t, biliErr)
	assert.Equal(t, PlatformBilibili, biliResolved.Platform)
	assert.Equal(t, "BV1xx411c7XD", biliResolved.VideoID)
	assert.Equal(t, 2, biliResolved.Page)

	_, evilRedirErr := resolveSvc.ResolveTargetURL(context.Background(), "https://b23.tv/evil")
	require.NotNil(t, evilRedirErr)
	assert.Equal(t, ErrCodeInvalidRequest, evilRedirErr.Code)

	// Per-platform CDN media allowlists & Referer requirements.
	allowCases := []struct {
		platform string
		allowed  []string
		blocked  []string
		referer  string
	}{
		{PlatformWeChatChannels, []string{"wxapp.tc.qq.com", "finder.video.qq.com", "cdn.video.qq.com"}, []string{"v26.douyinvod.com", "evil.com"}, ""},
		{PlatformTikTok, []string{"v16-webapp-prime.tiktokcdn.com", "v19.byteoversea.com"}, []string{"wxapp.tc.qq.com", "tiktokcdn.com"}, "https://www.tiktok.com/"},
		{PlatformDouyin, []string{"v26-web.douyinvod.com", "v3-dy.ixigua.com", "aweme.snssdk.com"}, []string{"v16.tiktokcdn.com", "douyinvod.com"}, "https://www.douyin.com/"},
		{PlatformXiaohongshu, []string{"ns-video-qn.xhscdn.com", "sns-video-bd.xhscdn.net", "sns-v11.rednotecdn.com"}, []string{"v26.douyinvod.com", "xhscdn.com", "rednotecdn.com"}, "https://www.xiaohongshu.com/"},
		{PlatformKuaishou, []string{"txmov2.a.kwimgs.com", "v2.kwaicdn.com"}, []string{"v26.douyinvod.com", "kwimgs.com"}, "https://www.kuaishou.com/"},
		{PlatformInstagram, []string{"scontent-lax3-1.cdninstagram.com", "video-lax3-1.xx.fbcdn.net"}, []string{"pbs.twimg.com", "cdninstagram.com"}, "https://www.instagram.com/"},
		{PlatformX, []string{"video.twimg.com", "pbs.twimg.com", "ton.twimg.com"}, []string{"scontent.cdninstagram.com", "twimg.com"}, ""},
		{PlatformBilibili, []string{"upos-sz-mirrorcos.bilivideo.com", "upos-hz-mirrorakam.akamaized.net", "i0.hdslb.com"}, []string{"evil.akamaized.net", "upos-.akamaized.net", "bilivideo.com"}, "https://www.bilibili.com/"},
	}
	for _, ac := range allowCases {
		for _, host := range ac.allowed {
			assert.True(t, IsVideoMediaHostAllowed(ac.platform, host), "%s should allow %s", ac.platform, host)
		}
		for _, host := range ac.blocked {
			assert.False(t, IsVideoMediaHostAllowed(ac.platform, host), "%s should block %s", ac.platform, host)
		}
		assert.Equal(t, ac.referer, VideoMediaReferer(ac.platform))
	}
	assert.False(t, IsVideoMediaHostAllowed("youtube", "rr1.googlevideo.com"))
}

func TestResearchVideoSevenNewPlatforms(t *testing.T) {
	t.Run("tiktok short resolve multi-bitrate and photo rejections", func(t *testing.T) {
		payload := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902158","desc":"TT video","create_time":1796717435,"author":{"unique_id":"ttcreator","nickname":"TT Creator"},"video":{"duration":14500,"width":720,"height":1280,"origin_cover":{"url_list":["https://p16.tiktokcdn.com/cover.jpg"]},"play_addr":{"data_size":1000,"url_list":["https://v16.tiktokcdn.com/default.mp4"]},"bit_rate":[{"gear_name":"normal_720_0","bit_rate":1200000,"play_addr":{"width":720,"height":1280,"data_size":2000,"url_list":["https://v16.tiktokcdn.com/720.mp4"]}},{"gear_name":"normal_1080_0","bit_rate":2400000,"play_addr":{"width":1080,"height":1920,"data_size":4000,"url_list":["https://v16.tiktokcdn.com/1080.mp4"]}}]},"statistics":{"digg_count":100,"comment_count":10,"share_count":5,"collect_count":20}}}}`
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "photoShort") {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://www.tiktok.com/@creator/photo/7717060767236902158"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://www.tiktok.com/@ttcreator/video/7717060767236902158"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "/api/v1/tiktok/app/v3/fetch_one_video", r.URL.Path)
			assert.Equal(t, "7717060767236902158", r.URL.Query().Get("aweme_id"))
			return httpTextResponse(http.StatusOK, "application/json", payload), nil
		})

		charge, events, _ := noopCharge()
		res, _, rErr := svc.Video(context.Background(), VideoRequest{URL: "https://vt.tiktok.com/videoShort/"}, charge)
		require.Nil(t, rErr)
		assert.Equal(t, PlatformTikTok, res.Platform)
		assert.Equal(t, "normal_1080_0", res.SelectedQuality)
		assert.Len(t, res.Variants, 3)
		assert.Equal(t, "default", res.Variants[2].Spec)
		assert.Equal(t, []string{"reserve:tiktok-video", "commit:tiktok-video"}, *events)

		// Pre-charge rejection for direct /photo/ URL and short-link resolved /photo/ URL.
		for _, photoURL := range []string{
			"https://www.tiktok.com/@creator/photo/7717060767236902158",
			"https://vt.tiktok.com/photoShort/",
		} {
			ch, ev, _ := noopCharge()
			_, _, pErr := svc.Video(context.Background(), VideoRequest{URL: photoURL}, ch)
			require.NotNil(t, pErr)
			assert.Equal(t, http.StatusBadRequest, pErr.HTTPStatus)
			assert.Empty(t, *ev)
		}

		// Upstream image_post_info refunds cleanly.
		svcPhoto := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902158","image_post_info":{"images":[{"display_image":{"url_list":["https://p16.tiktokcdn.com/img.jpg"]}}]}}}}`), nil
		})
		ch2, ev2, _ := noopCharge()
		_, _, imgErr := svcPhoto.Video(context.Background(), VideoRequest{URL: "https://www.tiktok.com/@creator/video/7717060767236902158"}, ch2)
		require.NotNil(t, imgErr)
		assert.Equal(t, http.StatusBadRequest, imgErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:tiktok-video", "refund:tiktok-video"}, *ev2)
	})

	t.Run("douyin direct share fallback non-watermark preference and photo refund", func(t *testing.T) {
		dyPayload := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717150431624957210","aweme_type":0,"desc":"DY demo","create_time":1796717435,"author":{"unique_id":"dy_handle","nickname":"DY Name"},"video":{"duration":12000,"width":720,"height":1280,"origin_cover":{"url_list":["https://p3.douyinpic.com/cover.jpg"]},"play_addr":{"data_size":999,"url_list":["https://aweme.snssdk.com/playwm/wm.mp4","https://v26-web.douyinvod.com/clean.mp4"]},"bit_rate":[{"gear_name":"adapt_1080","bit_rate":2000000,"play_addr":{"width":1080,"height":1920,"data_size":3000,"url_list":["https://aweme.snssdk.com/playwm/1080.mp4","https://v26-web.douyinvod.com/1080_clean.mp4"]}}]},"statistics":{"digg_count":88,"comment_count":9,"share_count":4,"collect_count":15}}}}`
		var calledPaths []string
		svc := newTestService(func(r *http.Request) (*http.Response, error) {
			// Simulate local HEAD resolution failure for short link -> falls back to share_url upstream endpoint.
			return httpTextResponse(http.StatusMethodNotAllowed, "text/plain", "head disallowed"), nil
		}, func(r *http.Request) (*http.Response, error) {
			calledPaths = append(calledPaths, r.URL.Path)
			return httpTextResponse(http.StatusOK, "application/json", dyPayload), nil
		})

		res1, _, err1 := svc.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7717150431624957210"}, nil)
		require.Nil(t, err1)
		assert.Equal(t, "/api/v1/douyin/app/v3/fetch_one_video_v3", calledPaths[0])
		assert.Equal(t, "dy_handle", res1.AuthorHandle)
		assert.Equal(t, "dy_handle", res1.AuthorChannelID)
		assert.Equal(t, "https://v26-web.douyinvod.com/1080_clean.mp4", res1.Selected.UpstreamURL)
		assert.NotContains(t, res1.Variants[1].UpstreamURL, "/playwm/")

		svcSecUID := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", strings.Replace(dyPayload, `"author":{"unique_id":"dy_handle"`, `"author":{"unique_id":"dy_handle","sec_uid":"MS4wLjABAAAA_CaseMix_99"`, 1)), nil
		})
		resSecUID, _, errSec := svcSecUID.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7717150431624957210"}, nil)
		require.Nil(t, errSec)
		assert.Equal(t, "dy_handle", resSecUID.AuthorHandle)
		assert.Equal(t, "MS4wLjABAAAA_CaseMix_99", resSecUID.AuthorChannelID)

		res2, _, err2 := svc.Video(context.Background(), VideoRequest{URL: "https://v.douyin.com/L4FJNR3/"}, nil)
		require.Nil(t, err2)
		assert.Equal(t, "/api/v1/douyin/app/v3/fetch_one_video_by_share_url", calledPaths[1])
		assert.Equal(t, PlatformDouyin, res2.Platform)

		svcImg := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717150431624957210","aweme_type":68,"images":[{}]}}}`), nil
		})
		ch, ev, _ := noopCharge()
		_, _, imgErr := svcImg.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7717150431624957210"}, ch)
		require.NotNil(t, imgErr)
		assert.Equal(t, http.StatusBadRequest, imgErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:douyin-video", "refund:douyin-video"}, *ev)

		svcFiltered := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"filter_detail":{"aweme_id":"7717150431624957210","filter_reason":"status_self_see"}}}`), nil
		})
		_, _, filtErr := svcFiltered.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7717150431624957210"}, nil)
		require.NotNil(t, filtErr)
		assert.Equal(t, http.StatusBadGateway, filtErr.HTTPStatus)
		assert.Contains(t, filtErr.Message, "status_self_see")
	})

	t.Run("xiaohongshu web_v3 note_id xsec_token short-link app_v2 and normal note rejection", func(t *testing.T) {
		xhsWebV3Payload := `{"code":200,"data":{"ok":1,"status":0,"data":{"items":[{"id":"69d8d0550000000022026c11","model_type":"note","note_card":{"note_id":"69d8d0550000000022026c11","type":"video","title":"WebV3 Title","desc":"WebV3 Desc","time":1796717435000,"user":{"user_id":"u_webv3","nickname":"WebV3Author"},"interact_info":{"liked_count":"2万","collected_count":"500","comment_count":"40","share_count":"15"},"image_list":[{"info_list":[{"url":"http://sns-webpic-qc.xhscdn.com/webv3_cov.jpg"}]}],"video":{"capa":{"duration":212},"media":{"video":{"duration":213},"stream":{"h264":[{"quality_type":"HD","width":720,"height":1280,"video_bitrate":1000000,"size":4000000,"master_url":"http://sns-v11.rednotecdn.com/stream/v3_720.mp4"}]}}}}}]}}}`
		svcWebV3 := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "/api/v1/xiaohongshu/web_v3/fetch_note_detail", r.URL.Path)
			assert.Equal(t, "69d8d0550000000022026c11", r.URL.Query().Get("note_id"))
			assert.Equal(t, "ABtok123", r.URL.Query().Get("xsec_token"))
			return httpTextResponse(http.StatusOK, "application/json", xhsWebV3Payload), nil
		})
		resWebV3, _, w3Err := svcWebV3.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/69d8d0550000000022026c11?xsec_token=ABtok123"}, nil)
		require.Nil(t, w3Err)
		assert.Equal(t, "https://www.xiaohongshu.com/explore/69d8d0550000000022026c11", resWebV3.URL)
		assert.Equal(t, "u_webv3", resWebV3.AuthorHandle)
		assert.Equal(t, "WebV3Author", resWebV3.AuthorName)
		require.NotNil(t, resWebV3.DurationSec)
		assert.Equal(t, 213, *resWebV3.DurationSec)
		require.NotNil(t, resWebV3.Likes)
		assert.EqualValues(t, 20000, *resWebV3.Likes)
		assert.Equal(t, "https://sns-webpic-qc.xhscdn.com/webv3_cov.jpg", resWebV3.CoverUpstreamURL)
		assert.Equal(t, "http://sns-v11.rednotecdn.com/stream/v3_720.mp4", resWebV3.Selected.UpstreamURL)

		// Default web_v3 path rejects both type=normal and non-video image_list-only notes (exercising hasImageList) + refunds,
		// and handles data.items.0.id + video.capa.duration fallbacks.
		for _, imgCase := range []struct {
			name    string
			payload string
		}{
			{"type_normal", `{"code":200,"data":{"data":{"items":[{"id":"69d8d0550000000022026c11","note_card":{"note_id":"69d8d0550000000022026c11","type":"normal","image_list":[{"url_default":"https://sns-webpic-qc.xhscdn.com/img1.jpg"}]}}]}}}`},
			{"omitted_type_image_list", `{"code":200,"data":{"data":{"items":[{"id":"69d8d0550000000022026c11","note_card":{"note_id":"69d8d0550000000022026c11","image_list":[{"url_pre":"https://sns-webpic-qc.xhscdn.com/img2.jpg"}]}}]}}}`},
		} {
			svcWebV3Img := newTestService(nil, func(r *http.Request) (*http.Response, error) {
				assert.Equal(t, "/api/v1/xiaohongshu/web_v3/fetch_note_detail", r.URL.Path)
				return httpTextResponse(http.StatusOK, "application/json", imgCase.payload), nil
			})
			chW3Img, evW3Img, _ := noopCharge()
			_, _, w3ImgErr := svcWebV3Img.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/69d8d0550000000022026c11"}, chW3Img)
			require.NotNil(t, w3ImgErr, imgCase.name)
			assert.Equal(t, http.StatusBadRequest, w3ImgErr.HTTPStatus, imgCase.name)
			assert.Equal(t, []string{"reserve:xiaohongshu-video", "refund:xiaohongshu-video"}, *evW3Img, imgCase.name)
		}

		// Direct data.items.0 fallback for id + video.capa.duration fallback.
		svcCapaFallback := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"items":[{"id":"69d8d0550000000022026c99","note_card":{"type":"video","image_list":[{"url_default":"https://sns-webpic-qc.xhscdn.com/def.jpg"}],"video":{"capa":{"duration":77},"media":{"stream":{"h264":[{"quality_type":"HD","width":720,"height":1280,"master_url":"https://sns-v11.rednotecdn.com/stream/capa.mp4"}]}}}}}]}}`), nil
		})
		resCapa, _, capaErr := svcCapaFallback.Video(context.Background(), VideoRequest{URL: "https://xhslink.com/o/shortCapa"}, nil)
		require.Nil(t, capaErr)
		assert.Equal(t, "69d8d0550000000022026c99", resCapa.ID)
		assert.Equal(t, "https://www.xiaohongshu.com/explore/69d8d0550000000022026c99", resCapa.URL)
		require.NotNil(t, resCapa.DurationSec)
		assert.Equal(t, 77, *resCapa.DurationSec)
		assert.Equal(t, "https://sns-webpic-qc.xhscdn.com/def.jpg", resCapa.CoverUpstreamURL)

		xhsPayload := `{"code":200,"data":{"data":[{"note_id":"697c0eee000000000a03c308","type":"video","title":"XHS Title","desc":"XHS Desc","time":1796717435000,"user":{"userid":"xhs123","nickname":"RedCreator"},"interact_info":{"liked_count":"1.2万","collected_count":300,"comment_count":20,"share_count":10},"images_list":[{"url":"https://ci.xiaohongshu.com/cover.jpg"}],"video_info_v2":{"media":{"video":{"duration":22},"stream":{"h264":[{"quality_type":"HD","width":720,"height":1280,"video_bitrate":1200000,"size":2222,"master_url":"https://ns-video-qn.xhscdn.com/720.mp4"}],"h265":[{"quality_type":"1080p","width":1080,"height":1920,"video_bitrate":1800000,"size":3333,"master_url":"","backup_urls":["https://sns-video-bd.xhscdn.net/1080_h265.mp4"]}]}}}}]}}`
		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			if share := r.URL.Query().Get("share_text"); share != "" {
				assert.Equal(t, "https://xhslink.com/o/shortXhs", share)
			} else {
				assert.Equal(t, "697c0eee000000000a03c308", r.URL.Query().Get("note_id"))
			}
			return httpTextResponse(http.StatusOK, "application/json", xhsPayload), nil
		})
		res, _, rErr := svc.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308"}, nil)
		require.Nil(t, rErr)
		assert.Equal(t, PlatformXiaohongshu, res.Platform)
		assert.Equal(t, "1080p", res.SelectedQuality)
		assert.Equal(t, "h265", res.Selected.Codec)
		require.NotNil(t, res.Likes)
		assert.EqualValues(t, 12000, *res.Likes)

		// Live app_v2 note_list[] shape: parent user, images_list cover, ms video.duration, media_str_json.stream + master_url fallback.
		appV2Payload := `{"code":200,"data":{"data":[{"user":{"userid":"u64c5","nickname":"ParentAuthor"},"note_list":[{"id":"6a1af9a60000000035022fd3","type":"video","title":"AppV2 Title","desc":"AppV2 Desc","time":1780152742,"liked_count":24880,"comments_count":102,"shared_count":170,"collected_count":2082,"images_list":[{"url":"http://sns-na-i4.xhscdn.com/cov.webp"}],"video":{"duration":12500,"width":720,"height":850,"video_codec":"h264","master_url":"http://sns-video-v4.xhscdn.com/fallback.mp4","media_str_json":{"video":{"duration":13},"stream":{"h264":[{"quality_type":"HD","width":720,"height":850,"video_bitrate":798857,"size":1349016,"master_url":"http://sns-video-v4.xhscdn.com/h264.mp4"}],"h265":[{"quality_type":"HD","width":720,"height":850,"video_bitrate":389880,"size":826700,"master_url":"http://sns-video-v4.xhscdn.com/h265.mp4"}]}}}}]}]}}`
		svcAppV2 := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", appV2Payload), nil
		})
		resApp, _, appErr := svcAppV2.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/6a1af9a60000000035022fd3"}, nil)
		require.Nil(t, appErr)
		assert.Equal(t, "u64c5", resApp.AuthorHandle)
		assert.Equal(t, "ParentAuthor", resApp.AuthorName)
		assert.Equal(t, "https://sns-na-i4.xhscdn.com/cov.webp", resApp.CoverUpstreamURL)
		require.NotNil(t, resApp.DurationSec)
		assert.Equal(t, 13, *resApp.DurationSec)
		assert.Equal(t, "http://sns-video-v4.xhscdn.com/h264.mp4", resApp.Selected.UpstreamURL)
		assert.Len(t, resApp.Variants, 2)

		// Video note with video.master_url fallback and millisecond video.duration (no media_str_json) works cleanly;
		// video note with no streams returns 502 instead of misclassifying as image note.
		masterOnlyPayload := `{"code":200,"data":{"data":[{"user":{"userid":"u2"},"note_list":[{"id":"6a1af9a60000000035022fd3","type":"video","images_list":[{"url":"https://sns-v11.rednotecdn.com/c.webp"}],"video":{"duration":12500,"width":720,"height":850,"video_codec":"h264","master_url":"http://sns-video-v4.xhscdn.com/master.mp4"}}]}]}}`
		svcMaster := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", masterOnlyPayload), nil
		})
		resMaster, _, mErr := svcMaster.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/6a1af9a60000000035022fd3"}, nil)
		require.Nil(t, mErr)
		require.NotNil(t, resMaster.DurationSec)
		assert.Equal(t, 13, *resMaster.DurationSec)
		assert.Equal(t, "http://sns-video-v4.xhscdn.com/master.mp4", resMaster.Selected.UpstreamURL)

		emptyVideoStream := `{"code":200,"data":{"data":[{"note_list":[{"id":"6a1af9a60000000035022fd3","type":"video","images_list":[{"url":"https://sns-na-i4.xhscdn.com/c.webp"}],"video":{"duration":12500}}]}]}}`
		svcEmptyVid := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", emptyVideoStream), nil
		})
		_, _, emptyVidErr := svcEmptyVid.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/6a1af9a60000000035022fd3"}, nil)
		require.NotNil(t, emptyVidErr)
		assert.Equal(t, http.StatusBadGateway, emptyVidErr.HTTPStatus)

		resShort, _, shortErr := svc.Video(context.Background(), VideoRequest{URL: "https://xhslink.com/o/shortXhs"}, nil)
		require.Nil(t, shortErr)
		assert.Equal(t, "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308", resShort.URL)

		svcImg := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"data":[{"note_id":"697c0eee000000000a03c308","type":"normal","images_list":[{"url":"https://ci.xiaohongshu.com/1.jpg"}]}]}}`), nil
		})
		ch, ev, _ := noopCharge()
		_, _, imgErr := svcImg.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/697c0eee000000000a03c308"}, ch)
		require.NotNil(t, imgErr)
		assert.Equal(t, http.StatusBadRequest, imgErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:xiaohongshu-video", "refund:xiaohongshu-video"}, *ev)
	})

	t.Run("kuaishou photo_id short-link and atlas rejection", func(t *testing.T) {
		ksPayload := `{"code":200,"data":{"photo":{"photoId":"3xhpk3xcf6e4iac","caption":"KS Demo","timestamp":1796717435000,"duration":18000,"userEid":"ks_user","userName":"KS Name","likeCount":50,"coverUrls":[{"url":"https://p1.a.kwimgs.com/cov.jpg"}],"manifest":{"adaptationSet":[{"representation":[{"qualityLabel":"1080p","width":1080,"height":1920,"avgBitrate":2000,"videoCodec":"AVC","url":"https://txmov2.a.kwimgs.com/1080.mp4"}]}]},"main_mv_urls":[{"url":"https://v2.kwaicdn.com/mv.mp4"}]}}}`
		var paths []string
		svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			paths = append(paths, r.URL.Path)
			return httpTextResponse(http.StatusOK, "application/json", ksPayload), nil
		})
		res1, _, err1 := svc.Video(context.Background(), VideoRequest{URL: "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iac"}, nil)
		require.Nil(t, err1)
		assert.Equal(t, "/api/v1/kuaishou/app/fetch_one_video", paths[0])
		assert.Equal(t, "1080p", res1.SelectedQuality)
		require.NotNil(t, res1.DurationSec)
		assert.Equal(t, 18, *res1.DurationSec)
		assert.Len(t, res1.Variants, 2)

		res2, _, err2 := svc.Video(context.Background(), VideoRequest{URL: "https://v.kuaishou.com/GK1234"}, nil)
		require.Nil(t, err2)
		assert.Equal(t, "/api/v1/kuaishou/app/fetch_one_video_by_url", paths[1])
		assert.Equal(t, PlatformKuaishou, res2.Platform)

		svcAtlas := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"photo":{"photoId":"3xhpk3xcf6e4iac","ext_params":{"atlas":{"list":["a.jpg"]}}}}}`), nil
		})
		ch, ev, _ := noopCharge()
		_, _, aErr := svcAtlas.Video(context.Background(), VideoRequest{URL: "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iac"}, ch)
		require.NotNil(t, aErr)
		assert.Equal(t, http.StatusBadRequest, aErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:kuaishou-video", "refund:kuaishou-video"}, *ev)
	})

	t.Run("instagram single reel carousel warning and photo post rejection", func(t *testing.T) {
		reelPayload := `{"code":200,"data":{"items":[{"code":"DUajw4YkorV","media_type":2,"taken_at":1796717435,"video_duration":9.6,"like_count":70,"comment_count":8,"caption":{"text":"IG Reel"},"user":{"username":"ig_user","full_name":"IG User"},"image_versions2":{"candidates":[{"url":"https://scontent.cdninstagram.com/cov.jpg"}]},"video_versions":[{"width":720,"height":1280,"url":"https://scontent.cdninstagram.com/720.mp4"},{"width":1080,"height":1920,"url":"https://scontent.cdninstagram.com/1080.mp4"},{"width":1080,"height":1920,"url":"https://scontent.cdninstagram.com/1080.mp4"}]}]}}`
		carouselPayload := `{"code":200,"data":{"items":[{"code":"DUcar123","media_type":8,"carousel_media":[{"media_type":1,"image_versions2":{"candidates":[{"url":"https://scontent.cdninstagram.com/p1.jpg"}]}},{"media_type":2,"video_versions":[{"width":720,"height":900,"url":"https://video.xx.fbcdn.net/c1.mp4"}]},{"media_type":2,"video_versions":[{"width":720,"height":900,"url":"https://video.xx.fbcdn.net/c2.mp4"}]}]}]}}`

		svcReel := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "/api/v1/instagram/v1/fetch_post_by_url", r.URL.Path)
			return httpTextResponse(http.StatusOK, "application/json", reelPayload), nil
		})
		res, _, err := svcReel.Video(context.Background(), VideoRequest{URL: "https://www.instagram.com/reel/DUajw4YkorV/"}, nil)
		require.Nil(t, err)
		assert.Equal(t, "1080p", res.SelectedQuality)
		assert.Len(t, res.Variants, 2)

		svcCarousel := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", carouselPayload), nil
		})
		resCar, _, carErr := svcCarousel.Video(context.Background(), VideoRequest{URL: "https://www.instagram.com/p/DUcar123/"}, nil)
		require.Nil(t, carErr)
		assert.Contains(t, resCar.Selected.UpstreamURL, "c1.mp4")
		assert.NotEmpty(t, resCar.Warnings)

		svcPhoto := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"items":[{"code":"DUimg1","media_type":1,"image_versions2":{"candidates":[{"url":"https://scontent.cdninstagram.com/img.jpg"}]}}]}}`), nil
		})
		ch, ev, _ := noopCharge()
		_, _, imgErr := svcPhoto.Video(context.Background(), VideoRequest{URL: "https://www.instagram.com/p/DUimg1/"}, ch)
		require.NotNil(t, imgErr)
		assert.Equal(t, http.StatusBadRequest, imgErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:instagram-video", "refund:instagram-video"}, *ev)
	})

	t.Run("x grouped and graphql video shapes m3u8 filter and text-only rejection", func(t *testing.T) {
		groupedPayload := `{"code":200,"data":{"tweet_id":"1808168603721650364","text":"X demo","created_at":"Mon Jan 02 15:04:05 -0700 2026","author":{"screen_name":"xcreator","name":"X Creator"},"favorites":33,"replies":2,"retweets":5,"media":{"video":[{"type":"video","media_url_https":"https://pbs.twimg.com/thumb.jpg","video_info":{"duration_millis":15000,"variants":[{"content_type":"application/x-mpegURL","url":"https://video.twimg.com/pl.m3u8"},{"bitrate":832000,"content_type":"video/mp4","url":"https://video.twimg.com/ext_tw_video/1/pu/vid/640x360/a.mp4"},{"bitrate":2176000,"content_type":"video/mp4","url":"https://video.twimg.com/ext_tw_video/1/pu/vid/1280x720/b.mp4"}]}}]}}}`
		graphqlPayload := `{"code":200,"data":{"tweetResult":{"result":{"rest_id":"1808168603721650365","legacy":{"full_text":"GQL multi","extended_entities":{"media":[{"type":"video","video_info":{"variants":[{"bitrate":950000,"content_type":"video/mp4","url":"https://video.twimg.com/ext_tw_video/2/pu/vid/720x720/first.mp4"}]}},{"type":"animated_gif","video_info":{"variants":[{"bitrate":0,"content_type":"video/mp4","url":"https://video.twimg.com/tweet_video/second.mp4"}]}}]}}}}}}`

		svc1 := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", groupedPayload), nil
		})
		res1, _, err1 := svc1.Video(context.Background(), VideoRequest{URL: "https://x.com/xcreator/status/1808168603721650364"}, nil)
		require.Nil(t, err1)
		assert.Len(t, res1.Variants, 2)
		assert.Equal(t, "720p", res1.SelectedQuality)
		assert.NotNil(t, res1.Selected.BitrateKbps)
		assert.Equal(t, 2176, *res1.Selected.BitrateKbps)

		svc2 := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", graphqlPayload), nil
		})
		res2, _, err2 := svc2.Video(context.Background(), VideoRequest{URL: "https://x.com/i/status/1808168603721650365"}, nil)
		require.Nil(t, err2)
		assert.NotEmpty(t, res2.Warnings)
		assert.Contains(t, res2.Selected.UpstreamURL, "first.mp4")

		svcText := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"tweet_id":"1808168603721650364","text":"No media here"}}`), nil
		})
		ch, ev, _ := noopCharge()
		_, _, tErr := svcText.Video(context.Background(), VideoRequest{URL: "https://x.com/i/status/1808168603721650364"}, ch)
		require.NotNil(t, tErr)
		assert.Equal(t, http.StatusBadRequest, tErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:x-video", "refund:x-video"}, *ev)
	})

	t.Run("bilibili html5 progressive 1x billing plus managed fallback 2x and dash/multi rejections", func(t *testing.T) {
		playMode := "durl_flv"
		managedPlayCalls := 0
		svcManaged := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "fetch_one_video") {
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"bvid":"BV1xx411c7XD","cid":111,"pic":"http://i0.hdslb.com/cov.jpg","title":"Bili Multi","duration":200,"pubdate":1796717435,"owner":{"mid":42,"name":"BiliUP"},"stat":{"like":10,"reply":2,"share":1,"favorite":5},"pages":[{"page":1,"cid":111,"duration":90},{"page":2,"cid":222,"duration":110}]}}`), nil
			}
			managedPlayCalls++
			assert.Equal(t, "222", r.URL.Query().Get("cid"))
			switch playMode {
			case "dash":
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"dash":{"video":[{"id":80}]}}}`), nil
			case "multi":
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"durl":[{"url":"https://upos-sz-mirrorcos.bilivideo.com/p1.mp4"},{"url":"https://upos-sz-mirrorcos.bilivideo.com/p2.mp4"}]}}`), nil
			default:
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"quality":64,"format":"flv720","durl":[{"size":4444,"url":"https://upos-sz-mirrorcos.bilivideo.com/p2.mp4"}]}}`), nil
			}
		})

		_, dry, dryErr := svcManaged.Video(context.Background(), VideoRequest{URL: "https://www.bilibili.com/video/BV1xx411c7XD?p=2", DryRun: true}, nil)
		require.Nil(t, dryErr)
		assert.InDelta(t, 0.005714, dry.EstimatedMaxCostUSD, 1e-6)

		ch, ev, charged := noopCharge()
		res, _, err := svcManaged.Video(context.Background(), VideoRequest{URL: "https://www.bilibili.com/video/BV1xx411c7XD?p=2"}, ch)
		require.Nil(t, err)
		assert.Equal(t, "720p", res.SelectedQuality)
		assert.Equal(t, "https://i0.hdslb.com/cov.jpg", res.CoverUpstreamURL)
		require.NotNil(t, res.DurationSec)
		assert.Equal(t, 110, *res.DurationSec)
		assert.NotEmpty(t, res.Warnings)
		assert.Equal(t, 1, managedPlayCalls)
		assert.Equal(t, []string{"reserve:bilibili-video", "commit:bilibili-video"}, *ev)
		assert.InDelta(t, 0.005714, (*charged)[0], 1e-6)

		// Public HTML5 progressive durl succeeds after metadata lookup and settles 1x unit price without calling managed playurl.
		pubManagedPlayCalls := 0
		svcPub := newTestService(func(r *http.Request) (*http.Response, error) {
			assert.Equal(t, "api.bilibili.com", r.URL.Host)
			assert.Equal(t, "1", r.URL.Query().Get("fnval"))
			assert.Equal(t, "html5", r.URL.Query().Get("platform"))
			assert.Equal(t, "1", r.URL.Query().Get("high_quality"))
			assert.Equal(t, "222", r.URL.Query().Get("cid"))
			assert.Equal(t, "https://www.bilibili.com/", r.Header.Get("Referer"))
			return httpTextResponse(http.StatusOK, "application/json", `{"code":0,"data":{"quality":64,"format":"mp4720","durl":[{"size":5555,"url":"https://upos-hz-mirrorakam.akamaized.net/html5.mp4"}]}}`), nil
		}, func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "fetch_one_video") {
				return httpTextResponse(http.StatusOK, "application/json", `{"code":200,"data":{"bvid":"BV1xx411c7XD","cid":111,"pic":"http://i0.hdslb.com/cov.jpg","title":"Bili HTML5","duration":200,"owner":{"mid":42,"name":"BiliUP"},"pages":[{"page":1,"cid":111,"duration":90},{"page":2,"cid":222,"duration":110}]}}`), nil
			}
			pubManagedPlayCalls++
			return httpTextResponse(http.StatusBadGateway, "application/json", `{"code":502}`), nil
		})
		chPub, evPub, chargedPub := noopCharge()
		resPub, _, pubErr := svcPub.Video(context.Background(), VideoRequest{URL: "https://www.bilibili.com/video/BV1xx411c7XD?p=2"}, chPub)
		require.Nil(t, pubErr)
		assert.Equal(t, 0, pubManagedPlayCalls)
		assert.Equal(t, "720p", resPub.SelectedQuality)
		assert.Empty(t, resPub.Warnings)
		assert.InDelta(t, 0.002857, resPub.CostUSD, 1e-6)
		assert.Equal(t, []string{"reserve:bilibili-video", "commit:bilibili-video"}, *evPub)
		assert.InDelta(t, 0.002857, (*chargedPub)[0], 1e-6)

		// Out-of-range part fails 400 and refunds cleanly.
		chBadP, evBadP, _ := noopCharge()
		_, _, badPErr := svcManaged.Video(context.Background(), VideoRequest{URL: "https://www.bilibili.com/video/BV1xx411c7XD?p=5"}, chBadP)
		require.NotNil(t, badPErr)
		assert.Equal(t, http.StatusBadRequest, badPErr.HTTPStatus)
		assert.Equal(t, []string{"reserve:bilibili-video", "refund:bilibili-video"}, *evBadP)

		// DASH-only and multi-segment fail 502 and refund cleanly.
		for _, mode := range []string{"dash", "multi"} {
			playMode = mode
			chFail, evFail, _ := noopCharge()
			_, _, fErr := svcManaged.Video(context.Background(), VideoRequest{URL: "https://www.bilibili.com/video/BV1xx411c7XD?p=2"}, chFail)
			require.NotNil(t, fErr, mode)
			assert.Equal(t, http.StatusBadGateway, fErr.HTTPStatus, mode)
			assert.Equal(t, []string{"reserve:bilibili-video", "refund:bilibili-video"}, *evFail, mode)
		}
	})

	t.Run("youtube remains unsupported for video extraction", func(t *testing.T) {
		svc := newTestService(nil, nil)
		_, _, err := svc.Video(context.Background(), VideoRequest{URL: "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}, nil)
		require.NotNil(t, err)
		assert.Equal(t, ErrCodeUnsupportedPlatform, err.Code)
		assert.Equal(t, http.StatusBadRequest, err.HTTPStatus)
	})
}

func TestResolveUpstreamVideoAliasesPreserveSecondaryPaths(t *testing.T) {
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	prevMaster := common.IsMasterNode
	prevMem, prevRedis := common.MemoryCacheEnabled, common.RedisEnabled
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.Log{}))
	model.DB = db
	model.InitLogDB()
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	t.Cleanup(func() {
		_ = sqlDB.Close()
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.IsMasterNode = prevMaster
		common.MemoryCacheEnabled, common.RedisEnabled = prevMem, prevRedis
	})

	aliasURL := "https://social-alias.example.invalid"
	ch := model.Channel{
		Name:          "social-video-aliases",
		Type:          constant.ChannelTypeAdvancedCustom,
		Status:        common.ChannelStatusEnabled,
		Group:         "default",
		Models:        "instagram-post,x-tweet,douyin-video,kuaishou-video,bilibili-video",
		BaseURL:       &aliasURL,
		Key:           "alias-key",
		OtherSettings: `{"advanced_custom":{"advanced_routes":[{"models":["douyin-video"],"upstream_path":"/custom/douyin/v3"},{"models":["bilibili-video"],"upstream_path":"/custom/bili/info"},{"models":["instagram-post"],"upstream_path":"/custom/ig/post"}]}}`,
	}
	require.NoError(t, db.Create(&ch).Error)
	require.NoError(t, ch.AddAbilities(nil))

	svc := NewService()
	svc.Config.DataGroup = "social-data-empty"
	svc.Config.UpstreamBaseURL = ""
	svc.Config.UpstreamAPIKey = ""

	for _, tc := range []struct {
		hint         string
		wantOverride string
	}{
		{"instagram-video", ""},
		{"x-video", ""},
		{"douyin-video-share", ""},
		{"kuaishou-video-url", ""},
		{"bilibili-playurl", ""},
		{"douyin-video", "/custom/douyin/v3"},
	} {
		up, uErr := svc.defaultResolveUpstream(tc.hint)
		require.NoError(t, uErr, tc.hint)
		assert.Equal(t, aliasURL, up.BaseURL, tc.hint)
		assert.Equal(t, tc.wantOverride, up.PathOverride, tc.hint)
	}
}

func TestResearchVideoCodecDetectionAndPreference(t *testing.T) {
	t.Run("aweme url_key flags and compatible fallback", func(t *testing.T) {
		cases := []struct {
			name             string
			targetURL        string
			payload          string
			wantQuality      string
			wantCodec        string
			wantURL          string
			wantDemotedCodec string
		}{
			{
				name:      "douyin url_key bytevc2 with is_bytevc1=0 yields to 720p h264",
				targetURL: "https://www.douyin.com/video/7716485026397830130",
				payload: `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830130","video":{"duration":10067,"width":1080,"height":1920,"bit_rate":[` +
					`{"gear_name":"adapt_1080_bvc2","is_bytevc1":0,"bit_rate":1800000,"play_addr":{"width":1080,"height":1920,"url_key":"v000000000av1264_bytevc2_1080p","url_list":["https://v26-web.douyinvod.com/1080_bvc2.mp4"]}},` +
					`{"gear_name":"normal_720_0","is_bytevc1":0,"bit_rate":1200000,"play_addr":{"width":720,"height":1280,"url_key":"v00000_h264_720p","url_list":["https://v26-web.douyinvod.com/720_h264.mp4"]}}` +
					`]}}}}`,
				wantQuality:      "normal_720_0",
				wantCodec:        "h264",
				wantURL:          "https://v26-web.douyinvod.com/720_h264.mp4",
				wantDemotedCodec: "bytevc2",
			},
			{
				name:      "douyin is_bytevc1=2 demoted behind 1080p h265",
				targetURL: "https://www.douyin.com/video/7716485026397830131",
				payload: `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830131","video":{"duration":10000,"width":1080,"height":1920,"bit_rate":[` +
					`{"gear_name":"adapt_1080_2","is_bytevc1":2,"bit_rate":1500000,"play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_v2.mp4"]}},` +
					`{"gear_name":"normal_1080_1","is_bytevc1":1,"bit_rate":1900000,"play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_h265.mp4"]}}` +
					`]}}}}`,
				wantQuality:      "normal_1080_1",
				wantCodec:        "h265",
				wantURL:          "https://v26-web.douyinvod.com/1080_h265.mp4",
				wantDemotedCodec: "bytevc2",
			},
			{
				name:      "douyin video_extra av1 and bvc2 gear_name demoted behind 720p h264",
				targetURL: "https://www.douyin.com/video/7716485026397830132",
				payload: `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830132","video":{"duration":10000,"width":1080,"height":1920,"bit_rate":[` +
					`{"gear_name":"adapt_1080_av1","bit_rate":1400000,"video_extra":"{\"codec_type\":\"av1\"}","play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_av1.mp4"]}},` +
					`{"gear_name":"adapt_bvc2_1080","bit_rate":1600000,"play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_bvc2.mp4"]}},` +
					`{"gear_name":"normal_720_0","bit_rate":1100000,"play_addr":{"width":720,"height":1280,"url_list":["https://v26-web.douyinvod.com/720_h264.mp4"]}}` +
					`]}}}}`,
				wantQuality:      "normal_720_0",
				wantCodec:        "h264",
				wantURL:          "https://v26-web.douyinvod.com/720_h264.mp4",
				wantDemotedCodec: "av1",
			},
			{
				name:      "only bytevc2 in bit_rate falls back to top-level play_addr_h264 default",
				targetURL: "https://www.douyin.com/video/7716485026397830133",
				payload: `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830133","video":{"duration":10000,"width":720,"height":1280,` +
					`"play_addr":{"url_list":["https://v26-web.douyinvod.com/def_bvc2.mp4"],"url_key":"v03_bytevc2_720p_900000"},` +
					`"play_addr_h264":{"url_list":["https://aweme.snssdk.com/playwm/wm.mp4","https://v26-web.douyinvod.com/def_h264.mp4"]},` +
					`"bit_rate":[{"gear_name":"adapt_1080_bvc2","is_bytevc1":2,"bit_rate":1500000,"play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_bvc2.mp4"]}}]}}}}`,
				wantQuality:      "default",
				wantCodec:        "h264",
				wantURL:          "https://v26-web.douyinvod.com/def_h264.mp4",
				wantDemotedCodec: "bytevc2",
			},
			{
				name:      "all variants bytevc2 preserves explicit codec without panic",
				targetURL: "https://www.tiktok.com/@creator/video/7717060767236902199",
				payload: `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902199","video":{"duration":9000,"width":1080,"height":1920,` +
					`"bit_rate":[{"gear_name":"bytevc2_1080p","bit_rate":1600000,"play_addr":{"width":1080,"height":1920,"url_key":"v00_bytevc2_1080p","url_list":["https://v16.tiktokcdn.com/1080_bvc2.mp4"]}}]}}}}`,
				wantQuality:      "bytevc2_1080p",
				wantCodec:        "bytevc2",
				wantURL:          "https://v16.tiktokcdn.com/1080_bvc2.mp4",
				wantDemotedCodec: "bytevc2",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
					return httpTextResponse(http.StatusOK, "application/json", tc.payload), nil
				})
				res, _, rErr := svc.Video(context.Background(), VideoRequest{URL: tc.targetURL}, nil)
				require.Nil(t, rErr)
				require.NotNil(t, res)
				assert.Equal(t, tc.wantQuality, res.SelectedQuality)
				assert.Equal(t, tc.wantCodec, res.Selected.Codec)
				assert.Equal(t, tc.wantURL, res.Selected.UpstreamURL)
				if tc.wantDemotedCodec != tc.wantCodec {
					assert.True(t, slices.ContainsFunc(res.Variants, func(v ResolvedVideoVariant) bool {
						return v.Codec == tc.wantDemotedCodec
					}), "expected demoted codec %q in variants", tc.wantDemotedCodec)
				}
			})
		}

		// Explicit quality still allows choosing a demoted variant when requested directly.
		svcExplicit := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", cases[0].payload), nil
		})
		resExplicit, _, eErr := svcExplicit.Video(context.Background(), VideoRequest{
			URL:     cases[0].targetURL,
			Quality: "adapt_1080_bvc2",
		}, nil)
		require.Nil(t, eErr)
		assert.Equal(t, "adapt_1080_bvc2", resExplicit.SelectedQuality)
		assert.Equal(t, "bytevc2", resExplicit.Selected.Codec)
	})

	t.Run("sibling platforms demote incompatible codecs and normalize labels", func(t *testing.T) {
		// Xiaohongshu: 1080p av1 demoted behind 720p h264.
		xhsPayload := `{"code":200,"data":{"data":{"items":[{"id":"69d8d0550000000022026c22","note_card":{"note_id":"69d8d0550000000022026c22","type":"video","video":{"media":{"stream":{"av1":[{"quality_type":"1080p","width":1080,"height":1920,"video_bitrate":2000000,"master_url":"https://sns-v11.rednotecdn.com/1080_av1.mp4"}],"h264":[{"quality_type":"HD","width":720,"height":1280,"video_bitrate":1000000,"master_url":"https://sns-v11.rednotecdn.com/720_h264.mp4"}]}}}}}]}}}`
		svcXHS := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", xhsPayload), nil
		})
		resXHS, _, xhsErr := svcXHS.Video(context.Background(), VideoRequest{URL: "https://www.xiaohongshu.com/explore/69d8d0550000000022026c22"}, nil)
		require.Nil(t, xhsErr)
		assert.Equal(t, "HD", resXHS.SelectedQuality)
		assert.Equal(t, "h264", resXHS.Selected.Codec)
		assert.Equal(t, "av1", resXHS.Variants[1].Codec)

		// Kuaishou: bytevc2 normalized to "bytevc2" (not h265) and ranked after 720p AVC.
		ksPayload := `{"code":200,"data":{"photo":{"photoId":"3xhpk3xcf6e4iad","manifest":{"adaptationSet":[{"representation":[{"qualityLabel":"1080p_bvc2","width":1080,"height":1920,"avgBitrate":2200,"videoCodec":"bytevc2","url":"https://txmov2.a.kwimgs.com/1080_bvc2.mp4"},{"qualityLabel":"720p","width":720,"height":1280,"avgBitrate":1400,"videoCodec":"AVC","url":"https://txmov2.a.kwimgs.com/720_avc.mp4"}]}]}}}}`
		svcKS := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", ksPayload), nil
		})
		resKS, _, ksErr := svcKS.Video(context.Background(), VideoRequest{URL: "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iad"}, nil)
		require.Nil(t, ksErr)
		assert.Equal(t, "720p", resKS.SelectedQuality)
		assert.Equal(t, "h264", resKS.Selected.Codec)
		assert.Equal(t, "bytevc2", resKS.Variants[1].Codec)

		// WeChat Channels: h266 codingFormat normalized to "vvc" and ranked after 720p h264.
		wxPayload := `{"code":200,"data":{"id":"15071958256936099199","objectDesc":{"mediaType":4,"media":[{"url":"https://wxapp.tc.qq.com/251/20304/stodownload?encfilekey=a","urlToken":"&token=b","spec":[{"fileFormat":"xWT1080","width":1080,"height":1920,"codingFormat":"h266","videoBitrate":1800,"levelOrder":50},{"fileFormat":"xWR111","width":720,"height":1280,"codingFormat":"h264","videoBitrate":1609,"levelOrder":100}]}]}}}`
		svcWX := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", wxPayload), nil
		})
		resWX, _, wxErr := svcWX.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, nil)
		require.Nil(t, wxErr)
		assert.Equal(t, "xWR111", resWX.SelectedQuality)
		assert.Equal(t, "h264", resWX.Selected.Codec)
		assert.Equal(t, "vvc", resWX.Variants[1].Codec)
	})

	t.Run("sentinel codec labels remain compatible and top-level default detects incompatible flags", func(t *testing.T) {
		for _, tc := range []struct {
			raw        string
			wantNorm   string
			wantCompat bool
		}{
			{"unknown", "", true},
			{"UNKNOWN", "", true},
			{"und", "", true},
			{"N/A", "", true},
			{"none", "none", false},
		} {
			got := normalizeCodecLabel(tc.raw)
			assert.Equal(t, tc.wantNorm, got, tc.raw)
			assert.Equal(t, tc.wantCompat, isCompatibleVideoCodec(got), tc.raw)
		}

		// Douyin video_extra sentinel "unknown" falls through to fallback instead of emitting "unknown".
		dySentinel := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830140","video":{"duration":10000,"width":1080,"height":1920,"bit_rate":[` +
			`{"gear_name":"normal_1080","bit_rate":1800000,"video_extra":"{\"codec_type\":\"unknown\"}","play_addr":{"width":1080,"height":1920,"url_list":["https://v26-web.douyinvod.com/1080_unknown.mp4"]}},` +
			`{"gear_name":"normal_720_0","bit_rate":1200000,"play_addr":{"width":720,"height":1280,"url_list":["https://v26-web.douyinvod.com/720_h264.mp4"]}}` +
			`]}}}}`
		svcDY := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", dySentinel), nil
		})
		resDY, _, dyErr := svcDY.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7716485026397830140"}, nil)
		require.Nil(t, dyErr)
		assert.Equal(t, "normal_1080", resDY.SelectedQuality)
		assert.Equal(t, "h264", resDY.Selected.Codec)

		// Kuaishou "unknown" and WeChat "und" stay compatible rather than demoted below lower-res variants.
		ksSentinel := `{"code":200,"data":{"photo":{"photoId":"3xhpk3xcf6e4iae","manifest":{"adaptationSet":[{"representation":[{"qualityLabel":"1080p_unk","width":1080,"height":1920,"avgBitrate":2200,"videoCodec":"unknown","url":"https://txmov2.a.kwimgs.com/1080_unk.mp4"},{"qualityLabel":"720p","width":720,"height":1280,"avgBitrate":1400,"videoCodec":"AVC","url":"https://txmov2.a.kwimgs.com/720_avc.mp4"}]}]}}}}`
		svcKS := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", ksSentinel), nil
		})
		resKS, _, ksErr := svcKS.Video(context.Background(), VideoRequest{URL: "https://www.kuaishou.com/short-video/3xhpk3xcf6e4iae"}, nil)
		require.Nil(t, ksErr)
		assert.Equal(t, "1080p_unk", resKS.SelectedQuality)
		assert.Equal(t, "", resKS.Selected.Codec)

		wxSentinel := `{"code":200,"data":{"id":"15071958256936099200","objectDesc":{"mediaType":4,"media":[{"url":"https://wxapp.tc.qq.com/251/20304/stodownload?encfilekey=a","urlToken":"&token=b","spec":[{"fileFormat":"xWT1080","width":1080,"height":1920,"codingFormat":"und","videoBitrate":1800,"levelOrder":50},{"fileFormat":"xWR111","width":720,"height":1280,"codingFormat":"h264","videoBitrate":1609,"levelOrder":100}]}]}}}`
		svcWX := newTestService(nil, func(r *http.Request) (*http.Response, error) {
			return httpTextResponse(http.StatusOK, "application/json", wxSentinel), nil
		})
		resWX, _, wxErr := svcWX.Video(context.Background(), VideoRequest{URL: "https://weixin.qq.com/sph/APtsHSVBEW"}, nil)
		require.Nil(t, wxErr)
		assert.Equal(t, "xWT1080", resWX.SelectedQuality)
		assert.Equal(t, "", resWX.Selected.Codec)

		// Top-level play_addr (no bit_rate[], no url_key) inspects is_bytevc2 / is_av1 / video_extra.
		for _, tc := range []struct {
			name      string
			videoJSON string
			wantCodec string
		}{
			{
				name:      "top-level is_bytevc2",
				videoJSON: `"duration":10000,"width":1080,"height":1920,"is_bytevc2":1,"play_addr":{"url_list":["https://v26-web.douyinvod.com/def_bvc2.mp4"]}`,
				wantCodec: "bytevc2",
			},
			{
				name:      "top-level is_av1",
				videoJSON: `"duration":10000,"width":1080,"height":1920,"is_av1":1,"play_addr":{"url_list":["https://v26-web.douyinvod.com/def_av1.mp4"]}`,
				wantCodec: "av1",
			},
			{
				name:      "top-level video_extra av1",
				videoJSON: `"duration":10000,"width":1080,"height":1920,"video_extra":"{\"codec_type\":\"av1\"}","play_addr":{"url_list":["https://v26-web.douyinvod.com/def_extra_av1.mp4"]}`,
				wantCodec: "av1",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				payload := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7716485026397830141","video":{` + tc.videoJSON + `}}}}`
				svcTop := newTestService(nil, func(r *http.Request) (*http.Response, error) {
					return httpTextResponse(http.StatusOK, "application/json", payload), nil
				})
				resTop, _, topErr := svcTop.Video(context.Background(), VideoRequest{URL: "https://www.douyin.com/video/7716485026397830141"}, nil)
				require.Nil(t, topErr)
				assert.Equal(t, "default", resTop.SelectedQuality)
				assert.Equal(t, tc.wantCodec, resTop.Selected.Codec)
			})
		}
	})
}

func TestClipAudioFileHeadSandboxing(t *testing.T) {
	tmpDir := t.TempDir()
	outPath := filepath.Join(tmpDir, "out.mp3")

	for _, tc := range []struct {
		name    string
		payload []byte
	}{
		{name: "hls playlist", payload: []byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:5.0,\nhttp://127.0.0.1/secret\n")},
		{name: "ffconcat", payload: []byte("ffconcat version 1.0\nfile '/etc/passwd'\n")},
		{name: "arbitrary text", payload: []byte("not a supported audio or video container")},
	} {
		t.Run("rejects "+tc.name+" before exec", func(t *testing.T) {
			inPath := filepath.Join(tmpDir, strings.ReplaceAll(tc.name, " ", "_")+".bin")
			require.NoError(t, os.WriteFile(inPath, tc.payload, 0o600))
			_, err := clipAudioFileHead(context.Background(), "/nonexistent-ffmpeg-binary", inPath, outPath, 5)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported source media container")
		})
	}

	ffmpegPath, lookErr := exec.LookPath("ffmpeg")
	if lookErr != nil {
		return
	}

	// Minimal valid 1-second 8kHz mono 16-bit PCM WAV (RIFF/WAVE).
	const sampleRate = 8000
	const dataLen = sampleRate * 2
	var wav bytes.Buffer
	wav.WriteString("RIFF")
	wav.Write([]byte{
		byte((36 + dataLen) & 0xff), byte((36 + dataLen) >> 8 & 0xff), byte((36 + dataLen) >> 16 & 0xff), byte((36 + dataLen) >> 24 & 0xff),
	})
	wav.WriteString("WAVEfmt ")
	wav.Write([]byte{
		16, 0, 0, 0, // PCM subchunk size
		1, 0, // PCM format
		1, 0, // mono
		0x40, 0x1f, 0, 0, // 8000 Hz
		0x80, 0x3e, 0, 0, // 16000 byte rate
		2, 0, // block align
		16, 0, // 16-bit
	})
	wav.WriteString("data")
	wav.Write([]byte{byte(dataLen & 0xff), byte((dataLen >> 8) & 0xff), byte((dataLen >> 16) & 0xff), byte((dataLen >> 24) & 0xff)})
	wav.Write(make([]byte, dataLen))

	wavPath := filepath.Join(tmpDir, "valid.wav")
	mp3Out := filepath.Join(tmpDir, "valid.mp3")
	require.NoError(t, os.WriteFile(wavPath, wav.Bytes(), 0o600))

	clipped, err := clipAudioFileHead(context.Background(), ffmpegPath, wavPath, mp3Out, 1)
	require.NoError(t, err)
	assert.NotEmpty(t, clipped)
}

func TestSummarizeUpstreamErrorBodyAndHTTP400Message(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		apiKey string
		want   string
	}{
		{
			name: "empty",
			raw:  "   \n\t ",
			want: "empty body",
		},
		{
			name: "json_fields_redacted",
			raw:  `{"code":400,"message":"bad query","detail":"see https://api.example.com/v1/x?foo=bar&token=abc&sig=xyz Bearer secret.jwt.tok cookie=s123"}`,
			want: "code=400 message=bad query detail=see [PRIVATE_MEDIA_URL] Bearer <REDACTED> cookie=[redacted]",
		},
		{
			name: "json_url_without_known_token_param_still_strips_query",
			raw:  `{"message":"fetch https://api.example.com/v1/x?foo=bar failed"}`,
			want: "message=fetch https://api.example.com/v1/x?[redacted] failed",
		},
		{
			name: "json_fallback_redacts_colon_secrets",
			raw:  `{"unknown_err":"x","token":"tok_live_123","api_key":"sk-live-456"}`,
			want: `{"unknown_err":"x","token":[redacted],"api_key":[redacted]}`,
		},
		{
			name: "json_fallback_redacts_escaped_quote_secret",
			raw:  `{"unknown":"x","token":"abc\"def"}`,
			want: `{"unknown":"x","token":[redacted]}`,
		},
		{
			name: "rel_query_after_equals_and_colon_redacted",
			raw:  `{"message":"/v1/foo?session_id=secret123&uid=42","detail":"redirect:/v1/foo?code=oauth_xyz"}`,
			want: `message=/v1/foo?[redacted] detail=redirect:/v1/foo?[redacted]`,
		},
		{
			name:   "sk_basic_apikey_and_rel_query_redacted",
			raw:    `{"message":"err sk-proj-abc123456 Authorization: Basic dXNlcjpwYXNz key=custom_secret_9876 /v1/foo?key=AIza123&signature=abc"}`,
			apiKey: "custom_secret_9876",
			want:   `message=err sk-<REDACTED> Authorization: [redacted] [redacted] key=[redacted] /v1/foo?[redacted]`,
		},
		{
			name: "cookie_header_redacted",
			raw:  `{"message":"Cookie: session=xyz; foo=bar"}`,
			want: `message=Cookie: [redacted]`,
		},
		{
			name: "nested_error_object",
			raw:  `{"error":{"code":"bad_param","message":"invalid keyword"}}`,
			want: "error.code=bad_param error.message=invalid keyword",
		},
		{
			name: "plain_text_truncated",
			raw:  strings.Repeat("x", 240),
			want: strings.Repeat("x", 200) + "...",
		},
		{
			name: "multibyte_cjk_truncated_safely",
			raw:  strings.Repeat("测", 210),
			want: strings.Repeat("测", 200) + "...",
		},
		{
			name: "utf8_4096_byte_scan_boundary_safe",
			raw:  strings.Repeat("a", 4095) + "测" + strings.Repeat("b", 20),
			want: strings.Repeat("a", 200) + "...",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, summarizeUpstreamErrorBody([]byte(tc.raw), tc.apiKey))
		})
	}

	var logBuf bytes.Buffer
	common.LogWriterMu.Lock()
	prevErrWriter := gin.DefaultErrorWriter
	gin.DefaultErrorWriter = &logBuf
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultErrorWriter = prevErrWriter
		common.LogWriterMu.Unlock()
	})

	svc := newTestService(nil, func(r *http.Request) (*http.Response, error) {
		return httpTextResponse(http.StatusBadRequest, "application/json", `{"code":400,"detail":"invalid param for upstream-fixture-tok","token":"leak_me"}`), nil
	})
	_, _, rErr := svc.Search(context.Background(), SearchRequest{Platform: "xhs", Query: "secret_query_val", Range: "7d"}, nil)
	require.NotNil(t, rErr)
	assert.Equal(t, http.StatusBadGateway, rErr.HTTPStatus)
	assert.Equal(t, "upstream returned status 400", rErr.Message)

	common.LogWriterMu.RLock()
	logged := logBuf.String()
	common.LogWriterMu.RUnlock()
	assert.Contains(t, logged, "research upstream error:")
	assert.Contains(t, logged, "model=xiaohongshu-search")
	assert.Contains(t, logged, "path=/api/v1/xiaohongshu/app_v2/search_notes")
	assert.NotContains(t, logged, "?keyword=")
	assert.NotContains(t, logged, "secret_query_val")
	assert.Contains(t, logged, "status=400")
	assert.Contains(t, logged, "code=upstream_unavailable")
	assert.Contains(t, logged, "summary=")
	assert.NotContains(t, logged, "leak_me")
	assert.NotContains(t, logged, "upstream-fixture-tok")
}
