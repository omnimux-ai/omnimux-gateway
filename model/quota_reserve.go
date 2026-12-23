package model

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

var ErrInsufficientWalletQuota = errors.New("insufficient wallet quota")

type cacheQuotaResult int

const (
	cacheQuotaInsufficient cacheQuotaResult = iota
	cacheQuotaOK
	cacheQuotaMiss
)

const userQuotaReserveScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
local quota = tonumber(redis.call('HGET', KEYS[1], 'Quota'))
if quota == nil or quota < tonumber(ARGV[1]) then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'Quota', -tonumber(ARGV[1]))
` + quotaReservationReceipt

const userQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[3])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'Quota', ARGV[1])
return 1`

const tokenQuotaReserveScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
local remain = tonumber(redis.call('HGET', KEYS[1], 'RemainQuota'))
if remain == nil or remain < tonumber(ARGV[1]) then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', -tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
` + quotaReservationReceipt

// The returned generation keeps a rollback from crediting a new hash whose
// SQL snapshot already excluded this reservation.
const quotaReservationReceipt = `
if ARGV[5] then
  redis.call('HSET', KEYS[1], ARGV[5], '1')
  return 1
end
redis.call('HSETNX', KEYS[1], 'QuotaGeneration', ARGV[4])
return redis.call('HGET', KEYS[1], 'QuotaGeneration')`

const tokenQuotaDeltaScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'RemainQuota') == 0
  or redis.call('HEXISTS', KEYS[1], 'UsedQuota') == 0 then
  return -1
end
redis.call('HINCRBY', KEYS[1], 'RemainQuota', tonumber(ARGV[1]))
redis.call('HINCRBY', KEYS[1], 'UsedQuota', -tonumber(ARGV[1]))
redis.call('HSET', KEYS[1], 'AccessedTime', ARGV[3])
return 1`

func quotaResultFromLua(result int, err error) (cacheQuotaResult, error) {
	if err != nil {
		return cacheQuotaMiss, err
	}
	switch result {
	case 1:
		return cacheQuotaOK, nil
	case 0:
		return cacheQuotaInsufficient, nil
	default:
		return cacheQuotaMiss, nil
	}
}

func reserveCachedQuota(script, key string, amount int64, id int, guard any, trackGeneration bool) (cacheQuotaResult, string, error) {
	// Batch queues and balance purchases rely on the existing Redis
	// decision. Their SQL balance can still include unflushed spending.
	if !trackGeneration {
		// Keep the receipt in the same hash as the hold. Eviction or
		// expiry must never remove one while leaving the other behind.
		const replay = `if redis.call('HEXISTS', KEYS[1], ARGV[5]) == 1 then return 1 end
`
		receipt := "QuotaHold:" + common.GetUUID()
		result, err := common.RDB.Eval(context.Background(), replay+script, []string{key}, amount, id, guard, "", receipt).Int()
		if err == nil && result == 1 {
			// Do not hold up the batch queue or a purchase transaction for
			// cleanup. An unremoved receipt expires with the balance hash.
			client := common.RDB
			gopool.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
				defer cancel()
				if cleanupErr := client.HDel(ctx, key, receipt).Err(); cleanupErr != nil {
					common.SysError(common.LogText("failed to clear quota reservation receipt: %s", cleanupErr))
				}
			})
		}
		status, err := quotaResultFromLua(result, err)
		return status, "", err
	}
	result, err := evalQuotaMutation(script, key, amount, id, guard, common.GetUUID())
	if err != nil {
		return cacheQuotaMiss, "", err
	}
	switch value := result.(type) {
	case string:
		return cacheQuotaOK, value, nil
	case int64:
		status, err := quotaResultFromLua(int(value), nil)
		return status, "", err
	default:
		return cacheQuotaMiss, "", errors.New("invalid quota reservation result")
	}
}

func cacheTryReserveUserQuota(userID int, amount int64) (cacheQuotaResult, error) {
	status, _, err := reserveCachedQuota(userQuotaReserveScript, getUserCacheKey(userID), amount, userID, userCacheSchemaVersion, false)
	return status, err
}

func cacheApplyUserQuotaDelta(userID int, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), userQuotaDeltaScript,
		[]string{getUserCacheKey(userID)}, delta, userID, userCacheSchemaVersion).Int()
	return quotaResultFromLua(result, err)
}

func cacheTryReserveTokenQuota(id int, key string, amount int64) (cacheQuotaResult, error) {
	status, _, err := reserveCachedQuota(tokenQuotaReserveScript, getTokenCacheKey(key), amount, id, common.GetTimestamp(), false)
	return status, err
}

