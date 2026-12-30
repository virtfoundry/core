package store

import (
	"context"
	"strings"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/util/retry"
)

func (k *Kubernetes) SaveUser(u *platform.User) error {
	return writeError("users", mapping.UserCRName(u.Username), retry.RetryOnConflict(retry.DefaultRetry, func() error {
		return k.saveUser(u)
	}))
}

func (k *Kubernetes) saveUser(u *platform.User) error {
	if u.RoleID == "" {
		u.RoleID = RoleIDForLegacy(u.Role)
	}
	if u.State == "" {
		u.State = "active"
	}

	ctx := context.Background()
	roleCRName := mapping.RoleCRNameForID(u.RoleID)
	if roleCRName == "" {
		// The reference is only a name, so it must be one userFromCR reads back as this role.
		if r, ok := k.GetRole(u.RoleID); ok && (r.IsSystem || (r.TenantID == u.TenantID && !mapping.IsReservedRoleName(r.Name))) {
			roleCRName = mapping.RoleCRName(r.Name)
		}
	}
	if roleCRName == "" {
		// The role could not be resolved: keep the stored reference, and never create a user without one.
		existing, err := k.dyn.Resource(mapping.UserGVR).Get(ctx, mapping.UserCRName(u.Username), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return iaerrors.NewNotFoundError("role", u.RoleID)
		}
		if err != nil {
			return err
		}
		roleCRName, _, _ = unstructured.NestedString(existing.Object, "spec", "roleRef", "name")
	}

	tenantCRName := ""
	if u.TenantID != "" {
		if t, ok := k.GetTenant(u.TenantID); ok {
			tenantCRName = mapping.TenantCRName(t.Slug)
		} else if t, ok := k.GetTenantBySlug(strings.TrimSuffix(u.Username, "-admin")); ok {
			tenantCRName = mapping.TenantCRName(t.Slug)
		}
	}

	crName := mapping.UserCRName(u.Username)
	obj := mapping.UserToUnstructured(u, roleCRName, tenantCRName)

	secret := mapping.UserSecret(crName, u.PasswordHash)
	_, secretErr := k.clientset.CoreV1().Secrets(k.systemNS()).Create(ctx, secret, metav1.CreateOptions{})
	if secretErr != nil && !apierrors.IsAlreadyExists(secretErr) {
		return secretErr
	}
	if apierrors.IsAlreadyExists(secretErr) {
		existing, getErr := k.clientset.CoreV1().Secrets(k.systemNS()).Get(ctx, secret.Name, metav1.GetOptions{})
		if getErr != nil {
			return getErr
		}
		if existing.Data == nil {
			existing.Data = map[string][]byte{}
		}
		existing.Data[mapping.SecretKeyPasswordHash] = []byte(u.PasswordHash)
		if _, err := k.clientset.CoreV1().Secrets(k.systemNS()).Update(ctx, existing, metav1.UpdateOptions{}); err != nil {
			return err
		}
	}

	existing, err := k.dyn.Resource(mapping.UserGVR).Get(ctx, crName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		created, createErr := k.dyn.Resource(mapping.UserGVR).Create(ctx, obj, metav1.CreateOptions{})
		if createErr == nil {
			*u = *k.userFromCR(ctx, created, true)
		}
		return createErr
	}
	if err != nil {
		return err
	}

	obj.SetResourceVersion(existing.GetResourceVersion())
	if tenantCRName == "" && u.TenantID != "" {
		// The tenant could not be resolved: keep the link instead of erasing it.
		if ref, ok, _ := unstructured.NestedMap(existing.Object, "spec", "tenantRef"); ok {
			_ = unstructured.SetNestedMap(obj.Object, ref, "spec", "tenantRef")
		}
	}
	updated, updateErr := k.dyn.Resource(mapping.UserGVR).Update(ctx, obj, metav1.UpdateOptions{})
	if updateErr == nil {
		*u = *k.userFromCR(ctx, updated, true)
	}
	return updateErr
}

func (k *Kubernetes) GetUserByUsername(username string) (*platform.User, bool) {
	obj, err := k.dyn.Resource(mapping.UserGVR).Get(context.Background(), mapping.UserCRName(username), metav1.GetOptions{})
	if err != nil {
		return nil, false
	}
	u := k.userFromCR(context.Background(), obj, true)
	return u, true
}

