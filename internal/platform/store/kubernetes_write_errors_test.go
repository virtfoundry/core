package store

import (
	"context"
	"errors"
	"testing"

	"github.com/virtfoundry/core/internal/auth"
	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func httpStatus(err error) int {
	var iaErr *iaerrors.IaaSError
	if errors.As(err, &iaErr) {
		return iaErr.HTTPStatus()
	}
	return 0
}

// A write the API server refuses must reach the caller: the API answered 201 and
// 200 for objects that were never stored, changed or deleted.
func TestWritesReturnAPIServerErrors(t *testing.T) {
	repo := newRoleTestStore(t)
	const tid = "tenant-a"
	role := &platform.RoleRecord{ID: "r1", TenantID: tid, Name: "dev", Permissions: []string{auth.PermVMsRead}}
	if err := repo.SaveRole(role); err != nil {
		t.Fatal(err)
	}
	user := saveUserWithRole(repo, "ana", SystemRoleIDTenantViewer)
	key := &platform.APIKey{ID: "k1", UserID: user.ID, TenantID: tid, Name: "ci", Prefix: "p1", SecretHash: "h"}
	vol := &platform.Volume{ID: "d1", TenantID: tid, Name: "d1", SizeGi: 1}
	sg := &platform.SecurityGroup{ID: "s1", TenantID: tid, Name: "web"}
	tg := &platform.TargetGroup{ID: "t1", TenantID: tid, Name: "tg", Protocol: "tcp", Port: 80}
	lb := &platform.LoadBalancer{ID: "l1", TenantID: tid, Name: "lb"}
	for _, err := range []error{repo.SaveAPIKey(key), repo.SaveVolume(vol), repo.SaveSG(sg), repo.SaveTargetGroup(tg), repo.SaveLoadBalancer(lb)} {
		if err != nil {
			t.Fatal(err)
		}
	}

	for _, verb := range []string{"create", "update", "delete"} {
		repo.dyn.(*fake.FakeDynamicClient).PrependReactor(verb, "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: a.GetResource().Resource}, "x", errors.New("denied"))
		})
	}
	for name, err := range map[string]error{
		"SaveTenant":          repo.SaveTenant(&platform.Tenant{Name: "c", Slug: "c"}),
		"DeleteTenant":        repo.DeleteTenant(tid),
		"PurgeTenantData":     repo.PurgeTenantData(tid),
		"SaveUser":            repo.SaveUser(user),
		"DeleteUser":          repo.DeleteUser(user.ID),
		"SaveRole":            repo.SaveRole(role),
		"SetRolePermissions":  repo.SetRolePermissions(role.ID, nil),
		"DeleteRole":          repo.DeleteRole(role.ID),
		"SaveAPIKey":          repo.SaveAPIKey(&platform.APIKey{ID: "k2", UserID: user.ID, TenantID: tid, Name: "new", Prefix: "p2"}),
		"DeleteAPIKey":        repo.DeleteAPIKey(key.ID),
		"SaveVPC":             repo.SaveVPC(&platform.VPC{ID: "v1", TenantID: tid, Name: "v1", CIDR: "10.1.0.0/16"}),
		"SaveNetwork":         repo.SaveNetwork(&platform.Network{ID: "n1", TenantID: tid, Name: "n1"}),
		"SaveSG":              repo.SaveSG(sg),
		"DeleteSG":            repo.DeleteSG(sg.ID),
		"SaveVolume":          repo.SaveVolume(vol),
		"DeleteVolume":        repo.DeleteVolume(vol.ID),
		"SaveSnapshot":        repo.SaveSnapshot(&platform.Snapshot{ID: "x", TenantID: tid, Name: "x"}),
		"SaveVMSnapshot":      repo.SaveVMSnapshot(&platform.VMSnapshot{ID: "x", TenantID: tid, Name: "x"}),
		"SaveVM":              repo.SaveVM(&platform.PlatformVM{ID: "x", TenantID: tid, Name: "x"}),
		"SaveSSHKeyPair":      repo.SaveSSHKeyPair(&platform.SSHKeyPair{ID: "x", TenantID: tid, Name: "x"}),
		"SaveServiceOffering": repo.SaveServiceOffering(&platform.ServiceOffering{ID: "x", Name: "x"}),
		"SaveVMTemplate":      repo.SaveVMTemplate(&platform.VMTemplate{ID: "x", Name: "x"}),
		"SaveTargetGroup":     repo.SaveTargetGroup(tg),
		"DeleteTargetGroup":   repo.DeleteTargetGroup(tg.ID),
		"SaveLoadBalancer":    repo.SaveLoadBalancer(lb),
		"DeleteLoadBalancer":  repo.DeleteLoadBalancer(lb.ID),
		"SaveLBListener":      repo.SaveLBListener(&platform.LBListener{ID: "x", LoadBalancerID: lb.ID, TargetGroupID: tg.ID, Port: 80}),
		"SaveLBTarget":        repo.SaveLBTarget(&platform.LBTarget{ID: "x", TargetGroupID: tg.ID, Port: 80}),
	} {
		if got := httpStatus(err); got != 500 {
			t.Errorf("%s: status %d (%v), want 500", name, got, err)
		}
	}
	if err := repo.SaveVolume(&platform.Volume{ID: "x", TenantID: "gone", Name: "x"}); httpStatus(err) != 404 {
		t.Errorf("unknown tenant: %v, want 404", err)
	}
}

