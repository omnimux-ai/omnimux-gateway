package model

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func createReserveTestUser(t *testing.T, quota int) User {
	t.Helper()
	user := User{
		Username:    "reserve-user-" + common.GetRandomString(6),
		Password:    "unused-password-hash",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
		Quota:       quota,
		AffCode:     "reserve-aff-" + common.GetRandomString(8),
	}
	require.NoError(t, DB.Create(&user).Error)
	return user
}

func createReserveTestToken(t *testing.T, remainQuota int) Token {
	t.Helper()
	token := Token{
		UserId:      1,
		Key:         "reserve-token-" + common.GetRandomString(8),
		Name:        "reserve-test",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: remainQuota,
	}
	require.NoError(t, token.Insert())
	return token
}

func getUserQuotaFromDB(t *testing.T, id int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").First(&user, id).Error)
	return user.Quota
}

func getTokenFromDB(t *testing.T, id int) Token {
	t.Helper()
	var token Token
	require.NoError(t, DB.First(&token, id).Error)
	return token
}

func resetBatchUpdateTestState(t *testing.T) {
	t.Helper()
	oldBatchEnabled := common.BatchUpdateEnabled
	common.BatchUpdateEnabled = false
	for i := range BatchUpdateTypeCount {
		batchUpdateLocks[i].Lock()
		batchUpdateStores[i] = make(map[int]int)
		batchUpdateLocks[i].Unlock()
	}
	t.Cleanup(func() {
		common.BatchUpdateEnabled = oldBatchEnabled
		for i := range BatchUpdateTypeCount {
			batchUpdateLocks[i].Lock()
			batchUpdateStores[i] = make(map[int]int)
			batchUpdateLocks[i].Unlock()
		}
	})
}

func TestTryReserveQuotaWithoutRedis(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)

	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 60)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 41)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 40, getUserQuotaFromDB(t, user.Id))

	token := createReserveTestToken(t, 80)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 25, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reloaded := getTokenFromDB(t, token.Id)
	assert.Equal(t, 55, reloaded.RemainQuota)
	assert.Equal(t, 25, reloaded.UsedQuota)

	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 56, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 55, getTokenFromDB(t, token.Id).RemainQuota)
}

func TestRedisBatchReserveNeverFallsBackToStaleDatabaseBalance(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, 10)
	reserved, err := TryReserveUserQuota(user.Id, 8)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id), "batch delta is not flushed yet")

	reserved, err = TryReserveUserQuota(user.Id, 3)
	require.NoError(t, err)
	assert.False(t, reserved, "stale DB balance must not authorize a second spend")
	cachedUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.Equal(t, 2, cachedUser.Quota)

	token := createReserveTestToken(t, 9)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	require.NoError(t, err)
	assert.True(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 3, false)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 9, getTokenFromDB(t, token.Id).RemainQuota)

	batchUpdate()
	assert.Equal(t, 2, getUserQuotaFromDB(t, user.Id))
	reloadedToken := getTokenFromDB(t, token.Id)
	assert.Equal(t, 2, reloadedToken.RemainQuota)
	assert.Equal(t, 7, reloadedToken.UsedQuota)
}

func TestWalletSettlementPreservesRedisReservations(t *testing.T) {
	for _, batch := range []bool{false, true} {
		name := "direct"
		if batch {
			name = "batch"
		}
		t.Run(name, func(t *testing.T) {
			truncateTables(t)
			resetBatchUpdateTestState(t)
			useUserCacheMiniRedis(t)
			common.BatchUpdateEnabled = batch
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)
			require.NoError(t, populateUserCache(user))
			_, err := cacheInitToken(token)
			require.NoError(t, err)
			// A reservation that has not reached this instance's queue or SQL.
			result, err := cacheTryReserveUserQuota(user.Id, 20)
			require.NoError(t, err)
			require.Equal(t, cacheQuotaOK, result)
			result, err = cacheTryReserveTokenQuota(token.Id, token.Key, 20)
			require.NoError(t, err)
			require.Equal(t, cacheQuotaOK, result)
			require.NoError(t, SettleWalletQuota(user.Id, 30, &SettlementToken{ID: token.Id, Key: token.Key}))
			if batch {
				assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
				batchUpdate()
			}
			assert.Equal(t, 70, getUserQuotaFromDB(t, user.Id))
			assert.Equal(t, 70, getTokenFromDB(t, token.Id).RemainQuota)
			cachedUser, err := cacheGetUserBase(user.Id)
			require.NoError(t, err)
			cachedToken, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			assert.Equal(t, 50, cachedUser.Quota)
			assert.Equal(t, 50, cachedToken.RemainQuota)
			assert.Equal(t, 50, cachedToken.UsedQuota)
		})
	}
}

func TestQuotaSettlementDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := setupQuotaMatrixDB(t, dialect, &User{}, &Token{}, &UserSubscription{})
			resetBatchUpdateTestState(t)
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)
			tokenRef := &SettlementToken{ID: token.Id, Key: token.Key}
			missingToken := &SettlementToken{ID: token.Id + 1, Key: "missing-settlement-token"}

			require.ErrorIs(t, SettleWalletQuota(user.Id, 30, missingToken), gorm.ErrRecordNotFound)
			assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
			require.NoError(t, SettleWalletQuota(user.Id, 30, tokenRef))
			require.NoError(t, SettleWalletQuota(user.Id, -10, tokenRef))
			assert.Equal(t, 80, getUserQuotaFromDB(t, user.Id))
			assert.Equal(t, 80, getTokenFromDB(t, token.Id).RemainQuota)

			require.NoError(t, db.Model(&user).Update("quota", 20).Error)
			sub := UserSubscription{UserId: user.Id, AmountTotal: 100, AmountUsed: 70, Status: "active", AllowanceEpoch: 1}
			seedSubscriptionResetSub(t, &sub)
			ref := SubscriptionAllowanceRef{Epoch: sub.AllowanceEpoch, Allocated: 20}
			_, err := SettleSubscriptionQuota(user.Id, sub.Id, 60, 0, ref, missingToken)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			assert.Equal(t, 20, getUserQuotaFromDB(t, user.Id))
			assert.EqualValues(t, 70, getSubscriptionResetSub(t, sub.Id).AmountUsed)

			charged, err := SettleSubscriptionQuota(user.Id, sub.Id, 60, 0, ref, tokenRef)
			require.NoError(t, err)
			assert.EqualValues(t, 30, charged.WalletDelta)
			assert.Equal(t, -10, getUserQuotaFromDB(t, user.Id))
			assert.EqualValues(t, 100, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			assert.Equal(t, 20, getTokenFromDB(t, token.Id).RemainQuota)

			// A late refund restores that request's wallet charge without
			// returning any of its retired allowance to the new window.
			require.NoError(t, db.Model(&sub).Updates(map[string]any{"amount_used": 60, "allowance_epoch": 2}).Error)
			_, err = SettleSubscriptionQuota(user.Id, sub.Id, -60, charged.WalletDelta, charged.Allowance, missingToken)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			assert.Equal(t, -10, getUserQuotaFromDB(t, user.Id))
			refunded, err := SettleSubscriptionQuota(user.Id, sub.Id, -60, charged.WalletDelta, charged.Allowance, tokenRef)
			require.NoError(t, err)
			assert.EqualValues(t, -30, refunded.WalletDelta)
			assert.Zero(t, refunded.SubscriptionDelta)
			assert.Equal(t, 20, getUserQuotaFromDB(t, user.Id))
			assert.EqualValues(t, 60, getSubscriptionResetSub(t, sub.Id).AmountUsed)
			assert.Equal(t, 80, getTokenFromDB(t, token.Id).RemainQuota)
		})
	}
}

type delayedQuotaFills struct {
	commands [][]any
}

func (h *delayedQuotaFills) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if cmd.Name() == "eval" && len(h.commands) < 2 && strings.Contains(cmd.Args()[1].(string), "'CacheMAC'") {
		h.commands = append(h.commands, append([]any(nil), cmd.Args()...))
		// Let the client deadline actually expire while SQL holds the lock.
		<-ctx.Done()
		return ctx, ctx.Err()
	}
	return ctx, nil
}

func (*delayedQuotaFills) AfterProcess(context.Context, redis.Cmder) error { return nil }

func (*delayedQuotaFills) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}

func (*delayedQuotaFills) AfterProcessPipeline(context.Context, []redis.Cmder) error { return nil }

func TestDelayedQuotaFillsCannotHideRefund(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, 10)
	token := createReserveTestToken(t, 0)
	require.NoError(t, DB.Model(&token).Update("used_quota", 30).Error)
	hook := &delayedQuotaFills{}
	common.RDB.AddHook(hook)
	_, err := GetUserCache(user.Id)
	require.NoError(t, err)
	_, err = GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	require.Len(t, hook.commands, 2)

	// Redis can execute a command even after its caller has timed out and
	// released the SQL lock. Deliver both old snapshots after the refund.
	require.NoError(t, SettleWalletQuota(user.Id, -30, &SettlementToken{ID: token.Id, Key: token.Key}))
	for _, args := range hook.commands {
		require.NoError(t, common.RDB.Do(context.Background(), args...).Err())
	}
	currentUser, err := GetUserCache(user.Id)
	require.NoError(t, err)
	currentToken, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 40, currentUser.Quota)
	assert.Equal(t, 30, currentToken.RemainQuota)
	assert.Zero(t, currentToken.UsedQuota)
}

func TestQuotaHydrationLockFailureDoesNotReturnStaleIdentity(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, 100)
	token := createReserveTestToken(t, 100)

	// A restrictive update can begin after the initial lookup and prevent
	// the locked read. Neither lookup may authorize from its earlier snapshot.
	const callback = "quota_hydration_lock_timeout"
	require.NoError(t, DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if _, locked := tx.Statement.ConnPool.(gorm.TxCommitter); !locked {
			return
		}
		switch tx.Statement.Dest.(type) {
		case *User:
			require.NoError(t, SetUserAuthVersionFence(user.Id, user.AuthVersion+1))
		case *Token:
			require.NoError(t, invalidateTokenCacheForMutation(token.Key))
		default:
			return
		}
		tx.AddError(context.DeadlineExceeded)
	}))
	t.Cleanup(func() { assert.NoError(t, DB.Callback().Query().Remove(callback)) })

	gotUser, err := GetUserCache(user.Id)
	assert.Error(t, err)
	assert.Nil(t, gotUser)
	gotToken, err := GetTokenByKey(token.Key, false)
	assert.Error(t, err)
	assert.Nil(t, gotToken)
}

func TestQuotaHydrationDoesNotPublishPreSettlementSnapshot(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := setupQuotaMatrixDB(t, dialect, &User{}, &Token{})
			oldKeyCol := commonKeyCol
			if dialect == "postgres" {
				commonKeyCol = `"key"`
			} else {
				commonKeyCol = "`key`"
			}
			t.Cleanup(func() { commonKeyCol = oldKeyCol })
			resetBatchUpdateTestState(t)
			useUserCacheMiniRedis(t)
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)

			userRead, tokenRead := make(chan struct{}), make(chan struct{})
			allowPublish := make(chan struct{})
			var capturedUser, capturedToken atomic.Bool
			require.NoError(t, db.Callback().Query().After("gorm:query").Register("hold_pre_settlement_snapshots", func(tx *gorm.DB) {
				var read chan struct{}
				switch tx.Statement.Dest.(type) {
				case *User:
					if capturedUser.CompareAndSwap(false, true) {
						read = userRead
					}
				case *Token:
					if capturedToken.CompareAndSwap(false, true) {
						read = tokenRead
					}
				}
				if read != nil {
					close(read)
					select {
					case <-allowPublish:
					case <-time.After(10 * time.Second):
						tx.AddError(errors.New("test did not release quota hydration"))
					}
				}
			}))
			userErr, tokenErr := make(chan error, 1), make(chan error, 1)
			go func() {
				_, err := GetUserCache(user.Id)
				userErr <- err
			}()
			go func() {
				_, err := GetTokenByKey(token.Key, false)
				tokenErr <- err
			}()
			defer func() {
				if allowPublish != nil {
					close(allowPublish)
				}
			}()
			for _, ready := range []<-chan struct{}{userRead, tokenRead} {
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatal("first SQL snapshot was not read")
				}
			}
			require.NoError(t, SettleWalletQuota(user.Id, 30, &SettlementToken{ID: token.Id, Key: token.Key}))
			close(allowPublish)
			require.NoError(t, <-userErr)
			require.NoError(t, <-tokenErr)
			allowPublish = nil
			cachedUser, err := cacheGetUserBase(user.Id)
			require.NoError(t, err)
			cachedToken, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			assert.Equal(t, 70, cachedUser.Quota)
			assert.Equal(t, 70, cachedToken.RemainQuota)
			assert.Equal(t, 30, cachedToken.UsedQuota)
		})
	}
}

