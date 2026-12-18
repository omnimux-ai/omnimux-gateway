package hostedaccount

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/hostedgateway"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		panic(err)
	}
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	sqlDB, err := db.DB()
	if err != nil {
		panic(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&model.User{}, &model.SubscriptionOrder{}, &model.Log{}); err != nil {
		panic(err)
	}
	if err := db.AutoMigrate(model.HostedModels()...); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

func clearHosted(t *testing.T) {
	t.Helper()
	for _, table := range []string{
		"hosted_tasks", "hosted_warmup_plans", "hosted_allocations",
		"hosted_orders", "hosted_entitlements", "hosted_accounts", "hosted_skus",
		"subscription_orders", "users",
	} {
		require.NoError(t, model.DB.Exec("DELETE FROM "+table).Error)
	}
}

func seedUserSKU(t *testing.T, quota int) (*model.User, *model.HostedSKU) {
	t.Helper()
	u := &model.User{Username: "u1", Password: "password1", Quota: quota, Status: 1, AffCode: common.GetRandomString(8)}
	require.NoError(t, model.DB.Create(u).Error)
	sku := &model.HostedSKU{Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS, PriceUSD: 99, Enabled: true}
	require.NoError(t, model.DB.Create(sku).Error)
	return u, sku
}

func TestFSMTransitions(t *testing.T) {
	assert.True(t, CanTransitionAccount(model.HostedAccountAssigned, model.HostedAccountWarmingUp))
	assert.True(t, CanTransitionAccount(model.HostedAccountReady, model.HostedAccountActive))
	assert.False(t, CanTransitionAccount(model.HostedAccountReady, model.HostedAccountAvailable))
	assert.False(t, CanTransitionAccount(model.HostedAccountActive, model.HostedAccountAssigned))
	assert.ErrorIs(t, ChannelUserFacingBlocked(model.HostedAccountWarmingUp), ErrChannelNotReady)
	assert.ErrorIs(t, ChannelUserFacingBlocked(model.HostedAccountSuspended), ErrChannelSuspended)
	assert.NoError(t, ChannelUserFacingBlocked(model.HostedAccountReady))
}

func TestSyncPhonesExcludesConfiguredGroups(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_DO_NOT_ALLOCATE", "reserved-phone, group:Personal recovery")
	moved := model.HostedAccount{PhoneID: "moved-phone", Status: model.HostedAccountAvailable, Allocatable: true}
	assigned := model.HostedAccount{PhoneID: "assigned-phone", Status: model.HostedAccountActive, AssignedUserID: 42}
	reserved := model.HostedAccount{PhoneID: "reserved-phone", Status: model.HostedAccountAvailable, Allocatable: true,
		LastSyncAt: common.GetTimestamp() + 120, Tags: "reserved-original"}
	require.NoError(t, model.DB.Create(&moved).Error)
	require.NoError(t, model.DB.Create(&assigned).Error)
	require.NoError(t, model.DB.Create(&reserved).Error)

	firstPage := make([]json.RawMessage, 50)
	firstPage[0] = json.RawMessage(`{"id":"public-phone","group":{"name":"Personal recovery stock"},"equipmentInfo":{"countryName":"USA"}}`)
	firstPage[1] = json.RawMessage(`{"id":"reserved-phone","equipmentInfo":{"countryName":"USA"},"tags":"reserved-current"}`)
	lastPage := []json.RawMessage{
		json.RawMessage(`{"id":"new-private-phone","group":{"name":"Personal recovery"},"equipmentInfo":{"countryName":"USA"},"tags":"🏠\u0000"}`),
		json.RawMessage(`{"id":"moved-phone","group":{"name":"Personal recovery"},"equipmentInfo":{"countryName":"USA"},"tags":"group=Personal recovery,country=USA"}`),
		json.RawMessage(`{"id":"assigned-phone","group":{"name":"Personal recovery"},"equipmentInfo":{"countryName":"USA"},"tags":"current"}`),
	}
	svc := NewService(gwClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v1/phone/list", r.URL.Path)
		var req struct {
			Page int `json:"page"`
		}
		if !assert.NoError(t, common.DecodeJson(r.Body, &req)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		items := firstPage
		if req.Page == 2 {
			items = lastPage
		}
		envelopeOK(w, map[string]any{"total": len(firstPage) + len(lastPage), "items": items})
	})))
	_, err := svc.SyncPhones(context.Background())
	require.NoError(t, err)

	var accounts []model.HostedAccount
	require.NoError(t, model.DB.Find(&accounts).Error)
	byPhone := make(map[string]model.HostedAccount, len(accounts))
	for _, account := range accounts {
		byPhone[account.PhoneID] = account
	}
	assert.Equal(t, model.HostedAccountProcuring, byPhone["new-private-phone"].Status)
	assert.False(t, byPhone["new-private-phone"].Allocatable)
	assert.Equal(t, model.HostedAccountProcuring, byPhone["moved-phone"].Status)
	assert.False(t, byPhone["moved-phone"].Allocatable)
	assert.Equal(t, "group=Personal recovery,country=USA", byPhone["moved-phone"].Tags)
	assert.Equal(t, model.HostedAccountActive, byPhone["assigned-phone"].Status)
	assert.Equal(t, 42, byPhone["assigned-phone"].AssignedUserID)
	assert.Equal(t, "current", byPhone["assigned-phone"].Tags)
	assert.True(t, byPhone["public-phone"].Allocatable)
	assert.Contains(t, byPhone, "reserved-phone")
	assert.Equal(t, model.HostedAccountProcuring, byPhone["reserved-phone"].Status)
	assert.False(t, byPhone["reserved-phone"].Allocatable)
	assert.Equal(t, "reserved-current", byPhone["reserved-phone"].Tags)

	t.Setenv("HOSTED_DO_NOT_ALLOCATE", "reserved-phone")
	// Model a later read without waiting for the clock to tick.
	require.NoError(t, model.DB.Model(&model.HostedAccount{}).
		Where("phone_id IN ?", []string{"moved-phone", "new-private-phone"}).Update("last_sync_at", 0).Error)
	_, err = svc.SyncPhones(context.Background())
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&moved, moved.ID).Error)
	assert.Equal(t, model.HostedAccountAvailable, moved.Status)
	assert.True(t, moved.Allocatable)
	var previouslyPrivate model.HostedAccount
	require.NoError(t, model.DB.Where("phone_id = ?", "new-private-phone").First(&previouslyPrivate).Error)
	assert.Equal(t, model.HostedAccountAvailable, previouslyPrivate.Status)
	assert.True(t, previouslyPrivate.Allocatable)
}

