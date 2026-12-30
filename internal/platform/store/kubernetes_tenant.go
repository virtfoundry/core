package store

import (
	"context"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func (k *Kubernetes) SaveTenant(t *platform.Tenant) error {
	defer k.invalidateTenantCache()
	return k.saveClusterMapped(mapping.TenantGVR, func() *unstructured.Unstructured {
		return mapping.TenantToUnstructured(t)
	}, func(saved *unstructured.Unstructured) {
		*t = *mapping.TenantFromUnstructured(saved)
	})
}

func (k *Kubernetes) GetTenant(id string) (*platform.Tenant, bool) {
	if id == "" {
		return nil, false
	}
	t := k.lookupTenant(func(s *tenantSnapshot) *platform.Tenant { return s.byID[id] })
	return t, t != nil
}

func (k *Kubernetes) GetTenantBySlug(slug string) (*platform.Tenant, bool) {
	ctx := context.Background()
	obj, err := k.dyn.Resource(mapping.TenantGVR).Get(ctx, mapping.TenantCRName(slug), metav1.GetOptions{})
	if err == nil {
		return mapping.TenantFromUnstructured(obj), true
	}
	if !apierrors.IsNotFound(err) {
		return nil, false
	}

	// The CR is not named after the slug. Try the slug label first, then fall back
	// to every Tenant: CRs created before the label existed (homelab-smoke) have
	// neither the label nor a slug-shaped name, and missing them makes callers
	// create a duplicate CR that fails on a slug collision.
	for _, opts := range []metav1.ListOptions{
		{LabelSelector: mapping.LabelSlug + "=" + slug},
		{},
	} {
		list, listErr := k.dyn.Resource(mapping.TenantGVR).List(ctx, opts)
		if listErr != nil {
			return nil, false
		}
		for i := range list.Items {
			specSlug, _, _ := unstructured.NestedString(list.Items[i].Object, "spec", "slug")
			if specSlug == slug {
				return mapping.TenantFromUnstructured(&list.Items[i]), true
			}
		}
	}
	return nil, false
}

func (k *Kubernetes) ListTenants() []*platform.Tenant {
	snap := k.tenantSnapshot()
	out := make([]*platform.Tenant, len(snap.tenants))
	copy(out, snap.tenants)
	return out
}

func (k *Kubernetes) DeleteTenant(id string) error {
	t, ok := k.GetTenant(id)
	if !ok {
		return nil
	}
	defer k.invalidateTenantCache()
	return k.deleteCluster(mapping.TenantGVR, mapping.TenantCRName(t.Slug))
}
