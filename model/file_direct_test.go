package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFileQuotaIsSharedByDirectAndServerUploads(t *testing.T) {
	setupFileRecordTestDB(t)
	require.NoError(t, DB.AutoMigrate(&User{}))
	require.NoError(t, DB.Create(&User{Id: 7, Username: "quota-owner", Status: 1}).Error)
	for i := 0; i < DefaultUserMaxFiles-1; i++ {
		require.NoError(t, CreateFile(&File{FileId: fmt.Sprintf("held-%d", i), UserId: 7, FileName: "a", MimeType: "image/png", StorageKey: "a", FileUrl: "https://files.example/a", Status: FileStatusActive}))
	}
	pending := &File{FileId: "direct", UserId: 7, FileName: "a", FileSize: 4, MimeType: "image/png", StorageKey: "direct", FileUrl: "https://files.example/direct", Status: FileStatusUploadPending}
	require.NoError(t, CreateFile(pending))
	require.NoError(t, ConfirmDirectFileUpload(pending.Id, 7, 4, "image/png", time.Now().Add(DefaultFileExpireDuration)))
	server := &File{FileId: "server", UserId: 7, FileName: "a", FileSize: 4, MimeType: "image/png", StorageKey: "server", FileUrl: "https://files.example/server", Status: FileStatusActive, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(DefaultFileExpireDuration)}
	assert.Error(t, CreateActiveFileWithinQuota(server))
	count, err := CountActiveUserFiles(7)
	require.NoError(t, err)
	assert.Equal(t, int64(DefaultUserMaxFiles), count)
}

func TestConfirmFileUploadDoesNotReactivateCompletedOrExpiredRow(t *testing.T) {
	setupFileRecordTestDB(t)
	for _, status := range []int{FileStatusActive, FileStatusExpired, FileStatusDeleted} {
		record := &File{FileId: time.Now().Format("150405.000000000"), UserId: 7, FileName: "a", FileSize: 4, MimeType: "image/png", StorageKey: "a", FileUrl: "https://files.example/a", ExpiresAt: time.Now().Add(time.Hour), Status: status}
		require.NoError(t, CreateFile(record))
		err := ConfirmFileUpload(record.Id, 99, "text/html", time.Now().Add(72*time.Hour))
		assert.Error(t, err)
		after, e := GetFileByFileId(record.FileId)
		require.NoError(t, e)
		assert.Equal(t, status, after.Status)
		assert.Equal(t, int64(4), after.FileSize)
	}
}

