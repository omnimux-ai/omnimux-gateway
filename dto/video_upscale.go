package dto

// VideoUpscaleProbeResult holds server-verified metadata extracted from an input
// video prior to submitting a video enhancement job.
type VideoUpscaleProbeResult struct {
	SourceURL      string  `json:"source_url,omitempty"`
	Container      string  `json:"container,omitempty"`
	Width          int     `json:"width"`
	Height         int     `json:"height"`
	Duration       float64 `json:"duration"`
	FrameRate      float64 `json:"fps"`
	ColorTransfer  string  `json:"color_transfer,omitempty"`
	ColorPrimaries string  `json:"color_primaries,omitempty"`
	ColorSpace     string  `json:"color_space,omitempty"`
	IsSDR          bool    `json:"is_sdr"`
	SizeBytes      int64   `json:"size_bytes,omitempty"`
}