// Simulate a command whose reply was lost after Redis executed it, or
// a timeout before a generation lookup could be sent.
type quotaFaultConn struct {
	net.Conn
	dropDebitReply *atomic.Bool
	failLookup     *atomic.Bool
	onReplyLoss    func()
	beforeCleanup  func()
	awaitDebit     bool
}

func (c *quotaFaultConn) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("hdel")) {
		c.beforeCleanup()
	}
	c.awaitDebit = bytes.Contains(p, []byte("HINCRBY"))
	if !c.awaitDebit && bytes.Contains(p, []byte("QuotaGeneration")) && c.failLookup.CompareAndSwap(true, false) {
		return 0, context.DeadlineExceeded
	}
	return c.Conn.Write(p)
}

func (c *quotaFaultConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if c.awaitDebit && (bytes.Contains(p[:n], []byte(":1\r\n")) || bytes.Contains(p[:n], []byte(":0\r\n"))) && c.dropDebitReply.CompareAndSwap(true, false) {
		c.onReplyLoss()
		return 0, io.EOF
	}
	return n, err
}

func TestQuotaCacheTransportFailures(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	original := common.RDB
	opts := *original.Options()
	dial := opts.Dialer
	var dropDebitReply, failLookup atomic.Bool
	var expireKey atomic.Pointer[string]
	var waitForFlush atomic.Pointer[chan struct{}]
	var cleanupBlocked atomic.Bool
	opts.Dialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &quotaFaultConn{Conn: conn, dropDebitReply: &dropDebitReply, failLookup: &failLookup, beforeCleanup: func() {
			if flushed := waitForFlush.Swap(nil); flushed != nil {
				select {
				case <-*flushed:
				case <-time.After(2 * time.Second):
					cleanupBlocked.Store(true)
				}
			}
		}, onReplyLoss: func() {
			if pattern := expireKey.Swap(nil); pattern != nil {
				ctx := context.Background()
				keys, err := original.Keys(ctx, *pattern).Result()
				assert.NoError(t, err)
				if len(keys) > 0 {
					assert.NoError(t, original.Del(ctx, keys...).Err())
				}
			}
		}}, nil
	}
	common.RDB = redis.NewClient(&opts)
	t.Cleanup(func() { common.RDB.Close(); common.RDB = original })

	t.Run("debit reply lost", func(t *testing.T) {
		user := createReserveTestUser(t, 100)
		require.NoError(t, populateUserCache(user))
		dropDebitReply.Store(true)
		require.NoError(t, SettleWalletQuota(user.Id, 40, nil))
		require.False(t, dropDebitReply.Load())
		current, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 60, current.Quota)
		assert.Equal(t, 60, getUserQuotaFromDB(t, user.Id))
	})

	t.Run("batch approval reply lost", func(t *testing.T) {
		common.BatchUpdateEnabled = true
		t.Cleanup(func() { common.BatchUpdateEnabled = false })
		user := createReserveTestUser(t, 100)
		require.NoError(t, populateUserCache(user))
		fieldsBefore, err := original.HLen(t.Context(), getUserCacheKey(user.Id)).Result()
		require.NoError(t, err)
		// Evict independent receipt keys while retaining the balance.
		pattern := "quota:reserved:{" + getUserCacheKey(user.Id) + "}:*"
		expireKey.Store(&pattern)
		flushed := make(chan struct{})
		waitForFlush.Store(&flushed)
		dropDebitReply.Store(true)
		reserved, err := TryReserveUserQuota(user.Id, 30)
		require.NoError(t, err)
		require.True(t, reserved)
		require.False(t, dropDebitReply.Load())
		current, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 70, current.Quota)
		batchUpdate()
		close(flushed)
		require.Eventually(t, func() bool {
			n, err := original.HLen(t.Context(), getUserCacheKey(user.Id)).Result()
			return err == nil && n == fieldsBefore
		}, 3*time.Second, 10*time.Millisecond)
		require.Nil(t, waitForFlush.Load())
		assert.False(t, cleanupBlocked.Load(), "receipt cleanup cannot delay queueing the debit")
		assert.Equal(t, 70, getUserQuotaFromDB(t, user.Id))
	})

	t.Run("balance expires before batch retry", func(t *testing.T) {
		common.BatchUpdateEnabled = true
		t.Cleanup(func() { common.BatchUpdateEnabled = false })
		user := createReserveTestUser(t, 100)
		require.NoError(t, populateUserCache(user))
		key := getUserCacheKey(user.Id)
		expireKey.Store(&key)
		dropDebitReply.Store(true)
		reserved, err := TryReserveUserQuota(user.Id, 80)
		require.NoError(t, err)
		require.True(t, reserved)
		require.Nil(t, expireKey.Load())
		reserved, err = TryReserveUserQuota(user.Id, 80)
		require.NoError(t, err)
		assert.False(t, reserved)
		batchUpdate()
		assert.Equal(t, 20, getUserQuotaFromDB(t, user.Id))
	})

	t.Run("batch denial reply lost", func(t *testing.T) {
		common.BatchUpdateEnabled = true
		t.Cleanup(func() { common.BatchUpdateEnabled = false })
		user := createReserveTestUser(t, 100)
		reserved, err := TryReserveUserQuota(user.Id, 80)
		require.NoError(t, err)
		require.True(t, reserved)
		dropDebitReply.Store(true)
		_, _, err = ReserveWalletForDirectPurchase(user.Id, 80)
		require.False(t, dropDebitReply.Load())
		assert.ErrorIs(t, err, ErrInsufficientWalletQuota)
		assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
		current, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 20, current.Quota)
	})

	t.Run("lookup timeout and rollback before commit acknowledgement", func(t *testing.T) {
		user := createReserveTestUser(t, 100)
		require.NoError(t, populateUserCache(user))
		const callback = "rollback_before_quota_commit"
		var rolledBack atomic.Bool
		require.NoError(t, DB.Callback().Update().After("gorm:update").Register(callback, func(tx *gorm.DB) {
			if !rolledBack.CompareAndSwap(false, true) {
				return
			}
			require.NoError(t, tx.Rollback().Error)
			failLookup.Store(true)
		}))
		t.Cleanup(func() { assert.NoError(t, DB.Callback().Update().Remove(callback)) })
		ok, err := TryReserveUserQuota(user.Id, 80)
		require.ErrorIs(t, err, ErrSettlementCommitUnknown)
		assert.False(t, ok)
		require.False(t, failLookup.Load())
		current, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 100, current.Quota)
		assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
	})
}

