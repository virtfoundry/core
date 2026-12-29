package loadbalancer

import (
	"context"
	"fmt"
	"strings"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/service/shared"
)

const (
	stateActive   = "Active"
	stateCreating = "Creating"

	maxLBName = 63 - len("lb-")
)

var errNoName = iaerrors.NewBadRequestError("name is required, with at least one letter a-z or digit")

// Service manages AWS-style L4 load balancers. It writes LoadBalancer and
// TargetGroup CRs; the operator reconciles them into a Service and EndpointSlices.
type Service struct {
	store store.Repository
}

func New(st store.Repository) *Service {
	return &Service{store: st}
}

func (s *Service) CreateTargetGroup(tenantID, name, protocol string, port int) (*platform.TargetGroup, error) {
	if mapping.TGCRName(name) == "" {
		return nil, errNoName
	}
	if port <= 0 {
		return nil, iaerrors.NewBadRequestError("port must be positive")
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = "tcp"
	}
	tg := &platform.TargetGroup{
		ID:        store.NewID(),
		TenantID:  tenantID,
		Name:      name,
		Protocol:  proto,
		Port:      port,
		State:     stateActive,
		CreatedAt: store.Now(),
	}
	if err := s.store.SaveTargetGroup(tg); err != nil {
		return nil, err
	}
	return tg, nil
}

func (s *Service) ListTargetGroups(tenantID string) ([]*platform.TargetGroup, error) {
	return s.store.ListTargetGroups(tenantID)
}

func (s *Service) DeleteTargetGroup(ctx context.Context, tenantID, id string) error {
	tg, ok := s.store.GetTargetGroup(id)
	if !ok || tg.TenantID != tenantID {
		return iaerrors.NewNotFoundError("target group", id)
	}
	// A listener points to its group by name: a new group with the same name would
	// receive the traffic of a port that was left behind.
	lbs, err := s.store.ListLoadBalancers(tenantID)
	if err != nil {
		return err
	}
	for _, lb := range lbs {
		for _, l := range lb.Listeners {
			if l.TargetGroupID == id {
				return iaerrors.NewConflictError(fmt.Sprintf("target group %q is used by port %d of load balancer %q", tg.Name, l.Port, lb.Name))
			}
		}
	}
	if err := s.store.DeleteLBTargetsByTargetGroup(id); err != nil {
		return err
	}
	return s.store.DeleteTargetGroup(id)
}

func (s *Service) CreateLoadBalancer(ctx context.Context, tenantID, name, description string) (*platform.LoadBalancer, error) {
	crName := mapping.LBCRName(name)
	if crName == "" {
		return nil, errNoName
	}
	// The operator names the Service "lb-<name>" and Kubernetes allows 63 characters.
	if len(crName) > maxLBName {
		return nil, iaerrors.NewBadRequestError(fmt.Sprintf("name must have at most %d characters", maxLBName))
	}
	ns, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}
	lbID := store.NewID()
	lb := &platform.LoadBalancer{
		ID:          lbID,
		TenantID:    tenantID,
		Name:        name,
		Description: description,
		Namespace:   ns,
		ServiceName: "lb-" + crName,
		State:       stateCreating,
		CreatedAt:   store.Now(),
	}
	if err := s.store.SaveLoadBalancer(lb); err != nil {
		return nil, err
	}
	return lb, nil
}

func (s *Service) ListLoadBalancers(tenantID string) ([]*platform.LoadBalancer, error) {
	return s.store.ListLoadBalancers(tenantID)
}

func (s *Service) DeleteLoadBalancer(ctx context.Context, tenantID, id string) error {
	lb, ok := s.store.GetLoadBalancer(id)
	if !ok || lb.TenantID != tenantID {
		return iaerrors.NewNotFoundError("load balancer", id)
	}
	// Listeners are part of the CR; the operator-owned Service and EndpointSlices
	// are garbage-collected with it.
	return s.store.DeleteLoadBalancer(id)
}

