package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestFileExpirationCleanup(t *testing.T) {
	if model.DB == nil {
		db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
		require.NoError(t, err)
		model.DB = db
	}
	require.NoError(t, model.DB.AutoMigrate(&model.File{}))

	tempDir := t.TempDir()
	driver := storage.NewLocalStorageDriver(tempDir)
	storage.SetGlobalDriver(driver)

	// Upload a file to storage
	ctx := context.Background()
	storageKey := "avatars/file_test_expired.png"
	_, err := driver.Upload(ctx, storageKey, []byte("fake png data"), "image/png")
	require.NoError(t, err)

	// Verify file exists in storage
	reader, _, _, err := driver.Get(ctx, storageKey)
	require.NoError(t, err)
	_ = reader.Close()

	// Insert file record into DB marked expired in the past
	expiredRecord := model.File{
		FileId:     "file_test_expired",
		UserId:     1,
		FileName:   "expired.png",
		FileSize:   13,
		MimeType:   "image/png",
		StorageKey: storageKey,
		FileUrl:    "https://example.com/expired.png",
		CreatedAt:  time.Now().Add(-80 * time.Hour),
		ExpiresAt:  time.Now().Add(-8 * time.Hour), // Expired 8 hours ago
		Status:     model.FileStatusActive,
	}
	require.NoError(t, model.CreateFile(&expiredRecord))

	// Run cleanup
	cleanupExpiredFiles()

	// Verify file record status changed to FileStatusExpired (2)
	updatedRecord, err := model.GetFileByFileId("file_test_expired")
	require.NoError(t, err)
	assert.Equal(t, model.FileStatusExpired, updatedRecord.Status)

	// Verify file was deleted from storage
	_, _, _, err = driver.Get(ctx, storageKey)
	assert.Error(t, err)
}

func TestFileExpirationCleanupArchivesReusableUploads(t *testing.T) {
	prevDB, prevDriver := model.DB, storage.GetStorageDriver()
	t.Cleanup(func() {
		model.DB = prevDB
		storage.SetGlobalDriver(prevDriver)
	})

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.File{}))

	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)
	ctx := context.Background()
	now := time.Now()

	cases := []struct {
		fileID         string
		key            string
		retentionClass string
		initStatus     int
		wantStatus     int
		wantArchivedAt bool
	}{
		{"file_arch_img", "photos/file_arch_img.jpg", model.FileRetentionClassReusableImage, model.FileStatusActive, model.FileStatusArchived, true},
		{"file_arch_vid", "videos/file_arch_vid.mp4", model.FileRetentionClassReferenceVideo, model.FileStatusActive, model.FileStatusArchived, true},
		{"file_exp_eph", "photos/file_exp_eph.jpg", model.FileRetentionClassEphemeral, model.FileStatusActive, model.FileStatusExpired, false},
		{"file_exp_pend", "photos/file_exp_pend.jpg", model.FileRetentionClassReusableImage, model.FileStatusUploadPending, model.FileStatusExpired, false},
	}

	for _, tc := range cases {
		_, err := driver.Upload(ctx, tc.key, []byte("payload"), "application/octet-stream")
		require.NoError(t, err)
		rec := model.File{
			FileId:         tc.fileID,
			UserId:         7,
			FileName:       tc.fileID,
			FileSize:       7,
			MimeType:       "application/octet-stream",
			StorageKey:     tc.key,
			FileUrl:        "https://example.com/" + tc.key,
			CreatedAt:      now.Add(-40 * 24 * time.Hour),
			ExpiresAt:      now.Add(-time.Hour),
			Status:         tc.initStatus,
			RetentionClass: tc.retentionClass,
		}
		require.NoError(t, model.CreateFile(&rec))
	}

	cleanupExpiredFiles()

	for _, tc := range cases {
		got, err := model.GetFileByFileId(tc.fileID)
		require.NoError(t, err)
		assert.Equal(t, tc.wantStatus, got.Status, tc.fileID)
		if tc.wantArchivedAt {
			assert.NotNil(t, got.ArchivedAt, tc.fileID)
		} else {
			assert.Nil(t, got.ArchivedAt, tc.fileID)
		}
		_, _, _, err = driver.Get(ctx, tc.key)
		assert.Error(t, err, tc.fileID)
	}
}