func TestQuotaReservationSurvivesReloadBeforeSQLWrite(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			setupQuotaMatrixDB(t, dialect, &User{}, &Token{})
			resetBatchUpdateTestState(t)
			cache := useUserCacheMiniRedis(t)
			user := createReserveTestUser(t, 100)
			token := createReserveTestToken(t, 100)
			require.NoError(t, populateUserCache(user))
			_, err := cacheInitToken(token)
			require.NoError(t, err)

			// An uncertain settlement can evict the original hash after the Redis
			// reservation. A replacement loaded before SQL updates the row contains
			// another request's reservation, but not ours.
			const callback = "reload_before_quota_reservation"
			require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
				switch tx.Statement.Model.(type) {
				case *User:
					cache.Del(getUserCacheKey(user.Id))
					require.NoError(t, populateUserCache(user))
					result, err := cacheTryReserveUserQuota(user.Id, 10)
					require.NoError(t, err)
					require.Equal(t, cacheQuotaOK, result)
				case *Token:
					cache.Del(getTokenCacheKey(token.Key))
					_, err := cacheInitToken(token)
					require.NoError(t, err)
					result, err := cacheTryReserveTokenQuota(token.Id, token.Key, 10)
					require.NoError(t, err)
					require.Equal(t, cacheQuotaOK, result)
				}
			}))
			t.Cleanup(func() { assert.NoError(t, DB.Callback().Update().Remove(callback)) })

			ok, err := TryReserveUserQuota(user.Id, 70)
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = TryReserveTokenQuota(token.Id, token.Key, 70, false)
			require.NoError(t, err)
			require.True(t, ok)
			currentUser, err := cacheGetUserBase(user.Id)
			require.NoError(t, err)
			currentToken, err := cacheGetTokenByKey(token.Key)
			require.NoError(t, err)
			assert.Equal(t, 20, currentUser.Quota)
			assert.Equal(t, 20, currentToken.RemainQuota)
			assert.Equal(t, 80, currentToken.UsedQuota)
			assert.Equal(t, 30, getUserQuotaFromDB(t, user.Id))
			assert.Equal(t, 30, getTokenFromDB(t, token.Id).RemainQuota)
		})
	}
}

func TestQuotaReservationRollbackDoesNotCreditNewHash(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	cache := useUserCacheMiniRedis(t)
	user := createReserveTestUser(t, 70)
	token := createReserveTestToken(t, 70)
	staleUser, staleToken := user, token
	staleUser.Quota, staleToken.RemainQuota = 100, 100
	require.NoError(t, populateUserCache(staleUser))
	_, err := cacheInitToken(staleToken)
	require.NoError(t, err)

	const callback = "rehydrate_quota_after_denied_reservation"
	require.NoError(t, DB.Callback().Update().After("gorm:update").Register(callback, func(tx *gorm.DB) {
		switch tx.Statement.Model.(type) {
		case *User:
			cache.Del(getUserCacheKey(user.Id))
			tx.AddError(populateUserCache(user))
		case *Token:
			cache.Del(getTokenCacheKey(token.Key))
			_, err := cacheInitToken(token)
			tx.AddError(err)
		}
	}))
	t.Cleanup(func() { assert.NoError(t, DB.Callback().Update().Remove(callback)) })

	reserved, err := TryReserveUserQuota(user.Id, 80)
	require.NoError(t, err)
	assert.False(t, reserved)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 80, false)
	require.NoError(t, err)
	assert.False(t, reserved)

	currentUser, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	currentToken, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 70, currentUser.Quota)
	assert.Equal(t, 70, currentToken.RemainQuota)
	assert.Zero(t, currentToken.UsedQuota)
}

func TestSQLiteQuotaHydrationLockOnDeferredTransaction(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quota-deferred.db") + "?_pragma=busy_timeout(25)&_pragma=journal_mode(WAL)"
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, pool.Close()) })
	require.NoError(t, db.AutoMigrate(&Token{}))
	require.NoError(t, db.Create(&Token{Id: 1, Key: "deferred-lock-fixture"}).Error)
	oldDB := DB
	DB = db
	t.Cleanup(func() { DB = oldDB })
	useUserCacheMiniRedis(t)
	require.NoError(t, db.Exec(`CREATE TRIGGER forbid_status_update BEFORE UPDATE ON tokens
		WHEN NEW.status = OLD.status BEGIN SELECT RAISE(ABORT, 'token row must not be touched'); END`).Error)
	tx := db.Begin()
	require.NoError(t, tx.Error)
	t.Cleanup(func() { _ = tx.Rollback().Error })

	require.NoError(t, lockSQLiteQuotaCacheRow(tx, &Token{}, 1))
	_, err = GetTokenByKey("missing-hydration-fixture", false)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "invalid keys must not wait for a SQLite write lock")
	nextWrite := db.Model(&Token{}).Where("id = 1").UpdateColumn("status", 2)
	require.ErrorContains(t, nextWrite.Error, "database is locked")
	require.NoError(t, tx.Commit().Error)
	require.NoError(t, db.Model(&Token{}).Where("id = 1").UpdateColumn("status", 2).Error)
}

