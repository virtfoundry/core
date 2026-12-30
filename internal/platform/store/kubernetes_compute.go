package store

import (
	"fmt"
	"sync"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func (k *Kubernetes) SaveVM(vm *platform.PlatformVM) error {
	ns, ok := k.tenantNamespace(vm.TenantID)
	if !ok {
		return fmt.Errorf("tenant namespace not found for %q", vm.TenantID)
	}
	offeringCR := ""
	if vm.ServiceOfferingID != "" {
		if o, ok := k.GetServiceOffering(vm.ServiceOfferingID); ok {
			offeringCR = mapping.SanitizeCRName(o.Name)
		}
	}
	templateCR := ""
	if vm.TemplateRef != "" {
		templateCR = mapping.SanitizeCRName(vm.TemplateRef)
	} else if vm.Template != "" {
		templateCR = mapping.SanitizeCRName(vm.Template)
	}
	networkRefs := map[string]string{}
	for _, nic := range vm.NICs {
		networkRefs[nic.NetworkID] = k.resolveNetworkCRName(nic.NetworkID)
	}
	slug := k.tenantSlug(vm.TenantID)
	prior := *vm
	return saveMapped(mapping.InstanceGVR, func() *unstructured.Unstructured {
		return mapping.InstanceToUnstructured(vm, slug, offeringCR, templateCR, networkRefs)
	}, func(saved *unstructured.Unstructured) {
		fromCR, err := mapping.InstanceFromUnstructured(saved, vm.TenantID, nil)
		if err != nil {
			return
		}
		mapping.MergePlatformVM(vm, &prior, fromCR)
	}, func(obj *unstructured.Unstructured) (*unstructured.Unstructured, error) {
		// The CR is named after the VM: saving over another VM would edit it.
		return k.upsertNamespacedIf(mapping.InstanceGVR, ns, obj, func(existing *unstructured.Unstructured) error {
			switch {
			case mapping.MatchesID(existing, prior.ID):
				return nil
			case existing.GetDeletionTimestamp() != nil:
				return iaerrors.NewConflictError("a vm named " + existing.GetName() + " is still being deleted, try again")
			}
			return iaerrors.NewConflictError("a vm named " + existing.GetName() + " already exists")
		})
	})
}

// networkIDByCRName resolves Network CR names of a namespace to network IDs,
// listing them once, on first use. A network that is gone resolves to "".
func (k *Kubernetes) networkIDByCRName(ns string) func(string) string {
	ids := sync.OnceValue(func() map[string]string {
		list, err := k.dyn.Resource(mapping.NetworkGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
		if err != nil {
			return nil
		}
		out := make(map[string]string, len(list.Items))
		for i := range list.Items {
			out[list.Items[i].GetName()] = mapping.ResourceID(&list.Items[i])
		}
		return out
	})
	return func(name string) string { return ids()[name] }
}

func (k *Kubernetes) GetVM(id string) (*platform.PlatformVM, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.InstanceGVR, id)
	if !ok {
		return nil, false
	}
	vm, err := mapping.InstanceFromUnstructured(obj, k.tenantIDForNamespace(ns), k.networkIDByCRName(ns))
	if err != nil {
		return nil, false
	}
	return vm, true
}

func (k *Kubernetes) GetVMByName(tenantID, name string) (*platform.PlatformVM, bool) {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil, false
	}
	obj, err := k.dyn.Resource(mapping.InstanceGVR).Namespace(ns).Get(k.ctx(), mapping.SanitizeCRName(name), metav1.GetOptions{})
	if err != nil {
		return nil, false
	}
	vm, err := mapping.InstanceFromUnstructured(obj, tenantID, k.networkIDByCRName(ns))
	if err != nil {
		return nil, false
	}
	return vm, true
}

func (k *Kubernetes) GetVMByExternalUUID(source, externalUUID string) (*platform.PlatformVM, bool) {
	for _, obj := range k.listNamespacedAll(mapping.InstanceGVR) {
		src, _, _ := unstructured.NestedString(obj.Object, "spec", "import", "source")
		ext, _, _ := unstructured.NestedString(obj.Object, "spec", "import", "externalUUID")
		if src == source && ext == externalUUID {
			vm, err := mapping.InstanceFromUnstructured(&obj, k.tenantIDForNamespace(obj.GetNamespace()), k.networkIDByCRName(obj.GetNamespace()))
			if err != nil {
				return nil, false
			}
			return vm, true
		}
	}
	return nil, false
}

func (k *Kubernetes) ListVMs(tenantID string) []*platform.PlatformVM {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	list, err := k.dyn.Resource(mapping.InstanceGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.PlatformVM, 0, len(list.Items))
	networkID := k.networkIDByCRName(ns)
	for i := range list.Items {
		vm, err := mapping.InstanceFromUnstructured(&list.Items[i], tenantID, networkID)
		if err != nil {
			continue
		}
		out = append(out, vm)
	}
	return out
}

