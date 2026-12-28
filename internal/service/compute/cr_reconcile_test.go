package compute

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/virtfoundry/core/internal/infra/hypervisor"
	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store"
)

type recordingHub struct {
	mu     sync.Mutex
	events []recordedEvent
}

type recordedEvent struct {
	tenantID  string
	eventType string
	payload   interface{}
}

func (h *recordingHub) BroadcastTenant(tenantID, eventType string, payload interface{}) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, recordedEvent{tenantID: tenantID, eventType: eventType, payload: payload})
}

func TestCanDeployViaOperator(t *testing.T) {
	mem := store.NewMemory()
	tenantID := "t-nets"
	mem.SaveNetwork(&platform.Network{
		ID: "net-isolated", TenantID: tenantID, Name: "private",
		NetworkType: platform.NetworkTypeIsolated,
	})
	mem.SaveNetwork(&platform.Network{
		ID: "net-shared", Name: "public",
		NetworkType: platform.NetworkTypeShared,
	})

	s := &Service{store: mem, operatorReconcile: true}
	linuxTmpl := &platform.VMTemplate{Name: "cirros", SourceType: "container"}
	isoTmpl := &platform.VMTemplate{Name: "win", SourceType: "iso"}

	if !s.canDeployViaOperator(linuxTmpl, DeployVMInput{}, nil) {
		t.Fatal("expected container deploy via operator")
	}
	if s.canDeployViaOperator(isoTmpl, DeployVMInput{}, nil) {
		t.Fatal("iso must not use CR-first path")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{PublicIP: true}, nil) {
		t.Fatal("public IP must not use CR-first path")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{PublicIP: true}, []string{"net-isolated"}) {
		t.Fatal("public_ip must refuse even with isolated network_ids")
	}
	if !s.canDeployViaOperator(linuxTmpl, DeployVMInput{}, []string{"net-isolated"}) {
		t.Fatal("isolated networks must use CR-first path")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{}, []string{"net-shared"}) {
		t.Fatal("shared networks must not use CR-first path")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{}, []string{"net-isolated", "net-shared"}) {
		t.Fatal("mixed isolated+shared must not use CR-first path")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{}, []string{"net-missing"}) {
		t.Fatal("unknown network ids must not use CR-first path")
	}
	if !s.canDeployViaOperator(linuxTmpl, DeployVMInput{SSHKeyID: "key-1"}, nil) {
		t.Fatal("SSH key should deploy via operator once sshKeyRefs is wired")
	}
	if s.canDeployViaOperator(linuxTmpl, DeployVMInput{CloudInitPassword: "x"}, nil) {
		t.Fatal("cloud_init_password must not use CR-first path")
	}
	if !s.canDeployViaOperator(linuxTmpl, DeployVMInput{CloudInitUserData: "#cloud-config\ntimezone: UTC\n"}, nil) {
		t.Fatal("cloud_init_user_data must stay on CR-first path (Instance.spec.cloudInitUserData)")
	}
}

func TestOperatorDeployUnsupportedReason(t *testing.T) {
	mem := store.NewMemory()
	mem.SaveNetwork(&platform.Network{
		ID: "net-shared", Name: "public", NetworkType: platform.NetworkTypeShared,
	})
	s := &Service{store: mem}
	msg := s.operatorDeployUnsupportedReason(
		&platform.VMTemplate{SourceType: "iso"},
		DeployVMInput{PublicIP: true, CloudInitPassword: "x"},
		[]string{"net-shared"},
	)
	for _, want := range []string{"iso template", "public_ip", "shared/public networks", "cloud_init_password", "refuse hypervisor dual-write"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("reason missing %q: %s", want, msg)
		}
	}
}

func TestBuildOperatorVMNics(t *testing.T) {
	mem := store.NewMemory()
	tenantID := "t-nics"
	mem.SaveNetwork(&platform.Network{
		ID: "net-a", TenantID: tenantID, Name: "private-a",
		NetworkType: platform.NetworkTypeIsolated,
	})
	mem.SaveNetwork(&platform.Network{
		ID: "net-other", TenantID: "other", Name: "foreign",
		NetworkType: platform.NetworkTypeIsolated,
	})
	s := &Service{store: mem}
	nics := s.buildOperatorVMNics(tenantID, []string{"net-a", "net-other", "net-missing"})
	if len(nics) != 1 {
		t.Fatalf("got %d nics, want 1", len(nics))
	}
	if nics[0].Name != "private-a" || nics[0].Type != "multus" || nics[0].NetworkID != "net-a" {
		t.Fatalf("unexpected nic: %+v", nics[0])
	}
}

