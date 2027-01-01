package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupInfluencerExploreCaptionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "original-caption.sqlite")), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.InfluencerExploreOriginalCaption{}, &model.InfluencerTemplateFeature{}))
	conn, err := db.DB()
	require.NoError(t, err)
	prior := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prior
		require.NoError(t, conn.Close())
	})
	return db
}

func TestInfluencerExploreSourceCaption(t *testing.T) {
	for _, fixture := range []struct{ title, description, want string }{
		{"风有点凉。", "风有点凉。 #日常#穿搭", "风有点凉。"},
		{"镜头转向我", "再拍一条。\r\n一起吗？ #手势", "镜头转向我\n再拍一条。\n一起吗？"},
		{"#风景#路人", "@昵称 🏝️ https://example.com/notes", ""},
		{"✨🌙", "今晚一起看月亮！🌙", "✨🌙\n今晚一起看月亮！🌙"},
		{"", " #生活 #换装 \n", ""},
		{"", "#New Year[话题]# ✨", ""},
		{"收工啦。", "收工啦。 #今天# ", "收工啦。"},
	} {
		assert.Equal(t, fixture.want, buildInfluencerExploreSourceCaption(fixture.title, fixture.description))
	}
}

func TestAdminPutInfluencerExploreCaptionsBindsReviewedOriginals(t *testing.T) {
	setupInfluencerExploreCaptionTestDB(t)
	driver := setupInfluencerExploreTest(t, true)
	engine := influencerExploreTestEngine()
	path := "/api/influencer/admin/explore/:surface/captions"
	engine.PUT(path, AdminPutInfluencerExploreCaptions)
	const surface = influencerExploreSurfaceApp
	const apiPath = "/api/influencer/admin/explore/app/captions"
	const postedID = "7000000000000000031"
	const expected = "这套还有谁没试过？"
	const filename = "a987654321abcdef.mp4"
	const ref = "/api/influencer/explore/media/app/" + filename
	publicRef := driver.GetPublicURL(influencerExploreMediaKey(surface, filename))
	item := InfluencerExploreItem{ID: "look-1", Title: "穿搭展示名", VideoURL: ref}
	saveSnapshot := func(items ...InfluencerExploreItem) {
		raw, err := common.Marshal(InfluencerExploreSnapshot{Version: 1, Surface: surface, Presets: items})
		require.NoError(t, err)
		_, err = driver.Upload(t.Context(), influencerExploreManifestKey(surface), raw, "application/json")
		require.NoError(t, err)
		invalidateInfluencerExploreCache(surface)
	}
	saveSnapshot(item)
	input := influencerExploreCaptionInput{
		TemplateID:        item.ID,
		TemplateVideoURL:  publicRef,
		SourcePlatform:    research.PlatformDouyin,
		SourcePostID:      postedID,
		SourceURL:         "https://www.douyin.com/video/" + postedID,
		SourceTitle:       expected,
		SourceDescription: expected + " #日常",
	}

	run := func(row influencerExploreCaptionInput, flags gin.H, want string) {
		t.Helper()
		flags["items"] = []influencerExploreCaptionInput{row}
		raw, err := common.Marshal(flags)
		require.NoError(t, err)
		response := influencerExploreJSONRequest(t, engine, http.MethodPut, apiPath, string(raw))
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		var body struct {
			Data struct {
				Results []influencerExploreCaptionWriteResult `json:"results"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &body))
		require.Len(t, body.Data.Results, 1)
		assert.Equal(t, want, body.Data.Results[0].Status)
		assert.NotContains(t, response.Body.String(), expected)
	}
	load := func(videoURL string, want string) {
		t.Helper()
		got, err := loadInfluencerExploreOriginalCaption(t.Context(), videoURL)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}

	run(input, gin.H{}, "would_insert")
	load(publicRef, "")
	bad := input
	bad.SourceTitle, bad.SourceDescription = "✨", "#穿搭 @创作者"
	run(bad, gin.H{"dry_run": false}, "invalid")
	bad = input
	bad.SourceURL = "https://www.douyin.com/video/7000000000000000032"
	run(bad, gin.H{"dry_run": false}, "invalid")
	bad = input
	bad.TemplateVideoURL = "https://other.example/new.mp4"
	run(bad, gin.H{"dry_run": false}, "source_mismatch")
	run(input, gin.H{"dry_run": false}, "inserted")
	run(input, gin.H{"dry_run": false}, "unchanged")
	load(publicRef, expected)
	load(ref, expected)
	load(publicRef+"?token=not-a-catalog-reference", "")
	match, err := findInfluencerExploreVideoMatch(t.Context(), publicRef)
	require.NoError(t, err)
	require.NotNil(t, match)
	require.False(t, match.Ambiguous)
	locked := &model.InfluencerWorkCaptionSource{TemplateID: match.Item.ID, VideoRef: match.VideoRef}

	bad = input
	bad.SourceTitle, bad.SourceDescription = "试图覆盖原文", ""
	run(bad, gin.H{"dry_run": false}, "conflict")
	load(publicRef, expected)

	public := influencerExploreJSONRequest(t, engine, http.MethodGet, "/api/influencer/explore?surface=app", "")
	require.Equal(t, http.StatusOK, public.Code)
	assert.Contains(t, public.Body.String(), item.Title)
	assert.NotContains(t, public.Body.String(), expected)
	assert.NotContains(t, public.Body.String(), postedID)
	otherItem := item
	otherItem.ID = "look-duplicate"
	saveSnapshot(item, otherItem)
	load(publicRef, "")
	ambiguous, err := findInfluencerExploreVideoMatch(t.Context(), publicRef)
	require.NoError(t, err)
	require.NotNil(t, ambiguous)
	assert.True(t, ambiguous.Ambiguous)
	saveSnapshot(otherItem)
	load(publicRef, "")
	lockedText, err := loadInfluencerExploreWorkCaptionSource(t.Context(), locked)
	require.NoError(t, err)
	assert.Equal(t, expected, lockedText)
	saveSnapshot()
	load(publicRef, "")

	const stagedID = "7000000000000000032"
	const stagedFilename = "f987654321abcdef.mp4"
	const stagedVideo = "/api/influencer/explore/media/app/" + stagedFilename
	staged := influencerExploreCaptionInput{
		TemplateID:       buildPublishTemplateID("douyin:" + stagedID),
		TemplateVideoURL: stagedVideo,
		SourcePlatform:   research.PlatformDouyin,
		SourcePostID:     stagedID,
		SourceURL:        "https://www.douyin.com/video/" + stagedID,
		SourceTitle:      "借一会儿风",
	}
	run(staged, gin.H{"dry_run": false, "stage_missing_templates": true}, "source_mismatch")
	_, err = driver.Upload(t.Context(), influencerExploreMediaKey(surface, stagedFilename), []byte("uploaded-video"), "video/mp4")
	require.NoError(t, err)
	run(staged, gin.H{"dry_run": false}, "source_mismatch")
	run(staged, gin.H{"dry_run": false, "stage_missing_templates": true}, "inserted")
	load(stagedVideo, "")
	saveSnapshot(InfluencerExploreItem{ID: staged.TemplateID, Title: "街拍展示名", VideoURL: stagedVideo})
	load(stagedVideo, "借一会儿风")
}

type captionPublishTestDriver struct {
	*influencerExploreTestDriver
	failManifest bool
}

func (d *captionPublishTestDriver) Upload(ctx context.Context, key string, raw []byte, contentType string) (string, error) {
	if d.failManifest && key == influencerExploreManifestKey(influencerExploreSurfaceApp) {
		return "", errors.New("manifest unavailable")
	}
	return d.influencerExploreTestDriver.Upload(ctx, key, raw, contentType)
}

func TestAdminPublishInfluencerExploreLinkSavesOriginalCaption(t *testing.T) {
	db := setupInfluencerExploreCaptionTestDB(t)
	driver := &captionPublishTestDriver{influencerExploreTestDriver: setupInfluencerExploreTest(t, true)}
	storage.SetGlobalDriver(driver)
	engine := influencerExploreTestEngine()
	const original = "再跳最后一次！"
	const postID = "7000000000000000001"
	const sourceURL = "https://www.douyin.com/video/" + postID
	fetchedCaption := original

	oldResolve, oldDownload := influencerExploreResearchVideoFn, influencerExploreDownloadVideoFn
	oldPrepare, oldRecognize := service.InfluencerTemplateMediaPreparer, service.InfluencerTemplateRecognizer
	t.Cleanup(func() {
		influencerExploreResearchVideoFn, influencerExploreDownloadVideoFn = oldResolve, oldDownload
		service.InfluencerTemplateMediaPreparer, service.InfluencerTemplateRecognizer = oldPrepare, oldRecognize
	})
	influencerExploreResearchVideoFn = func(_ context.Context, req research.VideoRequest, _ research.ChargeCallback) (*research.ResolvedVideo, *research.DryRunPreview, *research.ResearchError) {
		assert.Equal(t, sourceURL, req.URL)
		return &research.ResolvedVideo{
			ID:          postID,
			Platform:    research.PlatformDouyin,
			Title:       fetchedCaption + " #手势舞",
			Description: fetchedCaption,
			URL:         sourceURL,
			Variants:    []research.ResolvedVideoVariant{{UpstreamURL: "https://cdn.example/source.mp4", Codec: "h264"}},
		}, nil, nil
	}
	mp4 := influencerExploreSampleMP4()
	influencerExploreDownloadVideoFn = func(_ context.Context, _ string, _ string, dst string, _ int64, _ uint64) (int64, string, []byte, error) {
		require.NoError(t, os.WriteFile(dst, mp4, 0o600))
		return int64(len(mp4)), fmt.Sprintf("%x", sha256.Sum256(mp4)), mp4, nil
	}
	cover := influencerExploreSamplePNG(t, 720, 1280)
	service.InfluencerTemplateMediaPreparer = func(context.Context, string, []byte) (service.PreparedTemplateMedia, error) {
		return service.PreparedTemplateMedia{
			Probe:          dto.VideoUpscaleProbeResult{Container: "mp4", Width: 1080, Height: 1920, Duration: 12.4, FrameRate: 30},
			CoverBytes:     cover,
			CoverMIME:      "image/png",
			CoverExt:       "png",
			SampledFrames:  [][]byte{{0xff, 0xd8, 0xff}},
			VideoCodec:     "h264",
			AudioCodec:     "aac",
			ContainerLabel: "mp4",
		}, nil
	}
	service.InfluencerTemplateRecognizer = func(context.Context, service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		return service.InfluencerTemplateRecognitionResult{
			IsFemaleSolo:      true,
			Title:             "随手拍舞模板",
			Category:          "guofeng",
			RemakeFeasibility: 0.9,
			Source:            "vlm",
		}, nil
	}

	publish := func() *httptest.ResponseRecorder {
		return influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", fmt.Sprintf(`{"url":%q}`, sourceURL))
	}
	require.NoError(t, db.Migrator().DropTable(&model.InfluencerExploreOriginalCaption{}))
	failure := publish()
	require.Equal(t, http.StatusServiceUnavailable, failure.Code, failure.Body.String())
	assert.NotContains(t, failure.Body.String(), original)
	unpublished, _, err := readInfluencerExploreSnapshotFresh(t.Context(), driver, influencerExploreSurfaceApp)
	require.NoError(t, err)
	assert.Empty(t, unpublished.Community)
	require.NoError(t, db.AutoMigrate(&model.InfluencerExploreOriginalCaption{}))

	driver.failManifest = true
	failure = publish()
	require.Equal(t, http.StatusInternalServerError, failure.Code, failure.Body.String())
	assert.NotContains(t, failure.Body.String(), original)
	unpublished, _, err = readInfluencerExploreSnapshotFresh(t.Context(), driver, influencerExploreSurfaceApp)
	require.NoError(t, err)
	assert.Empty(t, unpublished.Community)
	fetchedCaption = "作者改过原帖"
	driver.failManifest = false

	response := publish()
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.NotContains(t, response.Body.String(), original)
	snapshot, _, err := readInfluencerExploreSnapshotFresh(t.Context(), driver, influencerExploreSurfaceApp)
	require.NoError(t, err)
	require.Len(t, snapshot.Community, 1)
	caption, err := loadInfluencerExploreOriginalCaption(t.Context(), snapshot.Community[0].VideoURL)
	require.NoError(t, err)
	assert.Equal(t, original, caption)
}
