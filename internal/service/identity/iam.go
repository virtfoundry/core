package identity

import (
	"fmt"
	"strings"
	"time"

	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	"github.com/virtfoundry/core/internal/service/shared"
	"k8s.io/apimachinery/pkg/util/validation"
)

type CreateUserInput struct {
	Username string
	Password string
	Email    string
	RoleID   string
	RoleName string
	Tags     []string
}

type CreateRoleInput struct {
	Name        string
	Description string
	Permissions []string
	Tags        []string
}

type CreateAPIKeyInput struct {
	Name          string
	ExpiresInDays int
	Scopes        []string
	Tags          []string
}

type CreateAPIKeyResult struct {
	Key    *platform.APIKey
	Secret string
}

func (s *Service) CreateUser(tenantID string, in CreateUserInput, actor *auth.Actor) (*platform.User, error) {
	if tenantID == "" {
		return nil, fmt.Errorf("tenant_id required")
	}
	username := strings.TrimSpace(in.Username)
	if username == "" || strings.TrimSpace(in.Password) == "" {
		return nil, fmt.Errorf("username and password required")
	}
	if _, ok := s.store.GetUserByUsername(username); ok {
		return nil, fmt.Errorf("username already exists")
	}
	roleID, role, err := s.resolveRoleForTenant(tenantID, in.RoleID, in.RoleName, actor)
	if err != nil {
		return nil, err
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	u := &platform.User{
		ID: store.NewID(), Username: username, PasswordHash: hash,
		Role: role, RoleID: roleID, TenantID: tenantID,
		Email: in.Email, State: "active", Tags: shared.NormalizeTags(in.Tags), CreatedAt: store.Now(),
	}
	if err := s.store.SaveUser(u); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Service) ListUsers(tenantID string) []*platform.User {
	if tenantID == "" {
		return s.store.ListUsers()
	}
	return s.store.ListUsersByTenant(tenantID)
}

func (s *Service) UpdateUser(tenantID, userID, email, roleID, state string, tags *[]string, actor *auth.Actor) (*platform.User, error) {
	u, ok := s.store.GetUser(userID)
	if !ok || u.TenantID != tenantID {
		return nil, fmt.Errorf("user not found")
	}
	if u.Role == platform.RoleRoot {
		return nil, fmt.Errorf("cannot modify root user")
	}
	if email != "" {
		u.Email = email
	}
	if state != "" {
		u.State = state
	}
	if tags != nil {
		u.Tags = shared.NormalizeTags(*tags)
	}
	if roleID != "" {
		role, err := s.roleForTenant(tenantID, roleID, actor)
		if err != nil {
			return nil, err
		}
		u.RoleID = role.ID
		u.Role = legacyRole(role)
	}
	if err := s.store.SaveUser(u); err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Service) DeleteUser(tenantID, userID string) error {
	u, ok := s.store.GetUser(userID)
	if !ok || u.TenantID != tenantID {
		return fmt.Errorf("user not found")
	}
	if u.Role == platform.RoleRoot {
		return fmt.Errorf("cannot delete root user")
	}
	return s.store.DeleteUser(userID)
}

func (s *Service) CreateRole(tenantID string, in CreateRoleInput, actor *auth.Actor) (*platform.RoleRecord, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("role name required")
	}
	if len(validation.IsDNS1123Label(name)) > 0 {
		return nil, fmt.Errorf("invalid role name: use only lowercase letters, digits and '-', up to 63 characters")
	}
	if mapping.IsReservedRoleName(name) {
		return nil, fmt.Errorf("invalid role name: %q is reserved", name)
	}
	if _, ok := s.store.GetRoleByName(tenantID, name); ok {
		return nil, fmt.Errorf("role name already exists")
	}
	if err := validateTenantRolePermissions(in.Permissions, actor); err != nil {
		return nil, err
	}
	r := &platform.RoleRecord{
		ID: store.NewID(), TenantID: tenantID, Name: name,
		Description: in.Description, Permissions: in.Permissions, Tags: shared.NormalizeTags(in.Tags), CreatedAt: store.Now(),
	}
	if err := s.store.SaveRole(r); err != nil {
		return nil, err
	}
	if err := s.store.SetRolePermissions(r.ID, in.Permissions); err != nil {
		return nil, err
	}
	r.Permissions = in.Permissions
	return r, nil
}

func (s *Service) ListRoles(tenantID string) []*platform.RoleRecord {
	return s.store.ListRoles(tenantID)
}

