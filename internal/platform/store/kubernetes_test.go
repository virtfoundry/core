package store

import (
	"context"
	"testing"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

func TestKubernetesStore_TenantRoundTrip(t *testing.T) {
	dyn := newTestDynamicClient()
	cs := kubefake.NewSimpleClientset()
	repo := &Kubernetes{dyn: dyn, clientset: cs}

	tenant := &platform.Tenant{
		Name: "Acme", Slug: "acme", Namespace: "virtfoundry-tenant-acme", State: "active", CreatedAt: Now(),
	}
	repo.SaveTenant(tenant)

	got, ok := repo.GetTenantBySlug("acme")
	if !ok || got.Slug != "acme" || got.Name != "Acme" {
		t.Fatalf("expected tenant by slug acme, got %#v ok=%v", got, ok)
	}
	if tenant.Slug != "acme" || tenant.Name != "Acme" {
		t.Fatalf("SaveTenant should refresh tenant fields, got %#v", tenant)
	}

	if got.ID != "" {
		byID, ok := repo.GetTenant(got.ID)
		if !ok || byID.Name != "Acme" {
			t.Fatalf("expected tenant by id %q, got %#v ok=%v", got.ID, byID, ok)
		}
	}

	list := repo.ListTenants()
	if len(list) != 1 {
		t.Fatalf("expected 1 tenant, got %d", len(list))
	}
}

func TestKubernetesStore_UserSecretRoundTrip(t *testing.T) {
	dyn := newTestDynamicClient()
	cs := kubefake.NewSimpleClientset()
	repo := &Kubernetes{dyn: dyn, clientset: cs}
	_ = repo.SeedIAM()

	user := &platform.User{
		Username:     "root",
		PasswordHash: "$2a$10$hash",
		Role:         platform.RoleRoot,
		RoleID:       SystemRoleIDRoot,
		State:        "active",
		CreatedAt:    Now(),
	}
	repo.SaveUser(user)

	got, ok := repo.GetUserByUsername("root")
	if !ok {
		t.Fatal("expected root user")
	}
	if got.PasswordHash != user.PasswordHash {
		t.Fatalf("password hash: got %q want %q", got.PasswordHash, user.PasswordHash)
	}
	if got.RoleID != SystemRoleIDRoot {
		t.Fatalf("role id: got %q want %q", got.RoleID, SystemRoleIDRoot)
	}
	if !repo.HasRootUser() {
		t.Fatal("expected HasRootUser true")
	}

	authUser, ok := repo.GetUserForAuth("root")
	if !ok {
		t.Fatal("expected GetUserForAuth root")
	}
	if authUser.PasswordHash != "" {
		t.Fatalf("GetUserForAuth should skip password Secret, got hash %q", authUser.PasswordHash)
	}
	if authUser.ID != got.ID || authUser.Username != "root" {
		t.Fatalf("GetUserForAuth identity: %#v want id=%q", authUser, got.ID)
	}
}

func TestKubernetesStore_AdminUserIncludesTenantRefWhenTenantIDCacheMisses(t *testing.T) {
	dyn := newTestDynamicClient()
	cs := kubefake.NewSimpleClientset()
	repo := &Kubernetes{dyn: dyn, clientset: cs}
	tenant := &platform.Tenant{Name: "Sub", Slug: "sub", Namespace: "virtfoundry-tenant-sub", State: "active"}
	repo.SaveTenant(tenant)

	user := &platform.User{
		Username: "sub-admin", TenantID: "stale-tenant-id", Role: platform.RoleTenantAdmin,
		RoleID: SystemRoleIDTenantAdmin, PasswordHash: "hash", State: "active",
	}
	repo.SaveUser(user)
	obj, err := dyn.Resource(mapping.UserGVR).Get(context.Background(), mapping.UserCRName(user.Username), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref, found, err := unstructured.NestedString(obj.Object, "spec", "tenantRef", "name")
	if err != nil || !found || ref != "sub" {
		t.Fatalf("tenantRef = %q (found=%v, err=%v), want sub", ref, found, err)
	}
}

func TestKubernetesStore_SystemRoleNamesRoundTrip(t *testing.T) {
	dyn := newTestDynamicClient()
	cs := kubefake.NewSimpleClientset()
	repo := &Kubernetes{dyn: dyn, clientset: cs}
	if err := repo.SeedIAM(); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{
		platform.SystemRoleRoot,
		platform.SystemRoleTenantAdmin,
		platform.SystemRoleTenantOperator,
		platform.SystemRoleTenantViewer,
	} {
		role, ok := repo.GetRoleByName("", name)
		if !ok {
			t.Fatalf("system role %q not found", name)
		}
		if role.Name != name {
			t.Fatalf("system role name = %q, want %q", role.Name, name)
		}
	}
}

func newTestDynamicClient() *fake.FakeDynamicClient {
	listKinds := map[schema.GroupVersionResource]string{
		mapping.TenantGVR:           "TenantList",
		mapping.UserGVR:             "UserList",
		mapping.RoleGVR:             "RoleList",
		mapping.SecurityGroupGVR:    "SecurityGroupList",
		mapping.DiskGVR:             "DiskList",
		mapping.DiskSnapshotGVR:     "DiskSnapshotList",
		mapping.InstanceGVR:         "InstanceList",
		mapping.APIKeyGVR:           "APIKeyList",
		mapping.InstanceSnapshotGVR: "InstanceSnapshotList",
		mapping.LoadBalancerGVR:     "LoadBalancerList",
		mapping.TargetGroupGVR:      "TargetGroupList",
		mapping.NetworkGVR:          "NetworkList",
		mapping.VPCGVR:              "VPCList",
		mapping.TemplateGVR:         "TemplateList",
		mapping.SSHKeyGVR:           "SSHKeyList",
		mapping.IPAddressGVR:        "IPAddressList",
		mapping.OfferingGVR:         "OfferingList",
	}
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	return fake.NewSimpleDynamicClientWithCustomListKinds(scheme, listKinds)
}

func TestTenantMapping(t *testing.T) {
	obj := mapping.TenantToUnstructured(&platform.Tenant{Name: "Acme", Slug: "acme"})
	if obj.GetName() != "acme" {
		t.Fatalf("cr name: got %q", obj.GetName())
	}
	name, _, _ := unstructured.NestedString(obj.Object, "spec", "name")
	if name != "Acme" {
		t.Fatalf("spec name: got %q", name)
	}

	obj.SetUID("uid-123")
	obj.SetCreationTimestamp(metav1.Now())
	_ = unstructured.SetNestedField(obj.Object, "virtfoundry-tenant-acme", "status", "namespace")
	got := mapping.TenantFromUnstructured(obj)
	if got.ID != "uid-123" || got.Namespace != "virtfoundry-tenant-acme" {
		t.Fatalf("unexpected mapped tenant: %#v", got)
	}
}

// Tenant CRs created before the slug label existed are named after something other
// than the slug (homelab-smoke has spec.slug=smoke) and carry no virtfoundry.io/slug
// label. GetTenantBySlug must still find them: startup re-runs EnsureTenant for
// every tenant, and a miss makes it create a duplicate CR named after the slug that
// the operator then fails on a slug collision.
func TestKubernetesStore_GetTenantBySlugFindsLegacyCRWithoutSlugLabel(t *testing.T) {
	dyn := newTestDynamicClient()
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}

	legacy := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": mapping.Group + "/" + mapping.Version,
		"kind":       "Tenant",
		"metadata":   map[string]interface{}{"name": "homelab-smoke"},
		"spec":       map[string]interface{}{"name": "Homelab Smoke", "slug": "smoke"},
	}}
	if _, err := dyn.Resource(mapping.TenantGVR).Create(context.Background(), legacy, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}

	got, ok := repo.GetTenantBySlug("smoke")
	if !ok {
		t.Fatal("GetTenantBySlug(smoke) did not find the legacy CR homelab-smoke")
	}
	if got.Slug != "smoke" || got.Name != "Homelab Smoke" {
		t.Fatalf("tenant = %#v, want slug=smoke name=%q", got, "Homelab Smoke")
	}
}

func TestKubernetesStore_SaveVMSnapshotKeepsPhaseAndVMName(t *testing.T) {
	repo := &Kubernetes{dyn: newTestDynamicClient(), clientset: kubefake.NewSimpleClientset()}
	repo.SaveTenant(&platform.Tenant{
		Name: "Acme", Slug: "acme", Namespace: "virtfoundry-tenant-acme", State: "active", CreatedAt: Now(),
	})
	tenant, ok := repo.GetTenantBySlug("acme")
	if !ok {
		t.Fatal("tenant not found")
	}

	// The InstanceSnapshot CR stores neither the KubeVirt phase nor the VM name:
	// reading it back after save must not blank what the caller just set.
	snap := &platform.VMSnapshot{ID: NewID(), TenantID: tenant.ID, VMName: "web", Name: "baseline", Phase: "Succeeded"}
	repo.SaveVMSnapshot(snap)
	if snap.Phase != "Succeeded" || snap.VMName != "web" {
		t.Fatalf("SaveVMSnapshot blanked transient fields: phase=%q vm=%q", snap.Phase, snap.VMName)
	}
}
