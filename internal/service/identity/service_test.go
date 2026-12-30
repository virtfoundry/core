package identity

import (
	"errors"
	"strings"
	"testing"

	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
)

func TestEnsureRootPasswordHashRestoresMissingHash(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)
	root, err := svc.BootstrapRoot("root", "initial-root-password")
	if err != nil {
		t.Fatalf("bootstrap root: %v", err)
	}

	// Simulate the Kubernetes User CR surviving while vf-user-root is missing.
	root.PasswordHash = ""
	restored, err := svc.EnsureRootPasswordHash("root", "initial-root-password")
	if err != nil {
		t.Fatalf("restore root password hash: %v", err)
	}
	if !restored {
		t.Fatal("expected missing root password hash to be restored")
	}

	stored, ok := st.GetUserByUsername("root")
	if !ok || stored.PasswordHash == "" {
		t.Fatalf("stored root hash = %#v, want non-empty hash", stored)
	}
	if !auth.CheckPassword(stored.PasswordHash, "initial-root-password") {
		t.Fatal("restored root hash does not match ROOT_PASSWORD")
	}
}

func TestEnsureRootPasswordHashFailsWithoutBootstrapPassword(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)
	st.SaveUser(&platform.User{ID: store.NewID(), Username: "root", Role: platform.RoleRoot})

	_, err := svc.EnsureRootPasswordHash("root", "")
	if err == nil || !strings.Contains(err.Error(), "ROOT_PASSWORD") {
		t.Fatalf("error = %v, want ROOT_PASSWORD recovery error", err)
	}
}

func TestResolveTenantID_RootUsesDefaultTenant(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)

	defaultTenantID := store.NewID()
	st.SaveUser(&platform.User{
		ID:       store.NewID(),
		Username: "root",
		Role:     platform.RoleRoot,
		TenantID: defaultTenantID,
	})

	claims := &auth.Claims{Role: platform.RoleRoot, TenantID: defaultTenantID}
	got, err := svc.ResolveTenantID(claims, "")
	if err != nil {
		t.Fatalf("ResolveTenantID: %v", err)
	}
	if got != defaultTenantID {
		t.Fatalf("got tenant %q, want %q", got, defaultTenantID)
	}
}

func TestResolveTenantID_RootImpersonatesOtherTenant(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)

	defaultTenantID := store.NewID()
	otherTenantID := store.NewID()

	claims := &auth.Claims{Role: platform.RoleRoot, TenantID: defaultTenantID}
	got, err := svc.ResolveTenantID(claims, otherTenantID)
	if err != nil {
		t.Fatalf("ResolveTenantID: %v", err)
	}
	if got != otherTenantID {
		t.Fatalf("got tenant %q, want %q", got, otherTenantID)
	}
}

func TestLinkRootToTenant(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)

	rootID := store.NewID()
	st.SaveUser(&platform.User{ID: rootID, Username: "root", Role: platform.RoleRoot})

	tenantID := store.NewID()
	svc.LinkRootToTenant(tenantID)

	root, ok := st.GetUserByUsername("root")
	if !ok {
		t.Fatal("root user not found")
	}
	if root.TenantID != tenantID {
		t.Fatalf("root tenant_id = %q, want %q", root.TenantID, tenantID)
	}

	svc.LinkRootToTenant(store.NewID())
	root, _ = st.GetUserByUsername("root")
	if root.TenantID != tenantID {
		t.Fatalf("LinkRootToTenant overwrote existing tenant_id")
	}
}

func TestTenantAdminCannotAssignPlatformRoot(t *testing.T) {
	st := store.NewMemory()
	if err := store.SeedIAM(st); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	tenantID := store.NewID()
	admin := &auth.Actor{Role: platform.RoleTenantAdmin, Permissions: auth.TenantAdminPermissions}

	if _, err := svc.CreateUser(tenantID, CreateUserInput{
		Username: "escalate-create", Password: "password", RoleID: store.SystemRoleIDRoot,
	}, admin); err == nil {
		t.Fatal("tenant admin created a platform root user")
	}

	target := &platform.User{ID: store.NewID(), Username: "target", TenantID: tenantID, Role: platform.RoleUser}
	st.SaveUser(target)
	if _, err := svc.UpdateUser(tenantID, target.ID, "", store.SystemRoleIDRoot, "", nil, admin); err == nil {
		t.Fatal("tenant admin updated a user to platform root")
	}
}

