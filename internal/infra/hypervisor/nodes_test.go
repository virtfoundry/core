package hypervisor

import (
	"context"
	"testing"

	k8sv1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func reqs(cpu, mem string) k8sv1.ResourceRequirements {
	return k8sv1.ResourceRequirements{Requests: k8sv1.ResourceList{
		k8sv1.ResourceCPU: resource.MustParse(cpu), k8sv1.ResourceMemory: resource.MustParse(mem),
	}}
}

func TestListNodeCapacity(t *testing.T) {
	always := k8sv1.ContainerRestartPolicyAlways
	node := newNode("worker-02", true, "4", "4", "8Gi", "8Gi", "v1", "os", "amd64")
	node.Labels = map[string]string{"kubevirt.io/schedulable": "true", "kubevirt.io/cpumanager": "true"}
	pod := func(name, nodeName string, phase k8sv1.PodPhase, labels map[string]string) *k8sv1.Pod {
		return &k8sv1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "x", Labels: labels},
			Spec: k8sv1.PodSpec{
				NodeName:   nodeName,
				Containers: []k8sv1.Container{{Resources: reqs("100m", "1Gi")}},
				InitContainers: []k8sv1.Container{
					{Resources: reqs("50m", "128Mi"), RestartPolicy: &always},
					{Resources: reqs("500m", "64Mi")},
				},
			},
			Status: k8sv1.PodStatus{Phase: phase},
		}
	}
	podLevel := pod("pod-level", "worker-02", k8sv1.PodRunning, nil)
	podLevel.Spec.Resources = &k8sv1.ResourceRequirements{Requests: k8sv1.ResourceList{k8sv1.ResourceCPU: resource.MustParse("2")}}
	d := &KubeVirtDriver{k8sClient: fake.NewSimpleClientset(
		node,
		newNode("worker-01", false, "4", "4", "8Gi", "8Gi", "v1", "os", "amd64"),
		pod("vm", "worker-02", k8sv1.PodRunning, map[string]string{"kubevirt.io": "virt-launcher"}),
		pod("app", "worker-02", k8sv1.PodRunning, nil),
		pod("done", "worker-02", k8sv1.PodSucceeded, map[string]string{"kubevirt.io": "virt-launcher"}),
		podLevel,
		pod("waiting", "", k8sv1.PodPending, nil),
	)}
	got, err := d.ListNodeCapacity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "worker-01" || got[0].Blocker != NodeNotReady {
		t.Fatalf("nodes: %+v", got)
	}
	n := got[1]
	// Per pod: init peak is sidecar 50m + 500m; memory is 1Gi + sidecar 128Mi.
	// The third pod asks for 2 CPUs as a whole and leaves memory to its containers.
	if n.CPUReservedMilli != 3100 || n.MemoryReserved != 3*(1152<<20) {
		t.Fatalf("reserved cpu=%d mem=%d", n.CPUReservedMilli, n.MemoryReserved)
	}
	if n.Pods != 3 || n.VMs != 1 || n.Blocker != "" || !n.CPUManager || got[0].CPUManager {
		t.Fatalf("counts: %+v", n)
	}
}

func TestNodeBlocker(t *testing.T) {
	for want, change := range map[string]func(*k8sv1.Node){
		"":               func(*k8sv1.Node) {},
		NodeDiskPressure: func(n *k8sv1.Node) {
			n.Status.Conditions = append(n.Status.Conditions, k8sv1.NodeCondition{Type: k8sv1.NodeDiskPressure, Status: k8sv1.ConditionTrue})
			n.Spec.Taints = []k8sv1.Taint{{Key: "node.kubernetes.io/disk-pressure", Effect: k8sv1.TaintEffectNoSchedule}}
		},
		NodeCordoned:   func(n *k8sv1.Node) { n.Spec.Unschedulable = true },
		NodeTainted:    func(n *k8sv1.Node) { n.Spec.Taints = []k8sv1.Taint{{Effect: k8sv1.TaintEffectNoSchedule}} },
		NodeNoKubeVirt: func(n *k8sv1.Node) { n.Labels = nil },
	} {
		n := newNode("n", true, "1", "1", "1Gi", "1Gi", "v1", "os", "amd64")
		n.Labels = map[string]string{"kubevirt.io/schedulable": "true"}
		change(n)
		if got := nodeBlocker(n); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}