// GetUserForAuth loads the User CR by username without fetching the password Secret.
func (k *Kubernetes) GetUserForAuth(username string) (*platform.User, bool) {
	obj, err := k.dyn.Resource(mapping.UserGVR).Get(context.Background(), mapping.UserCRName(username), metav1.GetOptions{})
	if err != nil {
		return nil, false
	}
	u := k.userFromCR(context.Background(), obj, false)
	return u, true
}

func (k *Kubernetes) HasRootUser() bool {
	list, err := k.dyn.Resource(mapping.UserGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		return false
	}
	for i := range list.Items {
		roleRef, _, _ := unstructured.NestedString(list.Items[i].Object, "spec", "roleRef", "name")
		if roleRef == mapping.RoleCRName(platform.SystemRoleRoot) {
			return true
		}
	}
	return false
}

func (k *Kubernetes) GetUser(id string) (*platform.User, bool) {
	list, err := k.dyn.Resource(mapping.UserGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		return nil, false
	}
	for i := range list.Items {
		if string(list.Items[i].GetUID()) == id {
			return k.userFromCR(context.Background(), &list.Items[i], true), true
		}
	}
	return nil, false
}

func (k *Kubernetes) ListUsers() []*platform.User {
	list, err := k.dyn.Resource(mapping.UserGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.User, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, k.userFromCR(context.Background(), &list.Items[i], true))
	}
	return out
}

func (k *Kubernetes) ListUsersByTenant(tenantID string) []*platform.User {
	t, ok := k.GetTenant(tenantID)
	if !ok {
		return nil
	}
	tenantCR := mapping.TenantCRName(t.Slug)
	list, err := k.dyn.Resource(mapping.UserGVR).List(context.Background(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	var out []*platform.User
	for i := range list.Items {
		ref, _, _ := unstructured.NestedString(list.Items[i].Object, "spec", "tenantRef", "name")
		username, _, _ := unstructured.NestedString(list.Items[i].Object, "spec", "username")
		if ref == tenantCR || username == tenantCR+"-admin" {
			out = append(out, k.userFromCR(context.Background(), &list.Items[i], true))
		}
	}
	return out
}

func (k *Kubernetes) DeleteUser(id string) error {
	u, ok := k.GetUser(id)
	if !ok {
		return nil
	}
	crName := mapping.UserCRName(u.Username)
	ctx := context.Background()
	if err := k.deleteCluster(mapping.UserGVR, crName); err != nil {
		return err
	}
	// The user is gone and cannot log in: a leftover Secret is only logged.
	secret := mapping.UserSecretName(crName)
	_ = deleteError("secrets", secret, k.clientset.CoreV1().Secrets(k.systemNS()).Delete(ctx, secret, metav1.DeleteOptions{}))
	return nil
}

func (k *Kubernetes) userFromCR(ctx context.Context, obj *unstructured.Unstructured, withPassword bool) *platform.User {
	hash := ""
	if withPassword {
		crName := obj.GetName()
		secretRef, _, _ := unstructured.NestedString(obj.Object, "spec", "secretRef", "name")
		key, _, _ := unstructured.NestedString(obj.Object, "spec", "secretRef", "key")
		if key == "" {
			key = mapping.SecretKeyPasswordHash
		}
		if secretRef == "" {
			secretRef = mapping.UserSecretName(crName)
		}
		if sec, err := k.clientset.CoreV1().Secrets(k.systemNS()).Get(ctx, secretRef, metav1.GetOptions{}); err == nil {
			hash = string(sec.Data[key])
		}
	}

	u := mapping.UserFromUnstructured(obj, hash)

	tenantRef, _, _ := unstructured.NestedString(obj.Object, "spec", "tenantRef", "name")
	if tenantRef != "" {
		// Tenant CR name == slug; use tenant snapshot cache (no live Get per user hydration).
		if t := k.lookupTenant(func(s *tenantSnapshot) *platform.Tenant { return s.bySlug[tenantRef] }); t != nil {
			u.TenantID = t.ID
		}
	}

	// UserFromUnstructured resolves system roles only; anything else is a role of the user's tenant.
	// ponytail: one Get per user with a custom role; cache name to ID if user lists get slow.
	if roleRef, _, _ := unstructured.NestedString(obj.Object, "spec", "roleRef", "name"); u.RoleID == "" && roleRef != "" {
		// Not empty: an empty RoleID means a pre-IAM user, who gets the legacy permissions.
		u.RoleID = "missing:" + roleRef
		if u.TenantID != "" {
			if r, ok := k.GetRoleByName(u.TenantID, roleRef); ok {
				u.RoleID = r.ID
			}
		}
	}
	return u
}
