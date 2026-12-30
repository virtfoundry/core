package store

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestSaveVM_ReturnsErrors(t *testing.T) {
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}

	if err := repo.SaveVM(&platform.PlatformVM{ID: "x", TenantID: "missing", Name: "vm"}); err == nil {
		t.Fatal("unknown tenant must return an error")
	}

	tenant := &platform.Tenant{ID: NewID(), Name: "t", Slug: "t", Namespace: "vf-t", State: "active", CreatedAt: Now()}
	repo.SaveTenant(tenant)
	dyn.PrependReactor("create", mapping.InstanceGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("denied")
	})
	if err := repo.SaveVM(&platform.PlatformVM{ID: "y", TenantID: tenant.ID, Name: "vm"}); err == nil {
		t.Fatal("failed Instance create must return an error")
	}
}

// Deploy gives every VM a new ID. Saving it under the name of another VM would
// edit that VM and answer 201.
func TestSaveVM_RefusesNameOfAnotherVM(t *testing.T) {
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	tenant := &platform.Tenant{ID: NewID(), Name: "t", Slug: "t", Namespace: "vf-t", State: "active", CreatedAt: Now()}
	if err := repo.SaveTenant(tenant); err != nil {
		t.Fatal(err)
	}
	deploy := func(display string) error {
		return repo.SaveVM(&platform.PlatformVM{ID: NewID(), TenantID: tenant.ID, Name: "web", DisplayName: display})
	}
	wantConflict := func(err error, msg string) {
		t.Helper()
		var ia *iaerrors.IaaSError
		if !errors.As(err, &ia) || ia.HTTPStatus() != http.StatusConflict || !strings.Contains(err.Error(), msg) {
			t.Fatalf("got %v, want 409 with %q", err, msg)
		}
	}
	if err := deploy("first"); err != nil {
		t.Fatal(err)
	}
	wantConflict(deploy("second"), "already exists")

	vm, ok := repo.GetVMByName(tenant.ID, "web")
	if !ok || vm.DisplayName != "first" {
		t.Fatalf("existing VM changed: %+v", vm)
	}
	vm.PowerState = "Halted"
	if err := repo.SaveVM(vm); err != nil {
		t.Fatalf("editing the VM itself: %v", err)
	}

	// The operator holds a deleted Instance until the KubeVirt VM is removed.
	instances := dyn.Resource(mapping.InstanceGVR).Namespace(tenant.Namespace)
	obj, err := instances.Get(t.Context(), "web", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	now := metav1.Now()
	obj.SetDeletionTimestamp(&now)
	if _, err := instances.Update(t.Context(), obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	wantConflict(deploy("third"), "being deleted")

	// Two deploys at once: the slower one finds the name free, then loses.
	if err := repo.DeleteVM(vm.ID); err != nil {
		t.Fatal(err)
	}
	dyn.PrependReactor("get", mapping.InstanceGVR.Resource, func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewNotFound(mapping.InstanceGVR.GroupResource(), "web")
	})
	if err := deploy("fast"); err != nil {
		t.Fatal(err)
	}
	wantConflict(deploy("slow"), "")
}
