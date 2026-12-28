package identity

import (
	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
)

// PermissionResolver loads effective permissions for users and roles.
type PermissionResolver struct {
	store store.Repository
}

func NewPermissionResolver(st store.Repository) *PermissionResolver {
	return &PermissionResolver{store: st}
}

// ForUser resolves permissions from role_id or legacy role enum.
func (r *PermissionResolver) ForUser(u *platform.User) []string {
	if u == nil {
		return nil
	}
	if u.RoleID != "" {
		return r.ForRole(u.RoleID)
	}
	return auth.LegacyRolePermissions(u.Role)
}

// ForRole returns what a role grants. An empty, deleted or unknown role grants
// nothing: falling back to the legacy permissions would hand out access nobody gave.
func (r *PermissionResolver) ForRole(roleID string) []string {
	// System role IDs are stable — skip the store (K8s RTT on every request).
	if perms := BuiltinPermissionsForRoleID(roleID); len(perms) > 0 {
		return perms
	}
	perms, _ := r.store.GetRolePermissions(roleID)
	return perms
}

// BuiltinPermissionsForRoleID maps fixed system role IDs to builtins without a store round-trip.
func BuiltinPermissionsForRoleID(roleID string) []string {
	switch roleID {
	case store.SystemRoleIDRoot:
		return BuiltinPermissions(platform.SystemRoleRoot)
	case store.SystemRoleIDTenantAdmin:
		return BuiltinPermissions(platform.SystemRoleTenantAdmin)
	case store.SystemRoleIDTenantOperator:
		return BuiltinPermissions(platform.SystemRoleTenantOperator)
	case store.SystemRoleIDTenantViewer:
		return BuiltinPermissions(platform.SystemRoleTenantViewer)
	default:
		return nil
	}
}

// ForAPIKey intersects key scopes with user permissions.
func (r *PermissionResolver) ForAPIKey(u *platform.User, key *platform.APIKey) []string {
	userPerms := r.ForUser(u)
	if key == nil || len(key.Scopes) == 0 {
		return userPerms
	}
	return auth.FilterScopes(key.Scopes, userPerms)
}

// BuiltinPermissions returns permissions for system role names.
func BuiltinPermissions(roleName string) []string {
	switch roleName {
	case platform.SystemRoleRoot:
		return []string{auth.PermAll}
	case platform.SystemRoleTenantAdmin:
		return append([]string{}, auth.TenantAdminPermissions...)
	case platform.SystemRoleTenantOperator:
		return append([]string{}, auth.TenantOperatorPermissions...)
	case platform.SystemRoleTenantViewer:
		return append([]string{}, auth.TenantViewerPermissions...)
	default:
		return nil
	}
}
