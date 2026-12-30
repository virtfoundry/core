package mapping

import (
	"fmt"
	"strings"

	"github.com/virtfoundry/core/internal/platform"
	"golang.org/x/crypto/ssh"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func InstanceCRName(vm *platform.PlatformVM) string {
	return SanitizeCRName(vm.Name)
}

// InstancePhaseToPlatformState maps CR status.phase to REST/UI VM state.
func InstancePhaseToPlatformState(phase string) string {
	switch phase {
	case "Ready":
		return "Running"
	case "Failed":
		return "Error"
	default:
		return phase
	}
}

// MergePlatformVM applies CR fields onto dst while preserving hypervisor-synced
// runtime fields when the CR status subresource has not been populated yet.
func MergePlatformVM(dst, prior, fromCR *platform.PlatformVM) {
	*dst = *fromCR
	// core#132: only fill empty state from prior — never clobber explicit Pending
	// (or Starting/Stopping) with a stale Running/Stopped from cache.
	if dst.State == "" && prior.State != "" {
		dst.State = prior.State
	}
	if dst.CPU == 0 && prior.CPU > 0 {
		dst.CPU = prior.CPU
	}
	if dst.MemoryMi == 0 && prior.MemoryMi > 0 {
		dst.MemoryMi = prior.MemoryMi
	}
	if dst.IP == "" && prior.IP != "" {
		dst.IP = prior.IP
	}
	if dst.Image == "" && prior.Image != "" {
		dst.Image = prior.Image
	}
	if dst.Template == "" && prior.Template != "" {
		dst.Template = prior.Template
	}
	if dst.HostName == "" && prior.HostName != "" {
		dst.HostName = prior.HostName
	}
	if dst.ErrorMsg == "" && prior.ErrorMsg != "" {
		dst.ErrorMsg = prior.ErrorMsg
	}
	if len(dst.NICs) == 0 && len(prior.NICs) > 0 {
		dst.NICs = prior.NICs
	}
	if len(dst.SSHKeyRefs) == 0 && len(prior.SSHKeyRefs) > 0 {
		dst.SSHKeyRefs = prior.SSHKeyRefs
	}
	if dst.UpdatedAt.IsZero() && !prior.UpdatedAt.IsZero() {
		dst.UpdatedAt = prior.UpdatedAt
	}
	if dst.PowerState == "" && prior.PowerState != "" {
		dst.PowerState = prior.PowerState
	}
	if !dst.DedicatedCPU && prior.DedicatedCPU {
		dst.DedicatedCPU = true
	}
	if dst.CloudInitUserData == "" && prior.CloudInitUserData != "" {
		dst.CloudInitUserData = prior.CloudInitUserData
	}
	if len(dst.Tags) == 0 && len(prior.Tags) > 0 {
		dst.Tags = prior.Tags
	}
}

func InstanceToUnstructured(vm *platform.PlatformVM, tenantSlug, offeringCR, templateCR string, networkRefs map[string]string) *unstructured.Unstructured {
	obj := newObject("Instance", InstanceCRName(vm), "")
	obj.SetLabels(BaseLabels(tenantSlug))
	SetLegacyID(obj, vm.ID)
	display := vm.DisplayName
	if display == "" {
		display = vm.Name
	}
	spec := map[string]interface{}{
		"displayName": display,
	}
	if offeringCR != "" {
		spec["offeringRef"] = localRef(offeringCR)
	}
	if templateCR != "" {
		spec["templateRef"] = localRef(templateCR)
	}
	nicsWritten := false
	if len(vm.NICs) > 0 {
		nics := make([]interface{}, 0, len(vm.NICs))
		for _, nic := range vm.NICs {
			netCR := networkRefs[nic.NetworkID]
			if netCR == "" {
				continue
			}
			nics = append(nics, map[string]interface{}{
				"name":       nic.Name,
				"networkRef": localRef(netCR),
			})
		}
		if len(nics) > 0 {
			spec["nics"] = nics
			nicsWritten = true
		}
	}
	if vm.PowerState != "" {
		spec["powerState"] = vm.PowerState
	}
	if vm.DedicatedCPU {
		spec["dedicatedCPU"] = true
	}
	if len(vm.SSHKeyRefs) > 0 {
		refs := make([]interface{}, 0, len(vm.SSHKeyRefs))
		for _, name := range vm.SSHKeyRefs {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			refs = append(refs, localRef(name))
		}
		if len(refs) > 0 {
			spec["sshKeyRefs"] = refs
		}
	}
	if ud := strings.TrimSpace(vm.CloudInitUserData); ud != "" {
		spec["cloudInitUserData"] = ud
	}
	// Always write spec.tags (even empty) so clearing all tags on update
	// actually removes them from the Instance CR. SaveVM hydrates vm from the
	// store first, so an empty slice here means "no tags", not "unspecified".
	tags := make([]interface{}, 0, len(vm.Tags))
	for _, tag := range vm.Tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		tags = append(tags, tag)
	}
	spec["tags"] = tags
	if imp := importMeta(vm.ExternalUUID, vm.ImportSource); imp != nil {
		spec["import"] = imp
	}
	_ = unstructured.SetNestedMap(obj.Object, spec, "spec")
	// Operator ≥0.7.2 refuses Instances with neither Multus nics nor this
	// annotation. Hypervisor/pod-network deploys (and CR-first without nics)
	// must opt in explicitly.
	if !nicsWritten {
		ann := obj.GetAnnotations()
		if ann == nil {
			ann = map[string]string{}
		}
		ann[AnnAllowPodNetwork] = "true"
		obj.SetAnnotations(ann)
	}
	return obj
}