func (k *Kubernetes) NetworkInUse(tenantID, networkID string) (bool, error) {
	net, netNS, ok := k.findNamespacedByID(mapping.NetworkGVR, networkID)
	if !ok {
		return false, fmt.Errorf("network not found")
	}
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return false, fmt.Errorf("tenant namespace not found for %q", tenantID)
	}
	if ns != netNS {
		return false, nil // networkRef has no namespace: only VMs next to the network can use it
	}
	list, err := k.dyn.Resource(mapping.InstanceGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return false, fmt.Errorf("list instances: %w", err)
	}
	for i := range list.Items {
		if list.Items[i].GetDeletionTimestamp() != nil {
			continue
		}
		nics, _, err := unstructured.NestedSlice(list.Items[i].Object, "spec", "nics")
		if err != nil {
			return false, fmt.Errorf("instance %s: %w", list.Items[i].GetName(), err)
		}
		for _, raw := range nics {
			nic, _ := raw.(map[string]interface{})
			if ref, _, _ := unstructured.NestedString(nic, "networkRef", "name"); ref == net.GetName() {
				return true, nil
			}
		}
	}
	return false, nil
}

func (k *Kubernetes) DeleteVM(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.InstanceGVR, id); ok {
		return k.deleteNamespaced(mapping.InstanceGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) SaveVolume(v *platform.Volume) error {
	ns, ok := k.tenantNamespace(v.TenantID)
	if !ok {
		return errTenantMissing(v.TenantID)
	}
	instanceCR := ""
	if v.VMID != "" {
		if vm, ok := k.GetVM(v.VMID); ok {
			instanceCR = mapping.InstanceCRName(vm)
		}
	}
	slug := k.tenantSlug(v.TenantID)
	prior := *v
	return k.saveNamespacedMapped(mapping.DiskGVR, ns, func() *unstructured.Unstructured {
		return mapping.DiskToUnstructured(v, slug, instanceCR)
	}, func(saved *unstructured.Unstructured) {
		fromCR := mapping.DiskFromUnstructured(saved, v.TenantID)
		*v = *fromCR
		if v.PVCName == "" && prior.PVCName != "" {
			v.PVCName = prior.PVCName
		}
		if v.VMID == "" && prior.VMID != "" {
			v.VMID = prior.VMID
			v.State = prior.State
		}
		if len(v.Tags) == 0 && len(prior.Tags) > 0 {
			v.Tags = prior.Tags
		}
	})
}

func (k *Kubernetes) volumeFromDisk(obj *unstructured.Unstructured, tenantID string) *platform.Volume {
	vol := mapping.DiskFromUnstructured(obj, tenantID)
	if vol.VMID == "" {
		vol.VMID = k.vmIDFromInstanceRef(tenantID, obj)
		if vol.VMID != "" {
			vol.State = "attached"
		}
	}
	return vol
}

func (k *Kubernetes) ListVolumes(tenantID string) []*platform.Volume {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	list, err := k.dyn.Resource(mapping.DiskGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.Volume, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, k.volumeFromDisk(&list.Items[i], tenantID))
	}
	return out
}

func (k *Kubernetes) ListVolumesByVMID(tenantID, vmID string) []*platform.Volume {
	var out []*platform.Volume
	for _, v := range k.ListVolumes(tenantID) {
		if v.VMID == vmID {
			out = append(out, v)
		}
	}
	return out
}

func (k *Kubernetes) GetVolume(id string) (*platform.Volume, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.DiskGVR, id)
	if !ok {
		return nil, false
	}
	tenantID := k.tenantIDForNamespace(ns)
	return k.volumeFromDisk(obj, tenantID), true
}