// The operator writes the status of the same objects, so a conflict is retried.
func TestSaveRetriesConflicts(t *testing.T) {
	repo := newRoleTestStore(t)
	sg := &platform.SecurityGroup{ID: "s1", TenantID: "tenant-a", Name: "web"}
	if err := repo.SaveSG(sg); err != nil {
		t.Fatal(err)
	}
	conflicts := 0
	repo.dyn.(*fake.FakeDynamicClient).PrependReactor("update", "securitygroups", func(k8stesting.Action) (bool, runtime.Object, error) {
		if conflicts++; conflicts > 1 {
			return false, nil, nil
		}
		return true, nil, apierrors.NewConflict(mapping.SecurityGroupGVR.GroupResource(), "web", errors.New("changed"))
	})
	sg.Description = "new"
	if err := repo.SaveSG(sg); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetSG(sg.ID); got == nil || got.Description != "new" {
		t.Fatalf("GetSG = %+v, want the new description", got)
	}
}

func TestAPIKeyRevokeAndNameConflict(t *testing.T) {
	repo := newRoleTestStore(t)
	user := saveUserWithRole(repo, "ana", SystemRoleIDTenantViewer)
	newKey := func(id string) *platform.APIKey {
		return &platform.APIKey{ID: id, UserID: user.ID, TenantID: "tenant-a", Name: "ci", Prefix: "prefix-" + id, SecretHash: "hash-" + id}
	}
	storedHash := func() string { // the fake clientset does not turn StringData into Data
		s, err := repo.clientset.CoreV1().Secrets("virtfoundry-tenant-a").Get(context.Background(), mapping.APIKeySecretName("ci"), metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return s.StringData[mapping.SecretKeyAPIHash]
	}
	if err := repo.SaveAPIKey(newKey("k1")); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveAPIKey(newKey("k2")); httpStatus(err) != 409 {
		t.Fatalf("second key with the same name: %v, want 409", err)
	}
	if _, ok := repo.GetAPIKeyByPrefix("prefix-k1"); !ok || storedHash() != "hash-k1" {
		t.Fatalf("first key found=%v hash=%q, want it untouched", ok, storedHash())
	}

	// The chart grants no Secret delete in tenant namespaces, so the hash may stay.
	repo.clientset.(*kubefake.Clientset).PrependReactor("delete", "secrets", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(schema.GroupResource{Resource: "secrets"}, "x", errors.New("denied"))
	})
	if err := repo.DeleteAPIKey("k1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := repo.GetAPIKeyByPrefix("prefix-k1"); ok {
		t.Fatal("revoked key still authenticates")
	}
	if err := repo.SaveAPIKey(newKey("k3")); err != nil {
		t.Fatal(err)
	}
	if _, ok := repo.GetAPIKeyByPrefix("prefix-k3"); !ok || storedHash() != "hash-k3" {
		t.Fatalf("key created after a revoke: found=%v hash=%q, want its own hash", ok, storedHash())
	}
}
