package store

import (
	"context"
	"testing"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	kubefake "k8s.io/client-go/kubernetes/fake"
)

// The API seeds the pool on every start: writing each address again takes
// longer than the liveness probe allows.
func TestSeedIPPoolWritesOnlyWhatIsMissing(t *testing.T) {
	ctx := context.Background()
	dyn := newTestDynamicClient()
	repo := &Kubernetes{dyn: dyn, clientset: kubefake.NewSimpleClientset()}
	if err := repo.SaveNetwork(&platform.Network{ID: platform.SharedNetworkID, Name: "public", NetworkType: platform.NetworkTypeShared}); err != nil {
		t.Fatal(err)
	}
	seed := func() (creates, updates, gets int) {
		t.Helper()
		dyn.ClearActions()
		if err := repo.SeedIPPool(platform.SharedNetworkID, "10.0.50.10", "10.0.50.99"); err != nil {
			t.Fatal(err)
		}
		a := dyn.Actions()
		if n := countResourceVerbs(a, "ipaddresses", "list"); n != 1 {
			t.Fatalf("listed addresses %d times, want 1", n)
		}
		return countResourceVerbs(a, "ipaddresses", "create"), countResourceVerbs(a, "ipaddresses", "update"), countResourceVerbs(a, "ipaddresses", "get")
	}
	if c, u, g := seed(); c != 90 || u != 0 || g != 0 {
		t.Fatalf("first start: %d creates, %d updates, %d gets, want 90, 0, 0", c, u, g)
	}
	if c, u, g := seed(); c != 0 || u != 0 || g != 0 {
		t.Fatalf("restart: %d creates, %d updates, %d gets, want none", c, u, g)
	}

	ips := dyn.Resource(mapping.IPAddressGVR).Namespace(mapping.SystemNamespace)
	if err := ips.Delete(ctx, "10-0-50-20", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	moved, err := ips.Get(ctx, "10-0-50-30", metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = unstructured.SetNestedField(moved.Object, "old", "spec", "networkRef", "name")
	if _, err := ips.Update(ctx, moved, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if c, u, _ := seed(); c != 1 || u != 1 {
		t.Fatalf("one missing and one on another network: %d creates, %d updates, want 1, 1", c, u)
	}
	moved, _ = ips.Get(ctx, "10-0-50-30", metav1.GetOptions{})
	if ref, _, _ := unstructured.NestedString(moved.Object, "spec", "networkRef", "name"); ref != "public" {
		t.Fatalf("networkRef = %q, want public", ref)
	}
}
