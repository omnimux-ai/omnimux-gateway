package model

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/go-redis/redis/v8"
	"gorm.io/gorm"
)

// A failed COMMIT may have reached the server. Replaying the delta could
// charge twice even though both writes were part of the same transaction.
var ErrSettlementCommitUnknown = errors.New("quota settlement commit outcome unknown")

// SettlementToken identifies the token charged alongside the funding source.
// Playground requests have no token.
type SettlementToken struct {
	ID  int
	Key string
}

// QuotaGeneration belongs to the live counters, not to a request. Concurrent
// settlements share it. Expiry and rehydration from SQL start a new generation.
// HSETNX never runs on a missing hash, and metadata refreshes leave it intact.
const quotaGenerationScript = `
redis.call('DEL', KEYS[2])
if redis.call('HEXISTS', KEYS[1], ARGV[1]) == 0 then
  return ''
end
redis.call('HSETNX', KEYS[1], 'QuotaGeneration', ARGV[2])
return redis.call('HGET', KEYS[1], 'QuotaGeneration')`

const matchQuotaGeneration = `
if redis.call('HGET', KEYS[1], 'QuotaGeneration') ~= ARGV[4] then
  return -1
end
`

func settlementCacheGenerations(walletID int, token *SettlementToken) (string, string) {
	if !common.RedisEnabled || common.RDB == nil || (walletID == 0 && token == nil) {
		return "", ""
	}
	// Both rows may be locked until COMMIT. Bound this single Redis round trip.
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	var wallet, tokenHash *redis.Cmd
	_, err := common.RDB.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		if walletID > 0 {
			key := getUserCacheKey(walletID)
			wallet = pipe.Eval(ctx, quotaGenerationScript, []string{key, quotaFillPermitKey(key)}, "Quota", common.GetUUID())
		}
		if token != nil {
			key := getTokenCacheKey(token.Key)
			tokenHash = pipe.Eval(ctx, quotaGenerationScript, []string{key, quotaFillPermitKey(key)}, "RemainQuota", common.GetUUID())
		}
		return nil
	})
	if err != nil {
		common.SysError(common.LogText("failed to identify quota cache generations: %s", err))
	}
	var userGeneration, tokenGeneration string
	if wallet != nil {
		userGeneration, _ = wallet.Text()
	}
	if tokenHash != nil {
		tokenGeneration, _ = tokenHash.Text()
	}
	return userGeneration, tokenGeneration
}

// A failed callback never attempted COMMIT. Once it has succeeded, the
// transaction error alone cannot tell us whether COMMIT took effect.
func settlementTransaction(apply func(*gorm.DB) error) error {
	readyToCommit := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		err := apply(tx)
		readyToCommit = err == nil
		return err
	})
	if err != nil && readyToCommit {
		return fmt.Errorf("%w: %w", ErrSettlementCommitUnknown, err)
	}
	return err
}

// SettleWalletQuota charges the full difference, including wallet arrears.
func SettleWalletQuota(userID, delta int, token *SettlementToken) error {
	if delta == 0 {
		return nil
	}
	if delta < -common.MaxWalletQuota || delta > common.MaxWalletQuota {
		return ErrWalletQuotaLimitExceeded
	}
	return settleQuota(int64(delta), token, userID, nil)
}

