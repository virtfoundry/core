package network

import (
	"context"
	"errors"
	"fmt"

	"github.com/virtfoundry/core/internal/platform"
	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform/branding"
	cidrutil "github.com/virtfoundry/core/internal/platform/cidr"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/service/shared"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var errVPCNotFound = errors.New("vpc not found")

func defaultSecurityGroupRules() []platform.SecurityGroupRule {
	return []platform.SecurityGroupRule{
		{Direction: "ingress", Protocol: "tcp", PortFrom: 80, CIDR: "0.0.0.0/0"},
	}
}

// EnsureDefaultSecurityGroup creates the tenant default SG (HTTP port 80) if missing.
func (s *Service) EnsureDefaultSecurityGroup(ctx context.Context, tenantID string) (*platform.SecurityGroup, error) {
	ns, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}
	if _, err := s.k8s.Clientset.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); err != nil {
		return nil, nil
	}
	for _, sg := range s.store.ListSGs(tenantID) {
		if sg.Name == branding.DefaultSecurityGroupName {
			return sg, nil
		}
	}
	return s.CreateSecurityGroup(ctx, tenantID, "", branding.DefaultSecurityGroupName,
		"Default security group — HTTP (port 80) ingress", defaultSecurityGroupRules(), nil)
}

// Service manages VPCs, private networks and security groups.
type Service struct {
	store store.Repository
	k8s   *platformk8s.Manager
}

func New(st store.Repository, k8s *platformk8s.Manager) *Service {
	return &Service{store: st, k8s: k8s}
}

// allVPCCIDRs lists VPC CIDRs of every tenant: isolated networks share the host
// (per-tenant bridge with the gateway on the node), so overlap across tenants breaks routing.
func (s *Service) allVPCCIDRs() []string {
	var out []string
	for _, t := range s.store.ListTenants() {
		for _, v := range s.store.ListVPCs(t.ID) {
			out = append(out, v.CIDR)
		}
	}
	return out
}

func (s *Service) CreateVPC(ctx context.Context, tenantID, name, vpcCIDR string, tags []string) (*platform.VPC, *platform.Network, error) {
	if _, ok := s.store.GetTenant(tenantID); !ok {
		return nil, nil, fmt.Errorf("tenant not found")
	}
	existing := s.allVPCCIDRs()
	if vpcCIDR == "" {
		plan := cidrutil.PlanVPC(existing)
		for _, s := range plan.Suggestions {
			if s.Available {
				vpcCIDR = s.CIDR
				break
			}
		}
		if vpcCIDR == "" {
			vpcCIDR = "10.0.0.0/16"
		}
	}
	if err := cidrutil.ValidateVPC(vpcCIDR, existing); err != nil {
		return nil, nil, err
	}

	tenantNS, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, nil, err
	}

	vpcID := store.NewID()
	vpcSlug := shared.SanitizeSlug(name)
	if vpcSlug == "" {
		return nil, nil, fmt.Errorf("invalid vpc name")
	}
	for _, v := range s.store.ListVPCs(tenantID) {
		if shared.SanitizeSlug(v.Name) == vpcSlug {
			return nil, nil, iaerrors.NewResourceInUseError("vpc", fmt.Sprintf("vpc %q already exists in this tenant", v.Name))
		}
	}

	defaultNetCIDR, err := cidrutil.AllocateSubnet(vpcCIDR, nil, 24)
	if err != nil {
		return nil, nil, err
	}

	nadName := fmt.Sprintf("%s-default", vpcSlug)
	labels := platformk8s.NADLabels{
		platformk8s.LabelTenantID: tenantID,
		platformk8s.LabelVPCID:    vpcID,
		branding.LabelVPCName:     name,
		branding.LabelNetworkRole: "default",
	}
	if err := s.k8s.CreateNetworkAttachment(ctx, tenantNS, nadName, defaultNetCIDR, labels); err != nil {
		return nil, nil, err
	}

	vpc := &platform.VPC{
		ID: vpcID, TenantID: tenantID, Name: name, CIDR: vpcCIDR,
		Namespace: tenantNS, State: "active", Tags: shared.NormalizeTags(tags), CreatedAt: store.Now(),
	}
	if err := s.store.SaveVPC(vpc); err != nil {
		return nil, nil, err
	}

	defNet := &platform.Network{
		ID: store.NewID(), TenantID: tenantID, VPCID: vpcID,
		Name: "default", CIDR: defaultNetCIDR, NetworkType: platform.NetworkTypeIsolated,
		NADNamespace: tenantNS, NADName: nadName,
		State: "active", CreatedAt: store.Now(),
	}
	if err := s.store.SaveNetwork(defNet); err != nil {
		_ = s.store.DeleteVPC(vpc.ID) // free the name for a retry
		return nil, nil, err
	}
	return vpc, defNet, nil
}

// EnsureDefaultVPC creates the AWS-style default VPC (10.0.0.0/16 + default subnet) if missing.
// If the default VPC exists but its default subnet was deleted/orphaned, restores the subnet only.
func (s *Service) EnsureDefaultVPC(ctx context.Context, tenantID string) (*platform.Network, error) {
	ns, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}
	if _, err := s.k8s.Clientset.CoreV1().Namespaces().Get(ctx, ns, metav1.GetOptions{}); err != nil {
		return nil, nil
	}
	if net, ok := s.defaultVPCNetwork(tenantID); ok {
		return net, nil
	}
	if vpc := s.findDefaultVPC(tenantID); vpc != nil {
		return s.CreateNetwork(ctx, tenantID, vpc.ID, "default", "", 24, nil)
	}
	_, defNet, err := s.CreateVPC(ctx, tenantID, branding.DefaultVPCName, branding.DefaultVPCCIDR, nil)
	if err != nil {
		_, defNet, err = s.CreateVPC(ctx, tenantID, branding.DefaultVPCName, "", nil)
	}
	if err != nil {
		return nil, err
	}
	return defNet, nil
}

