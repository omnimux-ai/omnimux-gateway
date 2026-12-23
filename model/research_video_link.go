package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	ResearchEntryGateway         = "gateway_research"
	ResearchEntryClientRejected  = "client_rejected"
	ResearchEntryDirectImported  = "direct_imported"
	ResearchEntryShareExtension  = "share_extension"
	ResearchEventStatusSucceeded = "succeeded"
	ResearchEventStatusFailed    = "failed"

	ResearchOpsStatusNew       = "new"
	ResearchOpsStatusReviewing = "reviewing"
	ResearchOpsStatusAdopted   = "adopted"
	ResearchOpsStatusIgnored   = "ignored"

	ResearchLinkAlertConfigOptionKey = "ResearchLinkAlertConfig"
)

var (
	supportedResearchPlatformsOrder = []string{
		"douyin",
		"xiaohongshu",
		"wechat_channels",
		"tiktok",
		"kuaishou",
		"bilibili",
		"instagram",
		"x",
	}
	validResearchOpsStatuses = []string{
		ResearchOpsStatusNew,
		ResearchOpsStatusReviewing,
		ResearchOpsStatusAdopted,
		ResearchOpsStatusIgnored,
	}
	validResearchEntryPoints = []string{
		ResearchEntryGateway,
		ResearchEntryClientRejected,
		ResearchEntryDirectImported,
		ResearchEntryShareExtension,
	}
)

// ResearchVideoImportEvent records one individual video-link import attempt across
// gateway extraction and authenticated client blind-spot intakes.
type ResearchVideoImportEvent struct {
	Id               int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	ImportID         string  `json:"import_id" gorm:"type:varchar(64);not null;uniqueIndex:idx_rvie_import_id"`
	UserID           int     `json:"user_id" gorm:"not null;index:idx_rvie_user_created,priority:1;index:idx_rvie_canonical_user,priority:2"`
	EntryPoint       string  `json:"entry_point" gorm:"type:varchar(32);not null;index"`
	Platform         string  `json:"platform" gorm:"type:varchar(32);not null;index:idx_rvie_platform_created,priority:1"`
	CanonicalKey     string  `json:"canonical_key" gorm:"type:varchar(191);not null;index:idx_rvie_canonical_user,priority:1"`
	VideoID          string  `json:"video_id" gorm:"type:varchar(128);not null"`
	CanonicalURL     string  `json:"canonical_url" gorm:"type:varchar(512);not null"`
	RawHost          string  `json:"raw_host" gorm:"type:varchar(128);not null;index"`
	Status           string  `json:"status" gorm:"type:varchar(24);not null;index:idx_rvie_status_created,priority:1"`
	ErrorCode        string  `json:"error_code" gorm:"type:varchar(64);not null;index"`
	ErrorMessage     string  `json:"error_message" gorm:"type:varchar(255);not null"`
	HTTPStatus       int     `json:"http_status" gorm:"not null"`
	LatencyMs        int64   `json:"latency_ms" gorm:"not null"`
	Title            string  `json:"title" gorm:"type:varchar(255);not null"`
	AuthorHandle     string  `json:"author_handle" gorm:"type:varchar(128);not null"`
	CreatorKeyHandle string  `json:"-" gorm:"-"`
	DurationSec      int     `json:"duration_sec" gorm:"not null"`
	RequestedQuality string  `json:"requested_quality" gorm:"type:varchar(32);not null"`
	SelectedQuality  string  `json:"selected_quality" gorm:"type:varchar(32);not null"`
	CostUSD          float64 `json:"cost_usd" gorm:"not null"`
	RequestID        string  `json:"request_id" gorm:"type:varchar(64);index"`
	LinkedTaskID     string  `json:"linked_task_id" gorm:"type:varchar(128);not null;index"`
	ClientSurface    string  `json:"client_surface" gorm:"type:varchar(32);not null"`
	AppVersion       string  `json:"app_version" gorm:"type:varchar(32);not null"`
	CreatedAt        int64   `json:"created_at" gorm:"not null;index:idx_rvie_created;index:idx_rvie_platform_created,priority:2;index:idx_rvie_status_created,priority:2;index:idx_rvie_user_created,priority:2"`
}