// settleQuota applies the funding and token adjustments together for direct SQL writes.
// The subscription adjustment returns the part that reached the wallet. Positive deltas charge quota.
func settleQuota(delta int64, token *SettlementToken, walletID int, subscription func(*gorm.DB) (int64, error)) error {
	if token != nil && (token.ID <= 0 || delta < -common.MaxQuota || delta > common.MaxQuota) {
		return errors.New("invalid token settlement")
	}
	if subscription == nil && walletID <= 0 {
		return errors.New("invalid wallet settlement")
	}
	// Keep batch mode on the existing queues. An instance owns only its
	// own queue and must never reconstruct a Redis balance from that queue.
	walletDelta := delta
	if common.BatchUpdateEnabled {
		if subscription == nil {
			addNewRecord(BatchUpdateTypeUserQuota, walletID, -int(delta))
			if err := cacheDecrUserQuota(walletID, delta); err != nil {
				common.SysError(common.LogText("failed to sync settlement for user %d: %s", walletID, err))
			}
		} else {
			if err := settlementTransaction(func(tx *gorm.DB) error {
				var err error
				walletDelta, err = subscription(tx)
				return err
			}); err != nil {
				return err
			}
			syncSubscriptionSettlementCache(walletID, walletDelta)
		}
		if token != nil {
			addNewRecord(BatchUpdateTypeTokenQuota, token.ID, -int(delta))
			if common.RedisEnabled {
				if _, err := cacheApplyTokenQuotaDelta(token.ID, token.Key, -delta); err != nil {
					common.SysError(common.LogText("failed to sync settlement for token %d: %s", token.ID, err))
				}
			}
		}
		return nil
	}

	var userGeneration, tokenGeneration string
	var commitErr error
	// Never send a paired adjustment to two independent batch queues.
	for attempt := range 2 {
		tokenWriteFailed := false
		err := settlementTransaction(func(tx *gorm.DB) error {
			var err error
			switch {
			case subscription != nil:
				walletDelta, err = subscription(tx)
			case delta > 0:
				err = applyUserQuotaDelta(tx, walletID, -int(delta))
			default:
				err = increaseUserQuota(tx, walletID, -int(delta))
			}
			if err != nil {
				return err
			}
			if token != nil {
				// Soft deletion during an in-flight request must not cancel
				// its charge. This update leaves the deletion marker intact.
				if err := applyTokenQuotaDelta(tx.Unscoped(), token.ID, -int(delta)); err != nil {
					tokenWriteFailed = true
					return err
				}
			}
			cacheWalletID := 0
			if walletDelta != 0 {
				cacheWalletID = walletID
			}
			userGeneration, tokenGeneration = settlementCacheGenerations(cacheWalletID, token)
			return nil
		})
		if err == nil || errors.Is(err, ErrSettlementCommitUnknown) {
			commitErr = err
			break
		}
		// The relay normally calls Settle just once. Retry a failed token
		// write once, only when COMMIT was never attempted.
		if tokenWriteFailed && attempt == 0 && !errors.Is(err, gorm.ErrRecordNotFound) {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		return err
	}

	// Only touch the generation observed under the SQL lock. With no
	// COMMIT acknowledgement, reload from SQL on the next read instead of
	// guessing whether to apply a charge or a refund.
	syncQuotaGeneration(walletID, nil, userGeneration, -walletDelta, commitErr)
	syncQuotaGeneration(0, token, tokenGeneration, -delta, commitErr)
	return commitErr
}

func syncQuotaGeneration(walletID int, token *SettlementToken, generation string, delta int64, commitErr error) {
	if generation == "" {
		return
	}
	var guard any = userCacheSchemaVersion
	id, key, script := walletID, getUserCacheKey(walletID), userQuotaDeltaScript
	if token != nil {
		id, key, script = token.ID, getTokenCacheKey(token.Key), tokenQuotaDeltaScript
		guard = common.GetTimestamp()
	}
	if commitErr != nil {
		script = `return redis.call('DEL', KEYS[1])`
	}
	if _, err := evalQuotaMutation(matchQuotaGeneration+script, key, delta, id, guard, generation); err != nil {
		common.SysError(common.LogText("failed to sync quota cache for row %d: %s", id, err))
	}
}

// go-redis v8 retries an ordinary EVAL on a lost reply. Its transactional
// pipeline does not retry a read failure after sending EXEC, so a lost
// acknowledgement cannot apply the same quota adjustment twice.
func evalQuotaMutation(script, key string, args ...any) (any, error) {
	ctx := context.Background()
	var result *redis.Cmd
	_, err := common.RDB.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		result = pipe.Eval(ctx, script, []string{key}, args...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result.Result()
}
