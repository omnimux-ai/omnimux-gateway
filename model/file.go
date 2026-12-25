package model

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	FileStatusActive  = 1
	FileStatusExpired = 2
	FileStatusDeleted = 3
	// FileStatusUploadPending marks a row whose upload ticket was issued but
	// whose object has not been verified yet. Pending rows reserve a user quota
	// slot until confirmed, rejected, or expired so abandoned tickets cannot
	// bypass the per-user file cap.
	FileStatusUploadPending = 4
	// Rejected tickets stay tracked until their write window has elapsed.
	FileStatusUploadRejected = 5
	// FileStatusArchived marks a reusable user upload whose object was purged
	// after inactivity while retaining DB metadata so clients can surface it.
	FileStatusArchived = 6

	FileRetentionClassEphemeral      = "ephemeral"
	FileRetentionClassReferenceVideo = "reference_video"
	FileRetentionClassReusableImage  = "reusable_image"

	DefaultUserMaxFiles                 = 2000
	DefaultUserMaxInternalFiles         = 2000
	DefaultFileExpireDuration           = 72 * time.Hour
	DefaultReferenceVideoExpireDuration = 7 * 24 * time.Hour
	DefaultReusableImageExpireDuration  = 30 * 24 * time.Hour
	DefaultFileTouchThrottleDuration    = 24 * time.Hour

	InternalUploadPathInfluencerReferenceFrozen = "influencer-reference/frozen"
	InternalUploadPathInfluencerReferenceDepth  = "influencer-reference/depth"
	InternalUploadPathInfluencerImageFrozen     = "influencer-image/frozen"
)

// NormalizeFileRetentionClass maps empty or unrecognized retention classes to
// ephemeral so legacy rows stay backward compatible.
func NormalizeFileRetentionClass(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case FileRetentionClassReusableImage:
		return FileRetentionClassReusableImage
	case FileRetentionClassReferenceVideo:
		return FileRetentionClassReferenceVideo
	default:
		return FileRetentionClassEphemeral
	}
}

// IsArchivableRetentionClass reports whether an expired active record should
// transition to FileStatusArchived instead of FileStatusExpired.
func IsArchivableRetentionClass(raw string) bool {
	switch NormalizeFileRetentionClass(raw) {
	case FileRetentionClassReusableImage, FileRetentionClassReferenceVideo:
		return true
	default:
		return false
	}
}

func fileRetentionHoursFromEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	hours, err := strconv.Atoi(raw)
	if err != nil || hours <= 0 || hours > 8760 {
		return fallback
	}
	return time.Duration(hours) * time.Hour
}

// FileRetentionTTL returns the configured active retention window for a class.
func FileRetentionTTL(retentionClass string) time.Duration {
	switch NormalizeFileRetentionClass(retentionClass) {
	case FileRetentionClassReusableImage:
		return fileRetentionHoursFromEnv("INFLUENCER_REUSABLE_IMAGE_TTL_HOURS", DefaultReusableImageExpireDuration)
	case FileRetentionClassReferenceVideo:
		return fileRetentionHoursFromEnv("INFLUENCER_REFERENCE_VIDEO_TTL_HOURS", DefaultReferenceVideoExpireDuration)
	default:
		return DefaultFileExpireDuration
	}
}

// InternalFileUploadPaths lists server-owned temporary storage namespaces whose
// lifecycle is managed separately from a user's personal upload library quota.
var InternalFileUploadPaths = []string{
	InternalUploadPathInfluencerReferenceFrozen,
	InternalUploadPathInfluencerReferenceDepth,
	InternalUploadPathInfluencerImageFrozen,
}

// IsInternalFileRecord reports whether uploadPath or storageKey belongs to an
// internal server-managed temporary file namespace.
func IsInternalFileRecord(uploadPath, storageKey string) bool {
	trimmedPath := strings.ToLower(strings.TrimSpace(uploadPath))
	if slices.Contains(InternalFileUploadPaths, trimmedPath) {
		return true
	}
	trimmedKey := strings.ToLower(strings.TrimSpace(storageKey))
	for _, prefix := range InternalFileUploadPaths {
		if strings.HasPrefix(trimmedKey, prefix+"/") {
			return true
		}
	}
	return false
}

