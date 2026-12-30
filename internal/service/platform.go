package service

import (
	"context"
	"fmt"
	"io"
	"log"

	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/config"
	"github.com/virtfoundry/core/internal/infra/hypervisor"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/branding"
	cidrutil "github.com/virtfoundry/core/internal/platform/cidr"
	"github.com/virtfoundry/core/internal/platform/importurl"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/service/compute"
	"github.com/virtfoundry/core/internal/service/identity"
	"github.com/virtfoundry/core/internal/service/jobs"
	"github.com/virtfoundry/core/internal/service/loadbalancer"
	"github.com/virtfoundry/core/internal/service/network"
	"github.com/virtfoundry/core/internal/service/shared"
	"github.com/virtfoundry/core/internal/service/sshkeys"
	"github.com/virtfoundry/core/internal/service/storage"
	"github.com/virtfoundry/core/internal/service/tenant"
)

// EventBroadcaster pushes realtime events to WebSocket clients.
type EventBroadcaster = shared.EventBroadcaster

// PlatformService is the facade over domain services. Handlers depend on this type.
type PlatformService struct {
	tenant   *tenant.Service
	identity *identity.Service
	network  *network.Service
	storage  *storage.Service
	compute  *compute.Service
	jobs     *jobs.Service
	sshkeys  *sshkeys.Service
	lb       *loadbalancer.Service
	kv       *hypervisor.KubeVirtDriver
}

func NewPlatformService(st store.Repository, k8s *platformk8s.Manager, kv *hypervisor.KubeVirtDriver, hub EventBroadcaster) *PlatformService {
	computeSvc := compute.New(st, k8s, kv, hub)
	tenantSvc := tenant.New(st, k8s)
	if _, ok := st.(*store.Kubernetes); ok {
		computeSvc.SetOperatorReconcile(true)
		tenantSvc.SetOperatorReconcile(true)
	}
	return &PlatformService{
		tenant:   tenantSvc,
		identity: identity.New(st),
		network:  network.New(st, k8s),
		storage:  storage.New(st, k8s),
		compute:  computeSvc,
		jobs:     jobs.New(st, computeSvc),
		sshkeys:  sshkeys.New(st),
		lb:       loadbalancer.New(st),
		kv:       kv,
	}
}

// --- identity ---

func (s *PlatformService) BootstrapRoot(username, password string) (*platform.User, error) {
	return s.identity.BootstrapRoot(username, password)
}

func (s *PlatformService) EnsureRootPasswordHash(username, password string) (bool, error) {
	return s.identity.EnsureRootPasswordHash(username, password)
}

func (s *PlatformService) BootstrapRootDefaultTenant(ctx context.Context) (*platform.Tenant, error) {
	tenant, err := s.tenant.EnsureTenant(ctx, branding.DefaultTenantName, branding.DefaultTenantSlug)
	if err != nil {
		return nil, err
	}
	if err := s.identity.LinkRootToTenant(tenant.ID); err != nil {
		// Tried again on the next start; root can still pick a tenant by header.
		log.Printf("[bootstrap] link root to tenant %s: %v", tenant.Slug, err)
	}
	return tenant, nil
}

func (s *PlatformService) BootstrapDefaultSecurityGroups(ctx context.Context) error {
	for _, t := range s.tenant.ListTenants() {
		// Re-ensure NS resources so existing tenants pick up the CDI importer
		// egress NetworkPolicy without recreating the tenant record.
		if _, err := s.tenant.EnsureTenant(ctx, t.Name, t.Slug); err != nil {
			return fmt.Errorf("ensure tenant namespace %s: %w", t.Slug, err)
		}
		if _, err := s.network.EnsureDefaultSecurityGroup(ctx, t.ID); err != nil {
			return fmt.Errorf("default security group for tenant %s: %w", t.Slug, err)
		}
		if _, err := s.network.EnsureDefaultVPC(ctx, t.ID); err != nil {
			return fmt.Errorf("default vpc for tenant %s: %w", t.Slug, err)
		}
		if err := s.compute.EnsureDefaultTemplates(t.ID); err != nil {
			return fmt.Errorf("default templates for tenant %s: %w", t.Slug, err)
		}
	}
	return nil
}