func (s *Service) CreateListener(ctx context.Context, tenantID, lbID, protocol string, port int, targetGroupID string) (*platform.LBListener, error) {
	if port <= 0 {
		return nil, iaerrors.NewBadRequestError("port must be positive")
	}
	lb, ok := s.store.GetLoadBalancer(lbID)
	if !ok || lb.TenantID != tenantID {
		return nil, iaerrors.NewNotFoundError("load balancer", lbID)
	}
	tg, ok := s.store.GetTargetGroup(targetGroupID)
	if !ok || tg.TenantID != tenantID {
		return nil, iaerrors.NewNotFoundError("target group", targetGroupID)
	}
	proto := strings.ToLower(strings.TrimSpace(protocol))
	if proto == "" {
		proto = tg.Protocol
	}
	listener := &platform.LBListener{
		ID:             store.NewID(),
		TenantID:       tenantID,
		LoadBalancerID: lbID,
		Protocol:       proto,
		Port:           port,
		TargetGroupID:  targetGroupID,
		CreatedAt:      store.Now(),
	}
	if err := s.store.SaveLBListener(listener); err != nil {
		return nil, err
	}
	return listener, nil
}

func (s *Service) DeleteListener(ctx context.Context, tenantID, lbID, listenerID string) error {
	lb, ok := s.store.GetLoadBalancer(lbID)
	if !ok || lb.TenantID != tenantID {
		return iaerrors.NewNotFoundError("load balancer", lbID)
	}
	listener, ok := s.store.GetLBListener(listenerID)
	if !ok || listener.LoadBalancerID != lbID || listener.TenantID != tenantID {
		return iaerrors.NewNotFoundError("listener", listenerID)
	}
	return s.store.DeleteLBListener(listenerID)
}

// RegisterTarget adds the VM to the group. Registering it again refreshes its IP,
// which changes when the VM stops and starts.
func (s *Service) RegisterTarget(ctx context.Context, tenantID, targetGroupID, vmID string) (*platform.LBTarget, error) {
	tg, ok := s.store.GetTargetGroup(targetGroupID)
	if !ok || tg.TenantID != tenantID {
		return nil, iaerrors.NewNotFoundError("target group", targetGroupID)
	}
	vm, ok := s.store.GetVM(vmID)
	if !ok || vm.TenantID != tenantID {
		return nil, iaerrors.NewNotFoundError("vm", vmID)
	}
	ip := resolveVMIP(vm)
	if ip == "" {
		return nil, iaerrors.NewBadRequestError("vm has no reachable IP")
	}
	target := &platform.LBTarget{
		ID:            store.NewID(),
		TenantID:      tenantID,
		TargetGroupID: targetGroupID,
		VMID:          vmID,
		IP:            ip,
		Port:          tg.Port,
		State:         "registered",
		CreatedAt:     store.Now(),
	}
	for _, cur := range s.store.ListLBTargets(targetGroupID) {
		if cur.VMID == vmID {
			target.ID = cur.ID
			break
		}
	}
	if err := s.store.SaveLBTarget(target); err != nil {
		return nil, err
	}
	return target, nil
}

func (s *Service) DeregisterTarget(ctx context.Context, tenantID, targetGroupID, targetID string) error {
	tg, ok := s.store.GetTargetGroup(targetGroupID)
	if !ok || tg.TenantID != tenantID {
		return iaerrors.NewNotFoundError("target group", targetGroupID)
	}
	for _, t := range s.store.ListLBTargets(targetGroupID) {
		if t.ID == targetID {
			return s.store.DeleteLBTarget(targetID)
		}
	}
	return iaerrors.NewNotFoundError("target", targetID)
}

func resolveVMIP(vm *platform.PlatformVM) string {
	if vm.IP != "" && !strings.HasPrefix(vm.IP, "10.233.") {
		return vm.IP
	}
	for _, nic := range vm.NICs {
		if nic.IP != "" {
			return nic.IP
		}
	}
	return vm.IP
}
