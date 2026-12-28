package compute

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/virtfoundry/core/internal/platform"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

// The SSH NodePort must follow the VM: its IP changes on stop/start, and the
// old one can go to another VM.
func TestVMSSHFollowsVM(t *testing.T) {
	const ns = "virtfoundry-tenant-t1"
	ctx := context.Background()
	mem := store.NewMemory()
	mem.SaveTenant(&platform.Tenant{ID: "t1", Slug: "t1", Namespace: ns})
	cs := kubefake.NewSimpleClientset()
	s := &Service{
		store: mem, k8s: &platformk8s.Manager{Clientset: cs},
		operatorReconcile: true, vmStates: map[vmStateKey]string{},
	}
	setIP := func(name, ip string) {
		t.Helper()
		if err := mem.SaveVM(&platform.PlatformVM{ID: name, TenantID: "t1", Name: name, Namespace: ns, IP: ip}); err != nil {
			t.Fatal(err)
		}
	}
	wantIP := func(step, want string) {
		t.Helper()
		ep, err := cs.CoreV1().Endpoints(ns).Get(ctx, "web-ssh", metav1.GetOptions{})
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		got := ""
		if len(ep.Subsets) > 0 {
			got = ep.Subsets[0].Addresses[0].IP
		}
		if got != want {
			t.Fatalf("%s: endpoint IP = %q, want %q", step, got, want)
		}
		if svc, _ := cs.CoreV1().Services(ns).Get(ctx, "web-ssh", metav1.GetOptions{}); svc.Spec.Ports[0].NodePort != 30022 {
			t.Fatalf("%s: node port changed: %+v", step, svc.Spec.Ports)
		}
	}

	setIP("web", "10.0.0.31")
	setIP("other", "10.0.0.40")
	if _, err := s.k8s.EnsureVMSSHService(ctx, ns, "web", "10.0.0.30", 30022, nil); err != nil {
		t.Fatal(err)
	}
	s.SyncAllVMStates(ctx)
	wantIP("stale before the API started", "10.0.0.31")
	setIP("web", "")
	s.SyncAllVMStates(ctx)
	wantIP("stopped", "")
	setIP("web", "10.0.0.32")
	s.SyncAllVMStates(ctx)
	wantIP("started with a new IP", "10.0.0.32")

	writes := len(cs.Actions())
	s.SyncAllVMStates(ctx)
	for _, a := range cs.Actions()[writes:] {
		if a.GetVerb() != "list" {
			t.Fatalf("nothing changed, unexpected call: %v", a)
		}
	}
	if eps, _ := cs.CoreV1().Endpoints(ns).List(ctx, metav1.ListOptions{}); len(eps.Items) != 1 {
		t.Fatalf("a VM without SSH exposure got endpoints: %+v", eps.Items)
	}

	// The operator could not reconcile the Instance: status.ip is stale, and
	// POST /vms/{name}/ssh has just used the live one.
	vm, _ := mem.GetVMByName("t1", "web")
	vm.State = "Error"
	if _, err := s.k8s.EnsureVMSSHService(ctx, ns, "web", "10.0.0.33", 30022, vmSSHOwner(vm)); err != nil {
		t.Fatal(err)
	}
	s.SyncAllVMStates(ctx)
	wantIP("stale status", "10.0.0.33")

	// A user service that happens to be called other-ssh is not ours to delete.
	if _, err := cs.CoreV1().Services(ns).Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "other-ssh"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "other"} {
		if err := s.k8s.DeleteVMSSHService(ctx, ns, name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := cs.CoreV1().Services(ns).Get(ctx, "web-ssh", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("service left behind: %v", err)
	}
	if _, err := cs.CoreV1().Endpoints(ns).Get(ctx, "web-ssh", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatalf("endpoints left behind: %v", err)
	}
	if _, err := cs.CoreV1().Services(ns).Get(ctx, "other-ssh", metav1.GetOptions{}); err != nil {
		t.Fatalf("unrelated service deleted: %v", err)
	}
}

// With the operator, the Instance owns the exposure, and a VM never inherits
// the one an earlier VM with its name left behind.
func TestVMSSHOwnedByInstance(t *testing.T) {
	const ns = "virtfoundry-tenant-t1"
	ctx := context.Background()
	created := time.Now().Truncate(time.Second)
	owner := func(uid string) []metav1.OwnerReference {
		return []metav1.OwnerReference{{APIVersion: "virtfoundry.io/v1alpha1", Kind: "Instance", Name: "web", UID: types.UID(uid)}}
	}
	for name, tc := range map[string]struct {
		exposed    time.Time
		owners     []metav1.OwnerReference
		wantIP     string
		wantOwners []metav1.OwnerReference
	}{
		"exposed before owners were set": {created, nil, "10.0.0.31", owner("vm-1")},
		"same owner":                     {created, owner("vm-1"), "10.0.0.31", owner("vm-1")},
		"older than the VM":              {created.Add(-time.Second), nil, "", nil},
		"owned by the earlier VM":        {created, owner("vm-0"), "", owner("vm-0")},
	} {
		t.Run(name, func(t *testing.T) {
			mem := store.NewMemory()
			mem.SaveTenant(&platform.Tenant{ID: "t1", Slug: "t1", Namespace: ns})
			if err := mem.SaveVM(&platform.PlatformVM{ID: "vm-1", TenantID: "t1", Name: "web", Namespace: ns, IP: "10.0.0.31", CreatedAt: created}); err != nil {
				t.Fatal(err)
			}
			meta := metav1.ObjectMeta{
				Name: "web-ssh", Namespace: ns, Labels: map[string]string{platformk8s.LabelVMSSH: "web"},
				CreationTimestamp: metav1.NewTime(tc.exposed), OwnerReferences: tc.owners,
			}
			cs := kubefake.NewSimpleClientset(&corev1.Service{ObjectMeta: meta}, &corev1.Endpoints{ObjectMeta: meta, Subsets: []corev1.EndpointSubset{{
				Addresses: []corev1.EndpointAddress{{IP: "10.0.0.30"}},
			}}})
			s := &Service{
				store: mem, k8s: &platformk8s.Manager{Clientset: cs},
				operatorReconcile: true, vmStates: map[vmStateKey]string{},
			}
			s.SyncAllVMStates(ctx)
			ep, err := cs.CoreV1().Endpoints(ns).Get(ctx, "web-ssh", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			svc, err := cs.CoreV1().Services(ns).Get(ctx, "web-ssh", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			ip := ""
			if len(ep.Subsets) > 0 {
				ip = ep.Subsets[0].Addresses[0].IP
			}
			if ip != tc.wantIP {
				t.Errorf("endpoint IP = %q, want %q", ip, tc.wantIP)
			}
			if !reflect.DeepEqual(ep.OwnerReferences, tc.wantOwners) || !reflect.DeepEqual(svc.OwnerReferences, tc.wantOwners) {
				t.Errorf("owners: endpoints %v, service %v, want %v", ep.OwnerReferences, svc.OwnerReferences, tc.wantOwners)
			}
		})
	}
}
