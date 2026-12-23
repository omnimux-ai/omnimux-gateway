package constant

var StreamingTimeout int
var DifyDebug bool
var MaxFileDownloadMB int
var StreamScannerMaxBufferMB int
var ForceStreamOption bool
var CountToken bool
var GetMediaToken bool
var GetMediaTokenNotStream bool
var UpdateTask bool
var MaxRequestBodyMB int

// PluginConcurrency caps active JavaScript hooks per plugin. Zero uses the
// built-in limit.
var PluginConcurrency int

// PluginMaxParked caps hooks that release an execution slot during utils.fetch.
// Zero uses the plugin's concurrency limit.
var PluginMaxParked int

// PluginIdlePoolSize caps idle runtimes per plugin. Zero uses concurrency.
var PluginIdlePoolSize int
var AnonymousRequestBodyLimitKB int
var AzureDefaultAPIVersion string
var NotifyLimitCount int
var NotificationLimitDurationMinute int
var GenerateDefaultToken bool
var ErrorLogEnabled bool
var TaskQueryLimit int
var TaskTimeoutMinutes int
var GenerationDispatchTimeoutMinutes = 10
var InfluencerImageTaskTimeoutMinutes = 10
var InfluencerVideoTaskTimeoutMinutes = 30
var InfluencerVideoUpscaleTaskTimeoutMinutes = 45
var TaskPollMaxFailures = 20
var TaskPluginProtocolTimeoutSeconds int
var TaskPluginProtocolTickMilliseconds int
var TaskPluginProtocolTickJitterMilliseconds int
var TaskPluginProtocolHeartbeatSeconds int

// temporary variable for sora patch, will be removed in future
var TaskPricePatches []string

// TrustedRedirectDomains is a list of trusted domains for redirect URL validation.
// Domains support subdomain matching (e.g., "example.com" matches "sub.example.com").
var TrustedRedirectDomains []string
