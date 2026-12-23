package dto

// AppBenefitCandidate describes a server-derived Layer 0 free-entitlement
// candidate for surface="app" generation requests. It is never decoded from
// untrusted client billing payloads.
type AppBenefitCandidate struct {
	Kind       string `json:"kind"`
	Strict     bool   `json:"strict,omitempty"`
	DeviceHash string `json:"device_hash,omitempty"`
}

const (
	AppBenefitFreeMultiview         = "free_multiview"
	AppBenefitFreeSingleView1K      = "free_single_view_1k"
	AppBenefitQuarterly2KMultiview  = "quarterly_2k_multiview"
	AppBenefitDailyStyling1K        = "daily_styling_1k"
	AppBenefitUnlimitedImageUpscale = "unlimited_image_upscale"

	AppTierStarter = "starter"
	AppTierWeekly  = "weekly"
	AppTierDaily   = "daily"
)

// AppProductBenefits defines structured perks stored as JSON text in
// app_billing_products.benefits_json and snapshotted onto app_subscriptions.
type AppProductBenefits struct {
	DailyFreeStyling1K       int    `json:"daily_free_styling_1k"`
	UnlimitedImageUpscale    bool   `json:"unlimited_image_upscale"`
	ImageUpscaleDailySoftCap int    `json:"image_upscale_daily_soft_cap"`
	QuarterlyFreeMultiview   int    `json:"quarterly_free_multiview"`
	MaxIdentities            int    `json:"max_identities"`
	PriorityQueue            bool   `json:"priority_queue"`
	TierCode                 string `json:"tier_code,omitempty"`
	NewUserOnly              bool   `json:"new_user_only,omitempty"`
	NonRenewing              bool   `json:"non_renewing,omitempty"`
	DurationDays             int    `json:"duration_days,omitempty"`
}
