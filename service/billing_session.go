package service

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

// ---------------------------------------------------------------------------
// BillingSession — 统一计费会话
// ---------------------------------------------------------------------------

// BillingSession 封装单次请求的预扣费/结算/退款生命周期。
// 实现 relaycommon.BillingSettler 接口。
type BillingSession struct {
	relayInfo        *relaycommon.RelayInfo
	funding          FundingSource
	preConsumedQuota int    // 实际预扣额度（信任用户可能为 0）
	tokenConsumed    int    // 令牌额度实际扣减量
	extraReserved    int    // 发送前补充预扣的额度（订阅退款时需要单独回滚）
	trusted          bool   // 是否命中信任额度旁路
	settlementDelta  int    // 固定已开始结算的额度差额
	commitErr        error  // 提交结果不明时禁止重放
	partialSettled   bool   // Completed realtime usage has already been charged.
	settled          bool   // Settle 全部完成（资金 + 令牌）
	refunded         bool   // Refund 已调用
	lang             string // 请求声明的语言，为空表示未声明
	mu               sync.Mutex
}

// Settle reconciles delivered usage with the reservation. A known rollback
// can be retried, but an ambiguous commit must never replay its delta.
func (s *BillingSession) Settle(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled || s.refunded {
		return nil
	}
	if s.commitErr != nil {
		return s.commitErr
	}
	if actualQuota < 0 {
		return errors.New("actual quota cannot be negative")
	}
	delta := actualQuota - s.preConsumedQuota
	if s.settlementDelta != 0 && delta != s.settlementDelta {
		return errors.New("cannot change quota during settlement retry")
	}
	if app, ok := s.funding.(*AppBillingFunding); ok && app.benefitApplied != "" {
		if err := app.Settle(0, nil); err != nil {
			return err
		}
		s.settled = true
		return nil
	}
	if delta == 0 {
		s.settled = true
		return nil
	}
	token := settlementToken(s.relayInfo)
	if app, ok := s.funding.(*AppBillingFunding); ok {
		// App reservations have a separate durable lifecycle.
		if err := app.Settle(delta, nil); err != nil {
			return err
		}
		s.settled = true
		return adjustAppSettlementToken(token, delta)
	}
	s.settlementDelta = delta
	if err := s.funding.Settle(delta, token); err != nil {
		if errors.Is(err, model.ErrSettlementCommitUnknown) {
			s.commitErr = err
		}
		return err
	}
	s.syncSubscriptionSettlement()
	s.settled = true
	return nil
}

func adjustAppSettlementToken(token *model.SettlementToken, delta int) error {
	if token == nil {
		return nil
	}
	if delta > 0 {
		return model.DecreaseTokenQuota(token.ID, token.Key, delta)
	}
	return model.IncreaseTokenQuota(token.ID, token.Key, -delta)
}

// SettlePartial charges newly observed cumulative usage without closing the
// session. Retain the initial reservation until final settlement; later usage
// can incur wallet debt, and final settlement only adjusts what is still due.
func (s *BillingSession) SettlePartial(actualQuota int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commitErr != nil {
		return s.commitErr
	}
	if s.settled || s.refunded || s.settlementDelta != 0 {
		return errors.New("billing session is closed")
	}
	if actualQuota < 0 {
		return errors.New("actual quota cannot be negative")
	}
	delta := actualQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}
	token := settlementToken(s.relayInfo)
	if err := s.funding.Settle(delta, token); err != nil {
		if errors.Is(err, model.ErrSettlementCommitUnknown) {
			s.commitErr = err
			s.relayInfo.RealtimeCommitUnknown = true
		}
		return err
	}
	s.partialSettled = true
	s.preConsumedQuota = actualQuota
	s.relayInfo.FinalPreConsumedQuota = actualQuota
	s.syncSubscriptionSettlement()
	if _, ok := s.funding.(*AppBillingFunding); ok {
		if err := adjustAppSettlementToken(token, delta); err != nil {
			return err
		}
	}
	if token != nil {
		s.tokenConsumed += delta
	}
	return nil
}

func (s *BillingSession) syncSubscriptionSettlement() {
	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		s.relayInfo.SubscriptionPostDelta = sub.postDelta
		s.relayInfo.SubscriptionWalletConsumed = sub.walletConsumed
		s.relayInfo.SubscriptionAllowanceEpoch = sub.allowance.Epoch
		s.relayInfo.SubscriptionAllowanceAllocated = sub.allowance.Allocated
		s.relayInfo.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter - sub.postDelta
	}
}

