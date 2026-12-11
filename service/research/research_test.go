package research

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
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
		assert.Equal(t, "7", r.URL.Query().Get("publish_time"))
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