func scopeUserQuotaFiles(db *gorm.DB) *gorm.DB {
	// Include NULL upload_path rows and use LOWER(...) consistently so
	// SQLite, MySQL, and PostgreSQL agree regardless of column collation.
	return db.Where(
		"(upload_path IS NULL OR LOWER(upload_path) NOT IN ?) AND LOWER(storage_key) NOT LIKE ? AND LOWER(storage_key) NOT LIKE ? AND LOWER(storage_key) NOT LIKE ?",
		InternalFileUploadPaths,
		InternalUploadPathInfluencerReferenceFrozen+"/%",
		InternalUploadPathInfluencerReferenceDepth+"/%",
		InternalUploadPathInfluencerImageFrozen+"/%",
	)
}

func scopeInternalQuotaFiles(db *gorm.DB) *gorm.DB {
	return db.Where(
		"(LOWER(upload_path) IN ? OR LOWER(storage_key) LIKE ? OR LOWER(storage_key) LIKE ? OR LOWER(storage_key) LIKE ?)",
		InternalFileUploadPaths,
		InternalUploadPathInfluencerReferenceFrozen+"/%",
		InternalUploadPathInfluencerReferenceDepth+"/%",
		InternalUploadPathInfluencerImageFrozen+"/%",
	)
}

// File stores uploaded file records, expiration time, and storage locations.
type File struct {
	Id             int64      `json:"id" gorm:"primaryKey;autoIncrement"`
	FileId         string     `json:"file_id" gorm:"type:varchar(64);uniqueIndex;not null"`
	UserId         int        `json:"user_id" gorm:"index;not null"`
	FileName       string     `json:"file_name" gorm:"type:varchar(255);not null"`
	OriginalName   string     `json:"original_name" gorm:"type:varchar(255)"`
	FileSize       int64      `json:"file_size" gorm:"not null"`
	MimeType       string     `json:"mime_type" gorm:"type:varchar(128);not null"`
	StorageKey     string     `json:"storage_key" gorm:"type:varchar(512);not null"`
	UploadPath     string     `json:"upload_path" gorm:"type:varchar(255)"`
	FileUrl        string     `json:"file_url" gorm:"type:text;not null"`
	DownloadUrl    string     `json:"download_url" gorm:"type:text"`
	CreatedAt      time.Time  `json:"created_at" gorm:"index;not null"`
	ExpiresAt      time.Time  `json:"expires_at" gorm:"index;not null"`
	Status         int        `json:"status" gorm:"index;default:1"`
	RetentionClass string     `json:"retention_class,omitempty" gorm:"type:varchar(32);index;default:''"`
	LastUsedAt     *time.Time `json:"last_used_at,omitempty" gorm:"index"`
	ArchivedAt     *time.Time `json:"archived_at,omitempty" gorm:"index"`
	// VideoMetadata carries the browser declaration for an
	// influencer_reference_video upload only; every other file keeps NULL.
	// The json serializer writes TEXT as a string on all three dialects, which
	// keeps PostgreSQL from encoding []byte as bytea.
	VideoMetadata json.RawMessage `json:"-" gorm:"type:text;serializer:json"`
}

func (File) TableName() string {
	return "files"
}

// CreateFile inserts a new file record into the database.
func CreateFile(file *File) error {
	if file == nil {
		return errors.New("file cannot be nil")
	}
	if file.CreatedAt.IsZero() {
		file.CreatedAt = time.Now()
	}
	if file.ExpiresAt.IsZero() {
		file.ExpiresAt = file.CreatedAt.Add(FileRetentionTTL(file.RetentionClass))
	}
	if file.Status == 0 {
		file.Status = FileStatusActive
	}
	return DB.Create(file).Error
}

// GetFileByFileId finds a single file by public file_id.
func GetFileByFileId(fileId string) (*File, error) {
	var f File
	err := DB.Where("file_id = ?", fileId).First(&f).Error
	if err != nil {
		return nil, err
	}
	return &f, nil
}

// GetUniqueFileByURL restores a frozen reference without accepting ambiguous records.
func GetUniqueFileByURL(ctx context.Context, fileURL string) (*File, error) {
	var files []File
	if err := DB.WithContext(ctx).Where("file_url = ?", fileURL).Limit(2).Find(&files).Error; err != nil {
		return nil, err
	}
	if len(files) != 1 || files[0].FileUrl != fileURL {
		return nil, errors.New("file URL is missing or ambiguous")
	}
	return &files[0], nil
}

var quotaCountedFileStatuses = []int{FileStatusActive, FileStatusUploadPending}