// Refund 退还所有预扣费，幂等安全，异步执行。
func (s *BillingSession) Refund(c *gin.Context) {
	s.mu.Lock()
	if s.settled || s.refunded || !s.needsRefundLocked() {
		s.mu.Unlock()
		return
	}
	s.refunded = true
	s.mu.Unlock()

	logger.LogInfo(c, common.LogText("user %d request failed, refunding the pre-consumed quota (token_quota=%s, funding=%s)",
		s.relayInfo.UserId,
		logger.FormatQuota(s.tokenConsumed),
		s.funding.Source(),
	))

	// 复制需要的值到闭包中
	tokenId := s.relayInfo.TokenId
	tokenKey := s.relayInfo.TokenKey
	isPlayground := s.relayInfo.IsPlayground
	tokenConsumed := s.tokenConsumed
	extraReserved := s.extraReserved
	subscriptionId := s.relayInfo.SubscriptionId
	// fork: the extra reservation is rolled back against the generation it was charged
	// in; a reset in between must not hand back the newer generation's allowance.
	subscriptionAllowance := model.SubscriptionAllowanceRef{}
	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		subscriptionAllowance = sub.allowance
	}
	funding := s.funding

	gopool.Go(func() {
		// 1) 退还资金来源
		if err := funding.Refund(); err != nil {
			common.SysLog(common.LogText("error refunding billing source: %s", err.Error()))
		}
		if extraReserved > 0 && funding.Source() == BillingSourceSubscription && subscriptionId > 0 {
			if _, err := model.PostConsumeUserSubscriptionDelta(subscriptionId, -int64(extraReserved), subscriptionAllowance); err != nil {
				common.SysLog(common.LogText("error refunding subscription extra reserved quota: %s", err.Error()))
			}
		}
		// 2) 退还令牌额度
		if tokenConsumed > 0 && !isPlayground {
			if err := model.IncreaseTokenQuota(tokenId, tokenKey, tokenConsumed); err != nil {
				common.SysLog(common.LogText("error refunding token quota: %s", err.Error()))
			}
		}
	})
}

// NeedsRefund 返回是否存在需要退还的预扣状态。
func (s *BillingSession) NeedsRefund() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.needsRefundLocked()
}

func (s *BillingSession) needsRefundLocked() bool {
	if s.settled || s.refunded || s.settlementDelta != 0 || s.partialSettled || s.commitErr != nil {
		return false
	}
	if s.tokenConsumed > 0 {
		return true
	}
	// 订阅可能在 tokenConsumed=0 时仍预扣了额度
	if sub, ok := s.funding.(*SubscriptionFunding); ok && sub.preConsumed > 0 {
		return true
	}
	if app, ok := s.funding.(*AppBillingFunding); ok && app.reserved {
		return true
	}
	return false
}

// GetPreConsumedQuota 返回实际预扣的额度。
func (s *BillingSession) GetPreConsumedQuota() int {
	return s.preConsumedQuota
}

func (s *BillingSession) Reserve(targetQuota int) error {
	return s.reserve(targetQuota, false)
}

// ReserveStrict behaves like Reserve but rejects insufficient wallet quota
// instead of admitting wallet debt, and overrides any prior trust bypass.
func (s *BillingSession) ReserveStrict(targetQuota int) error {
	return s.reserve(targetQuota, true)
}

func (s *BillingSession) reserve(targetQuota int, strictAvailable bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	imageRequest := false
	if s.relayInfo != nil {
		_, imageRequest = s.relayInfo.Request.(*dto.ImageRequest)
		imageRequest = imageRequest || s.relayInfo.ImageRequestCount > 0
	}
	requireAvailable := imageRequest || strictAvailable
	if s.settled || s.refunded || s.settlementDelta != 0 || s.commitErr != nil || (s.trusted && !requireAvailable) || targetQuota <= s.preConsumedQuota {
		return nil
	}

	delta := targetQuota - s.preConsumedQuota
	if delta <= 0 {
		return nil
	}

	if err := s.reserveFunding(delta, requireAvailable); err != nil {
		return err
	}
	if err := s.reserveToken(delta); err != nil {
		s.rollbackFundingReserve(delta)
		return err
	}

	s.preConsumedQuota += delta
	s.tokenConsumed += delta
	s.extraReserved += delta
	if requireAvailable {
		s.trusted = false
	}
	s.syncRelayInfo()
	return nil
}