func TestInternalFileQuotaPoolIsolatedFromUserFiles(t *testing.T) {
	setupFileRecordTestDB(t)
	require.NoError(t, DB.AutoMigrate(&User{}))
	require.NoError(t, DB.Create(&User{Id: 11, Username: "split-owner", Status: 1}).Error)
	now := time.Now()
	expires := now.Add(DefaultFileExpireDuration)

	// Fill user personal quota to ceiling, plus add internal files across all 3 namespaces
	// (including empty UploadPath matched only via StorageKey prefix).
	personalBatch := make([]*File, 0, DefaultUserMaxFiles)
	for i := range DefaultUserMaxFiles {
		personalBatch = append(personalBatch, &File{
			FileId: fmt.Sprintf("user-%d", i), UserId: 11, FileName: "u.png",
			MimeType: "image/png", StorageKey: fmt.Sprintf("uploads/u_%d.png", i), UploadPath: "uploads",
			FileUrl: fmt.Sprintf("https://files.example/u_%d.png", i), CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
		})
	}
	require.NoError(t, DB.CreateInBatches(personalBatch, 200).Error)

	internalSamples := []struct {
		id, path, key string
	}{
		{"int-frozen", InternalUploadPathInfluencerReferenceFrozen, InternalUploadPathInfluencerReferenceFrozen + "/clip.mp4"},
		{"int-depth", InternalUploadPathInfluencerReferenceDepth, InternalUploadPathInfluencerReferenceDepth + "/depth.mp4"},
		{"int-image", "", InternalUploadPathInfluencerImageFrozen + "/char.png"},
	}
	for _, sample := range internalSamples {
		pending := &File{
			FileId: sample.id, UserId: 11, FileName: "tmp.bin", FileSize: 12, MimeType: "application/octet-stream",
			StorageKey: sample.key, UploadPath: sample.path, FileUrl: "https://files.example/" + sample.key,
			CreatedAt: now, ExpiresAt: expires, Status: FileStatusUploadPending,
		}
		require.NoError(t, CreateFile(pending))
		require.ErrorContains(t, ConfirmDirectFileUpload(pending.Id, 11, 12, "application/octet-stream", expires), "internal file cannot be confirmed in user quota")
		require.NoError(t, ConfirmInternalFileUpload(pending.Id, 11, 12, "application/octet-stream", expires))
	}

	userCount, err := CountActiveUserFiles(11)
	require.NoError(t, err)
	assert.Equal(t, int64(DefaultUserMaxFiles), userCount)

	internalCount, err := CountActiveInternalFiles(11)
	require.NoError(t, err)
	assert.Equal(t, int64(len(internalSamples)), internalCount)

	// User personal upload is blocked by user quota, and internal records cannot enter user quota API.
	assert.ErrorContains(t, CreateActiveFileWithinQuota(&File{
		FileId: "int-via-user", UserId: 11, FileName: "x.png", StorageKey: InternalUploadPathInfluencerImageFrozen + "/x.png",
		UploadPath: InternalUploadPathInfluencerImageFrozen, FileUrl: "https://files.example/x.png", MimeType: "image/png",
		CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
	}), "internal file cannot use user quota")

	// Fill remaining internal quota and verify ceiling enforcement + non-internal rejection.
	remainingInternal := DefaultUserMaxInternalFiles - len(internalSamples)
	internalBatch := make([]*File, 0, remainingInternal)
	for i := range remainingInternal {
		internalBatch = append(internalBatch, &File{
			FileId: fmt.Sprintf("int-fill-%d", i), UserId: 11, FileName: "f.mp4",
			MimeType: "video/mp4", StorageKey: fmt.Sprintf("%s/f_%d.mp4", InternalUploadPathInfluencerReferenceFrozen, i),
			UploadPath: InternalUploadPathInfluencerReferenceFrozen, FileUrl: fmt.Sprintf("https://files.example/int_%d.mp4", i),
			CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
		})
	}
	require.NoError(t, DB.CreateInBatches(internalBatch, 200).Error)

	overflow := &File{
		FileId: "int-overflow", UserId: 11, FileName: "over.mp4", FileSize: 8, MimeType: "video/mp4",
		StorageKey: InternalUploadPathInfluencerReferenceDepth + "/over.mp4", UploadPath: InternalUploadPathInfluencerReferenceDepth,
		FileUrl: "https://files.example/over.mp4", CreatedAt: now, ExpiresAt: expires, Status: FileStatusUploadPending,
	}
	require.NoError(t, CreateFile(overflow))
	assert.ErrorContains(t, ConfirmInternalFileUpload(overflow.Id, 11, 8, "video/mp4", expires), "内部文件配额已耗尽")

	personalPending := &File{
		FileId: "user-via-internal", UserId: 11, FileName: "u.png", FileSize: 4, MimeType: "image/png",
		StorageKey: "uploads/u.png", UploadPath: "uploads", FileUrl: "https://files.example/u.png",
		CreatedAt: now, ExpiresAt: expires, Status: FileStatusUploadPending,
	}
	require.NoError(t, CreateFile(personalPending))
	assert.ErrorContains(t, ConfirmInternalFileUpload(personalPending.Id, 11, 4, "image/png", expires), "user file cannot be confirmed in internal quota")

	// Mixed-case upload_path or storage_key must still resolve to internal quota
	// identically across dialects and be blocked from personal quota helpers.
	mixedPending := &File{
		FileId: "int-mixed-case", UserId: 11, FileName: "m.png", FileSize: 8, MimeType: "image/png",
		StorageKey: "Influencer-Image/frozen/m.png", UploadPath: "Influencer-Image/frozen",
		FileUrl: "https://files.example/Influencer-Image/frozen/m.png", CreatedAt: now, ExpiresAt: expires, Status: FileStatusUploadPending,
	}
	require.True(t, IsInternalFileRecord(mixedPending.UploadPath, mixedPending.StorageKey))
	require.NoError(t, CreateFile(mixedPending))
	require.ErrorContains(t, ConfirmDirectFileUpload(mixedPending.Id, 11, 8, "image/png", expires), "internal file cannot be confirmed in user quota")
	require.ErrorContains(t, CreateActiveFileWithinQuota(&File{
		FileId: "mixed-via-user", UserId: 11, FileName: "m2.png", StorageKey: "uploads/m2.png",
		UploadPath: "Influencer-Reference/depth", FileUrl: "https://files.example/m2.png", MimeType: "image/png",
		CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
	}), "internal file cannot use user quota")

	// Unexpired personalPending consumes 1 user quota slot, while internal
	// overflow/mixedPending rows remain isolated from CountActiveUserFiles.
	userCountBeforeNull, err := CountActiveUserFiles(11)
	require.NoError(t, err)
	assert.Equal(t, int64(DefaultUserMaxFiles+1), userCountBeforeNull)

	// Rows with SQL NULL upload_path must count accurately based on storage_key.
	nullUserFile := &File{
		FileId: "null-user", UserId: 11, FileName: "nu.png", FileSize: 4, MimeType: "image/png",
		StorageKey: "uploads/nu.png", FileUrl: "https://files.example/uploads/nu.png",
		CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
	}
	require.NoError(t, CreateFile(nullUserFile))
	require.NoError(t, DB.Exec("UPDATE files SET upload_path = NULL WHERE id = ?", nullUserFile.Id).Error)
	userCountAfterNull, err := CountActiveUserFiles(11)
	require.NoError(t, err)
	// 2000 active personalBatch + personalPending + nullUserFile.
	assert.Equal(t, int64(DefaultUserMaxFiles+2), userCountAfterNull)

	nullInternalFile := &File{
		FileId: "null-internal", UserId: 11, FileName: "ni.mp4", FileSize: 4, MimeType: "video/mp4",
		StorageKey: InternalUploadPathInfluencerReferenceDepth + "/ni.mp4", FileUrl: "https://files.example/ni.mp4",
		CreatedAt: now, ExpiresAt: expires, Status: FileStatusActive,
	}
	require.NoError(t, CreateFile(nullInternalFile))
	require.NoError(t, DB.Exec("UPDATE files SET upload_path = NULL WHERE id = ?", nullInternalFile.Id).Error)
	internalCountAfterNull, err := CountActiveInternalFiles(11)
	require.NoError(t, err)
	assert.Equal(t, int64(DefaultUserMaxInternalFiles+1), internalCountAfterNull)

	// Expired internal files remain eligible for GetExpiredFiles sweep.
	require.NoError(t, DB.Model(&File{}).Where("file_id = ?", "int-frozen").Update("expires_at", now.Add(-time.Minute)).Error)
	expired, err := GetExpiredFiles(10)
	require.NoError(t, err)
	require.Len(t, expired, 1)
	assert.Equal(t, "int-frozen", expired[0].FileId)
}