// InstanceFromUnstructured maps an Instance CR to a VM. resolveNetwork turns the
// name of a Network CR into the network ID; without it the VM has no NICs.
func InstanceFromUnstructured(obj *unstructured.Unstructured, tenantID string, resolveNetwork func(string) string) (*platform.PlatformVM, error) {
	vm := &platform.PlatformVM{
		ID:         ResourceID(obj),
		TenantID:   tenantID,
		Name:       obj.GetName(),
		Namespace:  obj.GetNamespace(),
		Hypervisor: "KubeVirt",
		CreatedAt:  obj.GetCreationTimestamp().Time,
	}
	fieldError := func(path string, err error) error {
		return fmt.Errorf("instance %q: %s: %w", obj.GetName(), path, err)
	}

	display, err := instanceString(obj, "spec", "displayName")
	if err != nil {
		return nil, fieldError("spec.displayName", err)
	}
	vm.DisplayName = display
	ps, err := instanceString(obj, "spec", "powerState")
	if err != nil {
		return nil, fieldError("spec.powerState", err)
	}
	if ps != "" {
		vm.PowerState = ps
	}
	dc, err := instanceBool(obj, "spec", "dedicatedCPU")
	if err != nil {
		return nil, fieldError("spec.dedicatedCPU", err)
	}
	if dc {
		vm.DedicatedCPU = dc
	}
	tref, err := instanceString(obj, "spec", "templateRef", "name")
	if err != nil {
		return nil, fieldError("spec.templateRef.name", err)
	}
	if tref != "" {
		vm.TemplateRef = tref
	}
	oref, err := instanceString(obj, "spec", "offeringRef", "name")
	if err != nil {
		return nil, fieldError("spec.offeringRef.name", err)
	}
	if oref != "" {
		vm.ServiceOfferingID = oref
	}
	phase, err := instanceString(obj, "status", "phase")
	if err != nil {
		return nil, fieldError("status.phase", err)
	}
	if phase != "" {
		vm.State = InstancePhaseToPlatformState(phase)
	} else {
		vm.State = "Pending"
	}
	ip, err := instanceString(obj, "status", "ip")
	if err != nil {
		return nil, fieldError("status.ip", err)
	}
	if ip != "" {
		vm.IP = ip
	}
	vm.HostName, err = instanceString(obj, "status", "nodeName")
	if err != nil {
		return nil, fieldError("status.nodeName", err)
	}
	errMsg, err := instanceString(obj, "status", "errorMessage")
	if err != nil {
		return nil, fieldError("status.errorMessage", err)
	}
	if errMsg != "" {
		vm.ErrorMsg = errMsg
	}
	ext, err := instanceString(obj, "spec", "import", "externalUUID")
	if err != nil {
		return nil, fieldError("spec.import.externalUUID", err)
	}
	if ext != "" {
		vm.ExternalUUID = ext
	}
	src, err := instanceString(obj, "spec", "import", "source")
	if err != nil {
		return nil, fieldError("spec.import.source", err)
	}
	if src != "" {
		vm.ImportSource = src
	}
	if refs, found, err := unstructured.NestedSlice(obj.Object, "spec", "sshKeyRefs"); err != nil {
		return nil, fieldError("spec.sshKeyRefs", err)
	} else if found && len(refs) > 0 {
		out := make([]string, 0, len(refs))
		for i, raw := range refs {
			m, ok := raw.(map[string]interface{})
			if !ok {
				return nil, fieldError("spec.sshKeyRefs", fmt.Errorf("index %d: expected object", i))
			}
			name, _, _ := unstructured.NestedString(m, "name")
			name = strings.TrimSpace(name)
			if name != "" {
				out = append(out, name)
			}
		}
		vm.SSHKeyRefs = out
	}
	// A VM being deleted no longer holds its networks.
	if resolveNetwork != nil && obj.GetDeletionTimestamp() == nil {
		nics, _, err := unstructured.NestedSlice(obj.Object, "spec", "nics")
		if err != nil {
			return nil, fieldError("spec.nics", err)
		}
		for i, raw := range nics {
			m, ok := raw.(map[string]interface{})
			if !ok {
				return nil, fieldError("spec.nics", fmt.Errorf("index %d: expected object", i))
			}
			name, _, _ := unstructured.NestedString(m, "name")
			ref, _, _ := unstructured.NestedString(m, "networkRef", "name")
			vm.NICs = append(vm.NICs, platform.VMNic{Name: name, Type: "multus", NetworkID: resolveNetwork(ref)})
		}
		// status.ip does not say which NIC it belongs to.
		if len(vm.NICs) == 1 {
			vm.NICs[0].IP = vm.IP
		}
	}
	cloudInit, err := instanceString(obj, "spec", "cloudInitUserData")
	if err != nil {
		return nil, fieldError("spec.cloudInitUserData", err)
	}
	if cloudInit != "" {
		vm.CloudInitUserData = cloudInit
	}
	if tagsRaw, found, err := unstructured.NestedSlice(obj.Object, "spec", "tags"); err != nil {
		return nil, fieldError("spec.tags", err)
	} else if found && len(tagsRaw) > 0 {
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
			vm.Tags = tags
		}
	}
	return vm, nil
}

