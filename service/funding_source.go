package service

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
)

// ---------------------------------------------------------------------------
// FundingSource — 资金来源接口（钱包 or 订阅）
// ---------------------------------------------------------------------------

// FundingSource 抽象了预扣费的资金来源。
type FundingSource interface {
	// Source 返回资金来源标识："wallet" 或 "subscription"
	Source() string
	// PreConsume 从该资金来源预扣 amount 额度
	PreConsume(amount int) error
	// Settle 根据差额调整资金来源（正数补扣，负数退还）
	Settle(delta int) error
	// Refund 退还所有预扣费
	Refund() error
}

// ---------------------------------------------------------------------------
// WalletFunding — 钱包资金来源实现
// ---------------------------------------------------------------------------

// ErrInsufficientWalletQuota 钱包原子预扣失败（余额不足），未发生任何扣减。
// BillingSession 据此映射为 ErrorCodeInsufficientUserQuota，
// 使 wallet_first 等计费偏好可以回退到订阅。
var ErrInsufficientWalletQuota = errors.New("wallet quota insufficient")

type WalletFunding struct {
	userId   int
	consumed int // 实际预扣的用户额度
}

func (w *WalletFunding) Source() string { return BillingSourceWallet }

func (w *WalletFunding) PreConsume(amount int) error {
	if amount <= 0 {
		return nil
	}
	reserved, err := model.TryReserveUserQuota(w.userId, amount)
	if err != nil {
		return err
	}
	if !reserved {
		return ErrInsufficientWalletQuota
	}
	w.consumed = amount
	return nil
}

func (w *WalletFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return model.DecreaseUserQuota(w.userId, delta, false)
	}
	return model.IncreaseUserQuota(w.userId, -delta, false)
}

func (w *WalletFunding) Refund() error {
	if w.consumed <= 0 {
		return nil
	}
	// IncreaseUserQuota 是 quota += N 的非幂等操作，不能重试，否则会多退额度。
	// 订阅的 RefundSubscriptionPreConsume 有 requestId 幂等保护所以可以重试。
	return model.IncreaseUserQuota(w.userId, w.consumed, false)
}

// ---------------------------------------------------------------------------
// SubscriptionFunding — 订阅资金来源实现
// ---------------------------------------------------------------------------

type SubscriptionFunding struct {
	requestId      string
	userId         int
	modelName      string
	amount         int64 // 预扣的订阅额度（subConsume）
	subscriptionId int
	preConsumed    int64
	postDelta      int64
	walletConsumed int64
	// fork: allowance generation this request's subscription allocation belongs to.
	allowance model.SubscriptionAllowanceRef
	// 以下字段在 PreConsume 成功后填充，供 RelayInfo 同步使用
	AmountTotal     int64
	AmountUsedAfter int64
	PlanId          int
	PlanTitle       string
}

func (s *SubscriptionFunding) Source() string { return BillingSourceSubscription }

func (s *SubscriptionFunding) PreConsume(_ int) error {
	// amount 参数被忽略，使用内部 s.amount（已在构造时根据 preConsumedQuota 计算）
	res, err := model.PreConsumeUserSubscription(s.requestId, s.userId, s.modelName, 0, s.amount)
	if err != nil {
		return err
	}
	s.subscriptionId = res.UserSubscriptionId
	s.preConsumed = res.PreConsumed
	s.AmountTotal = res.AmountTotal
	s.AmountUsedAfter = res.AmountUsedAfter
	// fork: remember the allowance generation this reservation was charged in.
	s.allowance = model.SubscriptionAllowanceRef{Epoch: res.AllowanceEpoch, Allocated: res.PreConsumed}
	// 获取订阅计划信息
	if planInfo, err := model.GetSubscriptionPlanInfoByUserSubscriptionId(res.UserSubscriptionId); err == nil && planInfo != nil {
		s.PlanId = planInfo.PlanId
		s.PlanTitle = planInfo.PlanTitle
	}
	return nil
}

