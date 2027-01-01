package authz

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminConsoleAccessControlsTheAdminBaseline(t *testing.T) {
	db := newAuthzTestDB(t)
	require.NoError(t, Init(db))

	// The administrator baseline owns the console and preset publishing; a
	// common user owns neither.
	assert.True(t, Can(2, common.RoleAdminUser, AdminConsoleFullAccess))
	assert.True(t, Can(2, common.RoleAdminUser, InfluencerPresetPublish))
	assert.True(t, Can(1, common.RoleRootUser, InfluencerPresetPublish))
	assert.False(t, Can(3, common.RoleCommonUser, AdminConsoleFullAccess))
	assert.False(t, Can(3, common.RoleCommonUser, InfluencerPresetPublish))

	// Turning full console access off leaves exactly the permissions the
	// account itself was granted, and removes the administrator baseline.
	require.NoError(t, SetUserPermissions(2, PermissionsMap{
		ResourceAdminConsole:     {ActionFullAccess: false},
		ResourceInfluencerPreset: {ActionPublish: true},
	}))
	assert.False(t, Can(2, common.RoleAdminUser, AdminConsoleFullAccess))
	assert.True(t, Can(2, common.RoleAdminUser, InfluencerPresetPublish))
	assert.False(t, Can(2, common.RoleAdminUser, ChannelRead), "the administrator baseline must stop applying")
	assert.False(t, Can(2, common.RoleAdminUser, ChannelOperate), "the administrator baseline must stop applying")
	assert.True(t, Can(1, common.RoleRootUser, AdminConsoleFullAccess))

	// Other administrators keep their baseline.
	assert.True(t, Can(9, common.RoleAdminUser, AdminConsoleFullAccess))
	assert.True(t, Can(9, common.RoleAdminUser, ChannelRead))
	assert.True(t, Can(9, common.RoleAdminUser, InfluencerPresetPublish))

	// With full console access off, a baseline permission is only kept when the
	// account is granted it explicitly.
	require.NoError(t, SetUserPermissions(2, PermissionsMap{
		ResourceAdminConsole:     {ActionFullAccess: false},
		ResourceInfluencerPreset: {ActionPublish: false},
		ResourceChannel:          {ActionRead: true},
	}))
	assert.False(t, Can(2, common.RoleAdminUser, AdminConsoleFullAccess))
	assert.False(t, Can(2, common.RoleAdminUser, InfluencerPresetPublish))
	assert.True(t, Can(2, common.RoleAdminUser, ChannelRead))
	assert.False(t, Can(2, common.RoleAdminUser, ChannelWrite))

	// Clearing the overrides restores the administrator baseline.
	require.NoError(t, ClearUserPermissions(2))
	assert.True(t, Can(2, common.RoleAdminUser, AdminConsoleFullAccess))
	assert.True(t, Can(2, common.RoleAdminUser, InfluencerPresetPublish))
}
