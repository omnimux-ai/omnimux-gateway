package authz

const (
	ResourceInfluencerPreset = "influencer_preset"

	ActionPublish = "publish"
)

var InfluencerPresetPublish = Permission{Resource: ResourceInfluencerPreset, Action: ActionPublish}

// fork: influencer preset publishing follows the administrator baseline, so an
// unrestricted administrator keeps publishing; turning full console access off
// leaves the permission only when the account is granted it explicitly.
func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceInfluencerPreset,
		LabelKey: "Influencer preset publishing",
		Actions: []ActionDefinition{
			{
				Action:         ActionPublish,
				LabelKey:       "Publish presets",
				DescriptionKey: "Publish finished characters into the inspiration preset library.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
		},
	})
}