func TestSyncPhonesOlderSnapshotCannotReenableExcludedStock(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_DO_NOT_ALLOCATE", "group:Personal recovery")
	stock := model.HostedAccount{PhoneID: "previous-stock", Status: model.HostedAccountAvailable, Allocatable: true}
	require.NoError(t, model.DB.Create(&stock).Error)

	started := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	old := NewService(gwClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		envelopeOK(w, json.RawMessage(`{"items":[
			{"id":"previous-stock","equipmentInfo":{"countryName":"USA"}},
			{"id":"new-stock","equipmentInfo":{"countryName":"USA"}}
		]}`))
	})))
	fresh := NewService(gwClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		envelopeOK(w, json.RawMessage(`{"items":[
			{"id":"previous-stock","group":{"name":"Personal recovery"},"equipmentInfo":{"countryName":"USA"}},
			{"id":"new-stock","group":{"name":"Personal recovery"},"equipmentInfo":{"countryName":"USA"}}
		]}`))
	})))
	t.Cleanup(unblock)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := old.SyncPhones(ctx)
		finished <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("older stock request did not reach the gateway")
	}
	_, err := fresh.SyncPhones(ctx)
	require.NoError(t, err)
	unblock()
	require.NoError(t, <-finished)

	var accounts []model.HostedAccount
	require.NoError(t, model.DB.Find(&accounts).Error)
	require.Len(t, accounts, 2)
	for _, account := range accounts {
		assert.Equal(t, model.HostedAccountProcuring, account.Status, account.PhoneID)
		assert.False(t, account.Allocatable, account.PhoneID)
	}
}