func TestSettlementAfterTokenDeletion(t *testing.T) {
	truncateTables(t)
	user := createReserveTestUser(t, 100)
	token := Token{UserId: user.Id, Key: "deleted-in-flight", RemainQuota: 100}
	require.NoError(t, DB.Create(&token).Error)
	require.NoError(t, DB.Delete(&token).Error)
	require.NoError(t, SettleWalletQuota(user.Id, 40, &SettlementToken{ID: token.Id, Key: token.Key}))
	assert.Equal(t, 60, getUserQuotaFromDB(t, user.Id))
	var stored Token
	require.NoError(t, DB.Unscoped().First(&stored, token.Id).Error)
	assert.True(t, stored.DeletedAt.Valid)
	assert.Equal(t, 40, stored.UsedQuota)
}

func TestBatchUpdateAccumulatesTwoMaximumRequestCharges(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	common.BatchUpdateEnabled = true

	user := createReserveTestUser(t, common.MaxQuota*2+100)
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))
	require.NoError(t, DecreaseUserQuota(user.Id, common.MaxQuota, false))

	batchUpdate()
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))
}

func TestBatchUpdateAccumulatorSaturatesOverflow(t *testing.T) {
	resetBatchUpdateTestState(t)

	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MaxInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, 1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MaxInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()

	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	batchUpdateStores[BatchUpdateTypeUserQuota] = make(map[int]int)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
	addNewRecord(BatchUpdateTypeUserQuota, 1, math.MinInt)
	addNewRecord(BatchUpdateTypeUserQuota, 1, -1)
	batchUpdateLocks[BatchUpdateTypeUserQuota].Lock()
	assert.Equal(t, math.MinInt, batchUpdateStores[BatchUpdateTypeUserQuota][1])
	batchUpdateLocks[BatchUpdateTypeUserQuota].Unlock()
}

func TestReserveFallsBackToDatabaseWhenRedisIsUnavailable(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 20)
	require.NoError(t, populateUserCache(user))
	server.Close()

	// Redis 故障时降级为数据库条件更新：服务保持可用且不会超扣。
	reserved, err := TryReserveUserQuota(user.Id, 5)
	require.NoError(t, err)
	assert.True(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))

	reserved, err = TryReserveUserQuota(user.Id, 16)
	require.NoError(t, err)
	assert.False(t, reserved)
	assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
}

func TestSynchronousReserveCompensatesCacheWhenPersistenceFails(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)

	user := createReserveTestUser(t, 10)
	require.NoError(t, populateUserCache(user))
	require.NoError(t, DB.Delete(&user).Error)

	reserved, err := TryReserveUserQuota(user.Id, 6)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cached, cacheErr := cacheGetUserBase(user.Id)
	require.NoError(t, cacheErr)
	assert.Equal(t, 10, cached.Quota)

	token := createReserveTestToken(t, 12)
	_, err = GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	require.NoError(t, DB.Delete(&token).Error)
	reserved, err = TryReserveTokenQuota(token.Id, token.Key, 7, false)
	assert.False(t, reserved)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	cachedToken, cacheErr := cacheGetTokenByKey(token.Key)
	require.NoError(t, cacheErr)
	assert.Equal(t, 12, cachedToken.RemainQuota)
	assert.Zero(t, cachedToken.UsedQuota)
}

func TestTokenCacheInitPreservesLiveQuotaAndFenceBlocksStaleSnapshot(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	server := useUserCacheMiniRedis(t)

	token := createReserveTestToken(t, 100)
	loaded, err := GetTokenByKey(token.Key, true)
	require.NoError(t, err)
	stale := *loaded

	result, err := cacheApplyTokenQuotaDelta(token.Id, token.Key, -70)
	require.NoError(t, err)
	require.Equal(t, cacheQuotaOK, result)

	// 已存在的哈希只刷新 TTL：数据库快照不得覆盖已被原子预扣的余额。
	code, err := cacheInitToken(stale)
	require.NoError(t, err)
	assert.Equal(t, 2, code)
	cached, err := cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 30, cached.RemainQuota)

	// 变更期间：fence 删除缓存并拦截并发读者手中的过期快照。
	require.NoError(t, invalidateTokenCacheForMutation(token.Key))
	code, err = cacheInitToken(stale)
	require.NoError(t, err)
	assert.Zero(t, code, "the pre-mutation snapshot must not be published while fenced")
	_, err = cacheGetTokenByKey(token.Key)
	assert.Error(t, err)

	// fence 过期后可重新从数据库水合。
	server.FastForward(time.Duration(tokenCacheFenceSeconds+1) * time.Second)
	fresh, err := GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, 100, fresh.RemainQuota)
	cached, err = cacheGetTokenByKey(token.Key)
	require.NoError(t, err)
	assert.Equal(t, 100, cached.RemainQuota)
}