func (s *PlatformService) ResolveTenantID(claims *auth.Claims, requestedTenant string) (string, error) {
	return s.identity.ResolveTenantID(claims, requestedTenant)
}

func (s *PlatformService) ActorFromUser(u *platform.User) *auth.Actor {
	return s.identity.ActorFromUser(u)
}

func (s *PlatformService) CreateUser(tenantID string, in identity.CreateUserInput, actor *auth.Actor) (*platform.User, error) {
	return s.identity.CreateUser(tenantID, in, actor)
}

func (s *PlatformService) ListUsers(tenantID string) []*platform.User {
	return s.identity.ListUsers(tenantID)
}

func (s *PlatformService) UpdateUser(tenantID, userID, email, roleID, state string, tags *[]string, actor *auth.Actor) (*platform.User, error) {
	return s.identity.UpdateUser(tenantID, userID, email, roleID, state, tags, actor)
}

func (s *PlatformService) DeleteUser(tenantID, userID string) error {
	return s.identity.DeleteUser(tenantID, userID)
}

func (s *PlatformService) CreateRole(tenantID string, in identity.CreateRoleInput, actor *auth.Actor) (*platform.RoleRecord, error) {
	return s.identity.CreateRole(tenantID, in, actor)
}

func (s *PlatformService) ListRoles(tenantID string) []*platform.RoleRecord {
	return s.identity.ListRoles(tenantID)
}

func (s *PlatformService) UpdateRole(tenantID, roleID, desc string, perms []string, tags *[]string, actor *auth.Actor) (*platform.RoleRecord, error) {
	return s.identity.UpdateRole(tenantID, roleID, desc, perms, tags, actor)
}

func (s *PlatformService) DeleteRole(tenantID, roleID string) error {
	return s.identity.DeleteRole(tenantID, roleID)
}

func (s *PlatformService) CreateAPIKey(userID, tenantID string, in identity.CreateAPIKeyInput, actor *auth.Actor) (*identity.CreateAPIKeyResult, error) {
	return s.identity.CreateAPIKey(userID, tenantID, in, actor)
}

func (s *PlatformService) ListAPIKeys(userID, username, tenantID string, adminView bool) []*platform.APIKey {
	return s.identity.ListAPIKeys(userID, username, tenantID, adminView)
}

func (s *PlatformService) RevokeAPIKey(userID, keyID, tenantID string, admin, root bool) error {
	return s.identity.RevokeAPIKey(userID, keyID, tenantID, admin, root)
}

func (s *PlatformService) UpdateAPIKeyTags(userID, keyID, tenantID string, tags *[]string, admin, root bool) (*platform.APIKey, error) {
	return s.identity.UpdateAPIKeyTags(userID, keyID, tenantID, tags, admin, root)
}

func (s *PlatformService) BootstrapNetworking(ctx context.Context, cfg config.NetworkingConfig) error {
	s.compute.ConfigureVMNetworking(cfg.VM.DefaultNetwork, cfg.VM.AllowPodNetwork)
	return s.network.BootstrapSharedNetwork(ctx, cfg.Public)
}

func (s *PlatformService) BootstrapStorage(cfg config.StorageConfig) {
	s.compute.ConfigureStorage(cfg.DefaultClass, cfg.WindowsBootSizeGi, cfg.WindowsISOSizeGi)
	s.storage.ConfigureStorage(cfg.DefaultClass, cfg.SnapshotClass)
}

// BootstrapISOImport applies the ISO import allowlist and returns the effective
// hosts, so startup can log what tenants are allowed to import from.
func (s *PlatformService) BootstrapISOImport(cfg config.ISOImportConfig) []string {
	policy := importurl.NewPolicy(cfg.AllowedHosts)
	if cfg.DisableHTTPImport {
		policy = importurl.DenyAllPolicy()
	}
	s.compute.ConfigureISOImport(policy)
	return policy.AllowedHosts()
}

