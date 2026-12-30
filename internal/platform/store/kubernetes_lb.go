package store

import (
	"fmt"
	"log"
	"slices"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
)

// LoadBalancer and TargetGroup are CRs reconciled by the operator into a
// Service and EndpointSlices. Listeners live in LoadBalancer.spec.listeners and
// targets in TargetGroup.spec.targets, so every replica sees the same state.

func (k *Kubernetes) SaveLoadBalancer(lb *platform.LoadBalancer) error {
	ns, ok := k.tenantNamespace(lb.TenantID)
	if !ok {
		return errTenantMissing(lb.TenantID)
	}
	slug := k.tenantSlug(lb.TenantID)
	return k.saveOwnName(mapping.LoadBalancerGVR, ns, "load balancer", lb.ID, func() *unstructured.Unstructured {
		return mapping.LBToUnstructured(lb, slug)
	}, func(saved *unstructured.Unstructured) {
		*lb = *mapping.LBFromUnstructured(saved, lb.TenantID)
	})
}

// saveOwnName refuses to save over an object with the same CR name and another ID:
// the save would edit that object and answer with its ID.
func (k *Kubernetes) saveOwnName(gvr schema.GroupVersionResource, ns, kind, id string, build func() *unstructured.Unstructured, apply func(*unstructured.Unstructured)) error {
	return saveMapped(gvr, build, apply, func(obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		return k.upsertNamespacedIf(gvr, ns, obj, func(existing *unstructured.Unstructured) error {
			if mapping.MatchesID(existing, id) {
				return nil
			}
			return errNameTaken(kind, existing.GetName())
		})
	})
}

func (k *Kubernetes) GetLoadBalancer(id string) (*platform.LoadBalancer, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.LoadBalancerGVR, id)
	if !ok {
		return nil, false
	}
	return mapping.LBFromUnstructured(obj, k.tenantIDForNamespace(ns)), true
}

func (k *Kubernetes) ListLoadBalancers(tenantID string) ([]*platform.LoadBalancer, error) {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil, nil
	}
	list, err := k.dyn.Resource(mapping.LoadBalancerGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil, readError("load balancers", err)
	}
	// One list of target groups instead of one GET per listener. A listener without
	// a group ID reads as "the group was deleted", so a failure here is an error.
	tgs, err := k.dyn.Resource(mapping.TargetGroupGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil, readError("target groups", err)
	}
	tgIDs := make(map[string]string, len(tgs.Items))
	for i := range tgs.Items {
		tgIDs[tgs.Items[i].GetName()] = mapping.ResourceID(&tgs.Items[i])
	}
	out := make([]*platform.LoadBalancer, 0, len(list.Items))
	for i := range list.Items {
		lb := mapping.LBFromUnstructured(&list.Items[i], tenantID)
		lb.Listeners = k.listenersOf(&list.Items[i], func(name string) string { return tgIDs[name] })
		out = append(out, lb)
	}
	return out, nil
}

func (k *Kubernetes) DeleteLoadBalancer(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.LoadBalancerGVR, id); ok {
		return k.deleteNamespaced(mapping.LoadBalancerGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) SaveTargetGroup(tg *platform.TargetGroup) error {
	ns, ok := k.tenantNamespace(tg.TenantID)
	if !ok {
		return errTenantMissing(tg.TenantID)
	}
	slug := k.tenantSlug(tg.TenantID)
	return k.saveOwnName(mapping.TargetGroupGVR, ns, "target group", tg.ID, func() *unstructured.Unstructured {
		return mapping.TGToUnstructured(tg, slug)
	}, func(saved *unstructured.Unstructured) {
		*tg = *mapping.TGFromUnstructured(saved, tg.TenantID)
	})
}

func (k *Kubernetes) GetTargetGroup(id string) (*platform.TargetGroup, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.TargetGroupGVR, id)
	if !ok {
		return nil, false
	}
	return mapping.TGFromUnstructured(obj, k.tenantIDForNamespace(ns)), true
}