func TestDirectPurchaseRespectsUnflushedRedisQuotaAndRenewSocialSeatIsAtomic(t *testing.T) {
	truncateTables(t)
	resetBatchUpdateTestState(t)
	useUserCacheMiniRedis(t)
	common.BatchUpdateEnabled = true

	// H-8: User has 100 quota, spends 80 through relay (only in Redis while batch
	// update is unflushed). Direct purchase needing 50 must fail against Redis.
	user := createReserveTestUser(t, 100)
	reserved, err := TryReserveUserQuota(user.Id, 80)
	require.NoError(t, err)
	require.True(t, reserved)
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id), "DB still has stale balance")

	plan := &SubscriptionPlan{
		Title:         "Direct Purchase Guard",
		PriceAmount:   1,
		Enabled:       true,
		DurationUnit:  SubscriptionDurationMonth,
		DurationValue: 1,
	}
	require.NoError(t, DB.Create(plan).Error)
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 50
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	err = PurchaseSubscriptionWithBalance(user.Id, plan.Id)
	require.Error(t, err, "direct balance purchase must not spend quota already reserved in Redis")
	assert.Equal(t, 100, getUserQuotaFromDB(t, user.Id))

	// H-8: Atomic social seat renewal respects Redis unflushed quota and validity caps.
	require.NoError(t, DB.AutoMigrate(&SocialAccount{}, &SocialSeat{}))
	t.Cleanup(func() {
		DB.Exec("DELETE FROM social_seats")
		DB.Exec("DELETE FROM social_accounts")
	})

	now := time.Now().UTC()
	expiredAt := now.Add(-time.Hour)

	redisBlockedUser := createReserveTestUser(t, 100)
	blockedReserved, err := TryReserveUserQuota(redisBlockedUser.Id, 80)
	require.NoError(t, err)
	require.True(t, blockedReserved)
	blockedAcc := &SocialAccount{
		UserId:            redisBlockedUser.Id,
		Provider:          "tiktok_direct",
		ProviderAccountID: "acct-blocked-1",
		Platform:          "tiktok",
		Status:            SocialAccountStatusActive,
	}
	require.NoError(t, DB.Create(blockedAcc).Error)
	blockedSeat := &SocialSeat{
		UserId:            redisBlockedUser.Id,
		Status:            SocialSeatStatusOccupied,
		ExpiresAt:         expiredAt,
		OccupiedAccountID: &blockedAcc.ID,
		OpenedQuota:       40,
		CreatedAt:         expiredAt.Add(-SocialSeatWindow()),
		UpdatedAt:         expiredAt,
	}
	require.NoError(t, DB.Create(blockedSeat).Error)
	err = DB.Transaction(func(tx *gorm.DB) error {
		_, rErr := RenewOrActivateSeatTx(tx, redisBlockedUser.Id, blockedAcc.ID, 40, 7, SocialSeatMaxValidityDays, SocialSeatMaxSwapsPerWindow, 5, now)
		return rErr
	})
	require.ErrorIs(t, err, ErrSocialSeatQuota, "seat renewal must respect unflushed Redis quota reservation")
	assert.Equal(t, 100, getUserQuotaFromDB(t, redisBlockedUser.Id))

	seatUser := createReserveTestUser(t, 100)
	acc := &SocialAccount{
		UserId:            seatUser.Id,
		Provider:          "tiktok_direct",
		ProviderAccountID: "acct-renew-1",
		Platform:          "tiktok",
		Status:            SocialAccountStatusActive,
	}
	require.NoError(t, DB.Create(acc).Error)
	seat := &SocialSeat{
		UserId:            seatUser.Id,
		Status:            SocialSeatStatusOccupied,
		ExpiresAt:         expiredAt,
		OccupiedAccountID: &acc.ID,
		OpenedQuota:       40,
		CreatedAt:         expiredAt.Add(-SocialSeatWindow()),
		UpdatedAt:         expiredAt,
	}
	require.NoError(t, DB.Create(seat).Error)

	var firstRenewed *RenewSocialSeatResult
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		var rErr error
		firstRenewed, rErr = RenewOrActivateSeatTx(tx, seatUser.Id, acc.ID, 40, 7, 30, SocialSeatMaxSwapsPerWindow, 5, now)
		return rErr
	}))
	require.NotNil(t, firstRenewed)
	assert.Equal(t, 40, firstRenewed.ChargedQuota)
	assert.True(t, firstRenewed.CacheReserved)
	assert.Equal(t, 60, getUserQuotaFromDB(t, seatUser.Id))

	err = DB.Transaction(func(tx *gorm.DB) error {
		_, rErr := RenewOrActivateSeatTx(tx, seatUser.Id, acc.ID, 40, 7, 30, SocialSeatMaxSwapsPerWindow, 5, now)
		return rErr
	})
	require.ErrorIs(t, err, ErrSocialSeatRenewLimit, "second renewal pass exceeding max validity must not double-charge")
	assert.Equal(t, 60, getUserQuotaFromDB(t, seatUser.Id))

	overLimit, err := TryReserveUserQuota(seatUser.Id, 61)
	require.NoError(t, err)
	assert.False(t, overLimit, "Redis cache must reflect the 40 quota charged by RenewOrActivateSeatTx")
	exactRemaining, err := TryReserveUserQuota(seatUser.Id, 60)
	require.NoError(t, err)
	assert.True(t, exactRemaining, "no double-charge may occur on rejected second pass")
}

type legacyTopUpRow struct {
	Id            int `gorm:"primaryKey"`
	UserId        int `gorm:"index"`
	Amount        int64
	Money         float64
	TradeNo       string `gorm:"uniqueIndex;type:varchar(255)"`
	PaymentMethod string `gorm:"type:varchar(50)"`
	CreateTime    int64
	CompleteTime  int64
	Status        string `gorm:"type:varchar(50)"`
}

func (legacyTopUpRow) TableName() string { return "top_ups" }

type legacySubscriptionOrderRow struct {
	Id            int64 `gorm:"primaryKey"`
	UserId        int   `gorm:"index"`
	PlanId        int64 `gorm:"index"`
	Money         float64
	TradeNo       string `gorm:"uniqueIndex;type:varchar(128)"`
	PaymentMethod string `gorm:"type:varchar(32)"`
	CreateTime    int64
	CompleteTime  int64
	Status        string `gorm:"type:varchar(32)"`
}

func (legacySubscriptionOrderRow) TableName() string { return "subscription_orders" }