func (s *SubscriptionFunding) Settle(delta int) error {
	if delta == 0 {
		return nil
	}
	result, err := model.SettleUserSubscriptionDelta(s.userId, s.subscriptionId, int64(delta), s.walletConsumed, s.allowance)
	if err != nil {
		return err
	}
	s.postDelta += result.SubscriptionDelta
	s.walletConsumed += result.WalletDelta
	s.allowance = result.Allowance
	s.AmountUsedAfter = result.AmountUsed
	return nil
}

func (s *SubscriptionFunding) Refund() error {
	if s.preConsumed <= 0 {
		return nil
	}
	return refundWithRetry(func() error {
		return model.RefundSubscriptionPreConsume(s.requestId)
	})
}

// ---------------------------------------------------------------------------
// AppBillingFunding — 移动端专属 4 层瀑布流资金来源实现
// ---------------------------------------------------------------------------

type AppBillingFunding struct {
	requestId        string
	taskId           string
	userId           int
	modelName        string
	benefitCandidate *dto.AppBenefitCandidate
	allowFallback    bool
	deviceMaxGrants  int

	reservationKey string
	benefitApplied string
	preConsumed    int64
	reserved       bool
}

func (a *AppBillingFunding) Source() string { return BillingSourceApp }

func (a *AppBillingFunding) PreConsume(amount int) error {
	key := a.requestId
	if key == "" {
		return errors.New("app billing reservation key is required")
	}
	res, err := model.PreConsumeAppBilling(context.Background(), model.AppBillingPreConsumeRequest{
		ReservationKey:      key,
		UserID:              a.userId,
		TaskID:              a.taskId,
		ModelName:           a.modelName,
		Amount:              int64(max(amount, 0)),
		AllowWalletFallback: a.allowFallback,
		BenefitCandidate:    a.benefitCandidate,
		DeviceMaxGrants:     a.deviceMaxGrants,
	})
	if err != nil {
		return err
	}
	a.reservationKey = res.ReservationKey
	a.benefitApplied = res.BenefitApplied
	a.preConsumed = res.TotalQuota
	a.reserved = true
	return nil
}

func (a *AppBillingFunding) Settle(delta int) error {
	if !a.reserved || a.reservationKey == "" {
		return nil
	}
	if a.benefitApplied != "" {
		_, err := model.SettleAppBillingReservation(context.Background(), a.reservationKey, 0, a.allowFallback)
		return err
	}
	actual := max(a.preConsumed+int64(delta), 0)
	applied, err := model.SettleAppBillingReservation(context.Background(), a.reservationKey, actual, setting.AppBillingAllowGatewayWalletFallback())
	if err != nil {
		return err
	}
	a.preConsumed += applied
	return nil
}

func (a *AppBillingFunding) ReserveDelta(delta int) error {
	if !a.reserved || a.reservationKey == "" || delta <= 0 {
		return nil
	}
	if a.benefitApplied != "" {
		return nil
	}
	applied, err := model.ReserveAppBillingDelta(context.Background(), a.reservationKey, int64(delta), a.allowFallback)
	if err != nil {
		return err
	}
	a.preConsumed += applied
	return nil
}

func (a *AppBillingFunding) RollbackDelta(delta int) error {
	if !a.reserved || a.reservationKey == "" || delta <= 0 || a.benefitApplied != "" {
		return nil
	}
	target := max(a.preConsumed-int64(delta), 0)
	applied, err := model.SettleAppBillingReservation(context.Background(), a.reservationKey, target, a.allowFallback)
	if err != nil {
		return err
	}
	a.preConsumed += applied
	return nil
}

func (a *AppBillingFunding) Refund() error {
	if !a.reserved || a.reservationKey == "" {
		return nil
	}
	return refundWithRetry(func() error {
		_, err := model.RefundAppBillingReservation(context.Background(), a.reservationKey)
		return err
	})
}

// refundWithRetry 尝试多次执行退款操作以提高成功率，只能用于基于事务的退款函数！！！！！！
// try to refund with retries, only for refund functions based on transactions!!!
func refundWithRetry(fn func() error) error {
	if fn == nil {
		return nil
	}
	const maxAttempts = 3
	var lastErr error
	for i := range maxAttempts {
		if err := fn(); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if i < maxAttempts-1 {
			time.Sleep(time.Duration(200*(i+1)) * time.Millisecond)
		}
	}
	return lastErr
}