func instanceString(obj *unstructured.Unstructured, fields ...string) (string, error) {
	value, _, err := unstructured.NestedString(obj.Object, fields...)
	return value, err
}

func instanceBool(obj *unstructured.Unstructured, fields ...string) (bool, error) {
	value, _, err := unstructured.NestedBool(obj.Object, fields...)
	return value, err
}

func DiskCRName(v *platform.Volume) string {
	return SanitizeCRName(v.Name)
}

func DiskToUnstructured(v *platform.Volume, tenantSlug, instanceCR string) *unstructured.Unstructured {
	obj := newObject("Disk", DiskCRName(v), "")
	obj.SetLabels(BaseLabels(tenantSlug))
	SetLegacyID(obj, v.ID)
	spec := map[string]interface{}{
		"name":   v.Name,
		"sizeGi": int64(v.SizeGi),
	}
	if instanceCR != "" {
		spec["instanceRef"] = localRef(instanceCR)
	}
	tags := make([]interface{}, 0, len(v.Tags))
	for _, tag := range v.Tags {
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

func DiskFromUnstructured(obj *unstructured.Unstructured, tenantID string) *platform.Volume {
	v := &platform.Volume{
		ID:        ResourceID(obj),
		TenantID:  tenantID,
		Namespace: obj.GetNamespace(),
		State:     "active",
		CreatedAt: obj.GetCreationTimestamp().Time,
	}
	name, _, _ := unstructured.NestedString(obj.Object, "spec", "name")
	size, _, _ := unstructured.NestedInt64(obj.Object, "spec", "sizeGi")
	pvc, _, _ := unstructured.NestedString(obj.Object, "status", "pvcName")
	if pvc == "" && name != "" {
		pvc = SanitizeCRName(name)
	}
	v.Name = name
	v.SizeGi = int(size)
	v.PVCName = pvc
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
			v.Tags = tags
		}
	}
	return v
}