func verifySecurityMigrationOnDB(t *testing.T, openDB func() (*gorm.DB, func()), dbType common.DatabaseType) {
	t.Helper()
	models := []any{&User{}, &TopUp{}, &SubscriptionOrder{}, &Task{}, &VoiceClone{}, &File{}, &HostedAccount{}, &HostedEntitlement{}, &SocialOAuthState{}}

	t.Run("fresh_and_idempotent", func(t *testing.T) {
		db, cleanup := openDB()
		defer cleanup()
		oldDB := DB
		oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
		DB = db
		common.SetDatabaseTypes(dbType, oldLog)
		defer func() {
			DB = oldDB
			common.SetDatabaseTypes(oldMain, oldLog)
		}()

		require.NoError(t, db.AutoMigrate(models...))
		require.NoError(t, db.AutoMigrate(models...))
		require.NoError(t, BackfillVoiceClones())
		require.NoError(t, BackfillVoiceClones())

		created, err := ClaimOrVerifyVoiceCloneOwner(11, "omnimux_mig_spk_1", "task_1")
		require.NoError(t, err)
		assert.True(t, created)
		// Same-owner retry is idempotent and does not mark as newly claimed.
		createdAgain, err := ClaimOrVerifyVoiceCloneOwner(11, "omnimux_mig_spk_1", "task_1")
		require.NoError(t, err)
		assert.False(t, createdAgain)
		// Unique index rejects duplicate speaker_id row.
		require.Error(t, db.Create(&VoiceClone{SpeakerID: "omnimux_mig_spk_1", UserId: 22}).Error)
		// Foreign owner claim is rejected.
		_, err = ClaimOrVerifyVoiceCloneOwner(22, "omnimux_mig_spk_1", "task_2")
		require.ErrorIs(t, err, ErrVoiceCloneOwnedByOther)
		// Active listing, soft deletion, and fail-closed post-delete access check.
		require.NoError(t, ConfirmVoiceCloneOwner(11, "omnimux_mig_spk_1", "task_1"))
		active, err := ListActiveVoiceClonesByUser(11)
		require.NoError(t, err)
		require.Len(t, active, 1)
		assert.Equal(t, "omnimux_mig_spk_1", active[0].SpeakerID)
		require.NoError(t, MarkVoiceCloneDeleted(11, "omnimux_mig_spk_1"))
		allowed, err := CheckVoiceCloneAccess(11, "omnimux_mig_spk_1")
		require.NoError(t, err)
		assert.False(t, allowed)
		activeAfterDelete, err := ListActiveVoiceClonesByUser(11)
		require.NoError(t, err)
		assert.Empty(t, activeAfterDelete)
		// lockForUpdate works inside a transaction on this engine.
		require.NoError(t, db.Create(&User{Id: 11, Username: "mig-lock-user", Password: "x", AffCode: "miglock1", Quota: 50, Status: 1}).Error)
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var u User
			return lockForUpdate(tx).Where("id = ?", 11).First(&u).Error
		}))

		// Phase 3 DB-backed guards across SQLite / PostgreSQL / MySQL:
		// 1) Pending file quota slot reservation + direct confirm + NULL upload_path scoping.
		now := time.Now()
		pendingFile := &File{
			FileId: "mig_pending_1", UserId: 11, FileName: "clip.mp4", FileSize: 16,
			MimeType: "video/mp4", StorageKey: "videos/mig_pending_1.mp4", UploadPath: "videos",
			FileUrl: "https://files.example/videos/mig_pending_1.mp4", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
		}
		require.NoError(t, CreatePendingFileWithinQuota(pendingFile))
		count, err := CountActiveUserFiles(11)
		require.NoError(t, err)
		assert.EqualValues(t, 1, count)
		otherCount, err := CountOtherActiveUserFiles(11, pendingFile.Id)
		require.NoError(t, err)
		assert.EqualValues(t, 0, otherCount)
		require.NoError(t, ConfirmDirectFileUpload(pendingFile.Id, 11, 16, "video/mp4", now.Add(DefaultFileExpireDuration)))

		// 2) Hosted access guard.
		hasAccess, err := HasActiveHostedAccess(11)
		require.NoError(t, err)
		assert.False(t, hasAccess)
		cancelledEnt := &HostedEntitlement{
			UserID: 11, SkuID: 99, Quantity: 1, ExpireAt: common.GetTimestamp() + 3600, Status: HostedEntitlementCancelled,
		}
		require.NoError(t, db.Create(cancelledEnt).Error)
		hasAccess, err = HasActiveHostedAccess(11)
		require.NoError(t, err)
		assert.False(t, hasAccess)
		graceEnt := &HostedEntitlement{
			UserID: 11, SkuID: 1, Quantity: 1, ExpireAt: common.GetTimestamp() - 60, GraceUntil: common.GetTimestamp() + 3600, Status: HostedEntitlementGrace,
		}
		require.NoError(t, db.Create(graceEnt).Error)
		hasAccess, err = HasActiveHostedAccess(11)
		require.NoError(t, err)
		assert.True(t, hasAccess)
		require.NoError(t, db.Model(graceEnt).Update("grace_until", common.GetTimestamp()-10).Error)
		hasAccess, err = HasActiveHostedAccess(11)
		require.NoError(t, err)
		assert.False(t, hasAccess)
		require.NoError(t, db.Create(&HostedEntitlement{
			UserID: 11, SkuID: 2, Quantity: 1, ExpireAt: common.GetTimestamp() + 3600, Status: HostedEntitlementActive,
		}).Error)
		hasAccess, err = HasActiveHostedAccess(11)
		require.NoError(t, err)
		assert.True(t, hasAccess)

		// 3) Single-use TikTok OAuth state lifecycle.
		oauthState := &SocialOAuthState{
			State: "mig_state_1", UserId: 11, Provider: "tiktok",
			ExpiresAt: now.UTC().Add(SocialOAuthStateTTL), CreatedAt: now.UTC(),
		}
		require.NoError(t, CreateSocialOAuthState(oauthState))
		peeked, err := PeekSocialOAuthState("mig_state_1", "tiktok")
		require.NoError(t, err)
		assert.Equal(t, 11, peeked.UserId)
		consumed, err := ConsumeSocialOAuthState("mig_state_1", "tiktok")
		require.NoError(t, err)
		assert.Equal(t, 11, consumed.UserId)
		_, err = ConsumeSocialOAuthState("mig_state_1", "tiktok")
		require.Error(t, err)
	})

	t.Run("upgrade_from_legacy_schema", func(t *testing.T) {
		db, cleanup := openDB()
		defer cleanup()
		oldDB := DB
		oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
		DB = db
		common.SetDatabaseTypes(dbType, oldLog)
		defer func() {
			DB = oldDB
			common.SetDatabaseTypes(oldMain, oldLog)
		}()

		// Seed pre-change schema and representative rows.
		require.NoError(t, db.AutoMigrate(&User{}, &legacyTopUpRow{}, &legacySubscriptionOrderRow{}, &Task{}))
		require.NoError(t, db.Create(&legacyTopUpRow{
			UserId: 7, Amount: 10, Money: 80, TradeNo: "legacy-topup-1", PaymentMethod: "stripe", Status: common.TopUpStatusPending,
		}).Error)
		require.NoError(t, db.Create(&legacySubscriptionOrderRow{
			UserId: 7, PlanId: 2, Money: 29, TradeNo: "legacy-sub-1", PaymentMethod: "stripe", Status: common.TopUpStatusPending,
		}).Error)
		// Seed an earlier failed attempt by another user before the succeeded clone
		// to ensure BackfillVoiceClones prioritizes SUCCESS and skips FAILURE rows.
		require.NoError(t, db.Create(&Task{
			TaskID: "task_vc_failed_earlier", UserId: 99, Action: constant.TaskActionVoiceClone, Status: TaskStatusFailure,
			PrivateData: TaskPrivateData{UpstreamTaskID: "omnimux_legacy_speaker"},
		}).Error)
		require.NoError(t, db.Create(&Task{
			TaskID: "task_vc_legacy", UserId: 7, Action: constant.TaskActionVoiceClone, Status: TaskStatusSuccess,
			PrivateData: TaskPrivateData{UpstreamTaskID: "omnimux_legacy_speaker"},
		}).Error)

		// Run new AutoMigrate + Backfill twice to verify upgrade + idempotency.
		require.NoError(t, db.AutoMigrate(models...))
		require.NoError(t, BackfillVoiceClones())
		require.NoError(t, db.AutoMigrate(models...))
		require.NoError(t, BackfillVoiceClones())

		// Verify legacy rows survived and new columns are writable.
		var tu TopUp
		require.NoError(t, db.Where("trade_no = ?", "legacy-topup-1").First(&tu).Error)
		assert.Equal(t, int64(10), tu.Amount)
		require.NoError(t, db.Model(&tu).Updates(map[string]any{
			"credited_quota": 5000000, "expected_amount_minor": 8000, "expected_currency": "usd",
		}).Error)

		var sub SubscriptionOrder
		require.NoError(t, db.Where("trade_no = ?", "legacy-sub-1").First(&sub).Error)
		assert.Equal(t, 2, sub.PlanId)
		require.NoError(t, db.Model(&sub).Updates(map[string]any{
			"expected_amount_minor": 2900, "expected_currency": "usd", "provider_session_id": "cs_legacy",
		}).Error)

		// Verify legacy VOICE_CLONE task was backfilled into voice_clones.
		ownerID, found, err := GetVoiceCloneOwner("omnimux_legacy_speaker")
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, 7, ownerID)
	})
}