// BootstrapContainerImageAllowlist applies the ContainerDisk image allowlist and
// returns the effective prefixes for startup logging (issue #134).
func (s *PlatformService) BootstrapContainerImageAllowlist(cfg config.ContainerImageAllowlistConfig) []string {
	s.compute.ConfigureContainerImageAllowlist(cfg.AllowedPrefixes)
	return compute.BootstrapContainerImageAllowlist(cfg.AllowedPrefixes)
}

// --- tenant ---

func (s *PlatformService) CreateTenant(ctx context.Context, name, slug, adminPassword string) (*platform.Tenant, *platform.User, error) {
	return s.tenant.CreateTenant(ctx, name, slug, adminPassword, func(tenantID string) error {
		if _, err := s.network.EnsureDefaultSecurityGroup(ctx, tenantID); err != nil {
			return err
		}
		if _, err := s.network.EnsureDefaultVPC(ctx, tenantID); err != nil {
			return err
		}
		return s.compute.EnsureDefaultTemplates(tenantID)
	})
}

func (s *PlatformService) ListTenants() []*platform.Tenant {
	return s.tenant.ListTenants()
}

func (s *PlatformService) GetTenant(id string) (*platform.Tenant, bool) {
	return s.tenant.GetTenant(id)
}

func (s *PlatformService) DeleteTenant(ctx context.Context, id string) error {
	return s.tenant.DeleteTenant(ctx, id)
}

// --- network ---

func (s *PlatformService) CreateVPC(ctx context.Context, tenantID, name, cidr string, tags []string) (*platform.VPC, error) {
	vpc, _, err := s.network.CreateVPC(ctx, tenantID, name, cidr, tags)
	return vpc, err
}

func (s *PlatformService) CreateVPCWithDefaultNet(ctx context.Context, tenantID, name, cidr string, tags []string) (*platform.VPC, *platform.Network, error) {
	return s.network.CreateVPC(ctx, tenantID, name, cidr, tags)
}

func (s *PlatformService) ListVPCs(tenantID string) []*platform.VPC {
	return s.network.ListVPCs(tenantID)
}

func (s *PlatformService) UpdateVPC(ctx context.Context, tenantID, vpcID, name string, tags *[]string) (*platform.VPC, error) {
	return s.network.UpdateVPC(ctx, tenantID, vpcID, name, tags)
}

func (s *PlatformService) DeleteVPC(ctx context.Context, tenantID, vpcID string) error {
	return s.network.DeleteVPC(ctx, tenantID, vpcID)
}

func (s *PlatformService) CreateSecurityGroup(ctx context.Context, tenantID, vpcID, name, desc string, rules []platform.SecurityGroupRule, tags []string) (*platform.SecurityGroup, error) {
	return s.network.CreateSecurityGroup(ctx, tenantID, vpcID, name, desc, rules, tags)
}

func (s *PlatformService) ListSecurityGroups(tenantID string) []*platform.SecurityGroup {
	return s.network.ListSecurityGroups(tenantID)
}

func (s *PlatformService) UpdateSecurityGroup(ctx context.Context, tenantID, sgID, name string, desc *string, rules []platform.SecurityGroupRule, tags *[]string) (*platform.SecurityGroup, error) {
	return s.network.UpdateSecurityGroup(ctx, tenantID, sgID, name, desc, rules, tags)
}

func (s *PlatformService) DeleteSecurityGroup(ctx context.Context, tenantID, sgID string) error {
	return s.network.DeleteSecurityGroup(ctx, tenantID, sgID)
}

func (s *PlatformService) AddSGRules(ctx context.Context, tenantID, sgID string, rules []platform.SecurityGroupRule) (*platform.SecurityGroup, error) {
	return s.network.AddSGRules(ctx, tenantID, sgID, rules)
}