func DiskSnapshotToUnstructured(s *platform.Snapshot, diskCR string) *unstructured.Unstructured {
	obj := newObject("DiskSnapshot", SanitizeCRName(s.Name), "")
	SetLegacyID(obj, s.ID)
	spec := map[string]interface{}{
		"name":    s.Name,
		"diskRef": localRef(diskCR),
	}
	tags := make([]interface{}, 0, len(s.Tags))
	for _, tag := range s.Tags {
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

func DiskSnapshotFromUnstructured(obj *unstructured.Unstructured, tenantID, volumeID string) *platform.Snapshot {
	snap := &platform.Snapshot{
		ID:          ResourceID(obj),
		TenantID:    tenantID,
		VolumeID:    volumeID,
		Name:        stringFromSpec(obj, "name"),
		Namespace:   obj.GetNamespace(),
		SnapshotUID: stringFromStatus(obj, "volumeSnapshotName"),
		State:       stringFromStatus(obj, "phase"),
		CreatedAt:   obj.GetCreationTimestamp().Time,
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
			snap.Tags = tags
		}
	}
	return snap
}

func InstanceSnapshotToUnstructured(s *platform.VMSnapshot, instanceCR string) *unstructured.Unstructured {
	obj := newObject("InstanceSnapshot", SanitizeCRName(s.Name), "")
	SetLegacyID(obj, s.ID)
	spec := map[string]interface{}{
		"name":        s.Name,
		"instanceRef": localRef(instanceCR),
	}
	tags := make([]interface{}, 0, len(s.Tags))
	for _, tag := range s.Tags {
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

// MergeVMSnapshot sets dst to the snapshot read back from the CR, keeping the
// fields the InstanceSnapshot CR does not persist (the KubeVirt phase and the
// source VM name). Reading the CR back would otherwise blank them.
func MergeVMSnapshot(dst, prior, fromCR *platform.VMSnapshot) {
	*dst = *fromCR
	if dst.Phase == "" {
		dst.Phase = prior.Phase
	}
	if dst.VMName == "" {
		dst.VMName = prior.VMName
	}
	if dst.VMID == "" {
		dst.VMID = prior.VMID
	}
	if len(dst.Tags) == 0 && len(prior.Tags) > 0 {
		dst.Tags = prior.Tags
	}
}

func InstanceSnapshotFromUnstructured(obj *unstructured.Unstructured, tenantID, vmID string) *platform.VMSnapshot {
	snap := &platform.VMSnapshot{
		ID:          ResourceID(obj),
		TenantID:    tenantID,
		VMID:        vmID,
		Name:        stringFromSpec(obj, "name"),
		Namespace:   obj.GetNamespace(),
		SnapshotUID: stringFromStatus(obj, "kubevirtSnapshotName"),
		Phase:       stringFromStatus(obj, "phase"),
		CreatedAt:   obj.GetCreationTimestamp().Time,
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
			snap.Tags = tags
		}
	}
	return snap
}

func SSHKeyToUnstructured(k *platform.SSHKeyPair, tenantSlug string) *unstructured.Unstructured {
	obj := newObject("SSHKey", SanitizeCRName(k.Name), "")
	obj.SetLabels(BaseLabels(tenantSlug))
	SetLegacyID(obj, k.ID)
	spec := map[string]interface{}{"publicKey": k.PublicKey}
	tags := make([]interface{}, 0, len(k.Tags))
	for _, tag := range k.Tags {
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

func SSHKeyFromUnstructured(obj *unstructured.Unstructured, tenantID string) *platform.SSHKeyPair {
	k := &platform.SSHKeyPair{
		ID:          ResourceID(obj),
		TenantID:    tenantID,
		Name:        obj.GetName(),
		PublicKey:   stringFromSpec(obj, "publicKey"),
		Fingerprint: stringFromStatus(obj, "fingerprint"),
		CreatedAt:   obj.GetCreationTimestamp().Time,
	}
	// Nothing writes status.fingerprint, so derive it from the public key.
	if k.Fingerprint == "" {
		k.Fingerprint = sshFingerprint(k.PublicKey)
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
			k.Tags = tags
		}
	}
	return k
}

// sshFingerprint returns the OpenSSH SHA256 fingerprint of an authorized_keys
// line, or "" when the key does not parse.
func sshFingerprint(authorizedKey string) string {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(authorizedKey))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(pub)
}

func stringFromSpec(obj *unstructured.Unstructured, key string) string {
	v, _, _ := unstructured.NestedString(obj.Object, "spec", key)
	return v
}

func stringFromStatus(obj *unstructured.Unstructured, key string) string {
	v, _, _ := unstructured.NestedString(obj.Object, "status", key)
	return v
}