// CountActiveUserFiles returns the count of active and unexpired upload-pending
// personal files for a user so unconfirmed presigned tickets cannot bypass file quotas.
func CountActiveUserFiles(userId int) (int64, error) {
	var count int64
	now := time.Now()
	err := scopeUserQuotaFiles(DB.Model(&File{})).
		Where("user_id = ? AND status IN ? AND expires_at > ?", userId, quotaCountedFileStatuses, now).
		Count(&count).Error
	return count, err
}

// CountActiveInternalFiles returns the count of active, non-expired internal temporary files for a user.
func CountActiveInternalFiles(userId int) (int64, error) {
	var count int64
	now := time.Now()
	err := scopeInternalQuotaFiles(DB.Model(&File{})).
		Where("user_id = ? AND status = ? AND expires_at > ?", userId, FileStatusActive, now).
		Count(&count).Error
	return count, err
}

// CountOtherActiveUserFiles counts active and pending unexpired personal files
// excluding one pending row currently being confirmed.
func CountOtherActiveUserFiles(userId int, excludeID int64) (int64, error) {
	var count int64
	now := time.Now()
	err := scopeUserQuotaFiles(DB.Model(&File{})).
		Where("user_id = ? AND id <> ? AND status IN ? AND expires_at > ?", userId, excludeID, quotaCountedFileStatuses, now).
		Count(&count).Error
	return count, err
}

// GetExpiredFiles retrieves a batch of files that have exceeded expires_at:
// active rows whose 72-hour window closed, plus upload-pending rows whose ticket
// window closed without ever being confirmed. A pending row may have no object
// at all; deletion tolerates a missing key.
func GetExpiredFiles(batchSize int) ([]*File, error) {
	var files []*File
	now := time.Now()
	err := DB.Where("status IN ? AND expires_at <= ?", []int{FileStatusActive, FileStatusUploadPending, FileStatusUploadRejected}, now).
		Limit(batchSize).
		Find(&files).Error
	return files, err
}

// ConfirmFileUpload promotes an upload-pending record to a normal active file
// and records the size and content type observed in storage.
func ConfirmFileUpload(id int64, fileSize int64, mimeType string, expiresAt time.Time) error {
	result := DB.Model(&File{}).Where("id = ? AND status = ? AND expires_at > ?", id, FileStatusUploadPending, time.Now()).Updates(map[string]any{
		"status": FileStatusActive, "file_size": fileSize, "mime_type": mimeType, "expires_at": expiresAt,
	})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("upload is no longer pending")
	}
	return nil
}

// CreateActiveFileWithinQuota shares the owner lock with direct confirmations.
func CreateActiveFileWithinQuota(file *File) error {
	if file == nil {
		return errors.New("file cannot be nil")
	}
	if IsInternalFileRecord(file.UploadPath, file.StorageKey) {
		return errors.New("internal file cannot use user quota")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var owner User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", file.UserId).First(&owner).Error; err != nil {
			return err
		}
		var count int64
		if err := scopeUserQuotaFiles(tx.Model(&File{})).Where("user_id = ? AND status IN ? AND expires_at > ?", file.UserId, quotaCountedFileStatuses, time.Now()).Count(&count).Error; err != nil {
			return err
		}
		if count >= DefaultUserMaxFiles {
			return errors.New("文件配额已耗尽")
		}
		return tx.Create(file).Error
	})
}

// CreatePendingFileWithinQuota atomically reserves a quota slot when issuing a
// presigned upload ticket so concurrent or abandoned tickets cannot exceed the cap.
func CreatePendingFileWithinQuota(file *File) error {
	if file == nil {
		return errors.New("file cannot be nil")
	}
	file.Status = FileStatusUploadPending
	return CreateActiveFileWithinQuota(file)
}

// ConfirmDirectFileUpload serializes the user quota check and promotion for one owner.
func ConfirmDirectFileUpload(id int64, userID int, size int64, contentType string, expiresAt time.Time) error {
	return confirmQuotaScopedFileUpload(id, userID, size, contentType, expiresAt, false)
}

// ConfirmInternalFileUpload serializes the internal temporary storage quota check and promotion for one owner.
func ConfirmInternalFileUpload(id int64, userID int, size int64, contentType string, expiresAt time.Time) error {
	return confirmQuotaScopedFileUpload(id, userID, size, contentType, expiresAt, true)
}