func (s *PlatformService) PlanVPCCIDRs(tenantID string) cidrutil.VPCPlan {
	return s.network.PlanVPCCIDRs(tenantID)
}

func (s *PlatformService) PlanSubnetCIDRs(tenantID, vpcID string, prefix int) (cidrutil.SubnetPlan, error) {
	return s.network.PlanSubnetCIDRs(tenantID, vpcID, prefix)
}

func (s *PlatformService) CreateNetwork(ctx context.Context, tenantID, vpcID, name, cidr string, prefix int, tags []string) (*platform.Network, error) {
	return s.network.CreateNetwork(ctx, tenantID, vpcID, name, cidr, prefix, tags)
}

func (s *PlatformService) ListNetworks(tenantID string) []*platform.Network {
	return s.network.ListNetworks(tenantID)
}

func (s *PlatformService) UpdateNetwork(ctx context.Context, tenantID, networkID, name string, tags *[]string) (*platform.Network, error) {
	return s.network.UpdateNetwork(ctx, tenantID, networkID, name, tags)
}

func (s *PlatformService) DeleteNetwork(ctx context.Context, tenantID, networkID string) error {
	return s.network.DeleteNetwork(ctx, tenantID, networkID)
}

// --- storage ---

func (s *PlatformService) CreateVolume(ctx context.Context, tenantID, name string, sizeGi int, tags []string) (*platform.Volume, error) {
	return s.storage.CreateVolume(ctx, tenantID, name, sizeGi, tags)
}

func (s *PlatformService) ListVolumes(tenantID string) []*platform.Volume {
	return s.storage.ListVolumes(tenantID)
}

func (s *PlatformService) UpdateVolume(ctx context.Context, tenantID, volumeID string, tags *[]string) (*platform.Volume, error) {
	return s.storage.UpdateVolume(ctx, tenantID, volumeID, tags)
}

func (s *PlatformService) DeleteVolume(ctx context.Context, tenantID, volumeID string) error {
	return s.storage.DeleteVolume(ctx, tenantID, volumeID)
}

func (s *PlatformService) ListVolumesForVM(tenantID, vmName string) []*platform.Volume {
	return s.compute.ListVolumesForVM(tenantID, vmName)
}

func (s *PlatformService) AttachVolumeToVM(ctx context.Context, tenantID, vmName, volumeID string) (*platform.Volume, error) {
	return s.compute.AttachVolumeToVM(ctx, tenantID, vmName, volumeID)
}

func (s *PlatformService) DetachVolumeFromVM(ctx context.Context, tenantID, vmName, volumeID string) (*platform.Volume, error) {
	return s.compute.DetachVolumeFromVM(ctx, tenantID, vmName, volumeID)
}

func (s *PlatformService) CreateSnapshot(ctx context.Context, tenantID, volumeID, name string, tags []string) (*platform.Snapshot, error) {
	return s.storage.CreateSnapshot(ctx, tenantID, volumeID, name, tags)
}

func (s *PlatformService) ListSnapshots(tenantID string) []*platform.Snapshot {
	return s.storage.ListSnapshots(tenantID)
}

func (s *PlatformService) UpdateSnapshot(ctx context.Context, tenantID, snapshotID string, tags *[]string) (*platform.Snapshot, error) {
	return s.storage.UpdateSnapshot(ctx, tenantID, snapshotID, tags)
}

// --- compute ---

func (s *PlatformService) ListServiceOfferings(activeOnly bool) []*platform.ServiceOffering {
	return s.compute.ListServiceOfferings(activeOnly)
}

func (s *PlatformService) CreateServiceOffering(in compute.CreateServiceOfferingInput) (*platform.ServiceOffering, error) {
	return s.compute.CreateServiceOffering(in)
}

func (s *PlatformService) UpdateServiceOffering(id string, in compute.UpdateServiceOfferingInput) (*platform.ServiceOffering, error) {
	return s.compute.UpdateServiceOffering(id, in)
}

