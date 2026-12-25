package controller

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupFileRetentionTestEnv(t *testing.T) (*gorm.DB, storage.StorageDriver) {
	t.Helper()
	prevDB := model.DB
	prevDriver := storage.GetStorageDriver()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.File{}))
	require.NoError(t, db.Create(&model.User{Id: 41, Username: "owner", AffCode: "aff_owner_41"}).Error)
	require.NoError(t, db.Create(&model.User{Id: 99, Username: "other", AffCode: "aff_other_99"}).Error)
	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		model.DB = prevDB
		storage.SetGlobalDriver(prevDriver)
		_ = sqlDB.Close()
	})
	return db, driver
}

func TestPostInfluencerCLIFilesStatus(t *testing.T) {
	db, _ := setupFileRetentionTestEnv(t)
	now := time.Now()
	archivedAt := now.Add(-2 * time.Hour).UTC().Truncate(time.Second)

	rows := []model.File{
		{
			FileId: "file_active00000001", UserId: 41, FileName: "a.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_active00000001_a.jpg", FileUrl: "https://files.example/a.jpg",
			CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(29 * 24 * time.Hour),
			Status: model.FileStatusActive, RetentionClass: model.FileRetentionClassReusableImage,
		},
		{
			FileId: "file_archived000002", UserId: 41, FileName: "b.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_archived000002_b.jpg", FileUrl: "https://files.example/b.jpg",
			CreatedAt: now.Add(-40 * 24 * time.Hour), ExpiresAt: now.Add(-10 * 24 * time.Hour),
			Status: model.FileStatusArchived, RetentionClass: model.FileRetentionClassReusableImage, ArchivedAt: &archivedAt,
		},
		{
			FileId: "file_stale_arch0003", UserId: 41, FileName: "c.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_stale_arch0003_c.jpg", FileUrl: "https://files.example/c.jpg",
			CreatedAt: now.Add(-31 * 24 * time.Hour), ExpiresAt: now.Add(-time.Minute),
			Status: model.FileStatusActive, RetentionClass: model.FileRetentionClassReusableImage,
		},
		{
			FileId: "file_stale_eph00004", UserId: 41, FileName: "d.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_stale_eph00004_d.jpg", FileUrl: "https://files.example/d.jpg",
			CreatedAt: now.Add(-80 * time.Hour), ExpiresAt: now.Add(-time.Minute),
			Status: model.FileStatusActive, RetentionClass: model.FileRetentionClassEphemeral,
		},
		{
			FileId: "file_expired0000005", UserId: 41, FileName: "e.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_expired0000005_e.jpg", FileUrl: "https://files.example/e.jpg",
			CreatedAt: now.Add(-80 * time.Hour), ExpiresAt: now.Add(-8 * time.Hour),
			Status: model.FileStatusExpired,
		},
		{
			FileId: "file_pending0000006", UserId: 41, FileName: "f.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_pending0000006_f.jpg", FileUrl: "https://files.example/f.jpg",
			CreatedAt: now, ExpiresAt: now.Add(time.Hour), Status: model.FileStatusUploadPending,
		},
		{
			FileId: "file_deleted0000007", UserId: 41, FileName: "g.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_deleted0000007_g.jpg", FileUrl: "https://files.example/g.jpg",
			CreatedAt: now, ExpiresAt: now.Add(time.Hour), Status: model.FileStatusDeleted,
		},
		{
			FileId: "file_otherown000008", UserId: 99, FileName: "h.jpg", FileSize: 100, MimeType: "image/jpeg",
			StorageKey: "photos/file_otherown000008_h.jpg", FileUrl: "https://files.example/h.jpg",
			CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour),
			Status: model.FileStatusActive, RetentionClass: model.FileRetentionClassReusableImage,
		},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/api/influencer/v1/files/status", func(c *gin.Context) {
		c.Set("influencer_creation_api", true)
		c.Set("id", 41)
		c.Next()
	}, PostInfluencerCLIFilesStatus)

	callStatus := func(payload any) *httptest.ResponseRecorder {
		raw, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/files/status", bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	rec := callStatus(map[string]any{
		"file_ids": []string{
			"file_active00000001",
			"file_active00000001", // duplicate should be deduped
			"file_archived000002",
			"file_stale_arch0003",
			"file_stale_eph00004",
			"file_expired0000005",
			"file_pending0000006",
			"file_deleted0000007",
			"file_otherown000008",
			"file_missing0000009",
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp struct {
		Items map[string]influencerFileStatusItem `json:"items"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, "active", resp.Items["file_active00000001"].Status)
	assert.Equal(t, "reusable_image", resp.Items["file_active00000001"].RetentionClass)
	assert.NotEmpty(t, resp.Items["file_active00000001"].ExpiresAt)

	assert.Equal(t, "archived", resp.Items["file_archived000002"].Status)
	assert.Equal(t, archivedAt.Format(time.RFC3339), resp.Items["file_archived000002"].ArchivedAt)
	assert.Equal(t, "archived", resp.Items["file_stale_arch0003"].Status)
	assert.Equal(t, "expired", resp.Items["file_stale_eph00004"].Status)
	assert.Equal(t, "expired", resp.Items["file_expired0000005"].Status)
	assert.Equal(t, "missing", resp.Items["file_pending0000006"].Status)
	assert.Equal(t, "missing", resp.Items["file_deleted0000007"].Status)
	assert.Equal(t, "missing", resp.Items["file_otherown000008"].Status)
	assert.Equal(t, "missing", resp.Items["file_missing0000009"].Status)

	// Validation errors: empty, unknown field, bad format, >50 unique items.
	assert.Equal(t, http.StatusBadRequest, callStatus(map[string]any{"file_ids": []string{}}).Code)
	assert.Equal(t, http.StatusBadRequest, callStatus(map[string]any{"file_ids": []string{"file_active00000001"}, "extra": true}).Code)
	assert.Equal(t, http.StatusBadRequest, callStatus(map[string]any{"file_ids": []string{"bad_id"}}).Code)
	tooMany := make([]string, 51)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("file_batchitem_%04d", i)
	}
	assert.Equal(t, http.StatusBadRequest, callStatus(map[string]any{"file_ids": tooMany}).Code)
}

func TestFileUploadRetentionPurposeAndTouchOnUse(t *testing.T) {
	setupFileRetentionTestEnv(t)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/api/v1/files/upload/stream", func(c *gin.Context) {
		c.Set("id", 41)
		c.Next()
	}, FileUploadStream)

	uploadStream := func(purpose, fileName, contentType string, content []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("purpose", purpose)
		_ = w.WriteField("file_name", fileName)
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, fileName))
		h.Set("Content-Type", contentType)
		part, err := w.CreatePart(h)
		require.NoError(t, err)
		_, err = part.Write(content)
		require.NoError(t, err)
		require.NoError(t, w.Close())

		req := httptest.NewRequest(http.MethodPost, "/api/v1/files/upload/stream", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// Reusable image gets ~30d retention.
	imgRec := uploadStream("influencer_reusable_image", "look.jpg", "image/jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10})
	require.Equal(t, http.StatusOK, imgRec.Code, imgRec.Body.String())
	var imgResp struct {
		Data struct {
			FileID         string `json:"file_id"`
			RetentionClass string `json:"retention_class"`
			ExpiresAt      string `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(imgRec.Body.Bytes(), &imgResp))
	assert.Equal(t, "reusable_image", imgResp.Data.RetentionClass)
	exp, err := time.Parse(time.RFC3339, imgResp.Data.ExpiresAt)
	require.NoError(t, err)
	assert.Greater(t, time.Until(exp), 29*24*time.Hour)

	// App reference video gets ~7d retention.
	vidBytes := []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x00, 0x00, 'i', 's', 'o', 'm'}
	vidRec := uploadStream("influencer_app_reference_video", "clip.mp4", "video/mp4", vidBytes)
	require.Equal(t, http.StatusOK, vidRec.Code, vidRec.Body.String())
	var vidResp struct {
		Data struct {
			RetentionClass string `json:"retention_class"`
			ExpiresAt      string `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(vidRec.Body.Bytes(), &vidResp))
	assert.Equal(t, "reference_video", vidResp.Data.RetentionClass)
	vidExp, err := time.Parse(time.RFC3339, vidResp.Data.ExpiresAt)
	require.NoError(t, err)
	assert.Greater(t, time.Until(vidExp), 6*24*time.Hour)
	assert.Less(t, time.Until(vidExp), 8*24*time.Hour)

	// Mismatched MIME and whitespace-padded reserved purpose rejected.
	assert.Equal(t, http.StatusBadRequest, uploadStream("influencer_reusable_image", "bad.mp4", "video/mp4", vidBytes).Code)
	assert.Equal(t, http.StatusBadRequest, uploadStream("influencer_app_reference_video", "bad.jpg", "image/jpeg", []byte{0xFF, 0xD8, 0xFF}).Code)
	assert.Equal(t, http.StatusBadRequest, uploadStream(" influencer_reference_video ", "bypass.jpg", "image/jpeg", []byte{0xFF, 0xD8, 0xFF}).Code)

	// Unknown purpose stays ephemeral (~72h).
	ephRec := uploadStream("", "tmp.jpg", "image/jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0})
	require.Equal(t, http.StatusOK, ephRec.Code, ephRec.Body.String())
	var ephResp struct {
		Data struct {
			RetentionClass string `json:"retention_class"`
			ExpiresAt      string `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(ephRec.Body.Bytes(), &ephResp))
	assert.Equal(t, "ephemeral", ephResp.Data.RetentionClass)
	ephExp, err := time.Parse(time.RFC3339, ephResp.Data.ExpiresAt)
	require.NoError(t, err)
	assert.Less(t, time.Until(ephExp), 73*time.Hour)

	// Sliding TTL touch-on-use honors half-window and 24h throttle.
	rec, err := model.GetFileByFileId(imgResp.Data.FileID)
	require.NoError(t, err)
	now := time.Now()
	touched, err := model.TouchManagedFileIfNeeded(context.Background(), rec, now)
	require.NoError(t, err)
	assert.False(t, touched, "fresh 30d image must not touch db")

	// Move expiry into second half (< 15d left).
	rec.ExpiresAt = now.Add(10 * 24 * time.Hour)
	require.NoError(t, model.DB.Model(rec).Update("expires_at", rec.ExpiresAt).Error)
	touched, err = model.TouchManagedFileIfNeeded(context.Background(), rec, now)
	require.NoError(t, err)
	assert.True(t, touched)
	assert.Greater(t, rec.ExpiresAt.Sub(now), 29*24*time.Hour)

	// Immediately retrying must be throttled by 24h LastUsedAt gate even if expiry dropped again.
	rec.ExpiresAt = now.Add(5 * 24 * time.Hour)
	touched, err = model.TouchManagedFileIfNeeded(context.Background(), rec, now.Add(time.Hour))
	require.NoError(t, err)
	assert.False(t, touched)

	// Stale struct with expired DB row must not resurrect expires_at (cleanup race guard).
	require.NoError(t, model.DB.Model(rec).Updates(map[string]any{
		"expires_at":   now.Add(-time.Minute),
		"last_used_at": nil,
	}).Error)
	stale := *rec
	stale.ExpiresAt = now.Add(5 * 24 * time.Hour)
	stale.LastUsedAt = nil
	touched, err = model.TouchManagedFileIfNeeded(context.Background(), &stale, now)
	require.NoError(t, err)
	assert.False(t, touched)

	// Archived message returned by verifyManagedInfluencerImageFile and excluded from active quota.
	driver := generationMaterialStore(t)
	archivedKey := "photos/file_archived_verify.jpg"
	archivedURL := driver.GetPublicURL(archivedKey)
	require.NoError(t, model.DB.Create(&model.File{
		FileId: "file_archived_verify", UserId: 41, StorageKey: archivedKey, FileUrl: archivedURL,
		Status: model.FileStatusArchived, RetentionClass: model.FileRetentionClassReusableImage,
		CreatedAt: now.Add(-40 * 24 * time.Hour), ExpiresAt: now.Add(-10 * 24 * time.Hour),
	}).Error)
	assert.ErrorIs(t, verifyManagedInfluencerImageFile(context.Background(), 41, archivedURL), errManagedInfluencerImageArchived)
	activeCount, err := model.CountActiveUserFiles(41)
	require.NoError(t, err)
	assert.EqualValues(t, 2, activeCount, "only active video + ephemeral image count (archived + expired excluded)")
}
