package store

import (
	"testing"

	"github.com/virtfoundry/core/internal/platform"
)

func TestSaveSG_ClearsRules(t *testing.T) {
	repo := newRoleTestStore(t)
	repo.SaveSG(&platform.SecurityGroup{ID: "sg-1", TenantID: "tenant-a", Name: "web",
		Rules: []platform.SecurityGroupRule{{Direction: "ingress", Protocol: "tcp", PortFrom: 22, PortTo: 22, CIDR: "0.0.0.0/0"}}})
	sg, ok := repo.GetSG("sg-1")
	if !ok || len(sg.Rules) != 1 {
		t.Fatalf("GetSG = %+v ok=%v", sg, ok)
	}

	sg.Rules = []platform.SecurityGroupRule{}
	repo.SaveSG(sg)
	if got, ok := repo.GetSG("sg-1"); !ok || len(got.Rules) != 0 {
		t.Fatalf("rules after clearing = %+v ok=%v", got.Rules, ok)
	}
}