func TestStartStopVM_OperatorReconcileUsesPowerStateOnly(t *testing.T) {
	mem := store.NewMemory()
	tenantID := "t-dual"
	mem.SaveTenant(&platform.Tenant{ID: tenantID, Slug: "acme", Namespace: "virtfoundry-tenant-acme"})
	vm := &platform.PlatformVM{
		ID:         "vm-1",
		TenantID:   tenantID,
		Name:       "demo",
		Namespace:  "virtfoundry-tenant-acme",
		State:      "Running",
		PowerState: instancePowerHalted,
	}
	mem.SaveVM(vm)

	// kvBase is nil: Start/Stop must not require a KubeVirt patch when
	// operatorReconcile is on (core#131 — CR powerState is the only actuator).
	s := &Service{store: mem, operatorReconcile: true}
	ctx := context.Background()

	started, err := s.StartVM(ctx, tenantID, "demo")
	if err != nil {
		t.Fatalf("StartVM: %v", err)
	}
	if started.PowerState != instancePowerRunning {
		t.Fatalf("StartVM powerState=%q, want %q", started.PowerState, instancePowerRunning)
	}
	stored, ok := mem.GetVMByName(tenantID, "demo")
	if !ok || stored.PowerState != instancePowerRunning {
		t.Fatalf("store powerState after Start=%q", stored.PowerState)
	}

	stopped, err := s.StopVM(ctx, tenantID, "demo")
	if err != nil {
		t.Fatalf("StopVM: %v", err)
	}
	if stopped.PowerState != instancePowerHalted {
		t.Fatalf("StopVM powerState=%q, want %q", stopped.PowerState, instancePowerHalted)
	}
}

func TestDeployVM_OperatorReconcileSingleActuatorInvariant(t *testing.T) {
	// core#131: with operatorReconcile, DeployVM either uses deployVMViaOperator
	// (SaveVM/Instance only) or returns BadRequest via operatorDeployUnsupportedReason.
	// Never CreateVM + SaveVM in the same flow.
	mem := store.NewMemory()
	mem.SaveNetwork(&platform.Network{
		ID: "net-isolated", TenantID: "t1", Name: "private",
		NetworkType: platform.NetworkTypeIsolated,
	})
	mem.SaveNetwork(&platform.Network{
		ID: "net-shared", Name: "public",
		NetworkType: platform.NetworkTypeShared,
	})
	s := &Service{store: mem, operatorReconcile: true}
	linux := &platform.VMTemplate{Name: "ubuntu", SourceType: "container"}

	if !s.canDeployViaOperator(linux, DeployVMInput{SSHKeyID: "key-1"}, nil) {
		t.Fatal("CR-first path must accept SSH-key deploys")
	}
	if !s.canDeployViaOperator(linux, DeployVMInput{SSHKeyID: "key-1"}, []string{"net-isolated"}) {
		t.Fatal("CR-first path must accept isolated network_ids")
	}

	blocked := DeployVMInput{CloudInitPassword: "x", PublicIP: true}
	if s.canDeployViaOperator(linux, blocked, []string{"net-shared"}) {
		t.Fatal("blocked shapes must not take CR-first path")
	}
	msg := s.operatorDeployUnsupportedReason(linux, blocked, []string{"net-shared"})
	if !strings.Contains(msg, "refuse hypervisor dual-write") {
		t.Fatalf("expected dual-write refuse message, got %q", msg)
	}
	_ = iaerrors.NewBadRequestError(msg) // DeployVM wraps this exact helper
}

func TestDeployVMViaOperator_SetsMultusNICs(t *testing.T) {
	mem := store.NewMemory()
	tenantID := "t-deploy"
	mem.SaveTenant(&platform.Tenant{ID: tenantID, Slug: "acme", Namespace: "virtfoundry-tenant-acme"})
	mem.SaveNetwork(&platform.Network{
		ID: "net-priv", TenantID: tenantID, Name: "private",
		NetworkType: platform.NetworkTypeIsolated,
	})
	s := &Service{store: mem, operatorReconcile: true}
	linux := &platform.VMTemplate{Name: "cirros", SourceType: "container"}

	vm, err := s.deployVMViaOperator(
		context.Background(), tenantID, DeployVMInput{DisplayName: "demo"},
		"demo", "virtfoundry-tenant-acme", 1, 512, "quay.io/containerdisks/cirros:0.6.2",
		false, linux, "cirros", []string{"net-priv"},
	)
	if err != nil {
		t.Fatalf("deployVMViaOperator: %v", err)
	}
	if len(vm.NICs) != 1 {
		t.Fatalf("NICs=%d, want 1", len(vm.NICs))
	}
	nic := vm.NICs[0]
	if nic.Name != "private" || nic.Type != "multus" || nic.NetworkID != "net-priv" {
		t.Fatalf("unexpected NIC: %+v", nic)
	}
	stored, ok := mem.GetVMByName(tenantID, "demo")
	if !ok || len(stored.NICs) != 1 || stored.NICs[0].NetworkID != "net-priv" {
		t.Fatalf("store NICs not persisted: %+v", stored)
	}
}

