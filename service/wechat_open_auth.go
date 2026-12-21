package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

var (
	ErrWeChatOpenDisabled       = errors.New("wechat open platform auth is disabled")
	ErrWeChatOpenMissingUnionID = errors.New("wechat account is missing unionid")
	ErrWeChatOpenExchangeFailed = errors.New("wechat open platform authorization failed")
)

type WeChatOpenIdentity struct {
	UnionID string
	OpenID  string
}

type weChatOpenTokenResponse struct {
	AccessToken string `json:"access_token"`
	OpenID      string `json:"openid"`
	UnionID     string `json:"unionid"`
	ErrCode     int    `json:"errcode"`
	ErrMsg      string `json:"errmsg"`
}

// BuildWeChatOpenQRAuthURL constructs the standard WeChat Open Platform QR authorization URL.
func BuildWeChatOpenQRAuthURL(appID, redirectURI, state string) string {
	query := url.Values{}
	query.Set("appid", appID)
	query.Set("redirect_uri", redirectURI)
	query.Set("response_type", "code")
	query.Set("scope", "snsapi_login")
	query.Set("state", state)
	return "https://open.weixin.qq.com/connect/qrconnect?" + query.Encode() + "#wechat_redirect"
}

// ExchangeWeChatOpenCode exchanges a one-time OAuth code for a verified unionid.
// It fails closed when unionid is absent so Web and App accounts can never diverge by openid.
func ExchangeWeChatOpenCode(ctx context.Context, appID, appSecret, code string) (*WeChatOpenIdentity, error) {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.WeChatOpenEnabled {
		return nil, ErrWeChatOpenDisabled
	}
	appID = strings.TrimSpace(appID)
	appSecret = strings.TrimSpace(appSecret)
	code = strings.TrimSpace(code)
	if appID == "" || appSecret == "" {
		return nil, ErrWeChatOpenDisabled
	}
	if code == "" {
		return nil, ErrWeChatOpenExchangeFailed
	}

	apiBase := strings.TrimRight(cfg.WeChatOpenAPIBaseURL, "/")
	if apiBase == "" {
		apiBase = "https://api.weixin.qq.com"
	}
	endpoint, err := url.Parse(apiBase + "/sns/oauth2/access_token")
	if err != nil {
		return nil, ErrWeChatOpenExchangeFailed
	}
	q := endpoint.Query()
	q.Set("appid", appID)
	q.Set("secret", appSecret)
	q.Set("code", code)
	q.Set("grant_type", "authorization_code")
	endpoint.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: transport error", ErrWeChatOpenExchangeFailed)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: status=%d", ErrWeChatOpenExchangeFailed, resp.StatusCode)
	}
	var parsed weChatOpenTokenResponse
	if err := common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &parsed); err != nil {
		return nil, fmt.Errorf("%w: malformed response", ErrWeChatOpenExchangeFailed)
	}
	if parsed.ErrCode != 0 {
		return nil, fmt.Errorf("%w: errcode=%d", ErrWeChatOpenExchangeFailed, parsed.ErrCode)
	}
	unionID := strings.TrimSpace(parsed.UnionID)
	if unionID == "" {
		return nil, ErrWeChatOpenMissingUnionID
	}
	return &WeChatOpenIdentity{
		UnionID: unionID,
		OpenID:  strings.TrimSpace(parsed.OpenID),
	}, nil
}
