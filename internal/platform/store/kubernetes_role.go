package store

import (
	"context"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// roleNamespace returns where the Role CR lives: the system namespace for system
// roles, the tenant namespace for the others.
func (k *Kubernetes) roleNamespace(r *platform.RoleRecord) (string, bool) {
	if r.IsSystem {
		return k.systemNS(), true
	}
	t, ok := k.GetTenant(r.TenantID)
	if !ok || t.Namespace == "" {
		return "", false
	}
	return t.Namespace, true
}

func (k *Kubernetes) SaveRole(r *platform.RoleRecord) error {
	ctx := context.Background()
	ns, ok := k.roleNamespace(r)
	if !ok {
		return errTenantMissing(r.TenantID)
	}
	defer k.invalidateRolePermCache()

	// A role is replaced, not merged, so a removed permission is really removed.
	roles := k.dyn.Resource(mapping.RoleGVR).Namespace(ns)
	return saveMapped(mapping.RoleGVR, func() *unstructured.Unstructured {
		return mapping.RoleToUnstructured(r, ns)
	}, func(saved *unstructured.Unstructured) {
		*r = *mapping.RoleFromUnstructured(saved, r.TenantID)
	}, func(obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		existing, err := roles.Get(ctx, obj.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return roles.Create(ctx, obj, metav1.CreateOptions{})
		}
		if err != nil {
			return nil, err
		}
		obj.SetResourceVersion(existing.GetResourceVersion())
		return roles.Update(ctx, obj, metav1.UpdateOptions{})
	})
}

func (k *Kubernetes) GetRole(id string) (*platform.RoleRecord, bool) {
	if id == "" {
		return nil, false
	}
	if crName := mapping.RoleCRNameForID(id); crName != "" {
		obj, err := k.dyn.Resource(mapping.RoleGVR).Namespace(k.systemNS()).Get(context.Background(), crName, metav1.GetOptions{})
		if err != nil {
			return nil, false
		}
		return mapping.RoleFromUnstructured(obj, ""), true
	}

	list, err := k.dyn.Resource(mapping.RoleGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		return nil, false
	}
	for i := range list.Items {
		obj := &list.Items[i]
		if obj.GetAnnotations()[mapping.AnnRoleID] != id && string(obj.GetUID()) != id {
			continue
		}
		ns := obj.GetNamespace()
		if ns == k.systemNS() {
			return mapping.RoleFromUnstructured(obj, ""), true
		}
		// An empty tenant ID means "system role", so a namespace without a tenant is a miss.
		if t := k.lookupTenant(func(s *tenantSnapshot) *platform.Tenant { return s.byID[s.nsToID[ns]] }); t != nil {
			return mapping.RoleFromUnstructured(obj, t.ID), true
		}
	}
	return nil, false
}

func (k *Kubernetes) GetRoleByName(tenantID, name string) (*platform.RoleRecord, bool) {
	ns, ok := k.roleNamespace(&platform.RoleRecord{TenantID: tenantID, IsSystem: tenantID == ""})
	if !ok {
		return nil, false
	}
	obj, err := k.dyn.Resource(mapping.RoleGVR).Namespace(ns).Get(context.Background(), mapping.RoleCRName(name), metav1.GetOptions{})
	if err != nil {
		return nil, false
	}
	r := mapping.RoleFromUnstructured(obj, tenantID)
	if r.Name != name {
		return nil, false
	}
	return r, true
}

func (k *Kubernetes) ListRoles(tenantID string) []*platform.RoleRecord {
	var out []*platform.RoleRecord

	systemList, err := k.dyn.Resource(mapping.RoleGVR).Namespace(k.systemNS()).List(context.Background(), metav1.ListOptions{})
	if err == nil {
		for i := range systemList.Items {
			out = append(out, mapping.RoleFromUnstructured(&systemList.Items[i], ""))
		}
	}

	if t, ok := k.GetTenant(tenantID); ok && t.Namespace != "" {
		tenantList, listErr := k.dyn.Resource(mapping.RoleGVR).Namespace(t.Namespace).List(context.Background(), metav1.ListOptions{})
		if listErr == nil {
			for i := range tenantList.Items {
				out = append(out, mapping.RoleFromUnstructured(&tenantList.Items[i], tenantID))
			}
		}
	}
	return out
}

func (k *Kubernetes) DeleteRole(id string) error {
	r, ok := k.GetRole(id)
	if !ok {
		return nil
	}
	ns, ok := k.roleNamespace(r)
	if !ok {
		return nil
	}
	defer k.invalidateRolePermCache()
	return k.deleteNamespaced(mapping.RoleGVR, ns, mapping.RoleCRName(r.Name))
}

// GetRolePermissions returns the permissions stored in the role. An existing role
// without permissions is a hit with an empty list.
func (k *Kubernetes) GetRolePermissions(roleID string) ([]string, bool) {
	if perms, ok := k.cachedRolePermissions(roleID); ok {
		return perms, true
	}
	r, ok := k.GetRole(roleID)
	if !ok {
		return nil, false
	}
	k.storeRolePermissionsCache(roleID, r.Permissions)
	return append([]string(nil), r.Permissions...), true
}

func (k *Kubernetes) SetRolePermissions(roleID string, perms []string) error {
	r, ok := k.GetRole(roleID)
	if !ok {
		return iaerrors.NewNotFoundError("role", roleID)
	}
	r.Permissions = append([]string(nil), perms...)
	return k.SaveRole(r)
}