func (s *Service) findDefaultVPC(tenantID string) *platform.VPC {
	for _, vpc := range s.store.ListVPCs(tenantID) {
		if vpc.Name == branding.DefaultVPCName {
			return vpc
		}
	}
	return nil
}

func (s *Service) defaultVPCNetwork(tenantID string) (*platform.Network, bool) {
	vpc := s.findDefaultVPC(tenantID)
	if vpc == nil {
		return nil, false
	}
	for _, net := range s.store.ListNetworks(tenantID) {
		if net.VPCID == vpc.ID && net.Name == "default" {
			return net, true
		}
	}
	return nil, false
}

func (s *Service) ListVPCs(tenantID string) []*platform.VPC {
	return s.store.ListVPCs(tenantID)
}

func (s *Service) ListNetworksByVPC(tenantID, vpcID string) []*platform.Network {
	var out []*platform.Network
	for _, n := range s.store.ListNetworks(tenantID) {
		if n.VPCID == vpcID {
			out = append(out, n)
		}
	}
	return out
}

func (s *Service) CreateSecurityGroup(ctx context.Context, tenantID, vpcID, name, desc string, rules []platform.SecurityGroupRule, tags []string) (*platform.SecurityGroup, error) {
	ns, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}

	sg := &platform.SecurityGroup{
		ID: store.NewID(), TenantID: tenantID, VPCID: vpcID,
		Name: name, Description: desc, Rules: rules, Tags: shared.NormalizeTags(tags), CreatedAt: store.Now(),
	}
	if len(sg.Rules) == 0 {
		sg.Rules = defaultSecurityGroupRules()
	}
	// Save first: the store sets the final ID, which names the policy and selects its VMs.
	if err := s.store.SaveSG(sg); err != nil {
		return nil, err
	}
	if err := s.k8s.ApplySecurityGroup(ctx, ns, sg); err != nil {
		_ = s.store.DeleteSG(sg.ID) // free the name for a retry
		return nil, err
	}
	return sg, nil
}

func (s *Service) ListSecurityGroups(tenantID string) []*platform.SecurityGroup {
	return s.store.ListSGs(tenantID)
}

func (s *Service) AddSGRules(ctx context.Context, tenantID, sgID string, rules []platform.SecurityGroupRule) (*platform.SecurityGroup, error) {
	sg, ok := s.store.GetSG(sgID)
	if !ok || sg.TenantID != tenantID {
		return nil, fmt.Errorf("security group not found")
	}
	sg.Rules = append(sg.Rules, rules...)
	ns, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}
	if err := s.k8s.ApplySecurityGroup(ctx, ns, sg); err != nil {
		return nil, err
	}
	if err := s.store.SaveSG(sg); err != nil {
		return nil, err
	}
	return sg, nil
}

func (s *Service) CreateNetwork(ctx context.Context, tenantID, vpcID, name, subnetCIDR string, prefix int, tags []string) (*platform.Network, error) {
	if vpcID == "" {
		return nil, fmt.Errorf("vpc_id is required")
	}
	vpc, ok := s.findVPC(tenantID, vpcID)
	if !ok {
		return nil, fmt.Errorf("vpc not found")
	}

	tenantNS, err := shared.TenantNamespace(s.store, tenantID)
	if err != nil {
		return nil, err
	}

	existing := s.ListNetworksByVPC(tenantID, vpcID)
	var used []string
	for _, n := range existing {
		used = append(used, n.CIDR)
	}

	if prefix <= 0 {
		prefix = 24
	}
	if subnetCIDR == "" {
		subnetCIDR, err = cidrutil.AllocateSubnet(vpc.CIDR, used, prefix)
		if err != nil {
			return nil, err
		}
	}
	if err := cidrutil.ValidateSubnet(vpc.CIDR, subnetCIDR, used); err != nil {
		return nil, err
	}

	vpcSlug := shared.SanitizeSlug(vpc.Name)
	netSlug := shared.SanitizeSlug(name)
	if netSlug == "" {
		return nil, fmt.Errorf("invalid network name")
	}
	nadName := fmt.Sprintf("%s-%s", vpcSlug, netSlug)

	labels := platformk8s.NADLabels{
		platformk8s.LabelTenantID: tenantID,
		platformk8s.LabelVPCID:    vpcID,
		branding.LabelVPCName:     vpc.Name,
	}
	if err := s.k8s.CreateNetworkAttachment(ctx, tenantNS, nadName, subnetCIDR, labels); err != nil {
		return nil, err
	}

	net := &platform.Network{
		ID: store.NewID(), TenantID: tenantID, VPCID: vpcID,
		Name: name, CIDR: subnetCIDR, NetworkType: platform.NetworkTypeIsolated,
		NADNamespace: tenantNS, NADName: nadName,
		State: "active", Tags: shared.NormalizeTags(tags), CreatedAt: store.Now(),
	}
	if err := s.store.SaveNetwork(net); err != nil {
		return nil, err
	}
	return net, nil
}

func (s *Service) ListNetworks(tenantID string) []*platform.Network {
	return s.store.ListNetworks(tenantID)
}

func (s *Service) findVPC(tenantID, vpcID string) (*platform.VPC, bool) {
	for _, v := range s.store.ListVPCs(tenantID) {
		if v.ID == vpcID {
			return v, true
		}
	}
	return nil, false
}
