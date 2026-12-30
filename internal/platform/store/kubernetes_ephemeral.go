package store

import (
	"errors"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func (k *Kubernetes) SaveAPIKey(key *platform.APIKey) error {
	ns := mapping.SystemNamespace
	if key.TenantID != "" {
		if tns, ok := k.tenantNamespace(key.TenantID); ok {
			ns = tns
		}
	}
	userCR := ""
	if u, ok := k.GetUser(key.UserID); ok {
		userCR = mapping.UserCRName(u.Username)
	}
	crName := mapping.SanitizeCRName(key.Name)
	if crName == "" {
		crName = mapping.SanitizeCRName(key.Prefix)
	}
	obj := mapping.APIKeyToUnstructured(key, userCR, crName)
	secret := mapping.APIKeySecret(crName, key.SecretHash, ns)
	// The CR is named after the key: saving over another key would silently kill it.
	existing, err := k.dyn.Resource(mapping.APIKeyGVR).Namespace(ns).Get(k.ctx(), crName, metav1.GetOptions{})
	if err == nil && !mapping.MatchesID(existing, key.ID) {
		return iaerrors.NewConflictError("an api key named " + crName + " already exists")
	}
	if apierrors.IsNotFound(err) { // new key: the hash never changes afterwards
		_, err = k.clientset.CoreV1().Secrets(ns).Create(k.ctx(), secret, metav1.CreateOptions{})
		if apierrors.IsAlreadyExists(err) { // left by a deleted key with this name
			_, err = k.clientset.CoreV1().Secrets(ns).Update(k.ctx(), secret, metav1.UpdateOptions{})
		}
	}
	if err != nil {
		return writeError("apikeys", crName, err)
	}
	return k.saveNamespacedMapped(mapping.APIKeyGVR, ns, func() *unstructured.Unstructured { return obj }, func(saved *unstructured.Unstructured) {
		*key = *k.apiKeyFromCR(saved, ns, true)
	})
}

func (k *Kubernetes) GetAPIKey(id string) (*platform.APIKey, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.APIKeyGVR, id)
	if !ok {
		return nil, false
	}
	return k.apiKeyFromCR(obj, ns, true), true
}

func (k *Kubernetes) GetAPIKeyByPrefix(prefix string) (*platform.APIKey, bool) {
	for _, obj := range k.listNamespacedAll(mapping.APIKeyGVR) {
		p, _, _ := unstructured.NestedString(obj.Object, "spec", "prefix")
		if p != prefix {
			continue
		}
		key := k.apiKeyFromCR(&obj, obj.GetNamespace(), true)
		if key.RevokedAt == nil {
			return key, true
		}
	}
	return nil, false
}

func (k *Kubernetes) ListAPIKeys(userID, username string) []*platform.APIKey {
	u, ok := k.resolveUserForAPIKeyList(userID, username)
	if !ok {
		return nil
	}
	userCR := mapping.UserCRName(u.Username)
	var out []*platform.APIKey
	for _, obj := range k.listAPIKeysScoped(u.TenantID) {
		ref, _, _ := unstructured.NestedString(obj.Object, "spec", "userRef", "name")
		if ref != userCR {
			continue
		}
		// List hydration: map CR fields only — no Secret Get, no User List/Get per key.
		key := mapping.APIKeyFromUnstructured(&obj)
		key.UserID = u.ID
		key.TenantID = u.TenantID
		out = append(out, key)
	}
	return out
}

func (k *Kubernetes) ListAPIKeysByTenant(tenantID string) []*platform.APIKey {
	tenantNS, hasTenantNS := k.tenantNamespace(tenantID)
	// Cache userRef → identity for this list call (many keys often share one user).
	type userRefInfo struct{ userID, tenantID string }
	userCache := map[string]userRefInfo{}
	resolveUser := func(userRef string) userRefInfo {
		if userRef == "" {
			return userRefInfo{}
		}
		if info, ok := userCache[userRef]; ok {
			return info
		}
		info := userRefInfo{}
		if u, ok := k.GetUserForAuth(userRef); ok {
			info.userID = u.ID
			info.tenantID = u.TenantID
		}
		userCache[userRef] = info
		return info
	}

	var out []*platform.APIKey
	for _, obj := range k.listAPIKeysScoped(tenantID) {
		ns := obj.GetNamespace()
		userRef, _, _ := unstructured.NestedString(obj.Object, "spec", "userRef", "name")

		// Keys in the tenant namespace belong to that tenant — no User/Secret Get per key.
		if hasTenantNS && ns == tenantNS {
			key := mapping.APIKeyFromUnstructured(&obj)
			key.TenantID = tenantID
			key.UserID = resolveUser(userRef).userID
			out = append(out, key)
			continue
		}

		// System-namespace keys: resolve user once (cached) to learn TenantID.
		if ns != mapping.SystemNamespace {
			continue
		}
		key := mapping.APIKeyFromUnstructured(&obj)
		info := resolveUser(userRef)
		key.UserID = info.userID
		key.TenantID = info.tenantID
		if key.TenantID == tenantID {
			out = append(out, key)
		}
	}
	return out
}