func (ResearchVideoImportEvent) TableName() string {
	return "research_video_import_events"
}

// ResearchVideoLink aggregates normalized reference video links by canonical_key
// for product selection, conversion review, and operational triage.
type ResearchVideoLink struct {
	Id                   int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	CanonicalKey         string `json:"canonical_key" gorm:"type:varchar(191);not null;uniqueIndex:idx_rvl_canonical_key"`
	Platform             string `json:"platform" gorm:"type:varchar(32);not null;index"`
	VideoID              string `json:"video_id" gorm:"type:varchar(128);not null"`
	CanonicalURL         string `json:"canonical_url" gorm:"type:varchar(512);not null"`
	Title                string `json:"title" gorm:"type:varchar(255);not null"`
	AuthorHandle         string `json:"author_handle" gorm:"type:varchar(128);not null"`
	AuthorName           string `json:"author_name" gorm:"type:varchar(128);not null"`
	DurationSec          int    `json:"duration_sec" gorm:"not null"`
	TotalImports         int64  `json:"total_imports" gorm:"not null;index:idx_rvl_total_imports"`
	SuccessCount         int64  `json:"success_count" gorm:"not null"`
	FailureCount         int64  `json:"failure_count" gorm:"not null"`
	UniqueUserCount      int64  `json:"unique_user_count" gorm:"not null;index:idx_rvl_unique_users"`
	RemakeConvertCount   int64  `json:"remake_convert_count" gorm:"not null;index:idx_rvl_remakes"`
	LastStatus           string `json:"last_status" gorm:"type:varchar(24);not null"`
	LastErrorCode        string `json:"last_error_code" gorm:"type:varchar(64);not null"`
	FirstSeenAt          int64  `json:"first_seen_at" gorm:"not null"`
	LastSeenAt           int64  `json:"last_seen_at" gorm:"not null;index:idx_rvl_last_seen"`
	OpsStatus            string `json:"ops_status" gorm:"type:varchar(32);not null;index"`
	OpsNote              string `json:"ops_note" gorm:"type:varchar(500);not null"`
	LinkedExploreSurface string `json:"linked_explore_surface" gorm:"type:varchar(16);not null"`
	LinkedExploreID      string `json:"linked_explore_id" gorm:"type:varchar(128);not null;index"`
	UpdatedAt            int64  `json:"updated_at" gorm:"not null"`
}

func (ResearchVideoLink) TableName() string {
	return "research_video_links"
}

type ResearchPlatformStat struct {
	Platform     string  `json:"platform"`
	TotalImports int64   `json:"total_imports"`
	SuccessCount int64   `json:"success_count"`
	FailureCount int64   `json:"failure_count"`
	SuccessRate  float64 `json:"success_rate"`
}

type ResearchErrorStat struct {
	ErrorCode string `json:"error_code"`
	Count     int64  `json:"count"`
}

type ResearchLinkAlertConfig struct {
	Enabled      bool `json:"enabled"`
	ThresholdPct int  `json:"threshold_pct"`
	MinSamples   int  `json:"min_samples"`
	CooldownMin  int  `json:"cooldown_min"`
	WindowMin    int  `json:"window_min"`
}

type ResearchLinkActiveAlert struct {
	Platform     string  `json:"platform"`
	TotalSamples int64   `json:"total_samples"`
	SuccessRate  float64 `json:"success_rate"`
	ThresholdPct int     `json:"threshold_pct"`
}

