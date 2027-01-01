package authz

const (
	ResourceInfluencerPreset = "influencer_preset"

	ActionPublish = "publish"
)

var InfluencerPresetPublish = Permission{Resource: ResourceInfluencerPreset, Action: ActionPublish}

// fork: influencer preset publishing is an explicit grant. An administrator
// keeps the ordinary admin baseline unless the permission is granted, and the
// grant alone never restores the rest of the admin console.
func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceInfluencerPreset,
		LabelKey: "Influencer preset publishing",
		Actions: []ActionDefinition{
			{
				Action:         ActionPublish,
				LabelKey:       "Publish presets",
				DescriptionKey: "Publish finished characters into the inspiration preset library.",
			},
		},
	})
}