// ---------------------------------------------------------------------------
// PreConsume — 统一预扣费入口（含信任额度旁路）
// ---------------------------------------------------------------------------

// preConsume 执行预扣费：信任检查 -> 令牌预扣 -> 资金来源预扣。
// 任一步骤失败时原子回滚已完成的步骤。
func (s *BillingSession) preConsume(c *gin.Context, quota int) *types.NewAPIError {
	effectiveQuota := quota

	// ---- 信任额度旁路 ----
	if s.shouldTrust(c) {
		s.trusted = true
		effectiveQuota = 0
		logger.LogInfo(c, common.LogText("user %d has enough quota, trusted without pre-consume (funding=%s)", s.relayInfo.UserId, s.funding.Source()))
	} else if effectiveQuota > 0 {
		logger.LogInfo(c, common.LogText("user %d needs pre-consume %s (funding=%s)", s.relayInfo.UserId, logger.FormatQuota(effectiveQuota), s.funding.Source()))
	}

	// ---- 1) 预扣令牌额度 ----
	if effectiveQuota > 0 {
		if err := PreConsumeTokenQuota(s.relayInfo, effectiveQuota); err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		s.tokenConsumed = effectiveQuota
	}

	// ---- 2) 预扣资金来源 ----
	if err := s.funding.PreConsume(effectiveQuota); err != nil {
		// 预扣费失败，回滚令牌额度
		if s.tokenConsumed > 0 && !s.relayInfo.IsPlayground {
			if rollbackErr := model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, s.tokenConsumed); rollbackErr != nil {
				common.SysLog(common.LogText("error rolling back token quota (userId=%d, tokenId=%d, amount=%d, fundingErr=%s): %s",
					s.relayInfo.UserId, s.relayInfo.TokenId, s.tokenConsumed, err.Error(), rollbackErr.Error()))
			}
			s.tokenConsumed = 0
		}
		// TODO: model 层应定义哨兵错误（如 ErrNoActiveSubscription），用 errors.Is 替代字符串匹配
		if errors.Is(err, ErrInsufficientWalletQuota) {
			userQuota, quotaErr := model.GetUserQuota(s.relayInfo.UserId, false)
			if quotaErr != nil {
				userQuota = 0
			}
			return types.NewErrorWithStatusCode(
				errors.New(i18n.T(c, i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": logger.FormatQuota(userQuota)})),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if errors.Is(err, model.ErrAppBillingInsufficientQuota) {
			return types.NewErrorWithStatusCode(
				errors.New(i18n.T(c, i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": logger.FormatQuota(0)})),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		if errors.Is(err, model.ErrAppBenefitNotEligible) {
			return types.NewErrorWithStatusCode(
				err,
				types.ErrorCode("onboarding_benefit_unavailable"), http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		errMsg := err.Error()
		if strings.Contains(errMsg, "no active subscription") || strings.Contains(errMsg, "subscription quota insufficient") {
			return types.NewErrorWithStatusCode(errors.New(i18n.T(c, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": errMsg})), types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}

	s.preConsumedQuota = effectiveQuota
	if app, ok := s.funding.(*AppBillingFunding); ok && app.benefitApplied != "" {
		s.preConsumedQuota = 0
		if s.tokenConsumed > 0 && !s.relayInfo.IsPlayground {
			_ = model.IncreaseTokenQuota(s.relayInfo.TokenId, s.relayInfo.TokenKey, s.tokenConsumed)
			s.tokenConsumed = 0
		}
	}

	// ---- 同步 RelayInfo 兼容字段 ----
	s.syncRelayInfo()

	return nil
}

func (s *BillingSession) reserveFunding(delta int, requireAvailableQuota bool) error {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if requireAvailableQuota {
			// Image quantity is known before submission, including retries and
			// overrides. Reserve atomically instead of admitting wallet debt.
			if err := funding.PreConsume(delta); err != nil {
				if errors.Is(err, ErrInsufficientWalletQuota) {
					return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
				}
				return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
			}
			return nil
		}
		// 与结算补扣（SettleBilling 正差额 → WalletFunding.Settle）语义一致：
		// 全额无条件扣减，余额不足的部分记为欠费（余额可为负），不中断请求，
		// 保证日志记录的预扣额度与用户余额的实际变动始终对账一致。
		// DecreaseUserQuota 仅在数据库错误时失败。
		if err := model.DecreaseUserQuota(funding.userId, delta, false); err != nil {
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		funding.consumed += delta
		return nil
	case *SubscriptionFunding:
		ref, err := model.PostConsumeUserSubscriptionDelta(funding.subscriptionId, int64(delta), funding.allowance)
		if err != nil {
			return types.NewErrorWithStatusCode(
				errors.New(i18n.Translate(s.lang, i18n.MsgQuotaSubscriptionInsufficient, map[string]any{"Error": err.Error()})),
				types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden,
				types.ErrOptionWithSkipRetry(),
				types.ErrOptionWithNoRecordErrorLog(),
			)
		}
		funding.allowance = ref
		return nil
	case *AppBillingFunding:
		if funding.benefitApplied != "" {
			return nil
		}
		if err := funding.ReserveDelta(delta); err != nil {
			if errors.Is(err, model.ErrAppBillingInsufficientQuota) {
				return types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
		}
		return nil
	default:
		return types.NewError(fmt.Errorf("unsupported funding source: %s", s.funding.Source()), types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
	}
}

func (s *BillingSession) rollbackFundingReserve(delta int) {
	switch funding := s.funding.(type) {
	case *WalletFunding:
		if err := model.IncreaseUserQuota(funding.userId, delta, false); err != nil {
			common.SysLog(common.LogText("error rolling back wallet funding reserve: %s", err.Error()))
		} else {
			funding.consumed -= delta
		}
	case *SubscriptionFunding:
		ref, err := model.PostConsumeUserSubscriptionDelta(funding.subscriptionId, -int64(delta), funding.allowance)
		if err != nil {
			common.SysLog(common.LogText("error rolling back subscription funding reserve: %s", err.Error()))
		} else {
			funding.allowance = ref
		}
	case *AppBillingFunding:
		if funding.benefitApplied == "" {
			if err := funding.RollbackDelta(delta); err != nil {
				common.SysLog(common.LogText("error rolling back app billing funding reserve: %s", err.Error()))
			}
		}
	}
}

func (s *BillingSession) reserveToken(delta int) error {
	if delta <= 0 || s.relayInfo.IsPlayground {
		return nil
	}
	if err := PreConsumeTokenQuota(s.relayInfo, delta); err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return nil
}

// shouldTrust 统一信任额度检查，适用于钱包和订阅。
func (s *BillingSession) shouldTrust(c *gin.Context) bool {
	// 异步任务（ForcePreConsume=true）必须预扣全额，不允许信任旁路
	if s.relayInfo.ForcePreConsume {
		return false
	}

	trustQuota := operation_setting.GetQuotaSetting().TrustQuotaUSD * common.QuotaPerUnit
	if trustQuota <= 0 || math.IsNaN(trustQuota) || math.IsInf(trustQuota, 0) {
		return false
	}

	// 检查令牌是否充足
	tokenTrusted := s.relayInfo.TokenUnlimited
	if !tokenTrusted {
		tokenQuota := c.GetInt("token_quota")
		tokenTrusted = float64(tokenQuota) > trustQuota
	}
	if !tokenTrusted {
		return false
	}

	switch s.funding.Source() {
	case BillingSourceWallet:
		return float64(s.relayInfo.UserQuota) > trustQuota
	case BillingSourceSubscription:
		// 订阅不能启用信任旁路。原因：
		// 1. PreConsumeUserSubscription 要求 amount>0 来创建预扣记录并锁定订阅
		// 2. SubscriptionFunding.PreConsume 忽略参数，始终用 s.amount 预扣
		// 3. 若信任旁路将 effectiveQuota 设为 0，会导致 preConsumedQuota 与实际订阅预扣不一致
		return false
	case BillingSourceApp:
		return false
	default:
		return false
	}
}

// syncRelayInfo 将 BillingSession 的状态同步到 RelayInfo 的兼容字段上。
func (s *BillingSession) syncRelayInfo() {
	info := s.relayInfo
	info.FinalPreConsumedQuota = s.preConsumedQuota
	info.BillingSource = s.funding.Source()

	if sub, ok := s.funding.(*SubscriptionFunding); ok {
		info.SubscriptionId = sub.subscriptionId
		info.SubscriptionPreConsumed = sub.preConsumed + int64(s.extraReserved)
		info.SubscriptionPostDelta = 0
		info.SubscriptionAmountTotal = sub.AmountTotal
		info.SubscriptionAmountUsedAfterPreConsume = sub.AmountUsedAfter + int64(s.extraReserved)
		info.SubscriptionPlanId = sub.PlanId
		info.SubscriptionPlanTitle = sub.PlanTitle
		info.SubscriptionAllowanceEpoch = sub.allowance.Epoch
		info.SubscriptionAllowanceAllocated = sub.allowance.Allocated
		info.AppBillingReservationKey = ""
		info.AppBenefitApplied = ""
	} else if app, ok := s.funding.(*AppBillingFunding); ok {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
		info.SubscriptionAllowanceEpoch = 0
		info.SubscriptionAllowanceAllocated = 0
		info.AppBillingReservationKey = app.reservationKey
		info.AppBenefitApplied = app.benefitApplied
	} else {
		info.SubscriptionId = 0
		info.SubscriptionPreConsumed = 0
		info.SubscriptionAllowanceEpoch = 0
		info.SubscriptionAllowanceAllocated = 0
		info.AppBillingReservationKey = ""
		info.AppBenefitApplied = ""
	}
}

// ---------------------------------------------------------------------------
// NewBillingSession 工厂 — 根据计费偏好创建会话并处理回退
// ---------------------------------------------------------------------------

// NewBillingSession 根据用户计费偏好创建 BillingSession，处理 subscription_first / wallet_first 的回退。
func NewBillingSession(c *gin.Context, relayInfo *relaycommon.RelayInfo, preConsumedQuota int) (*BillingSession, *types.NewAPIError) {
	if relayInfo == nil {
		return nil, types.NewError(fmt.Errorf("relayInfo is nil"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}
	if apiErr := CheckGenerationDebt(relayInfo); apiErr != nil {
		return nil, apiErr
	}

	if relayInfo.AppBillingSurface == "app" && setting.IsAppBillingEnabled() {
		taskID := ""
		if relayInfo.TaskRelayInfo != nil {
			taskID = relayInfo.TaskRelayInfo.PublicTaskID
		}
		reservationKey := taskID
		if reservationKey == "" {
			reservationKey = relayInfo.RequestId
		}
		if suffix := strings.TrimSpace(relayInfo.AppBillingReservationKeySuffix); suffix != "" && reservationKey != "" {
			reservationKey += suffix
		}
		if reservationKey == "" {
			reservationKey = common.NewRequestId()
		}
		session := &BillingSession{
			relayInfo: relayInfo,
			lang:      i18n.StatedLang(c),
			funding: &AppBillingFunding{
				requestId:        reservationKey,
				taskId:           taskID,
				userId:           relayInfo.UserId,
				modelName:        relayInfo.GetBillingModelName(),
				benefitCandidate: relayInfo.AppBenefitCandidate,
				allowFallback:    setting.AppBillingAllowGatewayWalletFallback(),
				deviceMaxGrants:  setting.AppBillingOnboardingDeviceMaxGrants(),
			},
		}
		if apiErr := session.preConsume(c, preConsumedQuota); apiErr != nil {
			return nil, apiErr
		}
		return session, nil
	}

	var session *BillingSession
	tryWallet := func() *types.NewAPIError {
		userQuota, err := model.GetUserQuota(relayInfo.UserId, false)
		if err != nil {
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if apiErr := checkWalletFundingQuota(c, userQuota, preConsumedQuota); apiErr != nil {
			return apiErr
		}
		relayInfo.UserQuota = userQuota
		session = &BillingSession{
			relayInfo: relayInfo,
			funding:   &WalletFunding{userId: relayInfo.UserId},
			lang:      i18n.StatedLang(c),
		}
		return session.preConsume(c, preConsumedQuota)
	}

	trySubscription := func() *types.NewAPIError {
		subConsume := max(preConsumedQuota, 1)
		session = &BillingSession{
			relayInfo: relayInfo,
			lang:      i18n.StatedLang(c),
			funding: &SubscriptionFunding{
				requestId: relayInfo.RequestId,
				userId:    relayInfo.UserId,
				modelName: relayInfo.GetBillingModelName(),
				amount:    int64(subConsume),
			},
		}
		// The reservation and session both record the subscription minimum.
		return session.preConsume(c, subConsume)
	}

	if apiErr := tryPreferredFunding(relayInfo, tryWallet, trySubscription); apiErr != nil {
		return nil, apiErr
	}
	return session, nil
}

// CheckTaskFundingAvailability reads the funds for an estimated queue request.
// Dispatch still reserves the charge atomically against current state.
func CheckTaskFundingAvailability(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if apiErr := CheckGenerationDebt(info); apiErr != nil {
		return apiErr
	}
	if info.PriceData.FreeModel {
		return nil
	}
	quota := info.PriceData.Quota
	if info.QuotaClamp != nil || quota < 0 {
		return types.NewErrorWithStatusCode(errors.New("invalid task quote"), types.ErrorCodeModelPriceError,
			http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if info.AppBillingSurface == "app" && setting.IsAppBillingEnabled() {
		fits, err := model.CanCoverAppBilling(
			c.Request.Context(),
			info.UserId,
			int64(max(quota, 0)),
			setting.AppBillingAllowGatewayWalletFallback(),
			info.AppBenefitCandidate,
			setting.AppBillingOnboardingDeviceMaxGrants(),
		)
		if err != nil {
			if errors.Is(err, model.ErrAppBenefitNotEligible) {
				return types.NewErrorWithStatusCode(err, types.ErrorCode("onboarding_benefit_unavailable"),
					http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
			}
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !fits {
			return types.NewErrorWithStatusCode(
				errors.New(i18n.T(c, i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": logger.FormatQuota(0)})),
				types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
				types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return nil
	}
	return tryPreferredFunding(info, func() *types.NewAPIError {
		available, err := model.ReadWalletFundingQuota(info.UserId)
		if err != nil {
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		return checkWalletFundingQuota(c, available, quota)
	}, func() *types.NewAPIError {
		fits, err := model.UserSubscriptionCanCover(c.Request.Context(), info.UserId, int64(max(quota, 1)))
		if err != nil {
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !fits {
			return types.NewErrorWithStatusCode(errors.New("subscription quota insufficient"), types.ErrorCodeInsufficientUserQuota,
				http.StatusForbidden, types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
		}
		return nil
	})
}

func checkWalletFundingQuota(c *gin.Context, available, required int) *types.NewAPIError {
	if available <= 0 {
		return types.NewErrorWithStatusCode(
			errors.New(i18n.T(c, i18n.MsgQuotaUserInsufficient, map[string]any{"Remaining": logger.FormatQuota(available)})),
			types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
			types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	if available < required {
		return types.NewErrorWithStatusCode(
			errors.New(i18n.T(c, i18n.MsgQuotaPreConsumeInsufficient, map[string]any{"Remaining": logger.FormatQuota(available), "Required": logger.FormatQuota(required)})),
			types.ErrorCodeInsufficientUserQuota, http.StatusForbidden,
			types.ErrOptionWithSkipRetry(), types.ErrOptionWithNoRecordErrorLog())
	}
	return nil
}

func tryPreferredFunding(info *relaycommon.RelayInfo, wallet, subscription func() *types.NewAPIError) *types.NewAPIError {
	switch common.NormalizeBillingPreference(info.UserSetting.BillingPreference) {
	case "subscription_only":
		return subscription()
	case "wallet_only":
		return wallet()
	case "wallet_first":
		apiErr := wallet()
		if apiErr != nil && apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota {
			return subscription()
		}
		return apiErr
	default:
		active, err := model.HasActiveUserSubscription(info.UserId)
		if err != nil {
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if !active {
			return wallet()
		}
		apiErr := subscription()
		if apiErr == nil || apiErr.GetErrorCode() != types.ErrorCodeInsufficientUserQuota {
			return apiErr
		}
		allowOverflow, err := model.UserActiveSubscriptionsAllowWalletOverflow(info.UserId)
		if err != nil {
			return types.NewError(err, types.ErrorCodeQueryDataError, types.ErrOptionWithSkipRetry())
		}
		if allowOverflow {
			return wallet()
		}
		return apiErr
	}
}