type ResearchVideoOverview struct {
	TotalImports   int64                     `json:"total_imports"`
	SuccessCount   int64                     `json:"success_count"`
	FailureCount   int64                     `json:"failure_count"`
	SuccessRate    float64                   `json:"success_rate"`
	UniqueLinks    int64                     `json:"unique_links"`
	UniqueUsers    int64                     `json:"unique_users"`
	RemakeConverts int64                     `json:"remake_converts"`
	PlatformStats  []ResearchPlatformStat    `json:"platform_stats"`
	ErrorStats     []ResearchErrorStat       `json:"error_stats"`
	AlertConfig    ResearchLinkAlertConfig   `json:"alert_config"`
	ActiveAlerts   []ResearchLinkActiveAlert `json:"active_alerts"`
}

type ResearchVideoLinksFilter struct {
	Platform  string
	OpsStatus string
	Query     string
	Sort      string
	SinceTs   int64
	Page      int
	PageSize  int
}

type ResearchVideoLinkOpsPatch struct {
	OpsStatus            *string
	OpsNote              *string
	LinkedExploreSurface *string
	LinkedExploreID      *string
}

type ResearchVideoImportEventsFilter struct {
	Platform   string
	Status     string
	ErrorCode  string
	EntryPoint string
	LinkID     int64
	Query      string
	SinceTs    int64
	Page       int
	PageSize   int
}

func DefaultResearchLinkAlertConfig() ResearchLinkAlertConfig {
	return ResearchLinkAlertConfig{
		Enabled:      true,
		ThresholdPct: 80,
		MinSamples:   10,
		CooldownMin:  30,
		WindowMin:    30,
	}
}

func NormalizeResearchLinkAlertConfig(cfg ResearchLinkAlertConfig) ResearchLinkAlertConfig {
	if cfg.ThresholdPct < 1 || cfg.ThresholdPct > 99 {
		cfg.ThresholdPct = 80
	}
	if cfg.MinSamples < 1 || cfg.MinSamples > 1000 {
		cfg.MinSamples = 10
	}
	if cfg.CooldownMin < 5 || cfg.CooldownMin > 1440 {
		cfg.CooldownMin = 30
	}
	if cfg.WindowMin < 5 || cfg.WindowMin > 1440 {
		cfg.WindowMin = 30
	}
	return cfg
}

func IsValidResearchOpsStatus(status string) bool {
	return slices.Contains(validResearchOpsStatuses, status)
}