func confirmQuotaScopedFileUpload(id int64, userID int, size int64, contentType string, expiresAt time.Time, internal bool) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var owner User
		if err := lockForUpdate(tx).Select("id").Where("id = ?", userID).First(&owner).Error; err != nil {
			return err
		}
		now := time.Now()
		var pending File
		if err := tx.Where("id = ? AND user_id = ? AND status = ? AND expires_at > ?", id, userID, FileStatusUploadPending, now).First(&pending).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New("upload is no longer pending")
			}
			return err
		}
		if IsInternalFileRecord(pending.UploadPath, pending.StorageKey) != internal {
			if internal {
				return errors.New("user file cannot be confirmed in internal quota")
			}
			return errors.New("internal file cannot be confirmed in user quota")
		}
		var count int64
		scoped := scopeUserQuotaFiles(tx.Model(&File{}))
		limit := DefaultUserMaxFiles
		limitErr := "文件配额已耗尽"
		statuses := quotaCountedFileStatuses
		if internal {
			scoped = scopeInternalQuotaFiles(tx.Model(&File{}))
			limit = DefaultUserMaxInternalFiles
			limitErr = "内部文件配额已耗尽"
			statuses = []int{FileStatusActive}
		}
		if err := scoped.Where("user_id = ? AND id <> ? AND status IN ? AND expires_at > ?", userID, id, statuses, now).Count(&count).Error; err != nil {
			return err
		}
		if count >= int64(limit) {
			return errors.New(limitErr)
		}
		result := tx.Model(&File{}).Where("id = ? AND user_id = ? AND status = ? AND expires_at > ?", id, userID, FileStatusUploadPending, now).Updates(map[string]any{
			"status": FileStatusActive, "file_size": size, "mime_type": contentType, "expires_at": expiresAt,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("upload is no longer pending")
		}
		return nil
	})
}

// RejectPendingFileUpload cannot invalidate an already confirmed object.
func RejectPendingFileUpload(id int64) (bool, error) {
	result := DB.Model(&File{}).Where("id = ? AND status = ?", id, FileStatusUploadPending).Update("status", FileStatusUploadRejected)
	return result.RowsAffected == 1, result.Error
}

// MarkFileStatus updates the status of a file record.
func MarkFileStatus(id int64, status int) error {
	return DB.Model(&File{}).Where("id = ?", id).Update("status", status).Error
}

// MarkFileArchived marks a reusable upload archived after storage purge while
// preserving DB metadata so clients can surface the archived state before submit.
func MarkFileArchived(id int64, archivedAt time.Time) error {
	return DB.Model(&File{}).Where("id = ?", id).Updates(map[string]any{
		"status":      FileStatusArchived,
		"archived_at": archivedAt,
	}).Error
}

// GetUserFilesByFileIds fetches owner-scoped file records via the unique file_id index.
func GetUserFilesByFileIds(ctx context.Context, userID int, fileIDs []string) ([]File, error) {
	if DB == nil || userID <= 0 || len(fileIDs) == 0 {
		return nil, nil
	}
	var files []File
	err := DB.WithContext(ctx).Where("user_id = ? AND file_id IN ?", userID, fileIDs).Find(&files).Error
	return files, err
}

// TouchManagedFileIfNeeded slides expires_at forward for active archivable
// uploads only after entering the second half of their TTL window and honoring
// DefaultFileTouchThrottleDuration to bound write amplification.
func TouchManagedFileIfNeeded(ctx context.Context, file *File, now time.Time) (bool, error) {
	if DB == nil || file == nil || file.Id <= 0 || file.Status != FileStatusActive || !IsArchivableRetentionClass(file.RetentionClass) {
		return false, nil
	}
	ttl := FileRetentionTTL(file.RetentionClass)
	if file.ExpiresAt.Sub(now) >= ttl/2 {
		return false, nil
	}
	if file.LastUsedAt != nil && now.Sub(*file.LastUsedAt) < DefaultFileTouchThrottleDuration {
		return false, nil
	}
	nextExpiresAt := now.Add(ttl)
	throttleCutoff := now.Add(-DefaultFileTouchThrottleDuration)
	result := DB.WithContext(ctx).Model(&File{}).
		Where("id = ? AND status = ? AND expires_at > ? AND expires_at < ? AND (last_used_at IS NULL OR last_used_at <= ?)",
			file.Id, FileStatusActive, now, nextExpiresAt, throttleCutoff).
		Updates(map[string]any{
			"expires_at":   nextExpiresAt,
			"last_used_at": now,
		})
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 1 {
		file.ExpiresAt = nextExpiresAt
		touchedAt := now
		file.LastUsedAt = &touchedAt
		return true, nil
	}
	return false, nil
}

// DeleteFilePermanently removes a file record from the database.
func DeleteFilePermanently(id int64) error {
	return DB.Where("id = ?", id).Delete(&File{}).Error
}
