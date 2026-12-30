package k8s

import (
	"context"
	"fmt"

	"github.com/virtfoundry/core/internal/platform/branding"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	LabelVMSSH = branding.LabelVMSSH
)

// EnsureVMSSHService exposes guest SSH via NodePort. With an owner, the operator
// decides where the port goes and Kubernetes removes it once the owner is gone.
// Without one, it goes to vmIP.
func (m *Manager) EnsureVMSSHService(ctx context.Context, ns, vmName, vmIP string, nodePort int32, owner *metav1.OwnerReference) (int32, error) {
	var owners []metav1.OwnerReference
	if owner != nil {
		owners = []metav1.OwnerReference{*owner}
	}
	svcName := vmName + "-ssh"
	labels := map[string]string{
		LabelManagedBy: ManagedByValue,
		LabelVMSSH:     vmName,
		"app.kubernetes.io/name": vmName,
	}
	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:            svcName,
			Namespace:       ns,
			Labels:          labels,
			OwnerReferences: owners,
		},
		Spec: corev1.ServiceSpec{
			Type: corev1.ServiceTypeNodePort,
			Ports: []corev1.ServicePort{{
				Name:       "ssh",
				Port:       22,
				TargetPort: intstr.FromInt32(22),
				NodePort:   nodePort,
				Protocol:   corev1.ProtocolTCP,
			}},
		},
	}
	existing, err := m.Clientset.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{})
	if err == nil {
		svc.Spec.ClusterIP = existing.Spec.ClusterIP
		svc.ResourceVersion = existing.ResourceVersion
		if _, err := m.Clientset.CoreV1().Services(ns).Update(ctx, svc, metav1.UpdateOptions{}); err != nil {
			return 0, fmt.Errorf("update ssh service: %w", err)
		}
	} else {
		if _, err := m.Clientset.CoreV1().Services(ns).Create(ctx, svc, metav1.CreateOptions{}); err != nil {
			return 0, fmt.Errorf("create ssh service: %w", err)
		}
	}
	if owner == nil {
		ep := &corev1.Endpoints{
			ObjectMeta: metav1.ObjectMeta{Name: svcName, Namespace: ns, Labels: labels},
			Subsets:    vmSSHSubsets(vmIP),
		}
		if _, err := m.Clientset.CoreV1().Endpoints(ns).Update(ctx, ep, metav1.UpdateOptions{}); err != nil {
			if _, err2 := m.Clientset.CoreV1().Endpoints(ns).Create(ctx, ep, metav1.CreateOptions{}); err2 != nil {
				return 0, fmt.Errorf("upsert ssh endpoints: %w", err2)
			}
		}
	}
	out, err := m.Clientset.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{})
	if err != nil {
		return 0, err
	}
	for _, p := range out.Spec.Ports {
		if p.NodePort != 0 {
			return p.NodePort, nil
		}
	}
	return nodePort, nil
}

func vmSSHSubsets(vmIP string) []corev1.EndpointSubset {
	if vmIP == "" {
		return nil
	}
	return []corev1.EndpointSubset{{
		Addresses: []corev1.EndpointAddress{{IP: vmIP}},
		Ports:     []corev1.EndpointPort{{Name: "ssh", Port: 22, Protocol: corev1.ProtocolTCP}},
	}}
}

// ListVMSSHEndpoints returns the SSH Endpoints of every VM, keyed by "namespace/vm".
func (m *Manager) ListVMSSHEndpoints(ctx context.Context) (map[string]*corev1.Endpoints, error) {
	list, err := m.Clientset.CoreV1().Endpoints(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: LabelVMSSH})
	if err != nil {
		return nil, fmt.Errorf("list ssh endpoints: %w", err)
	}
	out := make(map[string]*corev1.Endpoints, len(list.Items))
	for i := range list.Items {
		ep := &list.Items[i]
		out[ep.Namespace+"/"+ep.Labels[LabelVMSSH]] = ep
	}
	return out, nil
}

// PointVMSSHEndpoints sends SSH traffic to vmIP, or nowhere when it is empty.
func (m *Manager) PointVMSSHEndpoints(ctx context.Context, ep *corev1.Endpoints, vmIP string) error {
	subsets := vmSSHSubsets(vmIP)
	if equality.Semantic.DeepEqual(ep.Subsets, subsets) {
		return nil
	}
	ep.Subsets = subsets
	if _, err := m.Clientset.CoreV1().Endpoints(ep.Namespace).Update(ctx, ep, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update ssh endpoints: %w", err)
	}
	return nil
}

// HandOverVMSSH leaves an SSH exposure to the operator: it removes the Endpoints
// written by the API. A given owner is first recorded on a Service that has none,
// because the operator ignores those.
func (m *Manager) HandOverVMSSH(ctx context.Context, ep *corev1.Endpoints, owner *metav1.OwnerReference) error {
	if owner != nil && len(ep.OwnerReferences) == 0 {
		svc, err := m.Clientset.CoreV1().Services(ep.Namespace).Get(ctx, ep.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get ssh service: %w", err)
		}
		svc.OwnerReferences = []metav1.OwnerReference{*owner}
		if _, err := m.Clientset.CoreV1().Services(ep.Namespace).Update(ctx, svc, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update ssh service: %w", err)
		}
	}
	if err := m.Clientset.CoreV1().Endpoints(ep.Namespace).Delete(ctx, ep.Name, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
		return fmt.Errorf("delete ssh endpoints: %w", err)
	}
	return nil
}

// DeleteVMSSHService removes the SSH exposure of a VM, if any.
func (m *Manager) DeleteVMSSHService(ctx context.Context, ns, vmName string) error {
	svcName := vmName + "-ssh"
	svc, err := m.Clientset.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{})
	if errors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get ssh service: %w", err)
	}
	if svc.Labels[LabelVMSSH] != vmName {
		return nil
	}
	if err := m.Clientset.CoreV1().Endpoints(ns).Delete(ctx, svcName, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
		return fmt.Errorf("delete ssh endpoints: %w", err)
	}
	if err := m.Clientset.CoreV1().Services(ns).Delete(ctx, svcName, metav1.DeleteOptions{}); err != nil && !errors.IsNotFound(err) {
		return fmt.Errorf("delete ssh service: %w", err)
	}
	return nil
}

// GetVMSSHNodePort returns the NodePort for an existing VM SSH service, if any.
func (m *Manager) GetVMSSHNodePort(ctx context.Context, ns, vmName string) (int32, bool, error) {
	svcName := vmName + "-ssh"
	svc, err := m.Clientset.CoreV1().Services(ns).Get(ctx, svcName, metav1.GetOptions{})
	if err != nil {
		if errors.IsNotFound(err) {
			return 0, false, nil
		}
		return 0, false, fmt.Errorf("get ssh service: %w", err)
	}
	for _, p := range svc.Spec.Ports {
		if p.NodePort != 0 {
			return p.NodePort, true, nil
		}
	}
	return 0, false, nil
}