func IsValidResearchEntryPoint(entry string) bool {
	return slices.Contains(validResearchEntryPoints, entry)
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func sanitizeResearchEventFields(event *ResearchVideoImportEvent) {
	event.ImportID = truncateRunes(event.ImportID, 64)
	if event.EntryPoint == "" {
		event.EntryPoint = ResearchEntryGateway
	}
	event.EntryPoint = truncateRunes(event.EntryPoint, 32)
	event.Platform = truncateRunes(strings.ToLower(event.Platform), 32)
	event.CanonicalKey = truncateRunes(event.CanonicalKey, 191)
	event.VideoID = truncateRunes(event.VideoID, 128)
	event.CanonicalURL = truncateRunes(event.CanonicalURL, 512)
	event.RawHost = truncateRunes(strings.ToLower(event.RawHost), 128)
	if event.Status != ResearchEventStatusSucceeded {
		event.Status = ResearchEventStatusFailed
	}
	event.ErrorCode = truncateRunes(event.ErrorCode, 64)
	event.ErrorMessage = truncateRunes(event.ErrorMessage, 255)
	event.Title = truncateRunes(event.Title, 255)
	event.AuthorHandle = truncateRunes(event.AuthorHandle, 128)
	event.RequestedQuality = truncateRunes(event.RequestedQuality, 32)
	event.SelectedQuality = truncateRunes(event.SelectedQuality, 32)
	event.RequestID = truncateRunes(event.RequestID, 64)
	event.LinkedTaskID = truncateRunes(event.LinkedTaskID, 128)
	event.ClientSurface = truncateRunes(event.ClientSurface, 32)
	event.AppVersion = truncateRunes(event.AppVersion, 32)
	if event.CreatedAt <= 0 {
		event.CreatedAt = time.Now().Unix()
	}
}

// RecordResearchVideoImport inserts an import event and optionally updates the
// deduplicated canonical link catalog in one portable transaction.
func RecordResearchVideoImport(ctx context.Context, event *ResearchVideoImportEvent, upsertCatalog bool, authorName string) error {
	if DB == nil || event == nil {
		return nil
	}
	sanitizeResearchEventFields(event)
	if event.ImportID == "" {
		return errors.New("import_id is required")
	}

	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(event).Error; err != nil {
			return err
		}
		if !upsertCatalog || event.CanonicalKey == "" {
			return nil
		}

		var locked ResearchVideoLink
		initial := ResearchVideoLink{
			CanonicalKey: event.CanonicalKey,
			Platform:     event.Platform,
			VideoID:      event.VideoID,
			CanonicalURL: event.CanonicalURL,
			Title:        event.Title,
			AuthorHandle: event.AuthorHandle,
			AuthorName:   truncateRunes(authorName, 128),
			DurationSec:  max(0, event.DurationSec),
			OpsStatus:    ResearchOpsStatusNew,
			FirstSeenAt:  event.CreatedAt,
			LastSeenAt:   event.CreatedAt,
			UpdatedAt:    event.CreatedAt,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "canonical_key"}},
			DoNothing: true,
		}).Create(&initial).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Select("id").Where("canonical_key = ?", event.CanonicalKey).First(&locked).Error; err != nil {
			return err
		}

		var uniqueUsers int64
		if err := tx.Model(&ResearchVideoImportEvent{}).
			Where("canonical_key = ? AND user_id > 0", event.CanonicalKey).
			Distinct("user_id").
			Count(&uniqueUsers).Error; err != nil {
			return err
		}

		updates := map[string]any{
			"total_imports":     gorm.Expr("total_imports + 1"),
			"unique_user_count": uniqueUsers,
			"last_status":       event.Status,
			"last_error_code":   event.ErrorCode,
			"last_seen_at":      event.CreatedAt,
			"updated_at":        event.CreatedAt,
		}
		if event.Status == ResearchEventStatusSucceeded {
			updates["success_count"] = gorm.Expr("success_count + 1")
		} else {
			updates["failure_count"] = gorm.Expr("failure_count + 1")
		}
		if event.VideoID != "" {
			updates["video_id"] = event.VideoID
		}
		if event.CanonicalURL != "" {
			updates["canonical_url"] = event.CanonicalURL
		}
		if event.Title != "" {
			updates["title"] = event.Title
		}
		if event.AuthorHandle != "" {
			updates["author_handle"] = event.AuthorHandle
		}
		if cleanName := truncateRunes(authorName, 128); cleanName != "" {
			updates["author_name"] = cleanName
		}
		if event.DurationSec > 0 {
			updates["duration_sec"] = event.DurationSec
		}

		return tx.Model(&ResearchVideoLink{}).
			Where("id = ?", locked.Id).
			Updates(updates).Error
	})
}

// LinkResearchVideoImportTask binds a generated video task to an owner-scoped import_id
// and increments the catalog conversion count exactly once per import event.
// It returns (true, nil) when linked now or already linked idempotently, and
// (false, nil) when the import event has not yet been persisted.
func LinkResearchVideoImportTask(ctx context.Context, userID int, importID, taskID string) (bool, error) {
	if DB == nil || userID <= 0 {
		return false, nil
	}
	importID = truncateRunes(importID, 64)
	taskID = truncateRunes(taskID, 128)
	if importID == "" || taskID == "" {
		return false, nil
	}

	linked := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&ResearchVideoImportEvent{}).
				Where("import_id = ? AND user_id = ?", importID, userID).
				UpdateColumn("linked_task_id", gorm.Expr("linked_task_id")).Error; err != nil {
				return err
			}
		}

		var evt ResearchVideoImportEvent
		res := lockForUpdate(tx).Where("import_id = ? AND user_id = ?", importID, userID).Limit(1).Find(&evt)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if evt.LinkedTaskID != "" {
			linked = true
			return nil
		}

		upd := tx.Model(&ResearchVideoImportEvent{}).
			Where("id = ? AND linked_task_id = ?", evt.Id, "").
			Update("linked_task_id", taskID)
		if upd.Error != nil {
			return upd.Error
		}
		linked = true
		if upd.RowsAffected == 0 || evt.CanonicalKey == "" {
			return nil
		}

		var locked ResearchVideoLink
		if err := lockForUpdate(tx).Select("id").Where("canonical_key = ?", evt.CanonicalKey).First(&locked).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		return tx.Model(&ResearchVideoLink{}).
			Where("id = ?", locked.Id).
			Updates(map[string]any{
				"remake_convert_count": gorm.Expr("remake_convert_count + 1"),
				"updated_at":           time.Now().Unix(),
			}).Error
	})
	return linked, err
}

