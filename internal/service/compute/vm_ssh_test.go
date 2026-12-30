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
// old one can go to another VM. Without the operator the API sends it there.
func TestVMSSHFollowsVM(t *testing.T) {
	const ns = "virtfoundry-tenant-t1"
	ctx := context.Background()
	mem := store.NewMemory()
	mem.SaveTenant(&platform.Tenant{ID: "t1", Slug: "t1", Namespace: ns})
	cs := kubefake.NewSimpleClientset()
	s := &Service{store: mem, k8s: &platformk8s.Manager{Clientset: cs}}
	sync := func() {
		t.Helper()
		eps, err := s.k8s.ListVMSSHEndpoints(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, vm := range mem.ListVMs("t1") {
			if ep := eps[vm.Namespace+"/"+vm.Name]; ep != nil {
				if err := s.syncVMSSH(ctx, ep, vm); err != nil {
					t.Fatal(err)
				}
			}
		}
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
	sync()
	wantIP("stale before the API started", "10.0.0.31")
	setIP("web", "")
	sync()
	wantIP("stopped", "")
	setIP("web", "10.0.0.32")
	sync()
	wantIP("started with a new IP", "10.0.0.32")

	writes := len(cs.Actions())
	sync()
	for _, a := range cs.Actions()[writes:] {
		if a.GetVerb() != "list" {
			t.Fatalf("nothing changed, unexpected call: %v", a)
		}
	}
	if eps, _ := cs.CoreV1().Endpoints(ns).List(ctx, metav1.ListOptions{}); len(eps.Items) != 1 {
		t.Fatalf("a VM without SSH exposure got endpoints: %+v", eps.Items)
	}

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

// With the operator, the Instance owns the exposure and the operator decides where
// it goes: the API only hands over what it wrote before. A VM never inherits the
// exposure an earlier VM with its name left behind.
func TestVMSSHHandedOverToOperator(t *testing.T) {
	const ns = "virtfoundry-tenant-t1"
	ctx := context.Background()
	created := time.Now().Truncate(time.Second)
	owner := func(uid string) []metav1.OwnerReference {
		return []metav1.OwnerReference{{APIVersion: "virtfoundry.io/v1alpha1", Kind: "Instance", Name: "web", UID: types.UID(uid)}}
	}
	for name, tc := range map[string]struct {
		exposed    time.Time
		owners     []metav1.OwnerReference
		state      string
		wantOwners []metav1.OwnerReference
	}{
		"exposed before owners were set": {created, nil, "Running", owner("vm-1")},
		"same owner":                     {created, owner("vm-1"), "Running", owner("vm-1")},
		"older than the VM":              {created.Add(-time.Second), nil, "Running", nil},
		"owned by the earlier VM":        {created, owner("vm-0"), "Running", owner("vm-0")},
		// The VM can still run, and the operator knows its live IP.
		"instance in error": {created, owner("vm-1"), "Error", owner("vm-1")},
	} {
		t.Run(name, func(t *testing.T) {
			mem := store.NewMemory()
			mem.SaveTenant(&platform.Tenant{ID: "t1", Slug: "t1", Namespace: ns})
			if err := mem.SaveVM(&platform.PlatformVM{ID: "vm-1", TenantID: "t1", Name: "web", Namespace: ns, IP: "10.0.0.31", State: tc.state, CreatedAt: created}); err != nil {
				t.Fatal(err)
			}
			meta := metav1.ObjectMeta{
				Name: "web-ssh", Namespace: ns, Labels: map[string]string{platformk8s.LabelVMSSH: "web"},
				CreationTimestamp: metav1.NewTime(tc.exposed), OwnerReferences: tc.owners,
			}
			ports := corev1.ServiceSpec{Ports: []corev1.ServicePort{{Name: "ssh", Port: 22, NodePort: 30022}}}
			cs := kubefake.NewSimpleClientset(&corev1.Service{ObjectMeta: meta, Spec: ports}, &corev1.Endpoints{ObjectMeta: meta, Subsets: []corev1.EndpointSubset{{
				Addresses: []corev1.EndpointAddress{{IP: "10.0.0.30"}},
			}}})
			s := &Service{
				store: mem, k8s: &platformk8s.Manager{Clientset: cs},
				operatorReconcile: true, vmStates: map[vmStateKey]string{},
			}
			s.SyncAllVMStates(ctx)
			if _, err := cs.CoreV1().Endpoints(ns).Get(ctx, "web-ssh", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
				t.Errorf("endpoints kept: %v", err)
			}
			svc, err := cs.CoreV1().Services(ns).Get(ctx, "web-ssh", metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(svc.OwnerReferences, tc.wantOwners) || svc.Spec.Ports[0].NodePort != 30022 {
				t.Errorf("service = %v %v, want owners %v", svc.OwnerReferences, svc.Spec.Ports, tc.wantOwners)
			}
		})
	}
}

func TestExposeSSHLeavesEndpointsToOperator(t *testing.T) {
	const ns = "virtfoundry-tenant-t1"
	ctx := context.Background()
	cs := kubefake.NewSimpleClientset()
	m := &platformk8s.Manager{Clientset: cs}
	vm := &platform.PlatformVM{ID: "vm-1", Name: "web", Namespace: ns}
	if port, err := m.EnsureVMSSHService(ctx, ns, "web", "10.0.0.30", 30022, vmSSHOwner(vm)); err != nil || port != 30022 {
		t.Fatalf("port = %d, %v", port, err)
	}
	if eps, _ := cs.CoreV1().Endpoints(ns).List(ctx, metav1.ListOptions{}); len(eps.Items) != 0 {
		t.Fatalf("endpoints = %+v", eps.Items)
	}
}
