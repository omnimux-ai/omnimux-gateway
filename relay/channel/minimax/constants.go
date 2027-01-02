package minimax

import (
	"net/http"
	"strings"

	channelconstant "github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// https://www.minimaxi.com/document/guides/chat-model/V2?id=65e0736ab2845de20908e2dd

var ModelList = []string{
	"abab6.5-chat",
	"abab6.5s-chat",
	"abab6-chat",
	"abab5.5-chat",
	"abab5.5s-chat",
	"MiniMax-M2.7",
	"MiniMax-M2.7-highspeed",
	"minimax-asr-1.0",
	"asr-1.0",
	"minimax-speech-2.8-hd",
	"minimax-speech-2.8-turbo",
	"speech-2.8-hd",
	"speech-2.8-turbo",
	"speech-2.6-hd",
	"speech-2.6-turbo",
	"speech-2.5-hd-preview",
	"speech-2.5-turbo-preview",
	"speech-02-hd",
	"speech-02-turbo",
	"speech-01-hd",
	"speech-01-turbo",
	"minimax-voice-clone",
	"minimax-voice-design",
	"MiniMax-M2.1",
	"MiniMax-M2.1-highspeed",
	"MiniMax-M2",
	"MiniMax-M2.5",
	"MiniMax-M2.5-highspeed",
	"image-01",
	"image-01-live",
}

var ChannelName = "minimax"

var speechModelAliases = map[string]string{
	"minimax-asr-1.0":          "asr-1.0",
	"minimax-speech-2.8-hd":    "speech-2.8-hd",
	"minimax-speech-2.8-turbo": "speech-2.8-turbo",
	"minimax-speech-2.6-hd":    "speech-2.6-hd",
	"minimax-speech-2.6-turbo": "speech-2.6-turbo",
	"minimax-speech-02-hd":     "speech-02-hd",
	"minimax-speech-02-turbo":  "speech-02-turbo",
	"minimax-speech-01-hd":     "speech-01-hd",
	"minimax-speech-01-turbo":  "speech-01-turbo",
}

// ResolveBaseURL returns the configured MiniMax base URL without a trailing
// slash, falling back to the channel default when unset.
func ResolveBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return strings.TrimRight(channelconstant.GetChannelBaseURL(channelconstant.ChannelTypeMiniMax), "/")
	}
	return trimmed
}

// ResolveUpstreamSpeechModel maps public minimax-* speech/ASR model names to
// MiniMax upstream wire model names while preserving explicit channel mappings.
func ResolveUpstreamSpeechModel(info *relaycommon.RelayInfo, fallback string) string {
	candidate := ""
	if info != nil {
		if info.ChannelMeta != nil && strings.TrimSpace(info.UpstreamModelName) != "" {
			candidate = strings.TrimSpace(info.UpstreamModelName)
		} else if strings.TrimSpace(info.OriginModelName) != "" {
			candidate = strings.TrimSpace(info.OriginModelName)
		}
	}
	if candidate == "" {
		candidate = strings.TrimSpace(fallback)
	}
	if mapped, ok := speechModelAliases[strings.ToLower(candidate)]; ok {
		return mapped
	}
	return candidate
}

// MapMiniMaxStatusCode maps MiniMax base_resp.status_code values to HTTP statuses.
func MapMiniMaxStatusCode(code int64) int {
	switch code {
	case 1002, 1039, 2205:
		return http.StatusTooManyRequests
	case 1004, 2049:
		return http.StatusUnauthorized
	case 1008:
		return http.StatusPaymentRequired
	case 1026, 1027:
		return http.StatusUnprocessableEntity
	case 2013, 1042, 1043, 2202, 2203, 2204, 2206:
		return http.StatusBadRequest
	case 2038:
		return http.StatusForbidden
	case 1001, 2201:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}