func (k *Kubernetes) ListTargetGroups(tenantID string) ([]*platform.TargetGroup, error) {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil, nil
	}
	list, err := k.dyn.Resource(mapping.TargetGroupGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil, readError("target groups", err)
	}
	out := make([]*platform.TargetGroup, 0, len(list.Items))
	for i := range list.Items {
		tg := mapping.TGFromUnstructured(&list.Items[i], tenantID)
		tg.Targets = k.targetsOf(&list.Items[i])
		out = append(out, tg)
	}
	return out, nil
}

func (k *Kubernetes) DeleteTargetGroup(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.TargetGroupGVR, id); ok {
		return k.deleteNamespaced(mapping.TargetGroupGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) SaveLBListener(l *platform.LBListener) error {
	tgName, ok := k.crNameByID(mapping.TargetGroupGVR, l.TargetGroupID)
	if !ok {
		return iaerrors.NewNotFoundError("target group", l.TargetGroupID)
	}
	return k.mutate(mapping.LoadBalancerGVR, l.LoadBalancerID, func(obj *unstructured.Unstructured) error {
		entries := mapping.LBListeners(obj)
		// Checked on the copy being written: two requests can open the same port at once.
		for _, e := range entries {
			if cur := mapping.LBListenerFromEntry(e, "", "", ""); cur.ID != l.ID && samePort(cur, l) {
				return errPortTaken(l)
			}
		}
		mapping.SetLBListeners(obj, replaceEntry(entries, mapping.LBListenerEntry(l, tgName)))
		return nil
	})
}

func (k *Kubernetes) GetLBListener(id string) (*platform.LBListener, bool) {
	for _, obj := range k.listNamespacedAll(mapping.LoadBalancerGVR) {
		for _, l := range k.listenersOf(&obj, k.targetGroupIDIn(obj.GetNamespace())) {
			if l.ID == id {
				return l, true
			}
		}
	}
	return nil, false
}

func (k *Kubernetes) ListLBListeners(loadBalancerID string) []*platform.LBListener {
	obj, _, ok := k.findNamespacedByID(mapping.LoadBalancerGVR, loadBalancerID)
	if !ok {
		return nil
	}
	return k.listenersOf(obj, k.targetGroupIDIn(obj.GetNamespace()))
}

func (k *Kubernetes) DeleteLBListener(id string) error {
	for _, obj := range k.listNamespacedAll(mapping.LoadBalancerGVR) {
		for _, l := range k.listenersOf(&obj, k.targetGroupIDIn(obj.GetNamespace())) {
			if l.ID == id {
				return k.mutate(mapping.LoadBalancerGVR, l.LoadBalancerID, func(o *unstructured.Unstructured) error {
					mapping.SetLBListeners(o, removeEntry(mapping.LBListeners(o), id))
					return nil
				})
			}
		}
	}
	return nil
}

func (k *Kubernetes) SaveLBTarget(t *platform.LBTarget) error {
	return k.mutate(mapping.TargetGroupGVR, t.TargetGroupID, func(obj *unstructured.Unstructured) error {
		// A VM is in a group once. Older versions stored it again on every registration,
		// and a copy left behind keeps sending traffic to the old IP.
		entries := slices.DeleteFunc(mapping.TGTargets(obj), func(e map[string]interface{}) bool {
			return t.VMID != "" && e["vmID"] == t.VMID && e["id"] != t.ID
		})
		mapping.SetTGTargets(obj, replaceEntry(entries, mapping.TGTargetEntry(t)))
		return nil
	})
}

func (k *Kubernetes) GetLBTarget(id string) (*platform.LBTarget, bool) {
	for _, obj := range k.listNamespacedAll(mapping.TargetGroupGVR) {
		for _, t := range k.targetsOf(&obj) {
			if t.ID == id {
				return t, true
			}
		}
	}
	return nil, false
}

func (k *Kubernetes) ListLBTargets(targetGroupID string) []*platform.LBTarget {
	obj, _, ok := k.findNamespacedByID(mapping.TargetGroupGVR, targetGroupID)
	if !ok {
		return nil
	}
	return k.targetsOf(obj)
}

func (k *Kubernetes) DeleteLBTarget(id string) error {
	for _, obj := range k.listNamespacedAll(mapping.TargetGroupGVR) {
		for _, t := range k.targetsOf(&obj) {
			if t.ID == id {
				return k.mutate(mapping.TargetGroupGVR, t.TargetGroupID, func(o *unstructured.Unstructured) error {
					mapping.SetTGTargets(o, removeEntry(mapping.TGTargets(o), id))
					return nil
				})
			}
		}
	}
	return nil
}

func (k *Kubernetes) DeleteLBTargetsByTargetGroup(targetGroupID string) error {
	return k.mutate(mapping.TargetGroupGVR, targetGroupID, func(obj *unstructured.Unstructured) error {
		mapping.SetTGTargets(obj, nil)
		return nil
	})
}

func (k *Kubernetes) targetGroupIDIn(ns string) func(string) string {
	return func(name string) string {
		if tg, ok := k.getByName(mapping.TargetGroupGVR, ns, name); ok {
			return mapping.ResourceID(tg)
		}
		return ""
	}
}

func (k *Kubernetes) listenersOf(obj *unstructured.Unstructured, tgIDByName func(string) string) []*platform.LBListener {
	tenantID := k.tenantIDForNamespace(obj.GetNamespace())
	lbID := mapping.ResourceID(obj)
	var out []*platform.LBListener
	for _, e := range mapping.LBListeners(obj) {
		l := mapping.LBListenerFromEntry(e, lbID, tenantID, tgIDByName(mapping.TGRefName(e)))
		l.CreatedAt = obj.GetCreationTimestamp().Time
		out = append(out, l)
	}
	return out
}

func (k *Kubernetes) targetsOf(obj *unstructured.Unstructured) []*platform.LBTarget {
	tg := mapping.TGFromUnstructured(obj, k.tenantIDForNamespace(obj.GetNamespace()))
	var out []*platform.LBTarget
	for _, e := range mapping.TGTargets(obj) {
		out = append(out, mapping.TGTargetFromEntry(e, tg))
	}
	return out
}

func (k *Kubernetes) getByName(gvr schema.GroupVersionResource, ns, name string) (*unstructured.Unstructured, bool) {
	obj, err := k.dyn.Resource(gvr).Namespace(ns).Get(k.ctx(), name, metav1.GetOptions{})
	return obj, err == nil
}

func (k *Kubernetes) crNameByID(gvr schema.GroupVersionResource, id string) (string, bool) {
	obj, _, ok := k.findNamespacedByID(gvr, id)
	if !ok {
		return "", false
	}
	return obj.GetName(), true
}

// mutate re-reads the CR and applies fn on every conflict, so two API replicas
// editing listeners or targets of the same parent do not lose each other's write.
func (k *Kubernetes) mutate(gvr schema.GroupVersionResource, id string, fn func(*unstructured.Unstructured) error) error {
	return writeError(gvr.Resource, id, retry.RetryOnConflict(retry.DefaultRetry, func() error {
		obj, ns, ok := k.findNamespacedByID(gvr, id)
		if !ok {
			return iaerrors.NewNotFoundError(gvr.Resource, id)
		}
		if err := fn(obj); err != nil {
			return err
		}
		_, err := k.dyn.Resource(gvr).Namespace(ns).Update(k.ctx(), obj, metav1.UpdateOptions{})
		return err
	}))
}

func replaceEntry(list []map[string]interface{}, e map[string]interface{}) []map[string]interface{} {
	for i := range list {
		if list[i]["id"] == e["id"] {
			list[i] = e
			return list
		}
	}
	return append(list, e)
}

func removeEntry(list []map[string]interface{}, id string) []map[string]interface{} {
	out := list[:0]
	for _, e := range list {
		if e["id"] != id {
			out = append(out, e)
		}
	}
	return out
}

func errNameTaken(kind, name string) error {
	return iaerrors.NewConflictError(kind + " " + name + " already exists")
}

// samePort: two listeners on one port make an invalid Service, which stops every port.
func samePort(a, b *platform.LBListener) bool {
	return a.Port == b.Port && a.Protocol == b.Protocol
}

func errPortTaken(l *platform.LBListener) error {
	return iaerrors.NewConflictError(fmt.Sprintf("port %d/%s is already open on this load balancer", l.Port, l.Protocol))
}

// readError hides the cluster detail for the same reason as writeError.
func readError(what string, err error) error {
	log.Printf("[store] read %s: %v", what, err)
	return iaerrors.NewInternalError("could not read " + what)
}