func (s *Service) UpdateRole(tenantID, roleID string, desc string, perms []string, tags *[]string, actor *auth.Actor) (*platform.RoleRecord, error) {
	r, ok := s.store.GetRole(roleID)
	if !ok || (r.IsSystem && !isRoot(actor)) || (!r.IsSystem && r.TenantID != tenantID) {
		return nil, fmt.Errorf("role not found")
	}
	if perms != nil && !r.IsSystem {
		if err := validateTenantRolePermissions(perms, actor); err != nil {
			return nil, err
		}
	}
	if desc != "" {
		r.Description = desc
	}
	if tags != nil {
		r.Tags = shared.NormalizeTags(*tags)
	}
	if err := s.store.SaveRole(r); err != nil {
		return nil, err
	}
	if perms != nil {
		if err := s.store.SetRolePermissions(roleID, perms); err != nil {
			return nil, err
		}
		r.Permissions = perms
	} else {
		r.Permissions, _ = s.store.GetRolePermissions(roleID)
	}
	return r, nil
}

func (s *Service) DeleteRole(tenantID, roleID string) error {
	r, ok := s.store.GetRole(roleID)
	if !ok || r.IsSystem || r.TenantID != tenantID {
		return fmt.Errorf("role not found")
	}
	return s.store.DeleteRole(roleID)
}

func (s *Service) CreateAPIKey(userID, tenantID string, in CreateAPIKeyInput, actor *auth.Actor) (*CreateAPIKeyResult, error) {
	if actor == nil || userID != actor.UserID {
		return nil, fmt.Errorf("forbidden")
	}
	u, ok := s.store.GetUser(userID)
	if !ok {
		return nil, fmt.Errorf("user not found")
	}
	if u.TenantID != tenantID && actor.Role != platform.RoleRoot {
		return nil, fmt.Errorf("forbidden")
	}
	full, prefix, hash, err := auth.GenerateAPIKey()
	if err != nil {
		return nil, err
	}
	resolver := NewPermissionResolver(s.store)
	userPerms := resolver.ForUser(u)
	scopes := auth.FilterScopes(in.Scopes, userPerms)
	var expires *time.Time
	if in.ExpiresInDays > 0 {
		t := time.Now().UTC().Add(time.Duration(in.ExpiresInDays) * 24 * time.Hour)
		expires = &t
	}
	k := &platform.APIKey{
		ID: store.NewID(), UserID: userID, TenantID: u.TenantID,
		Name: strings.TrimSpace(in.Name), Prefix: prefix, SecretHash: hash,
		Scopes: scopes, ExpiresAt: expires, Tags: shared.NormalizeTags(in.Tags), CreatedAt: store.Now(),
	}
	if k.Name == "" {
		k.Name = "default"
	}
	if err := s.store.SaveAPIKey(k); err != nil {
		return nil, err
	}
	return &CreateAPIKeyResult{Key: k, Secret: full}, nil
}

func (s *Service) ListAPIKeys(userID, username, tenantID string, adminView bool) []*platform.APIKey {
	if adminView && tenantID != "" {
		return s.store.ListAPIKeysByTenant(tenantID)
	}
	return s.store.ListAPIKeys(userID, username)
}

func (s *Service) RevokeAPIKey(userID, keyID, tenantID string, admin, root bool) error {
	k, ok := s.store.GetAPIKey(keyID)
	if !ok {
		return fmt.Errorf("api key not found")
	}
	if !admin && k.UserID != userID {
		return fmt.Errorf("forbidden")
	}
	if admin && !root && tenantID != "" && k.TenantID != tenantID {
		return fmt.Errorf("forbidden")
	}
	return s.store.DeleteAPIKey(keyID)
}

// UpdateAPIKeyTags replaces the key tag list. A nil slice leaves tags
// untouched; an empty slice clears them.
func (s *Service) UpdateAPIKeyTags(userID, keyID, tenantID string, tags *[]string, admin, root bool) (*platform.APIKey, error) {
	k, ok := s.store.GetAPIKey(keyID)
	if !ok {
		return nil, fmt.Errorf("api key not found")
	}
	if !admin && k.UserID != userID {
		return nil, fmt.Errorf("forbidden")
	}
	if admin && !root && tenantID != "" && k.TenantID != tenantID {
		return nil, fmt.Errorf("forbidden")
	}
	if tags != nil {
		k.Tags = shared.NormalizeTags(*tags)
	}
	if err := s.store.SaveAPIKey(k); err != nil {
		return nil, err
	}
	return k, nil
}

