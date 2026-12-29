package hypervisor

import (
	"context"
	"fmt"
	"sort"

	k8sv1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	kubevirtv1 "kubevirt.io/api/core/v1"
)

// NodeCapacity is what one node offers to the scheduler and how much of it is
// already reserved. Reserved is the sum of pod requests, never real usage.
type NodeCapacity struct {
	Name                string `json:"name"`
	CPUAllocatableMilli int64  `json:"cpu_allocatable_millicores"`
	CPUReservedMilli    int64  `json:"cpu_reserved_millicores"`
	MemoryAllocatable   int64  `json:"memory_allocatable_bytes"`
	MemoryReserved      int64  `json:"memory_reserved_bytes"`
	PodsAllocatable     int64  `json:"pods_allocatable"`
	Pods                int64  `json:"pods"`
	VMs                 int64  `json:"vms"`
	// CPUManager: KubeVirt only places VMs with dedicated CPU on nodes that have it.
	CPUManager bool `json:"cpu_manager"`
	// Blocker says why no new VM lands on the node; empty when it accepts them.
	Blocker string `json:"blocker,omitempty"`
}

const (
	NodeNotReady       = "not_ready"
	NodeDiskPressure   = "disk_pressure"
	NodeMemoryPressure = "memory_pressure"
	NodePIDPressure    = "pid_pressure"
	NodeCordoned       = "cordoned"
	NodeTainted        = "tainted"
	NodeNoKubeVirt     = "no_kubevirt"
)

// ListNodeCapacity reads every node and every live pod of the cluster. It is
// platform data: only root may see it.
func (d *KubeVirtDriver) ListNodeCapacity(ctx context.Context) ([]NodeCapacity, error) {
	// ResourceVersion 0 reads from the API server cache instead of etcd.
	nodes, err := d.k8sClient.CoreV1().Nodes().List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	pods, err := d.k8sClient.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{ResourceVersion: "0"})
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}

	out := make([]NodeCapacity, len(nodes.Items))
	byName := make(map[string]*NodeCapacity, len(nodes.Items))
	for i := range nodes.Items {
		node := &nodes.Items[i]
		alloc := node.Status.Allocatable
		out[i] = NodeCapacity{
			Name:                node.Name,
			CPUAllocatableMilli: alloc.Cpu().MilliValue(),
			MemoryAllocatable:   alloc.Memory().Value(),
			PodsAllocatable:     alloc.Pods().Value(),
			CPUManager:          node.Labels[kubevirtv1.CPUManager] == "true" || node.Labels[kubevirtv1.DeprecatedCPUManager] == "true",
			Blocker:             nodeBlocker(node),
		}
		byName[node.Name] = &out[i]
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		node := byName[pod.Spec.NodeName]
		if node == nil || pod.Status.Phase == k8sv1.PodSucceeded || pod.Status.Phase == k8sv1.PodFailed {
			continue
		}
		cpu, mem := podRequests(pod)
		node.Pods++
		node.CPUReservedMilli += cpu
		node.MemoryReserved += mem
		if pod.Labels[kubevirtv1.AppLabel] == "virt-launcher" {
			node.VMs++
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// nodeBlocker returns the first reason a VM cannot be scheduled on the node,
// from the most to the least urgent. VMs carry no tolerations, so any
// NoSchedule or NoExecute taint keeps them out.
func nodeBlocker(node *k8sv1.Node) string {
	if !isNodeReady(node) {
		return NodeNotReady
	}
	for _, p := range []struct {
		cond   k8sv1.NodeConditionType
		reason string
	}{
		{k8sv1.NodeDiskPressure, NodeDiskPressure},
		{k8sv1.NodeMemoryPressure, NodeMemoryPressure},
		{k8sv1.NodePIDPressure, NodePIDPressure},
	} {
		for _, c := range node.Status.Conditions {
			if c.Type == p.cond && c.Status == k8sv1.ConditionTrue {
				return p.reason
			}
		}
	}
	if node.Spec.Unschedulable {
		return NodeCordoned
	}
	for _, taint := range node.Spec.Taints {
		if taint.Effect == k8sv1.TaintEffectNoSchedule || taint.Effect == k8sv1.TaintEffectNoExecute {
			return NodeTainted
		}
	}
	if node.Labels[kubevirtv1.NodeSchedulable] != "true" {
		return NodeNoKubeVirt
	}
	return ""
}

// podRequests is what the scheduler counts for a pod: its containers plus the
// sidecars, or its largest init container if that is bigger, plus overhead.
// A request set on the pod itself replaces what its containers ask for.
func podRequests(pod *k8sv1.Pod) (cpuMilli, memBytes int64) {
	var initCPU, initMem, sideCPU, sideMem int64
	for i := range pod.Spec.Containers {
		req := pod.Spec.Containers[i].Resources.Requests
		cpuMilli += req.Cpu().MilliValue()
		memBytes += req.Memory().Value()
	}
	for i := range pod.Spec.InitContainers {
		c := &pod.Spec.InitContainers[i]
		cpu, mem := c.Resources.Requests.Cpu().MilliValue(), c.Resources.Requests.Memory().Value()
		if c.RestartPolicy != nil && *c.RestartPolicy == k8sv1.ContainerRestartPolicyAlways {
			sideCPU += cpu
			sideMem += mem
			cpu, mem = 0, 0
		}
		initCPU = max(initCPU, sideCPU+cpu)
		initMem = max(initMem, sideMem+mem)
	}
	cpuMilli, memBytes = max(cpuMilli+sideCPU, initCPU), max(memBytes+sideMem, initMem)
	if pod.Spec.Resources != nil {
		if q, ok := pod.Spec.Resources.Requests[k8sv1.ResourceCPU]; ok {
			cpuMilli = q.MilliValue()
		}
		if q, ok := pod.Spec.Resources.Requests[k8sv1.ResourceMemory]; ok {
			memBytes = q.Value()
		}
	}
	return cpuMilli + pod.Spec.Overhead.Cpu().MilliValue(), memBytes + pod.Spec.Overhead.Memory().Value()
}
