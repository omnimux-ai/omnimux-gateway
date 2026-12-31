package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUsersForPaginationTest(t *testing.T, total int) {
	t.Helper()
	for id := 1; id <= total; id++ {
		user := &User{
			Id:          id,
			Username:    fmt.Sprintf("user%02d", id),
			Password:    "password123",
			DisplayName: fmt.Sprintf("User %02d", id),
			Email:       fmt.Sprintf("user%02d@example.com", id),
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Group:       "default",
			AffCode:     fmt.Sprintf("aff%02d", id),
		}
		require.NoError(t, DB.Create(user).Error)
	}
}

func collectUserIDs(users []*User) []int {
	ids := make([]int, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.Id)
	}
	return ids
}

func TestGetAllUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	pageOne, total, err := GetAllUsers(&common.PageInfo{Page: 1, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, collectUserIDs(pageOne))

	pageTwo, total, err := GetAllUsers(&common.PageInfo{Page: 2, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(pageTwo))

	pageThree, total, err := GetAllUsers(&common.PageInfo{Page: 3, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{41, 42}, collectUserIDs(pageThree))
}

func TestSearchUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	users, total, err := SearchUsers("user", "", nil, nil, 20, 20, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(users))
}

func TestSearchUsersMatchesExactNormalizedPhoneAndPopulatesMaskedPhone(t *testing.T) {
	truncateTables(t)
	cnUser := &User{
		Id:          42,
		Username:    "sms_renamed42",
		Password:    "password123",
		DisplayName: "小鹿",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "vip",
		AffCode:     "affphone42",
	}
	intlUser := &User{
		Id:          43,
		Username:    "alice_studio",
		Password:    "password123",
		DisplayName: "Alice",
		Email:       "alice@example.com",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "affphone43",
	}
	unboundUser := &User{
		Id:          44,
		Username:    "wx_unbound44",
		Password:    "password123",
		DisplayName: "林夕",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AffCode:     "affphone44",
	}
	require.NoError(t, DB.Create(cnUser).Error)
	require.NoError(t, DB.Create(intlUser).Error)
	require.NoError(t, DB.Create(unboundUser).Error)
	require.NoError(t, DB.Create(&UserAuthIdentity{
		UserId:   cnUser.Id,
		Provider: AuthIdentityProviderPhone,
		Subject:  "+8613800138001",
	}).Error)
	require.NoError(t, DB.Create(&UserAuthIdentity{
		UserId:   intlUser.Id,
		Provider: AuthIdentityProviderPhone,
		Subject:  "+14155552671",
	}).Error)

	allUsers, allTotal, err := GetAllUsers(&common.PageInfo{Page: 1, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(3), allTotal)
	assert.Equal(t, "+86138****8001", allUsers[0].PhoneMasked)
	assert.Equal(t, "+14****2671", allUsers[1].PhoneMasked)
	assert.Empty(t, allUsers[2].PhoneMasked)

	cases := []struct {
		name     string
		keyword  string
		group    string
		wantIDs  []int
		wantMask string
	}{
		{name: "11-digit mainland", keyword: "13800138001", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "hyphenated mainland", keyword: "138-0013-8001", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "+86 spaced", keyword: " +86 138 0013 8001 ", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "86 prefix", keyword: "8613800138001", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "0086 prefix", keyword: "008613800138001", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "international E164", keyword: "+14155552671", wantIDs: []int{43}, wantMask: "+14****2671"},
		{name: "partial digits rejected", keyword: "1380013", wantIDs: []int{}},
		{name: "group filter respected", keyword: "13800138001", group: "default", wantIDs: []int{}},
		{name: "numeric id preserved", keyword: "42", wantIDs: []int{42}, wantMask: "+86138****8001"},
		{name: "empty keyword lists all", keyword: "   ", wantIDs: []int{42, 43, 44}},
		{name: "11-digit unmatched no int4 overflow", keyword: "13900009999", wantIDs: []int{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			users, total, searchErr := SearchUsers(tc.keyword, tc.group, nil, nil, 0, 20, NewUserSortOptions("id", "asc"))
			require.NoError(t, searchErr)
			assert.Equal(t, int64(len(tc.wantIDs)), total)
			assert.Equal(t, tc.wantIDs, collectUserIDs(users))
			if tc.wantMask != "" && len(users) == 1 {
				assert.Equal(t, tc.wantMask, users[0].PhoneMasked)
			}
		})
	}
}