func (s *Service) AuthenticateAPIKey(token string) (*auth.Actor, error) {
	prefix, ok := auth.ParseAPIKeyPrefix(token)
	if !ok {
		return nil, auth.ErrUnauthorized
	}
	k, ok := s.store.GetAPIKeyByPrefix(prefix)
	if !ok || k.RevokedAt != nil {
		return nil, auth.ErrUnauthorized
	}
	if k.ExpiresAt != nil && time.Now().After(*k.ExpiresAt) {
		return nil, auth.ErrUnauthorized
	}
	if !auth.VerifyAPIKey(token, k.SecretHash) {
		return nil, auth.ErrUnauthorized
	}
	u, ok := s.store.GetUser(k.UserID)
	if !ok || u.State == "disabled" {
		return nil, auth.ErrUnauthorized
	}
	resolver := NewPermissionResolver(s.store)
	perms := resolver.ForAPIKey(u, k)
	s.store.TouchAPIKeyLastUsed(k.ID)
	return &auth.Actor{
		UserID: u.ID, Username: u.Username, TenantID: u.TenantID,
		Role: u.Role, RoleID: u.RoleID, Permissions: perms,
		AuthMethod: "api_key", APIKeyID: k.ID,
	}, nil
}

func (s *Service) ActorFromUser(u *platform.User) *auth.Actor {
	resolver := NewPermissionResolver(s.store)
	return &auth.Actor{
		UserID: u.ID, Username: u.Username, TenantID: u.TenantID,
		Role: u.Role, RoleID: u.RoleID, Permissions: resolver.ForUser(u),
		AuthMethod: "jwt",
	}
}

func (s *Service) resolveRoleForTenant(tenantID, roleID, roleName string, actor *auth.Actor) (string, platform.Role, error) {
	if roleID != "" {
		r, err := s.roleForTenant(tenantID, roleID, actor)
		if err != nil {
			return "", "", err
		}
		return r.ID, legacyRole(r), nil
	}
	name := strings.TrimSpace(roleName)
	if name == "" {
		name = platform.SystemRoleTenantOperator
	}
	r, ok := s.store.GetRoleByName("", name)
	if !ok || !r.IsSystem {
		r, ok = s.store.GetRoleByName(tenantID, name)
	}
	if !ok {
		return "", "", fmt.Errorf("role not found")
	}
	if err := s.checkAssignable(r, actor); err != nil {
		return "", "", err
	}
	return r.ID, legacyRole(r), nil
}

func (s *Service) roleForTenant(tenantID, roleID string, actor *auth.Actor) (*platform.RoleRecord, error) {
	r, ok := s.store.GetRole(roleID)
	if !ok {
		return nil, fmt.Errorf("role not found")
	}
	if !r.IsSystem && r.TenantID != tenantID {
		return nil, fmt.Errorf("role not found")
	}
	if err := s.checkAssignable(r, actor); err != nil {
		return nil, err
	}
	return r, nil
}

// checkAssignable stops actors from handing out, or taking, a role that grants
// more than they hold. A custom role may carry users:write and little else.
func (s *Service) checkAssignable(r *platform.RoleRecord, actor *auth.Actor) error {
	if actor == nil || (isPlatformRootRole(r) && !isRoot(actor)) {
		return fmt.Errorf("forbidden")
	}
	for _, perm := range NewPermissionResolver(s.store).ForRole(r.ID) {
		if !auth.HasPermission(actor.Permissions, perm) {
			return fmt.Errorf("forbidden")
		}
	}
	return nil
}

func isRoot(actor *auth.Actor) bool {
	return actor != nil && actor.Role == platform.RoleRoot
}

func isPlatformRootRole(role *platform.RoleRecord) bool {
	return role.ID == store.SystemRoleIDRoot || role.Name == platform.SystemRoleRoot
}

// validateTenantRolePermissions ensures tenant admins can delegate only powers
// they already hold, and that tenant-owned roles can never gain platform scope.
func validateTenantRolePermissions(perms []string, actor *auth.Actor) error {
	if actor == nil {
		return fmt.Errorf("forbidden")
	}
	for _, perm := range perms {
		if perm == auth.PermAll || strings.Contains(perm, "*") || strings.HasPrefix(perm, "tenants:") {
			return fmt.Errorf("forbidden")
		}
		if !auth.HasPermission(actor.Permissions, perm) {
			return fmt.Errorf("forbidden")
		}
	}
	return nil
}

func legacyRole(r *platform.RoleRecord) platform.Role {
	if !r.IsSystem {
		return platform.RoleUser
	}
	switch r.Name {
	case platform.SystemRoleRoot:
		return platform.RoleRoot
	case platform.SystemRoleTenantAdmin:
		return platform.RoleTenantAdmin
	default:
		return platform.RoleUser
	}
}
