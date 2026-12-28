package compute

import (
	"context"
	"testing"

	"github.com/virtfoundry/core/internal/platform"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	if _, err := s.k8s.EnsureVMSSHService(ctx, ns, "web", "10.0.0.30", 30022); err != nil {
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

	// A user service that happens to be called other-ssh is not ours to delete.
	if _, err := cs.CoreV1().Services(ns).Create(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "other-ssh"}}, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "other"} {
		if err := s.DeleteVM(ctx, "t1", name); err != nil {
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
