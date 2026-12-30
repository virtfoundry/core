package store

import (
	"errors"
	"net/http"
	"testing"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestKubernetesStore_LoadBalancerRoundTrip(t *testing.T) {
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	repo.SaveTenant(&platform.Tenant{Name: "Acme", Slug: "acme", Namespace: "virtfoundry-tenant-acme", State: "active", CreatedAt: Now()})
	tenant, _ := repo.GetTenantBySlug("acme")

	tg := &platform.TargetGroup{ID: NewID(), TenantID: tenant.ID, Name: "web-tg", Protocol: "tcp", Port: 8080}
	repo.SaveTargetGroup(tg)
	lb := &platform.LoadBalancer{ID: NewID(), TenantID: tenant.ID, Name: "web", Description: "front"}
	repo.SaveLoadBalancer(lb)
	if lb.Namespace != "virtfoundry-tenant-acme" || lb.ServiceName != "lb-web" || lb.State != "Creating" {
		t.Fatalf("lb after save: %+v", lb)
	}

	l := &platform.LBListener{ID: NewID(), TenantID: tenant.ID, LoadBalancerID: lb.ID, Protocol: "tcp", Port: 80, TargetGroupID: tg.ID}
	repo.SaveLBListener(l)
	repo.SaveLBListener(l) // idempotent: same id replaces
	got := repo.ListLBListeners(lb.ID)
	if len(got) != 1 || got[0].Port != 80 || got[0].TargetGroupID != tg.ID || got[0].LoadBalancerID != lb.ID {
		t.Fatalf("listeners: %+v", got)
	}
	if _, ok := repo.GetLBListener(l.ID); !ok {
		t.Fatal("GetLBListener missed")
	}

	tgt := &platform.LBTarget{ID: NewID(), TenantID: tenant.ID, TargetGroupID: tg.ID, VMID: "vm1", IP: "10.0.0.4"}
	repo.SaveLBTarget(tgt)
	targets := repo.ListLBTargets(tg.ID)
	if len(targets) != 1 || targets[0].IP != "10.0.0.4" || targets[0].Port != 8080 {
		t.Fatalf("targets: %+v", targets)
	}

	// The lists carry the children: the API has no other way to read them.
	if lbs, _ := repo.ListLoadBalancers(tenant.ID); len(lbs) != 1 || len(lbs[0].Listeners) != 1 ||
		lbs[0].Listeners[0].ID != l.ID || lbs[0].Listeners[0].TargetGroupID != tg.ID {
		t.Fatalf("list load balancers: %+v", lbs)
	}
	if tgs, _ := repo.ListTargetGroups(tenant.ID); len(tgs) != 1 || len(tgs[0].Targets) != 1 || tgs[0].Targets[0].VMID != "vm1" {
		t.Fatalf("list target groups: %+v", tgs)
	}

	// Saving the LoadBalancer again must not wipe its listeners.
	repo.SaveLoadBalancer(&platform.LoadBalancer{ID: lb.ID, TenantID: tenant.ID, Name: "web", Description: "edited"})
	if n := len(repo.ListLBListeners(lb.ID)); n != 1 {
		t.Fatalf("listeners wiped by metadata save: %d", n)
	}

	// Operator status becomes state and VIP.
	obj, ns, _ := repo.findNamespacedByID(mapping.LoadBalancerGVR, lb.ID)
	_ = unstructured.SetNestedField(obj.Object, "Ready", "status", "phase")
	_ = unstructured.SetNestedField(obj.Object, "10.0.50.7", "status", "vip")
	if _, err := repo.dyn.Resource(mapping.LoadBalancerGVR).Namespace(ns).Update(repo.ctx(), obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if cur, _ := repo.GetLoadBalancer(lb.ID); cur.State != "Active" || cur.VIP != "10.0.50.7" {
		t.Fatalf("status mapping: %+v", cur)
	}

	repo.DeleteLBTarget(tgt.ID)
	repo.DeleteLBListener(l.ID)
	if len(repo.ListLBTargets(tg.ID)) != 0 || len(repo.ListLBListeners(lb.ID)) != 0 {
		t.Fatal("entries not deleted")
	}
	repo.DeleteLoadBalancer(lb.ID)
	repo.DeleteTargetGroup(tg.ID)
	lbs, _ := repo.ListLoadBalancers(tenant.ID)
	tgs, _ := repo.ListTargetGroups(tenant.ID)
	if len(lbs) != 0 || len(tgs) != 0 {
		t.Fatal("CRs not deleted")
	}
}

func TestKubernetesLB_RefusesToTakeOverAnotherObject(t *testing.T) {
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wantConflict := func(what string, err error) {
		t.Helper()
		var ia *iaerrors.IaaSError
		if !errors.As(err, &ia) || ia.HTTPStatus() != http.StatusConflict {
			t.Fatalf("%s: want 409, got %v", what, err)
		}
	}
	must(repo.SaveTenant(&platform.Tenant{Name: "Acme", Slug: "acme", Namespace: "virtfoundry-tenant-acme", State: "active", CreatedAt: Now()}))
	tenant, _ := repo.GetTenantBySlug("acme")

	tg := &platform.TargetGroup{ID: NewID(), TenantID: tenant.ID, Name: "web", Protocol: "tcp", Port: 8080}
	must(repo.SaveTargetGroup(tg))
	lb := &platform.LoadBalancer{ID: NewID(), TenantID: tenant.ID, Name: "web"}
	must(repo.SaveLoadBalancer(lb))

	// The CR name decides, not spec.name: kubectl can set them apart.
	obj, ns, _ := repo.findNamespacedByID(mapping.LoadBalancerGVR, lb.ID)
	_ = unstructured.SetNestedField(obj.Object, "Production site", "spec", "name")
	_, err := dyn.Resource(mapping.LoadBalancerGVR).Namespace(ns).Update(repo.ctx(), obj, metav1.UpdateOptions{})
	must(err)
	wantConflict("load balancer", repo.SaveLoadBalancer(&platform.LoadBalancer{ID: NewID(), TenantID: tenant.ID, Name: "web"}))
	wantConflict("target group", repo.SaveTargetGroup(&platform.TargetGroup{ID: NewID(), TenantID: tenant.ID, Name: "web", Protocol: "tcp", Port: 9999}))
	if cur, _ := repo.GetLoadBalancer(lb.ID); cur.Name != "Production site" {
		t.Fatalf("the refused save changed the object: %+v", cur)
	}

	listener := func(proto string) *platform.LBListener {
		return &platform.LBListener{ID: NewID(), TenantID: tenant.ID, LoadBalancerID: lb.ID, Protocol: proto, Port: 53, TargetGroupID: tg.ID}
	}
	must(repo.SaveLBListener(listener("tcp")))
	wantConflict("port", repo.SaveLBListener(listener("tcp")))
	must(repo.SaveLBListener(listener("udp")))

	// Two entries of one VM, as older versions stored them: a refresh leaves one.
	must(repo.mutate(mapping.TargetGroupGVR, tg.ID, func(o *unstructured.Unstructured) error {
		mapping.SetTGTargets(o, []map[string]interface{}{
			{"id": "a", "vmID": "vm1", "ip": "10.0.0.4"}, {"id": "b", "vmID": "vm1", "ip": "10.0.0.4"}, {"id": "c", "vmID": "vm2", "ip": "10.0.0.5"},
		})
		return nil
	}))
	must(repo.SaveLBTarget(&platform.LBTarget{ID: "a", TenantID: tenant.ID, TargetGroupID: tg.ID, VMID: "vm1", IP: "10.0.0.9"}))
	if got := repo.ListLBTargets(tg.ID); len(got) != 2 || got[0].IP != "10.0.0.9" || got[1].VMID != "vm2" {
		t.Fatalf("targets after refresh: %+v", got)
	}

	// Without the groups every listener would read as "its group was deleted".
	dyn.PrependReactor("list", "targetgroups", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("etcdserver: request timed out")
	})
	if got, err := repo.ListLoadBalancers(tenant.ID); err == nil {
		t.Fatalf("list answered without the groups: %+v", got)
	}
}