func TestSyncPhonesRetainsExclusionWhenLaterPageFails(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_DO_NOT_ALLOCATE", "group:Personal recovery")
	phone := model.HostedAccount{PhoneID: "moved-phone", Status: model.HostedAccountAvailable, Allocatable: true, Tags: "original"}
	require.NoError(t, model.DB.Create(&phone).Error)
	svc := NewService(gwClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Page int `json:"page"`
		}
		if !assert.NoError(t, common.DecodeJson(r.Body, &req)) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if req.Page > 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		items := make([]json.RawMessage, 50)
		row, err := common.Marshal(map[string]any{
			"id": "moved-phone", "group": map[string]string{"name": "Personal recovery"},
			"tags": strings.Repeat("标", 260) + "🏠\x00",
		})
		if !assert.NoError(t, err) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		items[0] = json.RawMessage(row)
		envelopeOK(w, map[string]any{"total": 51, "items": items})
	})))

	count, err := svc.SyncPhones(t.Context())
	require.Error(t, err)
	assert.Equal(t, 1, count)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.Equal(t, model.HostedAccountProcuring, phone.Status)
	assert.False(t, phone.Allocatable)
}

func TestSyncPhoneInventoryUsesDatabaseClockForLegacyRows(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_DO_NOT_ALLOCATE", "group:Personal recovery")
	observedAt, err := model.ReadDBTimestamp(model.DB)
	require.NoError(t, err)
	observedAt -= 10
	// Older versions wrote this timestamp using the application clock.
	phone := model.HostedAccount{PhoneID: "moved-phone", Status: model.HostedAccountAvailable, Allocatable: true, LastSyncAt: observedAt + 120}
	require.NoError(t, model.DB.Create(&phone).Error)
	items := []map[string]any{{"id": phone.PhoneID, "group": map[string]any{"name": "Personal recovery"}}}

	_, err = syncPhoneInventoryPage(items, observedAt)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.Equal(t, model.HostedAccountProcuring, phone.Status)
	assert.False(t, phone.Allocatable)
	assert.Equal(t, observedAt, phone.LastSyncAt)

	ordinary := []map[string]any{{"id": phone.PhoneID, "equipmentInfo": map[string]any{"countryName": "USA"}}}
	_, err = syncPhoneInventoryPage(ordinary, observedAt)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.False(t, phone.Allocatable)

	_, err = syncPhoneInventoryPage(ordinary, observedAt+1)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.Equal(t, model.HostedAccountAvailable, phone.Status)
	assert.True(t, phone.Allocatable)
	ordinary[0]["tags"] = "current ordinary tags"
	_, err = syncPhoneInventoryPage(ordinary, observedAt+1)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.Equal(t, "current ordinary tags", phone.Tags)
	ordinaryStock := phone

	// A delayed older exclusion cannot clear a later ordinary observation.
	_, err = syncPhoneInventoryPage(items, observedAt)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.True(t, phone.Allocatable)

	// An exclusion in the same second still wins, including over a delayed
	// optional tags write from the ordinary observation.
	items[0]["tags"] = "current private tags"
	_, err = syncPhoneInventoryPage(items, observedAt+1)
	require.NoError(t, err)
	syncInventoryTags(&ordinaryStock, observedAt+1, "stale ordinary tags")
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.False(t, phone.Allocatable)
	assert.Equal(t, "current private tags", phone.Tags)
	items[0]["tags"] = "updated private tags"
	_, err = syncPhoneInventoryPage(items, observedAt+1)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&phone, phone.ID).Error)
	assert.Equal(t, "updated private tags", phone.Tags)

	legacy := model.HostedAccount{PhoneID: "formerly-reserved", Status: model.HostedAccountAvailable, LastSyncAt: observedAt + 120}
	require.NoError(t, model.DB.Create(&legacy).Error)
	formerlyReserved := []map[string]any{{"id": legacy.PhoneID, "equipmentInfo": map[string]any{"countryName": "USA"}}}
	_, err = syncPhoneInventoryPage(formerlyReserved, observedAt)
	require.NoError(t, err)
	require.NoError(t, model.DB.First(&legacy, legacy.ID).Error)
	assert.True(t, legacy.Allocatable)
	assert.Equal(t, observedAt, legacy.LastSyncAt)
}

