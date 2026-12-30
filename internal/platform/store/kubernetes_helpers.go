package store

import (
	"context"
	"errors"
	"log"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
)

func (k *Kubernetes) ctx() context.Context { return context.Background() }

func (k *Kubernetes) searchNamespaces() []string {
	seen := map[string]struct{}{mapping.SystemNamespace: {}}
	out := []string{mapping.SystemNamespace}
	for _, t := range k.ListTenants() {
		if t.Namespace == "" {
			continue
		}
		if _, ok := seen[t.Namespace]; ok {
			continue
		}
		seen[t.Namespace] = struct{}{}
		out = append(out, t.Namespace)
	}
	return out
}

func (k *Kubernetes) upsertCluster(gvr schema.GroupVersionResource, obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	ctx := k.ctx()
	name := obj.GetName()
	existing, err := k.dyn.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return k.dyn.Resource(gvr).Create(ctx, obj, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	obj.SetResourceVersion(existing.GetResourceVersion())
	return k.dyn.Resource(gvr).Update(ctx, obj, metav1.UpdateOptions{})
}

func (k *Kubernetes) upsertNamespaced(gvr schema.GroupVersionResource, ns string, obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
	return k.upsertNamespacedIf(gvr, ns, obj, func(*unstructured.Unstructured) error { return nil })
}

// upsertNamespacedIf updates an existing object only when check accepts it.
func (k *Kubernetes) upsertNamespacedIf(gvr schema.GroupVersionResource, ns string, obj *unstructured.Unstructured, check func(existing *unstructured.Unstructured) error) (*unstructured.Unstructured, error) {
	ctx := k.ctx()
	name := obj.GetName()
	existing, err := k.dyn.Resource(gvr).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return k.dyn.Resource(gvr).Namespace(ns).Create(ctx, obj, metav1.CreateOptions{})
	}
	if err != nil {
		return nil, err
	}
	if err := check(existing); err != nil {
		return nil, err
	}
	mapping.MergeUnstructuredSpec(existing, obj)
	return k.dyn.Resource(gvr).Namespace(ns).Update(ctx, existing, metav1.UpdateOptions{})
}

func (k *Kubernetes) findClusterByID(gvr schema.GroupVersionResource, id string) (*unstructured.Unstructured, bool) {
	list, err := k.dyn.Resource(gvr).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil, false
	}
	for i := range list.Items {
		if mapping.MatchesID(&list.Items[i], id) {
			return &list.Items[i], true
		}
	}
	return nil, false
}

func (k *Kubernetes) findNamespacedByID(gvr schema.GroupVersionResource, id string) (*unstructured.Unstructured, string, bool) {
	for _, ns := range k.searchNamespaces() {
		list, err := k.dyn.Resource(gvr).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
		if err != nil {
			continue
		}
		for i := range list.Items {
			if mapping.MatchesID(&list.Items[i], id) {
				return &list.Items[i], ns, true
			}
		}
	}
	return nil, "", false
}

func (k *Kubernetes) deleteCluster(gvr schema.GroupVersionResource, name string) error {
	return deleteError(gvr.Resource, name, k.dyn.Resource(gvr).Delete(k.ctx(), name, metav1.DeleteOptions{}))
}

func (k *Kubernetes) deleteNamespaced(gvr schema.GroupVersionResource, ns, name string) error {
	return deleteError(gvr.Resource, name, k.dyn.Resource(gvr).Namespace(ns).Delete(k.ctx(), name, metav1.DeleteOptions{}))
}

func deleteError(resource, name string, err error) error {
	if apierrors.IsNotFound(err) {
		return nil
	}
	return writeError(resource, name, err)
}

// writeError turns a failed write into an API error. The cluster detail is only
// logged: its text ("not found", "required") would otherwise read as a client error.
func writeError(resource, name string, err error) error {
	var iaErr *iaerrors.IaaSError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &iaErr):
		return err
	case apierrors.IsInvalid(err):
		return iaerrors.NewBadRequestError(err.Error())
	case apierrors.IsConflict(err), apierrors.IsAlreadyExists(err):
		return iaerrors.NewConflictError(resource + " " + name + " was changed by another request, try again")
	}
	log.Printf("[store] write %s %s: %v", resource, name, err)
	return iaerrors.NewInternalError("could not write " + resource + " " + name)
}

func errTenantMissing(tenantID string) error {
	return iaerrors.NewNotFoundError("tenant", tenantID)
}

func (k *Kubernetes) listNamespacedAll(gvr schema.GroupVersionResource) []unstructured.Unstructured {
	var out []unstructured.Unstructured
	for _, ns := range k.searchNamespaces() {
		list, err := k.dyn.Resource(gvr).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
		if err != nil {
			continue
		}
		out = append(out, list.Items...)
	}
	return out
}

func (k *Kubernetes) tenantSlug(tenantID string) string {
	t, ok := k.GetTenant(tenantID)
	if !ok {
		return ""
	}
	return t.Slug
}

func (k *Kubernetes) tenantNamespace(tenantID string) (string, bool) {
	t, ok := k.GetTenant(tenantID)
	if !ok || t.Namespace == "" {
		return "", false
	}
	return t.Namespace, true
}

func (k *Kubernetes) saveClusterMapped(gvr schema.GroupVersionResource, build func() *unstructured.Unstructured, apply func(*unstructured.Unstructured)) error {
	return saveMapped(gvr, build, apply, func(obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		return k.upsertCluster(gvr, obj)
	})
}

func (k *Kubernetes) saveNamespacedMapped(gvr schema.GroupVersionResource, ns string, build func() *unstructured.Unstructured, apply func(*unstructured.Unstructured)) error {
	return saveMapped(gvr, build, apply, func(obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		return k.upsertNamespaced(gvr, ns, obj)
	})
}

// saveMapped retries conflicts: the operator writes the status of the same objects.
func saveMapped(gvr schema.GroupVersionResource, build func() *unstructured.Unstructured, apply func(*unstructured.Unstructured), upsert func(*unstructured.Unstructured) (*unstructured.Unstructured, error)) error {
	var saved *unstructured.Unstructured
	obj := build()
	err := retry.RetryOnConflict(retry.DefaultRetry, func() (err error) {
		saved, err = upsert(obj)
		return err
	})
	if err != nil {
		return writeError(gvr.Resource, obj.GetName(), err)
	}
	apply(saved)
	return nil
}