func TestSecuritySchemaMigrationFreshUpgradeAndIdempotency(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		verifySecurityMigrationOnDB(t, func() (*gorm.DB, func()) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)
			return db, func() { _ = sqlDB.Close() }
		}, common.DatabaseTypeSQLite)
	})

	if pgDSN := os.Getenv("SECURITY_VERIFY_PG_DSN"); pgDSN != "" {
		t.Run("postgres", func(t *testing.T) {
			verifySecurityMigrationOnDB(t, func() (*gorm.DB, func()) {
				adminDB, err := gorm.Open(postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{
					DSN:                  pgDSN,
					PreferSimpleProtocol: true,
				}}}, newGormConfig(false))
				require.NoError(t, err)
				schema := "sec_mig_" + strings.ToLower(common.GetRandomString(8))
				require.NoError(t, adminDB.Exec("CREATE SCHEMA "+schema).Error)
				sep := " "
				if strings.HasPrefix(pgDSN, "postgres://") || strings.HasPrefix(pgDSN, "postgresql://") {
					sep = "?"
					if strings.Contains(pgDSN, "?") {
						sep = "&"
					}
				}
				dsnWithSchema := pgDSN + sep + "search_path=" + schema
				db, err := gorm.Open(postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{
					DSN:                  dsnWithSchema,
					PreferSimpleProtocol: true,
				}}}, newGormConfig(false))
				require.NoError(t, err)
				sqlDB, err := db.DB()
				require.NoError(t, err)
				adminSQL, err := adminDB.DB()
				require.NoError(t, err)
				return db, func() {
					_ = sqlDB.Close()
					_ = adminDB.Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE").Error
					_ = adminSQL.Close()
				}
			}, common.DatabaseTypePostgreSQL)
		})
	}

	if mysqlDSN := os.Getenv("SECURITY_VERIFY_MYSQL_DSN"); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			verifySecurityMigrationOnDB(t, func() (*gorm.DB, func()) {
				cfg, err := mysqlDriver.ParseDSN(mysqlDSN)
				require.NoError(t, err)
				adminCfg := *cfg
				adminCfg.DBName = ""
				adminDB, _, err := OpenDatabaseDSN(adminCfg.FormatDSN(), false)
				require.NoError(t, err)
				dbName := "sec_mig_" + strings.ToLower(common.GetRandomString(8))
				require.NoError(t, adminDB.Exec("CREATE DATABASE `"+dbName+"` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci").Error)
				testCfg := *cfg
				testCfg.DBName = dbName
				db, _, err := OpenDatabaseDSN(testCfg.FormatDSN(), false)
				require.NoError(t, err)
				sqlDB, err := db.DB()
				require.NoError(t, err)
				adminSQL, err := adminDB.DB()
				require.NoError(t, err)
				return db, func() {
					_ = sqlDB.Close()
					_ = adminDB.Exec("DROP DATABASE IF EXISTS `" + dbName + "`").Error
					_ = adminSQL.Close()
				}
			}, common.DatabaseTypeMySQL)
		})
	}
}