func TestCreateOrderDeliversAvailablePhone(t *testing.T) {
	clearHosted(t)
	u, sku := seedUserSKU(t, 100000000)
	phone := &model.HostedAccount{
		PhoneID:     "phone-1",
		Platform:    model.HostedPlatformTikTok,
		Region:      model.HostedRegionUS,
		Status:      model.HostedAccountAvailable,
		Allocatable: true,
	}
	require.NoError(t, model.DB.Create(phone).Error)

	svc := NewService(nil)
	res, err := svc.CreateOrder(context.Background(), u.Id, CreateOrderInput{SkuID: sku.ID, Quantity: 1, IdempotencyKey: "ord-1"})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Entitlement.Quantity)
	assert.Greater(t, res.Entitlement.ExpireAt, int64(0))

	var acc model.HostedAccount
	require.NoError(t, model.DB.First(&acc, phone.ID).Error)
	assert.Equal(t, u.Id, acc.AssignedUserID)
	assert.Equal(t, model.HostedAccountWarmingUp, acc.Status)
	assert.Empty(t, acc.CredentialsEnc)

	view, err := svc.GetChannel(context.Background(), u.Id, acc.ID)
	require.NoError(t, err)
	assert.NotContains(t, view, "credentials")
	assert.NotContains(t, view, "credentials_enc")
}

func TestDistributeGateAndProfileEdit(t *testing.T) {
	clearHosted(t)
	u, _ := seedUserSKU(t, 1000)
	warming := &model.HostedAccount{
		PhoneID: "p-warm", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountWarmingUp, AssignedUserID: u.Id,
	}
	ready := &model.HostedAccount{
		PhoneID: "p-ready", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountReady, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(warming).Error)
	require.NoError(t, model.DB.Create(ready).Error)

	svc := NewService(nil)
	_, err := svc.CreateTask(context.Background(), u.Id, warming.ID, CreateTaskInput{Type: model.HostedTaskDistribute})
	assert.ErrorIs(t, err, ErrChannelNotReady)

	edit, err := svc.CreateTask(context.Background(), u.Id, warming.ID, CreateTaskInput{Type: model.HostedTaskProfileEdit, IdempotencyKey: "edit-1"})
	require.NoError(t, err)
	assert.Equal(t, model.HostedTaskPending, edit.Status)

	again, err := svc.CreateTask(context.Background(), u.Id, warming.ID, CreateTaskInput{Type: model.HostedTaskProfileEdit, IdempotencyKey: "edit-1"})
	require.NoError(t, err)
	assert.Equal(t, edit.ID, again.ID)

	dist, err := svc.CreateTask(context.Background(), u.Id, ready.ID, CreateTaskInput{Type: model.HostedTaskDistribute, IdempotencyKey: "d1"})
	require.NoError(t, err)
	assert.Equal(t, model.HostedTaskPending, dist.Status)
}

func TestMapRegion(t *testing.T) {
	p, r, ok := MapRegion("美区", "USA")
	assert.True(t, ok)
	assert.Equal(t, model.HostedPlatformTikTok, p)
	assert.Equal(t, model.HostedRegionUS, r)
	_, _, ok = MapRegion("东南亚", "TH")
	assert.False(t, ok)
}

func TestPresignWithoutGateway(t *testing.T) {
	svc := NewService(nil)
	_, err := svc.PresignMedia(context.Background(), 1, "a.mp4", "video/mp4")
	assert.ErrorIs(t, err, ErrGatewayUnavailable)
}