func (k *Kubernetes) DeleteVolume(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.DiskGVR, id); ok {
		return k.deleteNamespaced(mapping.DiskGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) SaveSnapshot(s *platform.Snapshot) error {
	ns, ok := k.tenantNamespace(s.TenantID)
	if !ok {
		return errTenantMissing(s.TenantID)
	}
	diskCR := ""
	if vol, ok := k.GetVolume(s.VolumeID); ok {
		diskCR = mapping.DiskCRName(vol)
	}
	prior := *s
	return k.saveNamespacedMapped(mapping.DiskSnapshotGVR, ns, func() *unstructured.Unstructured {
		return mapping.DiskSnapshotToUnstructured(s, diskCR)
	}, func(saved *unstructured.Unstructured) {
		fromCR := mapping.DiskSnapshotFromUnstructured(saved, s.TenantID, s.VolumeID)
		*s = *fromCR
		if s.State == "" && prior.State != "" {
			s.State = prior.State
		}
		if len(s.Tags) == 0 && len(prior.Tags) > 0 {
			s.Tags = prior.Tags
		}
	})
}

func (k *Kubernetes) ListSnapshots(tenantID string) []*platform.Snapshot {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	list, err := k.dyn.Resource(mapping.DiskSnapshotGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.Snapshot, 0, len(list.Items))
	for i := range list.Items {
		volID := k.volumeIDFromDiskRef(tenantID, &list.Items[i])
		out = append(out, mapping.DiskSnapshotFromUnstructured(&list.Items[i], tenantID, volID))
	}
	return out
}

func (k *Kubernetes) SaveVMSnapshot(s *platform.VMSnapshot) error {
	ns, ok := k.tenantNamespace(s.TenantID)
	if !ok {
		return errTenantMissing(s.TenantID)
	}
	instanceCR := ""
	if vm, ok := k.GetVM(s.VMID); ok {
		instanceCR = mapping.InstanceCRName(vm)
	}
	prior := *s
	return k.saveNamespacedMapped(mapping.InstanceSnapshotGVR, ns, func() *unstructured.Unstructured {
		return mapping.InstanceSnapshotToUnstructured(s, instanceCR)
	}, func(saved *unstructured.Unstructured) {
		mapping.MergeVMSnapshot(s, &prior, mapping.InstanceSnapshotFromUnstructured(saved, s.TenantID, s.VMID))
	})
}

func (k *Kubernetes) ListVMSnapshots(tenantID string) []*platform.VMSnapshot {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	list, err := k.dyn.Resource(mapping.InstanceSnapshotGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.VMSnapshot, 0, len(list.Items))
	for i := range list.Items {
		vmID := k.vmIDFromInstanceRef(tenantID, &list.Items[i])
		out = append(out, mapping.InstanceSnapshotFromUnstructured(&list.Items[i], tenantID, vmID))
	}
	return out
}

func (k *Kubernetes) GetVMSnapshot(id string) (*platform.VMSnapshot, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.InstanceSnapshotGVR, id)
	if !ok {
		return nil, false
	}
	tenantID := k.tenantIDForNamespace(ns)
	return mapping.InstanceSnapshotFromUnstructured(obj, tenantID, k.vmIDFromInstanceRef(tenantID, obj)), true
}

func (k *Kubernetes) DeleteVMSnapshot(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.InstanceSnapshotGVR, id); ok {
		return k.deleteNamespaced(mapping.InstanceSnapshotGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) SaveSSHKeyPair(key *platform.SSHKeyPair) error {
	ns, ok := k.tenantNamespace(key.TenantID)
	if !ok {
		return errTenantMissing(key.TenantID)
	}
	slug := k.tenantSlug(key.TenantID)
	prior := *key
	return k.saveNamespacedMapped(mapping.SSHKeyGVR, ns, func() *unstructured.Unstructured {
		return mapping.SSHKeyToUnstructured(key, slug)
	}, func(saved *unstructured.Unstructured) {
		*key = *mapping.SSHKeyFromUnstructured(saved, key.TenantID)
		if len(key.Tags) == 0 && len(prior.Tags) > 0 {
			key.Tags = prior.Tags
		}
	})
}

func (k *Kubernetes) GetSSHKeyPair(id string) (*platform.SSHKeyPair, bool) {
	obj, ns, ok := k.findNamespacedByID(mapping.SSHKeyGVR, id)
	if !ok {
		return nil, false
	}
	return mapping.SSHKeyFromUnstructured(obj, k.tenantIDForNamespace(ns)), true
}

func (k *Kubernetes) ListSSHKeyPairs(tenantID string) []*platform.SSHKeyPair {
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return nil
	}
	list, err := k.dyn.Resource(mapping.SSHKeyGVR).Namespace(ns).List(k.ctx(), metav1.ListOptions{})
	if err != nil {
		return nil
	}
	out := make([]*platform.SSHKeyPair, 0, len(list.Items))
	for i := range list.Items {
		out = append(out, mapping.SSHKeyFromUnstructured(&list.Items[i], tenantID))
	}
	return out
}

func (k *Kubernetes) DeleteSSHKeyPair(id string) error {
	if obj, ns, ok := k.findNamespacedByID(mapping.SSHKeyGVR, id); ok {
		return k.deleteNamespaced(mapping.SSHKeyGVR, ns, obj.GetName())
	}
	return nil
}

func (k *Kubernetes) volumeIDFromDiskRef(tenantID string, obj *unstructured.Unstructured) string {
	ref, _, _ := unstructured.NestedString(obj.Object, "spec", "diskRef", "name")
	if ref == "" {
		return ""
	}
	ns, ok := k.tenantNamespace(tenantID)
	if !ok {
		return ""
	}
	disk, err := k.dyn.Resource(mapping.DiskGVR).Namespace(ns).Get(k.ctx(), ref, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	return mapping.ResourceID(disk)
}

func (k *Kubernetes) vmIDFromInstanceRef(tenantID string, obj *unstructured.Unstructured) string {
	ref, _, _ := unstructured.NestedString(obj.Object, "spec", "instanceRef", "name")
	if ref == "" {
		return ""
	}
	for _, vm := range k.ListVMs(tenantID) {
		if mapping.InstanceCRName(vm) == ref {
			return vm.ID
		}
	}
	return ""
}