// listAPIKeysScoped lists APIKey CRs only in system + the tenant namespace (not every e2e ns).
func (k *Kubernetes) listAPIKeysScoped(tenantID string) []unstructured.Unstructured {
	seen := map[string]struct{}{mapping.SystemNamespace: {}}
	namespaces := []string{mapping.SystemNamespace}
	if ns, ok := k.tenantNamespace(tenantID); ok {
		if _, dup := seen[ns]; !dup {
			namespaces = append(namespaces, ns)
		}
	}
	var out []unstructured.Unstructured
	for _, ns := range namespaces {
		list, err := k.dyn.Resource(mapping.APIKeyGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
		if err != nil {
			continue
		}
		out = append(out, list.Items...)
	}
	return out
}

// resolveUserForAPIKeyList prefers a direct User CR Get by username (no User List).
func (k *Kubernetes) resolveUserForAPIKeyList(userID, username string) (*platform.User, bool) {
	if username != "" {
		if u, ok := k.GetUserForAuth(username); ok {
			if userID == "" || u.ID == userID {
				return u, true
			}
		}
	}
	if userID == "" {
		return nil, false
	}
	return k.GetUser(userID)
}

// DeleteAPIKey revokes a key by removing its CR; authentication looks the CR up.
func (k *Kubernetes) DeleteAPIKey(id string) error {
	obj, ns, ok := k.findNamespacedByID(mapping.APIKeyGVR, id)
	if !ok {
		return nil
	}
	if err := k.deleteNamespaced(mapping.APIKeyGVR, ns, obj.GetName()); err != nil {
		return err
	}
	// Best effort: the chart grants no Secret delete in tenant namespaces, and
	// the hash is useless without the CR.
	_ = k.clientset.CoreV1().Secrets(ns).Delete(k.ctx(), mapping.APIKeySecretName(obj.GetName()), metav1.DeleteOptions{})
	return nil
}

// TouchAPIKeyLastUsed does nothing: lastUsedAt was never stored, and saving the
// key on every request could bring back one revoked at the same time.
func (k *Kubernetes) TouchAPIKeyLastUsed(string) {}

func (k *Kubernetes) apiKeyFromCR(obj *unstructured.Unstructured, ns string, withSecret bool) *platform.APIKey {
	key := mapping.APIKeyFromUnstructured(obj)
	if withSecret {
		secretRef, _, _ := unstructured.NestedString(obj.Object, "spec", "secretRef", "name")
		if secretRef == "" {
			secretRef = mapping.APIKeySecretName(obj.GetName())
		}
		if sec, err := k.clientset.CoreV1().Secrets(ns).Get(k.ctx(), secretRef, metav1.GetOptions{}); err == nil {
			key.SecretHash = string(sec.Data[mapping.SecretKeyAPIHash])
		}
	}
	userRef, _, _ := unstructured.NestedString(obj.Object, "spec", "userRef", "name")
	if userRef == "" {
		return key
	}
	// Direct User Get by CR name — never ListUsers (N+1 on list hydration).
	uObj, err := k.dyn.Resource(mapping.UserGVR).Get(k.ctx(), userRef, metav1.GetOptions{})
	if err != nil {
		return key
	}
	u := k.userFromCR(k.ctx(), uObj, false)
	key.UserID = u.ID
	key.TenantID = u.TenantID
	return key
}

func (k *Kubernetes) SaveJob(j *platform.AsyncJob) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.jobs[j.ID] = j
}

func (k *Kubernetes) GetJob(id string) (*platform.AsyncJob, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	j, ok := k.jobs[id]
	return j, ok
}

func (k *Kubernetes) ListJobs(tenantID string) []*platform.AsyncJob {
	k.mu.RLock()
	defer k.mu.RUnlock()
	var out []*platform.AsyncJob
	for _, j := range k.jobs {
		if tenantID == "" || j.TenantID == tenantID {
			out = append(out, j)
		}
	}
	return out
}

func (k *Kubernetes) ListPendingJobs(limit int) []*platform.AsyncJob {
	k.mu.RLock()
	defer k.mu.RUnlock()
	var out []*platform.AsyncJob
	for _, j := range k.jobs {
		if j.Status != "pending" {
			continue
		}
		out = append(out, j)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out
}

func (k *Kubernetes) PurgeTenantData(tenantID string) error {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	gvrs := []schema.GroupVersionResource{
		mapping.InstanceGVR, mapping.DiskGVR, mapping.DiskSnapshotGVR, mapping.InstanceSnapshotGVR,
		mapping.NetworkGVR, mapping.SecurityGroupGVR, mapping.VPCGVR, mapping.TemplateGVR,
		mapping.SSHKeyGVR, mapping.APIKeyGVR, mapping.IPAddressGVR,
	}
	var errs []error
	for _, gvr := range gvrs {
		list, err := k.dyn.Resource(gvr).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
		if err != nil {
			errs = append(errs, deleteError(gvr.Resource, ns, err))
			continue
		}
		for i := range list.Items {
			errs = append(errs, k.deleteNamespaced(gvr, ns, list.Items[i].GetName()))
		}
	}
	for _, u := range k.ListUsersByTenant(tenantID) {
		errs = append(errs, k.DeleteUser(u.ID))
	}
	if t, ok := k.GetTenant(tenantID); ok {
		if u, ok := k.GetUserByUsername(t.Slug + "-admin"); ok {
			errs = append(errs, k.DeleteUser(u.ID))
		}
	}
	return errors.Join(errs...)
}