func (s *PlatformService) DeleteServiceOffering(id string) error {
	return s.compute.DeleteServiceOffering(id)
}

func (s *PlatformService) ListVMTemplates(tenantID string) []*platform.VMTemplate {
	return s.compute.ListVMTemplates(tenantID)
}

func (s *PlatformService) CreateVMTemplate(ctx context.Context, tenantID string, in compute.CreateVMTemplateInput) (*platform.VMTemplate, error) {
	return s.compute.CreateVMTemplate(ctx, tenantID, in)
}

func (s *PlatformService) UpdateVMTemplate(tenantID, id, displayName, description, image, sourceType, osType, cloudInit, state string) (*platform.VMTemplate, error) {
	return s.compute.UpdateVMTemplate(tenantID, id, displayName, description, image, sourceType, osType, cloudInit, state)
}

func (s *PlatformService) DeleteVMTemplate(tenantID, id string) error {
	return s.compute.DeleteVMTemplate(tenantID, id)
}

func (s *PlatformService) DeployVM(ctx context.Context, tenantID string, in PlatformDeployVMInput) (*platform.PlatformVM, error) {
	return s.compute.DeployVM(ctx, tenantID, in)
}

func (s *PlatformService) GetVM(ctx context.Context, tenantID, name string) (*platform.PlatformVM, error) {
	return s.compute.GetVM(ctx, tenantID, name)
}

func (s *PlatformService) UpdateVM(ctx context.Context, tenantID, name string, in UpdateVMInput) (*platform.PlatformVM, error) {
	return s.compute.UpdateVM(ctx, tenantID, name, in)
}

func (s *PlatformService) ListVMs(ctx context.Context, tenantID string) ([]*platform.PlatformVM, error) {
	return s.compute.ListVMs(ctx, tenantID)
}

func (s *PlatformService) SyncAllVMStates(ctx context.Context) {
	s.compute.SyncAllVMStates(ctx)
}

func (s *PlatformService) StartVM(ctx context.Context, tenantID, vmName string) (*platform.PlatformVM, error) {
	return s.compute.StartVM(ctx, tenantID, vmName)
}

func (s *PlatformService) StopVM(ctx context.Context, tenantID, vmName string) (*platform.PlatformVM, error) {
	return s.compute.StopVM(ctx, tenantID, vmName)
}

func (s *PlatformService) DeleteVM(ctx context.Context, tenantID, vmName string) error {
	return s.compute.DeleteVM(ctx, tenantID, vmName)
}

func (s *PlatformService) CreateVMSnapshot(ctx context.Context, tenantID, vmName, name string, tags []string) (*platform.VMSnapshot, error) {
	return s.compute.CreateVMSnapshot(ctx, tenantID, vmName, name, tags)
}

func (s *PlatformService) UpdateVMSnapshot(ctx context.Context, tenantID, snapshotID string, tags *[]string) (*platform.VMSnapshot, error) {
	return s.compute.UpdateVMSnapshot(ctx, tenantID, snapshotID, tags)
}

func (s *PlatformService) ListVMSnapshots(ctx context.Context, tenantID string) ([]*platform.VMSnapshot, error) {
	return s.compute.ListVMSnapshots(ctx, tenantID)
}

func (s *PlatformService) DeleteVMSnapshot(ctx context.Context, tenantID, snapName string) error {
	return s.compute.DeleteVMSnapshot(ctx, tenantID, snapName)
}

func (s *PlatformService) RestoreVMSnapshot(ctx context.Context, tenantID, snapName, vmName string) error {
	return s.compute.RestoreVMSnapshot(ctx, tenantID, snapName, vmName)
}

func (s *PlatformService) ReconcileAll(ctx context.Context) {
	s.compute.ReconcileAll(ctx)
}

// --- ssh keys ---

func (s *PlatformService) ListSSHKeys(tenantID string) []*platform.SSHKeyPair {
	return s.sshkeys.List(tenantID)
}

