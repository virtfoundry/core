package compute

import (
	"context"

	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/store/mapping"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// vmSSHOwner is the Instance that owns the SSH exposure of vm, so Kubernetes
// removes the NodePort with the VM however it is deleted.
func vmSSHOwner(vm *platform.PlatformVM) *metav1.OwnerReference {
	return &metav1.OwnerReference{
		APIVersion: mapping.InstanceGVR.GroupVersion().String(),
		Kind:       "Instance",
		Name:       mapping.InstanceCRName(vm),
		UID:        types.UID(vm.ID),
	}
}

// syncVMSSH sends the SSH NodePort to the current IP of the VM: it can change
// when the VM starts, and there is none while it is stopped.
func (s *Service) syncVMSSH(ctx context.Context, ep *corev1.Endpoints, vm *platform.PlatformVM) error {
	if !s.operatorReconcile {
		return s.k8s.PointVMSSHEndpoints(ctx, ep, vm.IP, nil)
	}
	// Left by an earlier VM with this name: nobody asked to expose this one.
	leftover := ep.CreationTimestamp.Time.Before(vm.CreatedAt)
	if len(ep.OwnerReferences) > 0 {
		leftover = string(ep.OwnerReferences[0].UID) != vm.ID
	}
	if leftover {
		return s.k8s.PointVMSSHEndpoints(ctx, ep, "", nil)
	}
	// The operator keeps the last status.ip when it cannot reconcile the
	// Instance. POST /vms/{name}/ssh reads the live one, so leave it alone.
	if vm.State == "Error" && vm.IP != "" {
		return nil
	}
	return s.k8s.PointVMSSHEndpoints(ctx, ep, vm.IP, vmSSHOwner(vm))
}
