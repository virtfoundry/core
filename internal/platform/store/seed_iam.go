package store

import (
	"errors"
	"time"

	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/platform"
)

// Fixed IDs for system roles (stable across deployments).
const (
	SystemRoleIDRoot          = "00000000-0000-4000-8000-000000000001"
	SystemRoleIDTenantAdmin   = "00000000-0000-4000-8000-000000000002"
	SystemRoleIDTenantOperator = "00000000-0000-4000-8000-000000000003"
	SystemRoleIDTenantViewer  = "00000000-0000-4000-8000-000000000004"
)

// SeedIAM creates system roles if missing.
func SeedIAM(r Repository) error {
	now := time.Now().UTC()
	systemRoles := []struct {
		id, name, desc string
		perms          []string
	}{
		{SystemRoleIDRoot, platform.SystemRoleRoot, "Platform operator", []string{auth.PermAll}},
		{SystemRoleIDTenantAdmin, platform.SystemRoleTenantAdmin, "Full tenant access", auth.TenantAdminPermissions},
		{SystemRoleIDTenantOperator, platform.SystemRoleTenantOperator, "Compute and network operator", auth.TenantOperatorPermissions},
		{SystemRoleIDTenantViewer, platform.SystemRoleTenantViewer, "Read-only tenant access", auth.TenantViewerPermissions},
	}
	var errs []error
	for _, sr := range systemRoles {
		if _, ok := r.GetRoleByName("", sr.name); ok {
			continue
		}
		errs = append(errs, r.SaveRole(&platform.RoleRecord{
			ID: sr.id, Name: sr.name, Description: sr.desc,
			IsSystem: true, CreatedAt: now,
		}), r.SetRolePermissions(sr.id, sr.perms))
	}
	return errors.Join(errs...)
}

// RoleIDForLegacy maps legacy User.Role to system role_id.
func RoleIDForLegacy(role platform.Role) string {
	switch role {
	case platform.RoleRoot:
		return SystemRoleIDRoot
	case platform.RoleTenantAdmin:
		return SystemRoleIDTenantAdmin
	case platform.RoleUser:
		return SystemRoleIDTenantViewer
	default:
		return SystemRoleIDTenantViewer
	}
}