func GetResearchLinkAlertConfig() (ResearchLinkAlertConfig, error) {
	cfg := DefaultResearchLinkAlertConfig()
	if DB == nil {
		return cfg, nil
	}
	var opt Option
	res := DB.Where(&Option{Key: ResearchLinkAlertConfigOptionKey}).Limit(1).Find(&opt)
	if res.Error != nil {
		return cfg, res.Error
	}
	if res.RowsAffected == 0 || strings.TrimSpace(opt.Value) == "" {
		return cfg, nil
	}
	if err := common.UnmarshalJsonStr(opt.Value, &cfg); err != nil {
		return DefaultResearchLinkAlertConfig(), err
	}
	return NormalizeResearchLinkAlertConfig(cfg), nil
}

func SaveResearchLinkAlertConfig(cfg ResearchLinkAlertConfig) (ResearchLinkAlertConfig, error) {
	normalized := NormalizeResearchLinkAlertConfig(cfg)
	if DB == nil {
		return normalized, nil
	}
	raw, err := common.Marshal(normalized)
	if err != nil {
		return normalized, err
	}
	if err := UpdateOption(ResearchLinkAlertConfigOptionKey, string(raw)); err != nil {
		return normalized, err
	}
	return normalized, nil
}

func QueryResearchWindowPlatformStats(ctx context.Context, sinceTs int64) ([]ResearchPlatformStat, error) {
	return queryResearchWindowPlatformStats(ctx, sinceTs, false)
}