func (s *PlatformService) CreateSSHKey(tenantID, name string, tags []string) (*sshkeys.CreateResult, error) {
	return s.sshkeys.Create(tenantID, name, tags)
}

func (s *PlatformService) RegisterSSHKey(tenantID, name, publicKey string, tags []string) (*platform.SSHKeyPair, error) {
	return s.sshkeys.Register(tenantID, name, publicKey, tags)
}

func (s *PlatformService) UpdateSSHKey(tenantID, id string, tags *[]string) (*platform.SSHKeyPair, error) {
	return s.sshkeys.UpdateTags(tenantID, id, tags)
}

func (s *PlatformService) DeleteSSHKey(tenantID, id string) error {
	return s.sshkeys.Delete(tenantID, id)
}

func (s *PlatformService) ExposeVMSSH(ctx context.Context, tenantID, vmName string, nodePort int32) (int32, error) {
	return s.compute.ExposeVMSSH(ctx, tenantID, vmName, nodePort)
}

func (s *PlatformService) GetVMSSH(ctx context.Context, tenantID, vmName string) (*compute.VMSSHInfo, error) {
	return s.compute.GetVMSSH(ctx, tenantID, vmName)
}

// --- jobs ---

func (s *PlatformService) EnqueueJob(tenantID, jobType, payload string) *platform.AsyncJob {
	return s.jobs.Enqueue(tenantID, jobType, payload)
}

func (s *PlatformService) ProcessPendingJobs(ctx context.Context) {
	s.jobs.ProcessPending(ctx)
}

func (s *PlatformService) StreamVMLogs(ctx context.Context, tenantID, vmName string, tailLines int64, follow bool) (io.ReadCloser, error) {
	return s.compute.StreamLogs(ctx, tenantID, vmName, tailLines, follow)
}

func (s *PlatformService) VMLogExploreURL(tenantID, vmName string) string {
	return s.compute.LogExploreURL(tenantID, vmName)
}

// --- load balancers ---

func (s *PlatformService) CreateTargetGroup(tenantID, name, protocol string, port int) (*platform.TargetGroup, error) {
	return s.lb.CreateTargetGroup(tenantID, name, protocol, port)
}

func (s *PlatformService) ListTargetGroups(tenantID string) ([]*platform.TargetGroup, error) {
	return s.lb.ListTargetGroups(tenantID)
}

func (s *PlatformService) DeleteTargetGroup(ctx context.Context, tenantID, id string) error {
	return s.lb.DeleteTargetGroup(ctx, tenantID, id)
}

func (s *PlatformService) CreateLoadBalancer(ctx context.Context, tenantID, name, description string) (*platform.LoadBalancer, error) {
	return s.lb.CreateLoadBalancer(ctx, tenantID, name, description)
}

func (s *PlatformService) ListLoadBalancers(tenantID string) ([]*platform.LoadBalancer, error) {
	return s.lb.ListLoadBalancers(tenantID)
}

func (s *PlatformService) DeleteLoadBalancer(ctx context.Context, tenantID, id string) error {
	return s.lb.DeleteLoadBalancer(ctx, tenantID, id)
}

func (s *PlatformService) CreateLBListener(ctx context.Context, tenantID, lbID, protocol string, port int, targetGroupID string) (*platform.LBListener, error) {
	return s.lb.CreateListener(ctx, tenantID, lbID, protocol, port, targetGroupID)
}

func (s *PlatformService) DeleteLBListener(ctx context.Context, tenantID, lbID, listenerID string) error {
	return s.lb.DeleteListener(ctx, tenantID, lbID, listenerID)
}

func (s *PlatformService) RegisterLBTarget(ctx context.Context, tenantID, targetGroupID, vmID string) (*platform.LBTarget, error) {
	return s.lb.RegisterTarget(ctx, tenantID, targetGroupID, vmID)
}

func (s *PlatformService) DeregisterLBTarget(ctx context.Context, tenantID, targetGroupID, targetID string) error {
	return s.lb.DeregisterTarget(ctx, tenantID, targetGroupID, targetID)
}
