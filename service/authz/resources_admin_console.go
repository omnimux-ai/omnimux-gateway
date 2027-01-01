package authz

const (
	ResourceAdminConsole = "admin_console"

	ActionFullAccess = "full_access"
)

var AdminConsoleFullAccess = Permission{Resource: ResourceAdminConsole, Action: ActionFullAccess}

// fork: an administrator whose full console access is turned off keeps only
// the admin routes whose permission is still granted.
func init() {
	RegisterResource(ResourceDefinition{
		Resource: ResourceAdminConsole,
		LabelKey: "Admin console access",
		Actions: []ActionDefinition{
			{
				Action:         ActionFullAccess,
				LabelKey:       "Full admin console access",
				DescriptionKey: "Use every admin page and action. When off, the administrator can only use admin routes whose permission is granted.",
				DefaultRoles:   []string{BuiltInRoleAdmin},
			},
		},
	})
}