func cacheApplyTokenQuotaDelta(id int, key string, delta int64) (cacheQuotaResult, error) {
	result, err := common.RDB.Eval(context.Background(), tokenQuotaDeltaScript,
		[]string{getTokenCacheKey(key)}, delta, id, common.GetTimestamp()).Int()
	return quotaResultFromLua(result, err)
}

func applyUserQuotaDelta(tx *gorm.DB, id, delta int) error {
	result := tx.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota + ?", delta))
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func applyTokenQuotaDelta(tx *gorm.DB, id, delta int) error {
	result := tx.Model(&Token{}).Where("id = ?", id).Updates(
		map[string]any{
			"remain_quota":  gorm.Expr("remain_quota + ?", delta),
			"used_quota":    gorm.Expr("used_quota - ?", delta),
			"accessed_time": common.GetTimestamp(),
		},
	)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

func reserveUserQuotaDB(tx *gorm.DB, id int, quota int) (bool, error) {
	result := tx.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	return result.RowsAffected == 1, result.Error
}

func reserveTokenQuotaDB(tx *gorm.DB, id int, quota int) (bool, error) {
	result := tx.Model(&Token{}).
		Where("id = ? AND remain_quota >= ?", id, quota).
		Updates(map[string]any{
			"remain_quota":  gorm.Expr("remain_quota - ?", quota),
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"accessed_time": common.GetTimestamp(),
		})
	return result.RowsAffected == 1, result.Error
}

// Distinguish a disappeared cached row from a concurrent quota rejection.
func checkQuotaReservationRow(row any, id int) error {
	var count int64
	if err := DB.Model(row).Where("id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// The original Redis hold precedes SQL. A cache replacement before the SQL
// update cannot contain that hold. Capture the live generation under the row
// lock so a later reload from committed SQL never gets charged twice.
func persistQuotaReservation(walletID int, token *SettlementToken, amount int, original string) (bool, error) {
	var row any = &User{}
	id := walletID
	reserve := reserveUserQuotaDB
	if token != nil {
		row, id = &Token{}, token.ID
		reserve = reserveTokenQuotaDB
	}

	var reserved bool
	var live string
	err := settlementTransaction(func(tx *gorm.DB) error {
		var err error
		reserved, err = reserve(tx, id, amount)
		if err != nil || !reserved {
			return err
		}
		walletGeneration, tokenGeneration := settlementCacheGenerations(walletID, token)
		live = walletGeneration
		if token != nil {
			live = tokenGeneration
		}
		return nil
	})
	switch {
	case reserved && errors.Is(err, ErrSettlementCommitUnknown):
		// A failed generation lookup must not strand the original hold.
		// The Lua comparison still protects any replacement hash.
		if live == "" {
			live = original
		}
		syncQuotaGeneration(walletID, token, live, 0, err)
		return false, err
	case err != nil || !reserved:
		syncQuotaGeneration(walletID, token, original, int64(amount), nil)
		if err == nil {
			err = checkQuotaReservationRow(row, id)
		}
		return false, err
	case live != original:
		syncQuotaGeneration(walletID, token, live, -int64(amount), nil)
	}
	return true, nil
}

// TryReserveUserQuota atomically checks and deducts a user's wallet quota.
// 缓存命中时以缓存余额为准（避免批量模式下过期的数据库余额放大并发超扣）；
// Redis 异常或水合失败时降级为数据库条件更新，保证服务可用。
func TryReserveUserQuota(id int, quota int) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota == 0 {
		return true, nil
	}
	if !common.RedisEnabled {
		return reserveUserQuotaDB(DB, id, quota)
	}

	key := getUserCacheKey(id)
	batch := common.BatchUpdateEnabled
	result, generation, err := reserveCachedQuota(userQuotaReserveScript, key, int64(quota), id, userCacheSchemaVersion, !batch)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetUserCache(id); hydrateErr == nil {
			result, generation, err = reserveCachedQuota(userQuotaReserveScript, key, int64(quota), id, userCacheSchemaVersion, !batch)
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog(common.LogText("user quota cache reserve unavailable, falling back to database: %s", err.Error()))
		}
		return reserveUserQuotaDB(DB, id, quota)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if batch {
		addNewRecord(BatchUpdateTypeUserQuota, id, -quota)
		return true, nil
	}
	return persistQuotaReservation(id, nil, quota, generation)
}

// ReserveWalletForDirectPurchaseTx atomically reserves wallet quota in Redis
// during a direct-SQL balance purchase transaction. Passing tx ensures Redis
// cache hydration reads through the caller's transaction instead of opening a
// second DB connection (which avoids SQLite single-connection deadlocks and
// connection-pool exhaustion under row locks). Callers MUST invoke release() if
// the SQL transaction fails or rolls back; when reserved is true, callers MUST
// NOT decrement the Redis user quota cache a second time after commit.
func ReserveWalletForDirectPurchaseTx(tx *gorm.DB, userId int, quota int) (reserved bool, release func(), err error) {
	noop := func() {}
	if quota < 0 {
		return false, noop, errors.New("quota cannot be negative")
	}
	if quota == 0 || !common.RedisEnabled || common.RDB == nil {
		return false, noop, nil
	}
	result, cacheErr := cacheTryReserveUserQuota(userId, int64(quota))
	if cacheErr == nil && result == cacheQuotaMiss {
		var hydrateErr error
		if tx != nil {
			var user User
			if common.BatchUpdateEnabled {
				hydrateErr = tx.First(&user, userId).Error
				if hydrateErr == nil {
					hydrateErr = populateUserCache(user)
				}
			} else {
				hydrateErr = lockSQLiteQuotaCacheRow(tx, &User{}, userId)
				if hydrateErr == nil {
					hydrateErr = lockForUpdate(tx).First(&user, userId).Error
				}
				if hydrateErr == nil {
					ctx, cancel := context.WithTimeout(tx.Statement.Context, quotaCacheHydrationTimeout)
					hydrateErr = writeUserCacheWithContext(ctx, user.ToBaseUser(), true)
					cancel()
				}
			}
		} else {
			_, hydrateErr = GetUserCache(userId)
		}
		if hydrateErr == nil {
			result, cacheErr = cacheTryReserveUserQuota(userId, int64(quota))
		}
	}
	if cacheErr != nil || result == cacheQuotaMiss {
		if cacheErr != nil {
			common.SysLog(common.LogText("direct balance purchase cache reserve unavailable, falling back to database: %s", cacheErr.Error()))
		}
		return false, noop, nil
	}
	if result == cacheQuotaInsufficient {
		return false, noop, ErrInsufficientWalletQuota
	}
	var released atomic.Bool
	return true, func() {
		if !released.CompareAndSwap(false, true) {
			return
		}
		if compensated, compErr := cacheApplyUserQuotaDelta(userId, int64(quota)); compErr != nil || compensated != cacheQuotaOK {
			common.SysError(common.LogText("failed to compensate direct balance purchase cache reserve: user_id=%d quota=%d result=%d err=%v", userId, quota, compensated, compErr))
		}
	}, nil
}

// ReserveWalletForDirectPurchase reserves wallet quota outside an explicit SQL tx.
func ReserveWalletForDirectPurchase(userId int, quota int) (reserved bool, release func(), err error) {
	return ReserveWalletForDirectPurchaseTx(nil, userId, quota)
}

// TryReserveTokenQuota atomically checks and deducts a token quota. Unlimited
// tokens skip the balance check but still update remain/used accounting.
func TryReserveTokenQuota(id int, key string, quota int, unlimited bool) (bool, error) {
	if quota < 0 {
		return false, errors.New("quota cannot be negative")
	}
	if quota == 0 {
		return true, nil
	}
	if unlimited {
		return true, DecreaseTokenQuota(id, key, quota)
	}
	if !common.RedisEnabled {
		return reserveTokenQuotaDB(DB, id, quota)
	}

	cacheKey := getTokenCacheKey(key)
	batch := common.BatchUpdateEnabled
	result, generation, err := reserveCachedQuota(tokenQuotaReserveScript, cacheKey, int64(quota), id, common.GetTimestamp(), !batch)
	if err == nil && result == cacheQuotaMiss {
		if _, hydrateErr := GetTokenByKey(key, true); hydrateErr == nil {
			result, generation, err = reserveCachedQuota(tokenQuotaReserveScript, cacheKey, int64(quota), id, common.GetTimestamp(), !batch)
		}
	}
	if err != nil || result == cacheQuotaMiss {
		if err != nil {
			common.SysLog(common.LogText("token quota cache reserve unavailable, falling back to database: %s", err.Error()))
		}
		return reserveTokenQuotaDB(DB, id, quota)
	}
	if result == cacheQuotaInsufficient {
		return false, nil
	}
	if batch {
		addNewRecord(BatchUpdateTypeTokenQuota, id, -quota)
		return true, nil
	}
	return persistQuotaReservation(0, &SettlementToken{ID: id, Key: key}, quota, generation)
}