func TestPresignMediaEnforcesMIMEAndActiveAccess(t *testing.T) {
	clearHosted(t)
	u, sku := seedUserSKU(t, 1000)

	var gwCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gwCalls++
		require.Equal(t, "/api/v1/material/getUploadUrl", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"uploadUrl":"https://upload.example/put","resourceUrl":"https://cdn.example/res.mp4"}}`))
	}))
	defer srv.Close()

	gw := hostedgateway.NewClient(hostedgateway.Config{BaseURL: srv.URL, APIKey: "test-key"})
	svc := NewService(gw)
	require.True(t, svc.GatewayReady())

	for _, badType := range []string{"", "   ", ";charset=utf-8", "image/svg+xml", "text/html", "application/javascript"} {
		_, err := svc.PresignMedia(context.Background(), u.Id, "payload.svg", badType)
		assert.ErrorIs(t, err, ErrInvalidRequest, "content_type=%q must fail closed", badType)
	}
	assert.Zero(t, gwCalls)

	// No active account or entitlement -> ErrHostedAccessRequired.
	_, err := svc.PresignMedia(context.Background(), u.Id, "clip.mp4", "video/mp4")
	assert.ErrorIs(t, err, ErrHostedAccessRequired)
	assert.Zero(t, gwCalls)

	// Cancelled entitlement alone must remain denied.
	require.NoError(t, model.DB.Create(&model.HostedEntitlement{
		UserID:   u.Id,
		SkuID:    sku.ID,
		Quantity: 1,
		ExpireAt: common.GetTimestamp() + 3600,
		Status:   model.HostedEntitlementCancelled,
	}).Error)
	_, err = svc.PresignMedia(context.Background(), u.Id, "clip.mp4", "video/mp4")
	assert.ErrorIs(t, err, ErrHostedAccessRequired)
	assert.Zero(t, gwCalls)

	// Active entitlement permits image/video/audio uploads.
	require.NoError(t, model.DB.Create(&model.HostedEntitlement{
		UserID:   u.Id,
		SkuID:    sku.ID + 1,
		Quantity: 1,
		ExpireAt: common.GetTimestamp() + 3600,
		Status:   model.HostedEntitlementActive,
	}).Error)
	for _, ct := range []string{"video/mp4", "image/png; charset=utf-8", "audio/mpeg"} {
		out, okErr := svc.PresignMedia(context.Background(), u.Id, "ok.bin", ct)
		require.NoError(t, okErr, "content_type=%q should succeed", ct)
		assert.Equal(t, "https://upload.example/put", out["upload_url"])
		assert.Equal(t, "https://cdn.example/res.mp4", out["resource_url"])
	}
	assert.Equal(t, 3, gwCalls)
}

func TestCreateTaskStaysPendingWithoutDispatch(t *testing.T) {
	clearHosted(t)
	u, _ := seedUserSKU(t, 1000)
	ready := &model.HostedAccount{
		PhoneID: "p-pending", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountReady, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(ready).Error)
	svc := NewService(nil)
	dist, err := svc.CreateTask(context.Background(), u.Id, ready.ID, CreateTaskInput{
		Type: model.HostedTaskDistribute, IdempotencyKey: "stay-pending", MediaURL: "https://cdn.example/a.mp4",
	})
	require.NoError(t, err)
	assert.Equal(t, model.HostedTaskPending, dist.Status)
	n, err := svc.DispatchDueTasks(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 0, n)
	var stored model.HostedTask
	require.NoError(t, model.DB.First(&stored, dist.ID).Error)
	assert.Equal(t, model.HostedTaskPending, stored.Status)
	view, err := svc.GetTask(context.Background(), u.Id, dist.ID)
	require.NoError(t, err)
	assert.NotContains(t, view, "credentials")
	assert.NotContains(t, view, "password")
}

func TestPutCredentialsOmitsFromDTO(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_CRED_KEY", testCredKey())
	u, _ := seedUserSKU(t, 1000)
	acc := &model.HostedAccount{
		PhoneID: "p-cred", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountWarmingUp, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	svc := NewService(nil)
	row, err := svc.PutCredentials(context.Background(), acc.ID, PutCredentialsInput{
		Username: "user", Password: "pw", TOTPSecret: "totp", RecoveryEmail: "a@b.c",
	})
	require.NoError(t, err)
	assert.Equal(t, true, row["ok"])
	assert.Equal(t, acc.ID, row["account_id"])
	assert.NotContains(t, row, "password")
	assert.NotContains(t, row, "username")
	assert.NotContains(t, row, "totp_secret")
	assert.NotContains(t, row, "credentials")
	assert.NotContains(t, row, "credentials_enc")

	view, err := svc.GetChannel(context.Background(), u.Id, acc.ID)
	require.NoError(t, err)
	assert.NotContains(t, view, "credentials")
	assert.NotContains(t, view, "password")
	assert.NotContains(t, view, "totp_secret")

	admin, err := svc.AdminGetAccount(context.Background(), acc.ID)
	require.NoError(t, err)
	assert.NotContains(t, admin, "credentials")
	assert.NotContains(t, admin, "password")

	var stored model.HostedAccount
	require.NoError(t, model.DB.First(&stored, acc.ID).Error)
	assert.NotEmpty(t, stored.CredentialsEnc)
	assert.NotContains(t, stored.CredentialsEnc, "pw")
}

func TestPublicDTOJSONOmitsCredentialSubstring(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_CRED_KEY", testCredKey())
	u, _ := seedUserSKU(t, 1000)
	enc, err := Seal(CredentialPlain{Username: "u", Password: "secret-pw", TOTPSecret: "totp"})
	require.NoError(t, err)
	acc := &model.HostedAccount{
		PhoneID: "p-json", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountWarmingUp, AssignedUserID: u.Id, CredentialsEnc: enc,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	svc := NewService(nil)
	channels, err := svc.ListChannels(context.Background(), u.Id, "")
	require.NoError(t, err)
	view, err := svc.GetChannel(context.Background(), u.Id, acc.ID)
	require.NoError(t, err)
	admin, err := svc.AdminGetAccount(context.Background(), acc.ID)
	require.NoError(t, err)
	put, err := svc.PutCredentials(context.Background(), acc.ID, PutCredentialsInput{Username: "u2", Password: "pw2"})
	require.NoError(t, err)
	blob, err := json.Marshal([]any{channels, view, admin, put})
	require.NoError(t, err)
	s := strings.ToLower(string(blob))
	for _, needle := range []string{"credentials_enc", `"password"`, "totp_secret", "secret-pw", "recovery_email"} {
		assert.NotContains(t, s, needle)
	}
}

func TestPutCredentialsReservedPhoneAllowed(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_CRED_KEY", testCredKey())
	u, _ := seedUserSKU(t, 1000)
	acc := &model.HostedAccount{
		PhoneID: ReservedMonthlyPhoneID, Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountReserved, Allocatable: false, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	svc := NewService(nil)
	row, err := svc.PutCredentials(context.Background(), acc.ID, PutCredentialsInput{Username: "ops", Password: "x"})
	require.NoError(t, err)
	assert.Equal(t, true, row["ok"])
	var stored model.HostedAccount
	require.NoError(t, model.DB.First(&stored, acc.ID).Error)
	assert.NotEmpty(t, stored.CredentialsEnc)
}

func TestPutCredentialsMissingKey(t *testing.T) {
	clearHosted(t)
	t.Setenv("HOSTED_CRED_KEY", "")
	u, _ := seedUserSKU(t, 1000)
	acc := &model.HostedAccount{
		PhoneID: "p-nokey", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountAvailable, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	svc := NewService(nil)
	_, err := svc.PutCredentials(context.Background(), acc.ID, PutCredentialsInput{Username: "u", Password: "p"})
	assert.ErrorIs(t, err, ErrCredKeyMissing)
	var stored model.HostedAccount
	require.NoError(t, model.DB.First(&stored, acc.ID).Error)
	assert.Empty(t, stored.CredentialsEnc)
}

func TestAdminPoolOmitsCredentialsAndRefusesReservedPhone(t *testing.T) {
	clearHosted(t)
	u, sku := seedUserSKU(t, 1000)
	reserved := &model.HostedAccount{
		PhoneID: ReservedMonthlyPhoneID, Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountReserved, Allocatable: false, DisplayName: "10 美区",
		Tags: "group=美区,country=USA", CredentialsEnc: "secret-must-not-leak",
	}
	stock := &model.HostedAccount{
		PhoneID: "phone-ok", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountAvailable, Allocatable: true, DisplayName: "21 美区",
	}
	require.NoError(t, model.DB.Create(reserved).Error)
	require.NoError(t, model.DB.Create(stock).Error)
	now := common.GetTimestamp()
	order := &model.HostedOrder{
		UserID: u.Id, SkuID: sku.ID, Kind: model.HostedOrderKindInitial,
		Quantity: 1, DeliveredCount: 0, Status: model.HostedOrderPaid,
		DeadlineAt: now + 3600, IdempotencyKey: "adm-ord-1", CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, model.DB.Create(order).Error)

	svc := NewService(nil)
	pool, err := svc.AdminListPool(context.Background())
	require.NoError(t, err)
	require.Len(t, pool, 2)
	for _, row := range pool {
		assert.NotContains(t, row, "credentials")
		assert.NotContains(t, row, "credentials_enc")
		assert.NotContains(t, row, "password")
	}

	_, err = svc.SetAllocatable(context.Background(), reserved.ID, true)
	assert.ErrorIs(t, err, ErrReservedPhone)
	var still model.HostedAccount
	require.NoError(t, model.DB.First(&still, reserved.ID).Error)
	assert.False(t, still.Allocatable)

	updated, err := svc.SetAllocatable(context.Background(), stock.ID, false)
	require.NoError(t, err)
	assert.Equal(t, false, updated["allocatable"])

	orders, err := svc.AdminListOrders(context.Background())
	require.NoError(t, err)
	require.Len(t, orders, 1)
	assert.Equal(t, u.Username, orders[0]["user"])
	assert.Equal(t, 0, orders[0]["delivered"])
	assert.NotContains(t, orders[0], "credentials")

	skus, err := svc.AdminListSKUs(context.Background())
	require.NoError(t, err)
	require.Len(t, skus, 1)
	assert.Equal(t, int64(1), skus[0]["open_orders"])
	assert.Equal(t, int64(0), skus[0]["stock"])
}

func TestAdminSKUToggleAndAccountDetailOmitsCredentials(t *testing.T) {
	clearHosted(t)
	u, sku := seedUserSKU(t, 1000)
	acc := &model.HostedAccount{
		PhoneID: "phone-detail", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountAssigned, Allocatable: false, DisplayName: "22 美区",
		AssignedUserID: u.Id, CredentialsEnc: "secret-must-not-leak",
		BrandConfig: `{"nick_name":"north"}`,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	now := common.GetTimestamp()
	task := &model.HostedTask{
		AccountID: acc.ID, UserID: u.Id, Type: model.HostedTaskDistribute,
		Status: model.HostedTaskSucceeded, IdempotencyKey: "adm-task-1",
		Metrics: `{"views":4,"likes":1,"comments":0}`, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, model.DB.Create(task).Error)

	svc := NewService(nil)
	disabled, err := svc.SetSKUEnabled(context.Background(), sku.ID, false)
	require.NoError(t, err)
	assert.Equal(t, false, disabled["enabled"])
	var stored model.HostedSKU
	require.NoError(t, model.DB.First(&stored, sku.ID).Error)
	assert.False(t, stored.Enabled)

	enabled, err := svc.SetSKUEnabled(context.Background(), sku.ID, true)
	require.NoError(t, err)
	assert.Equal(t, true, enabled["enabled"])

	detail, err := svc.AdminGetAccount(context.Background(), acc.ID)
	require.NoError(t, err)
	assert.Equal(t, u.Username, detail["buyer"])
	assert.Equal(t, "north", detail["brand"])
	assert.NotContains(t, detail, "credentials")
	assert.NotContains(t, detail, "credentials_enc")
	assert.NotContains(t, detail, "password")
	tasks, ok := detail["tasks"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, tasks, 1)
	assert.NotContains(t, tasks[0], "credentials")

	_, err = svc.AdminSync(context.Background())
	assert.ErrorIs(t, err, ErrGatewayUnavailable)
}

func TestAdminCancelAndRetryTask(t *testing.T) {
	clearHosted(t)
	u, _ := seedUserSKU(t, 1000)
	acc := &model.HostedAccount{
		PhoneID: "phone-task", Platform: model.HostedPlatformTikTok, Region: model.HostedRegionUS,
		Status: model.HostedAccountReady, AssignedUserID: u.Id,
	}
	require.NoError(t, model.DB.Create(acc).Error)
	now := common.GetTimestamp()
	pending := &model.HostedTask{
		AccountID: acc.ID, UserID: u.Id, Type: model.HostedTaskDistribute,
		Status: model.HostedTaskPending, IdempotencyKey: "adm-cancel-1",
		CreatedAt: now, UpdatedAt: now,
	}
	failed := &model.HostedTask{
		AccountID: acc.ID, UserID: u.Id, Type: model.HostedTaskDistribute,
		Status: model.HostedTaskFailed, IdempotencyKey: "adm-retry-1",
		Payload: `{"caption":"retry-me"}`, ErrorCode: "gateway", ErrorMsg: "boom",
		CreatedAt: now, UpdatedAt: now,
	}
	succeeded := &model.HostedTask{
		AccountID: acc.ID, UserID: u.Id, Type: model.HostedTaskDistribute,
		Status: model.HostedTaskSucceeded, IdempotencyKey: "adm-ok-1",
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, model.DB.Create(pending).Error)
	require.NoError(t, model.DB.Create(failed).Error)
	require.NoError(t, model.DB.Create(succeeded).Error)

	svc := NewService(nil)
	cancelled, err := svc.AdminCancelTask(context.Background(), pending.ID)
	require.NoError(t, err)
	assert.Equal(t, model.HostedTaskCancelled, cancelled["status"])
	assert.NotContains(t, cancelled, "credentials")
	assert.NotContains(t, cancelled, "payload")

	_, err = svc.AdminCancelTask(context.Background(), succeeded.ID)
	assert.ErrorIs(t, err, ErrInvalidRequest)
	_, err = svc.AdminCancelTask(context.Background(), failed.ID)
	assert.ErrorIs(t, err, ErrInvalidRequest)

	_, err = svc.AdminRetryTask(context.Background(), failed.ID)
	assert.ErrorIs(t, err, ErrGatewayUnavailable)

	ready := NewService(&hostedgateway.Client{BaseURL: "http://127.0.0.1:9", APIKey: "k"})
	_, err = ready.AdminRetryTask(context.Background(), pending.ID)
	assert.ErrorIs(t, err, ErrInvalidRequest)
	_, err = ready.AdminRetryTask(context.Background(), succeeded.ID)
	assert.ErrorIs(t, err, ErrInvalidRequest)

	retry, err := ready.AdminRetryTask(context.Background(), failed.ID)
	require.NoError(t, err)
	assert.Equal(t, model.HostedTaskPending, retry["status"])
	assert.Equal(t, acc.ID, retry["channel_id"])
	assert.NotContains(t, retry, "credentials")
	assert.NotContains(t, retry, "credentials_enc")
	assert.NotContains(t, retry, "password")
	assert.NotContains(t, retry, "payload")
	assert.NotEqual(t, failed.ID, retry["id"])

	var stored model.HostedTask
	require.NoError(t, model.DB.First(&stored, failed.ID).Error)
	assert.Equal(t, model.HostedTaskFailed, stored.Status)
}