func TestTenantRolePermissionsAreBoundedByActor(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)
	tenantID := store.NewID()
	admin := &auth.Actor{Role: platform.RoleTenantAdmin, Permissions: auth.TenantAdminPermissions}

	for _, permissions := range [][]string{{auth.PermAll}, {auth.PermTenantsWrite}} {
		if _, err := svc.CreateRole(tenantID, CreateRoleInput{Name: store.NewID(), Permissions: permissions}, admin); err == nil {
			t.Fatalf("created tenant role with forbidden permissions %v", permissions)
		}
	}
	if _, err := svc.CreateRole(tenantID, CreateRoleInput{Name: "out-of-scope", Permissions: []string{auth.PermTenantsRead}}, admin); err == nil {
		t.Fatal("tenant admin granted a permission it does not hold")
	}

	role, err := svc.CreateRole(tenantID, CreateRoleInput{Name: "vm-reader", Permissions: []string{auth.PermVMsRead}}, admin)
	if err != nil {
		t.Fatalf("create legitimate tenant role: %v", err)
	}
	if _, err := svc.UpdateRole(tenantID, role.ID, "", []string{auth.PermTenantsWrite}, nil, admin); err == nil {
		t.Fatal("updated tenant role with tenants:write")
	}
}

func TestTenantAdminCanAssignTenantRoleAndRootCanManageSystemRole(t *testing.T) {
	st := store.NewMemory()
	if err := store.SeedIAM(st); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	tenantID := store.NewID()
	admin := &auth.Actor{Role: platform.RoleTenantAdmin, Permissions: auth.TenantAdminPermissions}
	role, err := svc.CreateRole(tenantID, CreateRoleInput{Name: "vm-reader", Permissions: []string{auth.PermVMsRead}}, admin)
	if err != nil {
		t.Fatalf("create tenant role: %v", err)
	}
	user, err := svc.CreateUser(tenantID, CreateUserInput{Username: "reader", Password: "password", RoleID: role.ID}, admin)
	if err != nil {
		t.Fatalf("assign tenant role: %v", err)
	}
	if user.RoleID != role.ID {
		t.Fatalf("role_id = %q, want %q", user.RoleID, role.ID)
	}

	root := &auth.Actor{Role: platform.RoleRoot, Permissions: []string{auth.PermAll}}
	rootUser, err := svc.CreateUser(tenantID, CreateUserInput{
		Username: "platform-root", Password: "password", RoleID: store.SystemRoleIDRoot,
	}, root)
	if err != nil {
		t.Fatalf("root assigned platform root role: %v", err)
	}
	if rootUser.Role != platform.RoleRoot {
		t.Fatalf("role = %q, want %q", rootUser.Role, platform.RoleRoot)
	}
	if _, err := svc.UpdateRole(tenantID, store.SystemRoleIDTenantViewer, "root managed", []string{auth.PermVMsRead}, nil, root); err != nil {
		t.Fatalf("root updated system role: %v", err)
	}
}

func TestRevokeAPIKeyRequiresTenantMatchForAdmin(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)
	tenantA := store.NewID()
	tenantB := store.NewID()
	userA := store.NewID()
	userB := store.NewID()

	st.SaveAPIKey(&platform.APIKey{
		ID: "key-b", UserID: userB, TenantID: tenantB, Name: "other", Prefix: "abcd",
	})

	err := svc.RevokeAPIKey(userA, "key-b", tenantA, true, false)
	if err == nil || err.Error() != "forbidden" {
		t.Fatalf("cross-tenant admin revoke = %v, want forbidden", err)
	}
	k, ok := st.GetAPIKey("key-b")
	if !ok || k.RevokedAt != nil {
		t.Fatal("key should remain active after forbidden revoke")
	}

	if err := svc.RevokeAPIKey(userA, "key-b", tenantB, true, false); err != nil {
		t.Fatalf("same-tenant admin revoke: %v", err)
	}
	k, ok = st.GetAPIKey("key-b")
	if !ok || k.RevokedAt == nil {
		t.Fatal("key should be revoked after same-tenant revoke")
	}
}

func TestRevokeAPIKeyRootCanCrossTenant(t *testing.T) {
	st := store.NewMemory()
	svc := New(st)
	st.SaveAPIKey(&platform.APIKey{
		ID: "key-x", UserID: "u1", TenantID: "tenant-x", Name: "x", Prefix: "zzzz",
	})
	if err := svc.RevokeAPIKey("root", "key-x", "other-tenant", true, true); err != nil {
		t.Fatalf("root revoke: %v", err)
	}
	k, ok := st.GetAPIKey("key-x")
	if !ok || k.RevokedAt == nil {
		t.Fatal("key should be revoked")
	}
}