func TestPrepareVideoReferenceMediaManagedFiles(t *testing.T) {
	prevDB, prevDriver := model.DB, storage.GetStorageDriver()
	t.Cleanup(func() {
		model.DB = prevDB
		storage.SetGlobalDriver(prevDriver)
	})

	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, model.DB.AutoMigrate(&model.File{}))

	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)

	mp4Bytes := []byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom")
	ctx := context.Background()
	_, err = driver.Upload(ctx, "uploads/ref_valid.mp4", mp4Bytes, "video/mp4")
	require.NoError(t, err)
	_, err = driver.Upload(ctx, "uploads/ref_expired.mp4", mp4Bytes, "video/mp4")
	require.NoError(t, err)
	_, err = driver.Upload(ctx, "uploads/ref_inactive.mp4", mp4Bytes, "video/mp4")
	require.NoError(t, err)

	now := time.Now()
	const validURL = "https://gateway.example/api/v1/files/download/file_managed_valid"
	const expiredURL = "https://gateway.example/api/v1/files/download/file_managed_expired"
	const inactiveURL = "https://gateway.example/api/v1/files/download/file_managed_inactive"

	for _, rec := range []model.File{
		{
			FileId: "file_managed_valid", UserId: 42, FileName: "ref.mp4", FileSize: int64(len(mp4Bytes)),
			MimeType: "video/mp4", StorageKey: "uploads/ref_valid.mp4",
			DownloadUrl: validURL, FileUrl: validURL,
			CreatedAt: now, ExpiresAt: now.Add(time.Hour), Status: model.FileStatusActive,
		},
		{
			FileId: "file_managed_expired", UserId: 42, FileName: "expired.mp4", FileSize: int64(len(mp4Bytes)),
			MimeType: "video/mp4", StorageKey: "uploads/ref_expired.mp4",
			DownloadUrl: expiredURL, FileUrl: expiredURL,
			CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Minute), Status: model.FileStatusActive,
		},
		{
			FileId: "file_managed_inactive", UserId: 42, FileName: "inactive.mp4", FileSize: int64(len(mp4Bytes)),
			MimeType: "video/mp4", StorageKey: "uploads/ref_inactive.mp4",
			DownloadUrl: inactiveURL, FileUrl: inactiveURL,
			CreatedAt: now, ExpiresAt: now.Add(time.Hour), Status: model.FileStatusExpired,
		},
	} {
		record := rec
		require.NoError(t, model.CreateFile(&record))
	}

	newCtx := func(userID int) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Request.Host = "gateway.example"
		if userID > 0 {
			c.Set("id", userID)
		}
		return c
	}

	dataURL, size, err := PrepareVideoReferenceMedia(newCtx(42), "video", validURL, 40<<20)
	require.NoError(t, err)
	assert.Equal(t, "data:video/mp4;base64,AAAAGGZ0eXBtcDQyAAAAAG1wNDJpc29t", dataURL)
	assert.Equal(t, int64(len(mp4Bytes)), size)

	for _, tc := range []struct {
		name     string
		userID   int
		url      string
		maxBytes int64
		wantErr  string
	}{
		{name: "wrong user", userID: 99, url: validURL, maxBytes: 40 << 20, wantErr: "unavailable to this account"},
		{name: "missing user", userID: 0, url: validURL, maxBytes: 40 << 20, wantErr: "unavailable to this account"},
		{name: "expired file", userID: 42, url: expiredURL, maxBytes: 40 << 20, wantErr: "unavailable to this account"},
		{name: "inactive file", userID: 42, url: inactiveURL, maxBytes: 40 << 20, wantErr: "unavailable to this account"},
		{name: "exceeds caller budget", userID: 42, url: validURL, maxBytes: int64(len(mp4Bytes) - 1), wantErr: "exceed the file size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := PrepareVideoReferenceMedia(newCtx(tc.userID), "video", tc.url, tc.maxBytes)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}
