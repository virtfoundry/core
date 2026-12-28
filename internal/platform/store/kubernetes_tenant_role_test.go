package store

import (
	"context"
	"testing"

	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

// newRoleTestStore returns a store with the system roles and tenants a and b.
func newRoleTestStore(t *testing.T) *Kubernetes {
	t.Helper()
	repo := &Kubernetes{dyn: newTestDynamicClient(), clientset: kubefake.NewSimpleClientset()}
	if err := repo.SeedIAM(); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"a", "b"} {
		obj := mapping.TenantToUnstructured(&platform.Tenant{Name: slug, Slug: slug, State: "active"})
		obj.SetUID(types.UID("tenant-" + slug))
		if _, err := repo.dyn.Resource(mapping.TenantGVR).Create(context.Background(), obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := repo.GetTenant("tenant-a"); !ok {
		t.Fatal("tenant-a not visible")
	}
	return repo
}

func saveUserWithRole(repo *Kubernetes, name, roleID string) *platform.User {
	repo.SaveUser(&platform.User{Username: name, PasswordHash: "h", Role: platform.RoleUser, RoleID: roleID, TenantID: "tenant-a", State: "active"})
	u, _ := repo.GetUserForAuth(name)
	return u
}

func TestTenantRole_RoundTrip(t *testing.T) {
	repo := newRoleTestStore(t)
	repo.SaveRole(&platform.RoleRecord{ID: "r1", TenantID: "tenant-a", Name: "vm-reader"})
	repo.SetRolePermissions("r1", []string{auth.PermVMsRead})

	r, ok := repo.GetRole("r1")
	if !ok || r.TenantID != "tenant-a" || r.IsSystem || len(r.Permissions) != 1 {
		t.Fatalf("GetRole = %+v ok=%v", r, ok)
	}
	if list, _ := repo.dyn.Resource(mapping.RoleGVR).Namespace(repo.systemNS()).List(context.Background(), metav1.ListOptions{}); len(list.Items) != 4 {
		t.Fatalf("system namespace has %d roles, want 4", len(list.Items))
	}
	if _, ok := repo.GetRoleByName("tenant-b", "vm-reader"); ok {
		t.Fatal("role of tenant a visible by name in tenant b")
	}

	if perms, ok := repo.GetRolePermissions("r1"); !ok || len(perms) != 1 {
		t.Fatalf("GetRolePermissions = %v ok=%v", perms, ok)
	}

	repo.SetRolePermissions("r1", []string{})
	if r, _ := repo.GetRole("r1"); len(r.Permissions) != 0 {
		t.Fatalf("permissions not cleared: %v", r.Permissions)
	}

	for range 2 { // the second read comes from the cache
		if perms, ok := repo.GetRolePermissions("r1"); !ok || len(perms) != 0 {
			t.Fatalf("GetRolePermissions of an empty role = %v ok=%v", perms, ok)
		}
	}

	repo.DeleteRole("r1")
	if _, ok := repo.GetRole("r1"); ok {
		t.Fatal("role not deleted")
	}
	if perms, ok := repo.GetRolePermissions("r1"); ok {
		t.Fatalf("deleted role still has permissions %v", perms)
	}
}

func TestTenantRole_AssignedToUser(t *testing.T) {
	repo := newRoleTestStore(t)
	repo.SaveRole(&platform.RoleRecord{ID: "r1", TenantID: "tenant-a", Name: "vm-reader", Permissions: []string{auth.PermVMsRead}})
	repo.SaveRole(&platform.RoleRecord{ID: "rb", TenantID: "tenant-b", Name: "other", Permissions: []string{auth.PermVMsWrite}})

	u := saveUserWithRole(repo, "ana", "r1")
	if u == nil || u.RoleID != "r1" || u.Role != platform.RoleUser {
		t.Fatalf("user role = %q %q, want r1 user", u.RoleID, u.Role)
	}
	if got := saveUserWithRole(repo, "bob", "rb"); got != nil {
		t.Fatalf("user of tenant a saved with a role of tenant b: %+v", got)
	}

	// The role is deleted: the user keeps the reference, and it resolves to no role.
	repo.DeleteRole("r1")
	u, _ = repo.GetUserForAuth("ana")
	if u.RoleID == "" || u.RoleID == "r1" {
		t.Fatalf("RoleID = %q, want an ID that matches no role", u.RoleID)
	}
	if _, ok := repo.GetRole(u.RoleID); ok {
		t.Fatalf("RoleID %q still resolves", u.RoleID)
	}
	u.Email = "ana@example.com"
	repo.SaveUser(u)
	obj, err := repo.dyn.Resource(mapping.UserGVR).Get(context.Background(), "ana", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ref, _, _ := unstructured.NestedString(obj.Object, "spec", "roleRef", "name"); ref != "vm-reader" {
		t.Fatalf("roleRef = %q, want vm-reader", ref)
	}
}

// Users reference roles by name, so a tenant role must never be mistaken for a
// system role, by name, ID or isSystem flag.
func TestTenantRole_CannotImpersonateSystemRole(t *testing.T) {
	repo := newRoleTestStore(t)
	ctx := context.Background()
	roles := repo.dyn.Resource(mapping.RoleGVR).Namespace("virtfoundry-tenant-a")
	addCR := func(name, id string) {
		obj := mapping.RoleToUnstructured(&platform.RoleRecord{ID: id, Name: name, IsSystem: true, Permissions: []string{auth.PermAll}}, "virtfoundry-tenant-a")
		obj.SetUID(types.UID("uid-" + name))
		if _, err := roles.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}

	addCR("platform-root", "evil")
	if r, ok := repo.GetRole("evil"); !ok || r.IsSystem || r.Name != "platform-root" || r.TenantID != "tenant-a" {
		t.Fatalf("GetRole = %+v ok=%v", r, ok)
	}
	if u := saveUserWithRole(repo, "eve", "evil"); u != nil {
		t.Fatalf("user saved with a role named after the root role: %+v", u)
	}

	addCR("helper", SystemRoleIDRoot)
	if r, ok := repo.GetRole(SystemRoleIDRoot); !ok || r.Name != platform.SystemRoleRoot {
		t.Fatalf("root role ID resolved to %+v ok=%v", r, ok)
	}
	if u := saveUserWithRole(repo, "ana", "uid-helper"); u == nil || u.RoleID != "uid-helper" || u.Role != platform.RoleUser {
		t.Fatalf("user = %+v, want role uid-helper", u)
	}

	addCR(SystemRoleIDRoot, "r-uuid")
	if u := saveUserWithRole(repo, "bob", "r-uuid"); u == nil || u.RoleID != "r-uuid" {
		t.Fatalf("user = %+v, want role r-uuid", u)
	}
	repo.DeleteRole("r-uuid")
	if u, _ := repo.GetUserForAuth("bob"); u.RoleID == SystemRoleIDRoot {
		t.Fatal("dangling role reference became the root role ID")
	}

	repo.SaveRole(&platform.RoleRecord{ID: "x", TenantID: "no-such-tenant", Name: "lost"})
	if _, ok := repo.GetRole("x"); ok {
		t.Fatal("role of an unknown tenant was stored")
	}
}
