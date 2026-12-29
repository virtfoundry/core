package store

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestVMNetworksAreReadBack(t *testing.T) {
	ctx := context.Background()
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	tenant := &platform.Tenant{Name: "Acme", Slug: "acme", State: "active"}
	if err := repo.SaveTenant(tenant); err != nil {
		t.Fatal(err)
	}
	var nics []platform.VMNic
	for _, name := range []string{"front", "back"} {
		n := &platform.Network{TenantID: tenant.ID, Name: name, NetworkType: platform.NetworkTypeIsolated}
		if err := repo.SaveNetwork(n); err != nil {
			t.Fatal(err)
		}
		nics = append(nics, platform.VMNic{Name: name, Type: "multus", NetworkID: n.ID})
	}
	save := func(name string, nics []platform.VMNic) {
		t.Helper()
		vm := &platform.PlatformVM{TenantID: tenant.ID, Name: name, NICs: nics}
		if err := repo.SaveVM(vm); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(vm.NICs, nics) {
			t.Fatalf("NICs after saving %s: %+v, want %+v", name, vm.NICs, nics)
		}
	}
	save("two", nics)
	save("one", nics[:1])
	save("pod", nil)
	instances := dyn.Resource(mapping.InstanceGVR).Namespace(tenant.Namespace)
	one, err := instances.Get(ctx, "one", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = unstructured.SetNestedField(one.Object, "10.0.0.5", "status", "ip")
	_ = unstructured.SetNestedField(one.Object, "worker-01", "status", "nodeName")
	if _, err := instances.Update(ctx, one, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}

	withIP := []platform.VMNic{nics[0]}
	withIP[0].IP = "10.0.0.5"
	want := map[string][]platform.VMNic{"two": nics, "one": withIP, "pod": nil}
	dyn.ClearActions()
	for _, vm := range repo.ListVMs(tenant.ID) {
		if !reflect.DeepEqual(vm.NICs, want[vm.Name]) {
			t.Fatalf("list %s: %+v, want %+v", vm.Name, vm.NICs, want[vm.Name])
		}
		if vm.Name == "one" && vm.HostName != "worker-01" {
			t.Fatalf("host name: %q", vm.HostName)
		}
	}
	if n := countResourceVerbs(dyn.Actions(), "networks", "list"); n != 1 {
		t.Fatalf("listing VMs listed networks %d times, want 1", n)
	}
	if n := countResourceVerbs(dyn.Actions(), "networks", "get"); n != 0 {
		t.Fatalf("listing VMs read networks one by one: %d", n)
	}

	// Power changes and edits save what was read. They must leave the networks
	// alone, even when one of them is gone.
	if err := repo.DeleteNetwork(nics[1].NetworkID); err != nil {
		t.Fatal(err)
	}
	for name := range want {
		before, _ := instances.Get(ctx, name, metav1.GetOptions{})
		vm, ok := repo.GetVMByName(tenant.ID, name)
		if !ok {
			t.Fatalf("%s not found", name)
		}
		if name == "two" && (len(vm.NICs) != 2 || vm.NICs[0].NetworkID != nics[0].NetworkID || vm.NICs[1].NetworkID != "") {
			t.Fatalf("NICs with a deleted network: %+v", vm.NICs)
		}
		vm.PowerState = "Halted"
		if err := repo.SaveVM(vm); err != nil {
			t.Fatal(err)
		}
		after, _ := instances.Get(ctx, name, metav1.GetOptions{})
		wantNics, _, _ := unstructured.NestedSlice(before.Object, "spec", "nics")
		gotNics, _, _ := unstructured.NestedSlice(after.Object, "spec", "nics")
		if !reflect.DeepEqual(gotNics, wantNics) || !reflect.DeepEqual(after.GetAnnotations(), before.GetAnnotations()) {
			t.Fatalf("%s: saving changed the networks: %v %v, want %v %v", name, gotNics, after.GetAnnotations(), wantNics, before.GetAnnotations())
		}
	}

	// A VM on its way out no longer holds its networks: Terraform deletes the
	// network right after the VM.
	two, _ := instances.Get(ctx, "two", metav1.GetOptions{})
	now := metav1.Now()
	two.SetDeletionTimestamp(&now)
	vm, err := mapping.InstanceFromUnstructured(two, tenant.ID, func(string) string { return "id" })
	if err != nil || vm.NICs != nil {
		t.Fatalf("NICs of a VM being deleted: %+v, %v", vm.NICs, err)
	}
}

func TestNetworkInUse(t *testing.T) {
	dyn := newTestDynamicClient()
	assignUIDsOnCreate(dyn)
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	tenant := &platform.Tenant{Name: "Acme", Slug: "acme", State: "active"}
	if err := repo.SaveTenant(tenant); err != nil {
		t.Fatal(err)
	}
	used := &platform.Network{ID: "legacy-1", TenantID: tenant.ID, Name: "front", NetworkType: platform.NetworkTypeIsolated}
	free := &platform.Network{TenantID: tenant.ID, Name: "back", NetworkType: platform.NetworkTypeIsolated}
	for _, n := range []*platform.Network{used, free} {
		if err := repo.SaveNetwork(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.SaveVM(&platform.PlatformVM{TenantID: tenant.ID, Name: "web", NICs: []platform.VMNic{{Name: "front", NetworkID: used.ID}}}); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{used.ID: true, "legacy-1": true, free.ID: false} {
		if got, err := repo.NetworkInUse(tenant.ID, id); err != nil || got != want {
			t.Errorf("network %s: in use = %v, %v, want %v", id, got, err, want)
		}
	}
	dyn.PrependReactor("list", "instances", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.New("etcdserver: request timed out")
	})
	if _, err := repo.NetworkInUse(tenant.ID, used.ID); err == nil {
		t.Error("the VMs could not be read: want an error")
	}
}
