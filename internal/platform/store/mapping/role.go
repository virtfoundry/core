package mapping

import (
	"strings"

	"github.com/virtfoundry/core/internal/platform"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func RoleCRName(roleName string) string {
	return strings.ReplaceAll(roleName, ".", "-")
}

func RoleToUnstructured(r *platform.RoleRecord, namespace string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	obj.SetAPIVersion(Group + "/" + Version)
	obj.SetKind("Role")
	obj.SetName(RoleCRName(r.Name))
	obj.SetNamespace(namespace)
	obj.SetLabels(map[string]string{LabelPartOf: PartOfValue})
	if r.ID != "" {
		obj.SetAnnotations(map[string]string{AnnRoleID: r.ID})
	}

	spec := map[string]interface{}{
		"description": r.Description,
		"isSystem":    r.IsSystem,
	}
	if len(r.Permissions) > 0 {
		perms := make([]interface{}, len(r.Permissions))
		for i, p := range r.Permissions {
			perms[i] = p
		}
		spec["permissions"] = perms
	}
	tags := make([]interface{}, 0, len(r.Tags))
	for _, tag := range r.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		tags = append(tags, tag)
	}
	spec["tags"] = tags
	_ = unstructured.SetNestedMap(obj.Object, spec, "spec")
	return obj
}

// RoleFromUnstructured maps a Role CR. tenantID is the tenant that owns the
// namespace of the CR, empty for the system namespace. A Role in a tenant
// namespace is never a system role, whatever its spec or annotations say.
func RoleFromUnstructured(obj *unstructured.Unstructured, tenantID string) *platform.RoleRecord {
	r := &platform.RoleRecord{
		ID:        obj.GetAnnotations()[AnnRoleID],
		CreatedAt: obj.GetCreationTimestamp().Time,
	}
	if r.ID == "" || (tenantID != "" && RoleCRNameForID(r.ID) != "") {
		r.ID = string(obj.GetUID())
	}
	desc, _, _ := unstructured.NestedString(obj.Object, "spec", "description")
	isSystem, _, _ := unstructured.NestedBool(obj.Object, "spec", "isSystem")
	perms, _, _ := unstructured.NestedStringSlice(obj.Object, "spec", "permissions")
	r.Description = desc
	r.IsSystem = isSystem && tenantID == ""
	r.TenantID = tenantID
	r.Permissions = perms
	if r.IsSystem {
		r.Name = roleNameFromCR(obj.GetName())
	} else {
		r.Name = obj.GetName()
	}
	if tagsRaw, found, err := unstructured.NestedSlice(obj.Object, "spec", "tags"); err == nil && found && len(tagsRaw) > 0 {
		tags := make([]string, 0, len(tagsRaw))
		for _, raw := range tagsRaw {
			tag, ok := raw.(string)
			if !ok {
				continue
			}
			tag = strings.TrimSpace(tag)
			if tag != "" {
				tags = append(tags, tag)
			}
		}
		if len(tags) > 0 {
			r.Tags = tags
		}
	}
	return r
}

// IsReservedRoleName reports whether a role with this name would share its CR name
// with a system role. Users reference roles by CR name, so tenants cannot use it.
func IsReservedRoleName(name string) bool {
	crName := RoleCRName(name)
	return roleNameFromCR(crName) != crName
}

func roleNameFromCR(crName string) string {
	switch crName {
	case "platform-root":
		return platform.SystemRoleRoot
	case "tenant-admin", "platform-tenant-admin":
		return platform.SystemRoleTenantAdmin
	case "tenant-operator", "platform-tenant-operator":
		return platform.SystemRoleTenantOperator
	case "tenant-viewer", "platform-tenant-viewer":
		return platform.SystemRoleTenantViewer
	default:
		return crName
	}
}

func RoleCRNameForID(roleID string) string {
	switch roleID {
	case "00000000-0000-4000-8000-000000000001":
		return RoleCRName(platform.SystemRoleRoot)
	case "00000000-0000-4000-8000-000000000002":
		return RoleCRName(platform.SystemRoleTenantAdmin)
	case "00000000-0000-4000-8000-000000000003":
		return RoleCRName(platform.SystemRoleTenantOperator)
	case "00000000-0000-4000-8000-000000000004":
		return RoleCRName(platform.SystemRoleTenantViewer)
	default:
		return ""
	}
}