func TestSyncAllVMStates_OperatorReconcileBroadcastsPhaseChange(t *testing.T) {
	// core#132: under operatorReconcile, Sync must detect CR phase changes and
	// broadcast — not cache-only short-circuit.
	mem := store.NewMemory()
	tenantID := "t-sync"
	mem.SaveTenant(&platform.Tenant{ID: tenantID, Slug: "acme", Namespace: "virtfoundry-tenant-acme"})
	mem.SaveVM(&platform.PlatformVM{
		ID:        "vm-1",
		TenantID:  tenantID,
		Name:      "demo",
		Namespace: "virtfoundry-tenant-acme",
		State:     "Running",
	})

	hub := &recordingHub{}
	s := &Service{
		store:             mem,
		hub:               hub,
		operatorReconcile: true,
		vmStates:          make(map[vmStateKey]string),
	}
	ctx := context.Background()

	s.SyncAllVMStates(ctx)
	if len(hub.events) != 0 {
		t.Fatalf("first sync seeds signatures only, got %d events", len(hub.events))
	}

	stored, ok := mem.GetVMByName(tenantID, "demo")
	if !ok {
		t.Fatal("vm missing")
	}
	stored.State = "Pending"
	mem.SaveVM(stored)

	s.SyncAllVMStates(ctx)
	if len(hub.events) != 1 {
		t.Fatalf("phase change should broadcast once, got %d events", len(hub.events))
	}
	ev := hub.events[0]
	if ev.tenantID != tenantID || ev.eventType != "vm.updated" {
		t.Fatalf("unexpected event: %+v", ev)
	}
	payload, ok := ev.payload.(vmEvent)
	if !ok {
		t.Fatalf("payload type %T", ev.payload)
	}
	if payload.Name != "demo" || payload.State != "Pending" {
		t.Fatalf("broadcast payload: %+v", payload)
	}

	// Intermediate Starting must also broadcast (no masking).
	stored.State = "Starting"
	mem.SaveVM(stored)
	s.SyncAllVMStates(ctx)
	if len(hub.events) != 2 {
		t.Fatalf("Starting change should broadcast, got %d events", len(hub.events))
	}
	payload, ok = hub.events[1].payload.(vmEvent)
	if !ok || payload.State != "Starting" {
		t.Fatalf("expected Starting broadcast, got %+v", hub.events[1].payload)
	}
}

func TestRequireOperatorTemplate(t *testing.T) {
	tmpl := &platform.VMTemplate{Name: "cirros", SourceType: "container"}

	err := requireOperatorTemplate(true, nil)
	if err == nil || !strings.Contains(err.Error(), "template_id is required") {
		t.Fatalf("operator reconcile without a template must be a 400 naming template_id, got %v", err)
	}
	if err := requireOperatorTemplate(true, tmpl); err != nil {
		t.Fatalf("a deploy with a template must pass: %v", err)
	}
	if err := requireOperatorTemplate(false, nil); err != nil {
		t.Fatalf("the legacy hypervisor path may deploy from an image: %v", err)
	}
}

// Security groups are NetworkPolicies, which do not filter Multus bridge NICs.
// A deploy that asks for one must fail instead of starting an unfiltered VM.
func TestDeployVM_OperatorReconcileRefusesSecurityGroups(t *testing.T) {
	mem := store.NewMemory()
	mem.SaveTenant(&platform.Tenant{ID: "t1", Slug: "acme", Namespace: "virtfoundry-tenant-acme"})
	mem.SaveNetwork(&platform.Network{
		ID: "net-priv", TenantID: "t1", Name: "private",
		NetworkType: platform.NetworkTypeIsolated, NADName: "private", NADNamespace: "virtfoundry-tenant-acme",
	})
	mem.SaveSSHKeyPair(&platform.SSHKeyPair{ID: "key-1", TenantID: "t1", Name: "admin", PublicKey: "ssh-ed25519 AAAA"})
	mem.SaveVMTemplate(&platform.VMTemplate{
		ID: "tmpl-1", Name: "ubuntu", SourceType: "container", OSType: "linux",
		Image: "quay.io/containerdisks/ubuntu:22.04", State: "Active",
	})
	s := New(mem, nil, &hypervisor.KubeVirtDriver{}, nil)
	s.SetOperatorReconcile(true)
	in := DeployVMInput{
		Name: "web", TemplateID: "tmpl-1", SSHKeyID: "key-1", NetworkIDs: []string{"net-priv"},
		SecurityGroupIDs: []string{"sg-1"},
	}

	_, err := s.DeployVM(t.Context(), "t1", in)
	var iaErr *iaerrors.IaaSError
	if !errors.As(err, &iaErr) || iaErr.HTTPStatus() != 400 || !strings.Contains(iaErr.Message, "security_group_ids") {
		t.Fatalf("err = %v, want 400 naming security_group_ids", err)
	}
	if _, ok := mem.GetVMByName("t1", "web"); ok {
		t.Fatal("refused deploy must not store an Instance")
	}

	in.SecurityGroupIDs = []string{}
	if _, err := s.DeployVM(t.Context(), "t1", in); err != nil {
		t.Fatalf("empty security_group_ids must deploy: %v", err)
	}
}
