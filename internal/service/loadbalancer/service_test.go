package loadbalancer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
)

func wantConflict(t *testing.T, what string, err error) {
	t.Helper()
	var ia *iaerrors.IaaSError
	if !errors.As(err, &ia) || ia.HTTPStatus() != http.StatusConflict {
		t.Fatalf("%s: want 409, got %v", what, err)
	}
}

func TestLoadBalancerListsCarryChildrenAndRefuseDuplicates(t *testing.T) {
	ctx := context.Background()
	st := store.NewMemory()
	if err := st.SaveTenant(&platform.Tenant{ID: "t1", Name: "acme", Slug: "acme", Namespace: "ns"}); err != nil {
		t.Fatal(err)
	}
	vm := &platform.PlatformVM{ID: "vm1", TenantID: "t1", Name: "web", IP: "10.0.0.4"}
	if err := st.SaveVM(vm); err != nil {
		t.Fatal(err)
	}
	s := New(st)

	tg, err := s.CreateTargetGroup("t1", "web", "", 8080)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateTargetGroup("t1", "Web", "", 9090)
	wantConflict(t, "target group name", err)

	lb, err := s.CreateLoadBalancer(ctx, "t1", "web", "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateLoadBalancer(ctx, "t1", "web", "")
	wantConflict(t, "load balancer name", err)

	if _, err := s.CreateListener(ctx, "t1", lb.ID, "", 80, tg.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.CreateListener(ctx, "t1", lb.ID, "TCP", 80, tg.ID)
	wantConflict(t, "listener port", err)

	// The VM got another IP after a stop and start: registering refreshes it.
	if _, err := s.RegisterTarget(ctx, "t1", tg.ID, "vm1"); err != nil {
		t.Fatal(err)
	}
	vm.IP = "10.0.0.9"
	if err := st.SaveVM(vm); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RegisterTarget(ctx, "t1", tg.ID, "vm1"); err != nil {
		t.Fatal(err)
	}

	lbs, _ := s.ListLoadBalancers("t1")
	tgs, _ := s.ListTargetGroups("t1")
	if len(lbs) != 1 || len(lbs[0].Listeners) != 1 || lbs[0].Listeners[0].Port != 80 {
		t.Fatalf("load balancers: %+v", lbs)
	}
	if len(tgs) != 1 || len(tgs[0].Targets) != 1 || tgs[0].Targets[0].IP != "10.0.0.9" {
		t.Fatalf("target groups: %+v", tgs)
	}

	target := tgs[0].Targets[0].ID
	if err := s.DeregisterTarget(ctx, "other", tg.ID, target); err == nil {
		t.Fatal("another tenant removed the target")
	}
	if err := s.DeregisterTarget(ctx, "t1", tg.ID, target); err != nil {
		t.Fatal(err)
	}
	if tgs, _ = s.ListTargetGroups("t1"); len(tgs[0].Targets) != 0 {
		t.Fatalf("target still registered: %+v", tgs[0].Targets)
	}

	wantConflict(t, "group behind an open port", s.DeleteTargetGroup(ctx, "t1", tg.ID))
	if err := s.DeleteListener(ctx, "t1", lb.ID, lbs[0].Listeners[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTargetGroup(ctx, "t1", tg.ID); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"", "!!!", "负载", strings.Repeat("a", maxLBName+1)} {
		var ia *iaerrors.IaaSError
		if _, err := s.CreateLoadBalancer(ctx, "t1", name, ""); !errors.As(err, &ia) || ia.HTTPStatus() != http.StatusBadRequest {
			t.Fatalf("load balancer name %q: want 400, got %v", name, err)
		}
	}
	if lb, err = s.CreateLoadBalancer(ctx, "t1", strings.Repeat("a", maxLBName), ""); err != nil || len(lb.ServiceName) != 63 {
		t.Fatalf("longest name: %+v %v", lb, err)
	}
}