func queryResearchWindowPlatformStats(ctx context.Context, sinceTs int64, excludeClientErrors bool) ([]ResearchPlatformStat, error) {
	if DB == nil {
		return []ResearchPlatformStat{}, nil
	}
	type row struct {
		Platform     string
		TotalImports int64
		SuccessCount int64
		FailureCount int64
	}
	var rows []row
	q := DB.WithContext(ctx).
		Model(&ResearchVideoImportEvent{}).
		Select("platform, COUNT(*) AS total_imports, COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count, COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failure_count", ResearchEventStatusSucceeded, ResearchEventStatusFailed).
		Where("created_at >= ? AND entry_point = ?", sinceTs, ResearchEntryGateway)
	if excludeClientErrors {
		q = q.Where("status = ? OR http_status = 0 OR http_status >= ?", ResearchEventStatusSucceeded, 500)
	}
	err := q.Group("platform").Find(&rows).Error
	if err != nil {
		return nil, err
	}

	byPlatform := make(map[string]ResearchPlatformStat, len(rows))
	for _, r := range rows {
		rate := 0.0
		if r.TotalImports > 0 {
			rate = float64(r.SuccessCount) * 100 / float64(r.TotalImports)
		}
		byPlatform[r.Platform] = ResearchPlatformStat{
			Platform:     r.Platform,
			TotalImports: r.TotalImports,
			SuccessCount: r.SuccessCount,
			FailureCount: r.FailureCount,
			SuccessRate:  rate,
		}
	}

	stats := make([]ResearchPlatformStat, 0, len(supportedResearchPlatformsOrder))
	for _, p := range supportedResearchPlatformsOrder {
		if existing, ok := byPlatform[p]; ok {
			stats = append(stats, existing)
		} else {
			stats = append(stats, ResearchPlatformStat{Platform: p})
		}
	}
	slices.SortFunc(stats, func(a, b ResearchPlatformStat) int {
		if a.TotalImports != b.TotalImports {
			if a.TotalImports > b.TotalImports {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Platform, b.Platform)
	})
	return stats, nil
}

func EvaluateActiveResearchAlerts(ctx context.Context, cfg ResearchLinkAlertConfig, now time.Time) ([]ResearchLinkActiveAlert, error) {
	if !cfg.Enabled || DB == nil {
		return []ResearchLinkActiveAlert{}, nil
	}
	sinceTs := now.Add(-time.Duration(cfg.WindowMin) * time.Minute).Unix()
	stats, err := queryResearchWindowPlatformStats(ctx, sinceTs, true)
	if err != nil {
		return nil, err
	}
	alerts := make([]ResearchLinkActiveAlert, 0)
	for _, s := range stats {
		if s.TotalImports < int64(cfg.MinSamples) {
			continue
		}
		if s.SuccessRate < float64(cfg.ThresholdPct) {
			alerts = append(alerts, ResearchLinkActiveAlert{
				Platform:     s.Platform,
				TotalSamples: s.TotalImports,
				SuccessRate:  s.SuccessRate,
				ThresholdPct: cfg.ThresholdPct,
			})
		}
	}
	return alerts, nil
}

func GetResearchVideoOverview(ctx context.Context, sinceTs int64, now time.Time) (*ResearchVideoOverview, error) {
	cfg, _ := GetResearchLinkAlertConfig()
	overview := &ResearchVideoOverview{
		PlatformStats: make([]ResearchPlatformStat, 0),
		ErrorStats:    make([]ResearchErrorStat, 0),
		AlertConfig:   cfg,
		ActiveAlerts:  make([]ResearchLinkActiveAlert, 0),
	}
	if DB == nil {
		return overview, nil
	}

	type kpiRow struct {
		TotalImports   int64
		SuccessCount   int64
		FailureCount   int64
		RemakeConverts int64
	}
	var kpi kpiRow
	if err := DB.WithContext(ctx).
		Model(&ResearchVideoImportEvent{}).
		Select(
			"COUNT(*) AS total_imports, COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS success_count, COALESCE(SUM(CASE WHEN status = ? THEN 1 ELSE 0 END), 0) AS failure_count, COALESCE(SUM(CASE WHEN linked_task_id != ? THEN 1 ELSE 0 END), 0) AS remake_converts",
			ResearchEventStatusSucceeded, ResearchEventStatusFailed, "",
		).
		Where("created_at >= ?", sinceTs).
		Find(&kpi).Error; err != nil {
		return nil, err
	}

	var uniqueUsers int64
	if err := DB.WithContext(ctx).
		Model(&ResearchVideoImportEvent{}).
		Where("created_at >= ? AND user_id > 0", sinceTs).
		Distinct("user_id").
		Count(&uniqueUsers).Error; err != nil {
		return nil, err
	}

	var uniqueLinks int64
	if err := DB.WithContext(ctx).
		Model(&ResearchVideoImportEvent{}).
		Where("created_at >= ? AND canonical_key != ?", sinceTs, "").
		Distinct("canonical_key").
		Count(&uniqueLinks).Error; err != nil {
		return nil, err
	}

	platformStats, err := QueryResearchWindowPlatformStats(ctx, sinceTs)
	if err != nil {
		return nil, err
	}

	errorStats := make([]ResearchErrorStat, 0)
	if err := DB.WithContext(ctx).
		Model(&ResearchVideoImportEvent{}).
		Select("error_code, COUNT(*) AS count").
		Where("created_at >= ? AND status = ? AND error_code != ?", sinceTs, ResearchEventStatusFailed, "").
		Group("error_code").
		Order("count DESC, error_code ASC").
		Limit(12).
		Find(&errorStats).Error; err != nil {
		return nil, err
	}

	activeAlerts, err := EvaluateActiveResearchAlerts(ctx, cfg, now)
	if err != nil {
		return nil, err
	}

	successRate := 0.0
	if kpi.TotalImports > 0 {
		successRate = float64(kpi.SuccessCount) * 100 / float64(kpi.TotalImports)
	}
	overview.TotalImports = kpi.TotalImports
	overview.SuccessCount = kpi.SuccessCount
	overview.FailureCount = kpi.FailureCount
	overview.SuccessRate = successRate
	overview.UniqueLinks = uniqueLinks
	overview.UniqueUsers = uniqueUsers
	overview.RemakeConverts = kpi.RemakeConverts
	overview.PlatformStats = platformStats
	overview.ErrorStats = errorStats
	overview.ActiveAlerts = activeAlerts
	return overview, nil
}

func ListResearchVideoLinks(ctx context.Context, filter ResearchVideoLinksFilter) ([]ResearchVideoLink, int64, error) {
	if DB == nil {
		return []ResearchVideoLink{}, 0, nil
	}
	page := max(1, filter.Page)
	pageSize := min(100, max(1, filter.PageSize))

	query := DB.WithContext(ctx).Model(&ResearchVideoLink{})
	if filter.SinceTs > 0 {
		query = query.Where("last_seen_at >= ?", filter.SinceTs)
	}
	if filter.Platform != "" && filter.Platform != "all" {
		query = query.Where("platform = ?", filter.Platform)
	}
	if filter.OpsStatus != "" && filter.OpsStatus != "all" {
		query = query.Where("ops_status = ?", filter.OpsStatus)
	}
	if q := strings.ToLower(strings.TrimSpace(filter.Query)); q != "" {
		like := "%" + q + "%"
		query = query.Where(
			"LOWER(title) LIKE ? OR LOWER(canonical_url) LIKE ? OR LOWER(author_handle) LIKE ? OR LOWER(video_id) LIKE ? OR LOWER(linked_explore_id) LIKE ?",
			like, like, like, like, like,
		)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	orderClause := "unique_user_count DESC, total_imports DESC, id DESC"
	switch filter.Sort {
	case "total_imports":
		orderClause = "total_imports DESC, unique_user_count DESC, id DESC"
	case "remake_count":
		orderClause = "remake_convert_count DESC, unique_user_count DESC, id DESC"
	case "failures":
		orderClause = "failure_count DESC, last_seen_at DESC, id DESC"
	case "recent":
		orderClause = "last_seen_at DESC, id DESC"
	}

	items := make([]ResearchVideoLink, 0)
	if err := query.Order(orderClause).Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func UpdateResearchVideoLinkOps(ctx context.Context, id int64, patch ResearchVideoLinkOpsPatch) (*ResearchVideoLink, error) {
	if DB == nil || id <= 0 {
		return nil, gorm.ErrRecordNotFound
	}
	var link ResearchVideoLink
	if err := DB.WithContext(ctx).First(&link, id).Error; err != nil {
		return nil, err
	}

	updates := map[string]any{
		"updated_at": time.Now().Unix(),
	}
	if patch.OpsStatus != nil {
		status := strings.TrimSpace(*patch.OpsStatus)
		if !IsValidResearchOpsStatus(status) {
			return nil, errors.New("invalid ops_status")
		}
		updates["ops_status"] = status
	}
	if patch.OpsNote != nil {
		updates["ops_note"] = truncateRunes(*patch.OpsNote, 500)
	}
	if patch.LinkedExploreSurface != nil {
		surface := strings.ToLower(strings.TrimSpace(*patch.LinkedExploreSurface))
		if surface != "" && surface != "app" && surface != "web" {
			return nil, errors.New("invalid linked_explore_surface")
		}
		updates["linked_explore_surface"] = surface
	}
	if patch.LinkedExploreID != nil {
		exploreID := truncateRunes(*patch.LinkedExploreID, 128)
		updates["linked_explore_id"] = exploreID
		if exploreID == "" && patch.LinkedExploreSurface == nil {
			updates["linked_explore_surface"] = ""
		} else if exploreID != "" && patch.LinkedExploreSurface == nil && link.LinkedExploreSurface == "" {
			updates["linked_explore_surface"] = "app"
		}
	}

	if err := DB.WithContext(ctx).Model(&ResearchVideoLink{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}
	if err := DB.WithContext(ctx).First(&link, id).Error; err != nil {
		return nil, err
	}
	return &link, nil
}

func ListResearchVideoImportEvents(ctx context.Context, filter ResearchVideoImportEventsFilter) ([]ResearchVideoImportEvent, int64, error) {
	if DB == nil {
		return []ResearchVideoImportEvent{}, 0, nil
	}
	page := max(1, filter.Page)
	pageSize := min(100, max(1, filter.PageSize))

	query := DB.WithContext(ctx).Model(&ResearchVideoImportEvent{})
	if filter.LinkID > 0 {
		var link ResearchVideoLink
		res := DB.WithContext(ctx).Select("canonical_key").Where("id = ?", filter.LinkID).Limit(1).Find(&link)
		if res.Error != nil {
			return nil, 0, res.Error
		}
		if res.RowsAffected == 0 || link.CanonicalKey == "" {
			return []ResearchVideoImportEvent{}, 0, nil
		}
		query = query.Where("canonical_key = ?", link.CanonicalKey)
	}
	if filter.SinceTs > 0 {
		query = query.Where("created_at >= ?", filter.SinceTs)
	}
	if filter.Platform != "" && filter.Platform != "all" {
		query = query.Where("platform = ?", filter.Platform)
	}
	if filter.Status != "" && filter.Status != "all" {
		query = query.Where("status = ?", filter.Status)
	}
	if filter.ErrorCode != "" && filter.ErrorCode != "all" {
		query = query.Where("error_code = ?", filter.ErrorCode)
	}
	if filter.EntryPoint != "" && filter.EntryPoint != "all" {
		query = query.Where("entry_point = ?", filter.EntryPoint)
	}
	if q := strings.ToLower(strings.TrimSpace(filter.Query)); q != "" {
		like := "%" + q + "%"
		query = query.Where(
			"LOWER(canonical_url) LIKE ? OR LOWER(raw_host) LIKE ? OR LOWER(error_code) LIKE ? OR LOWER(error_message) LIKE ? OR LOWER(linked_task_id) LIKE ? OR LOWER(request_id) LIKE ?",
			like, like, like, like, like, like,
		)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	items := make([]ResearchVideoImportEvent, 0)
	if err := query.Order("created_at DESC, id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&items).Error; err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func GetResearchVideoImportEventsByIDs(ctx context.Context, ids []int64, limit int) ([]ResearchVideoImportEvent, error) {
	if DB == nil || len(ids) == 0 || limit <= 0 {
		return []ResearchVideoImportEvent{}, nil
	}
	unique := make([]int64, 0, min(len(ids), limit))
	for _, id := range ids {
		if id > 0 && !slices.Contains(unique, id) {
			unique = append(unique, id)
			if len(unique) >= limit {
				break
			}
		}
	}
	if len(unique) == 0 {
		return []ResearchVideoImportEvent{}, nil
	}
	var items []ResearchVideoImportEvent
	if err := DB.WithContext(ctx).Where("id IN ?", unique).Find(&items).Error; err != nil {
		return nil, err
	}
	byID := make(map[int64]ResearchVideoImportEvent, len(items))
	for _, item := range items {
		byID[item.Id] = item
	}
	ordered := make([]ResearchVideoImportEvent, 0, len(unique))
	for _, id := range unique {
		if item, ok := byID[id]; ok {
			ordered = append(ordered, item)
		}
	}
	return ordered, nil
}