func TestCreateRoleRejectsUnsafeNames(t *testing.T) {
	svc := New(store.NewMemory())
	admin := &auth.Actor{Role: platform.RoleTenantAdmin, Permissions: auth.TenantAdminPermissions}
	for _, name := range []string{
		"platform-root", "platform.root", "tenant-admin", "tenant.admin", "tenant-operator", "tenant-viewer",
		"platform-tenant-admin", "platform-tenant-operator", "platform-tenant-viewer", "a.b", "a_b", "VM Reader",
	} {
		if _, err := svc.CreateRole("t1", CreateRoleInput{Name: name, Permissions: []string{auth.PermVMsRead}}, admin); err == nil {
			t.Errorf("role name %q was accepted", name)
		}
	}
}

func TestCustomRoleGrantsOnlyWhatItLists(t *testing.T) {
	st := store.NewMemory()
	if err := store.SeedIAM(st); err != nil {
		t.Fatal(err)
	}
	svc := New(st)
	admin := &auth.Actor{Role: platform.RoleTenantAdmin, Permissions: auth.TenantAdminPermissions}
	role, err := svc.CreateRole("t1", CreateRoleInput{Name: "helper", Permissions: []string{auth.PermUsersWrite}}, admin)
	if err != nil {
		t.Fatal(err)
	}
	u, err := svc.CreateUser("t1", CreateUserInput{Username: "ana", Password: "password", RoleID: role.ID}, admin)
	if err != nil {
		t.Fatal(err)
	}
	perms := NewPermissionResolver(st)
	if got := perms.ForUser(u); len(got) != 1 || got[0] != auth.PermUsersWrite {
		t.Fatalf("permissions = %v", got)
	}

	// users:write alone must not lead to a stronger role.
	helper := &auth.Actor{UserID: u.ID, Role: u.Role, Permissions: perms.ForUser(u)}
	if _, err := svc.UpdateUser("t1", u.ID, "", store.SystemRoleIDTenantAdmin, "", nil, helper); err == nil {
		t.Fatal("helper promoted itself to tenant admin by id")
	}
	if _, err := svc.CreateUser("t1", CreateUserInput{Username: "eve", Password: "password", RoleName: platform.SystemRoleTenantAdmin}, helper); err == nil {
		t.Fatal("helper created a tenant admin by name")
	}
	if _, err := svc.CreateUser("t1", CreateUserInput{Username: "eve", Password: "password"}, helper); err == nil {
		t.Fatal("helper created a tenant operator by default")
	}
	if _, err := svc.CreateUser("t1", CreateUserInput{Username: "bob", Password: "password", RoleID: role.ID}, helper); err != nil {
		t.Fatalf("helper could not assign the role it holds: %v", err)
	}

	if _, err := svc.UpdateRole("t1", role.ID, "", []string{}, nil, admin); err != nil {
		t.Fatal(err)
	}
	if got := perms.ForUser(u); len(got) != 0 {
		t.Fatalf("empty role grants %v", got)
	}
	if err := svc.DeleteRole("t1", role.ID); err != nil {
		t.Fatal(err)
	}
	if got := perms.ForUser(u); len(got) != 0 {
		t.Fatalf("deleted role grants %v", got)
	}
}

type failingKeyStore struct{ *store.Memory }

func (failingKeyStore) SaveAPIKey(*platform.APIKey) error { return errors.New("write refused") }
func (failingKeyStore) DeleteAPIKey(string) error         { return errors.New("write refused") }

func TestAPIKeyWriteErrorsReachTheCaller(t *testing.T) {
	mem := store.NewMemory()
	if err := errors.Join(
		mem.SaveUser(&platform.User{ID: "u1", Username: "ana", TenantID: "t1"}),
		mem.SaveAPIKey(&platform.APIKey{ID: "k1", UserID: "u1", TenantID: "t1"}),
	); err != nil {
		t.Fatal(err)
	}
	svc := New(failingKeyStore{mem})
	if _, err := svc.CreateAPIKey("u1", "t1", CreateAPIKeyInput{Name: "ci"}, &auth.Actor{UserID: "u1"}); err == nil {
		t.Error("CreateAPIKey returned a key that was not stored")
	}
	if err := svc.RevokeAPIKey("u1", "k1", "t1", false, false); err == nil {
		t.Error("RevokeAPIKey reported success for a key that still exists")
	}
}
