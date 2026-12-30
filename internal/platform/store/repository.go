package store

import "github.com/virtfoundry/core/internal/platform"

// Repository persists platform state. Memory and Kubernetes (CRD) backends implement it.
type Repository interface {
	SaveUser(u *platform.User) error
	GetUserByUsername(username string) (*platform.User, bool)
	// GetUserForAuth is the lean username lookup for JWT validation: same as
	// GetUserByUsername but may omit PasswordHash (no Secret fetch on K8s).
	GetUserForAuth(username string) (*platform.User, bool)
	HasRootUser() bool
	GetUser(id string) (*platform.User, bool)
	ListUsers() []*platform.User
	ListUsersByTenant(tenantID string) []*platform.User
	DeleteUser(id string) error

	SaveRole(r *platform.RoleRecord) error
	GetRole(id string) (*platform.RoleRecord, bool)
	GetRoleByName(tenantID, name string) (*platform.RoleRecord, bool)
	ListRoles(tenantID string) []*platform.RoleRecord
	DeleteRole(id string) error
	GetRolePermissions(roleID string) ([]string, bool)
	SetRolePermissions(roleID string, perms []string) error

	SaveAPIKey(k *platform.APIKey) error
	GetAPIKey(id string) (*platform.APIKey, bool)
	GetAPIKeyByPrefix(prefix string) (*platform.APIKey, bool)
	// ListAPIKeys returns keys for userID. Optional username enables a direct
	// User CR Get on Kubernetes (avoids List-by-ID); Memory ignores username.
	ListAPIKeys(userID, username string) []*platform.APIKey
	ListAPIKeysByTenant(tenantID string) []*platform.APIKey
	DeleteAPIKey(id string) error
	TouchAPIKeyLastUsed(id string)

	SeedIAM() error

	SaveTenant(t *platform.Tenant) error
	GetTenant(id string) (*platform.Tenant, bool)
	GetTenantBySlug(slug string) (*platform.Tenant, bool)
	ListTenants() []*platform.Tenant
	DeleteTenant(id string) error
	PurgeTenantData(tenantID string) error

	SaveVPC(v *platform.VPC) error
	GetVPC(id string) (*platform.VPC, bool)
	ListVPCs(tenantID string) []*platform.VPC
	DeleteVPC(id string) error

	SaveSG(sg *platform.SecurityGroup) error
	ListSGs(tenantID string) []*platform.SecurityGroup
	GetSG(id string) (*platform.SecurityGroup, bool)
	DeleteSG(id string) error

	SaveNetwork(n *platform.Network) error
	ListNetworks(tenantID string) []*platform.Network
	GetSharedNetwork() (*platform.Network, bool)
	GetNetwork(id string) (*platform.Network, bool)
	DeleteNetwork(id string) error


	AllocateIPAddress(networkID string) (*platform.IPAddress, error)
	ReleaseIPAddressByVMNic(vmNicID string)
	ReleaseIPAddressByAddress(networkID, address string)
	SeedIPPool(networkID, start, end string) error

	SaveVolume(v *platform.Volume) error
	ListVolumes(tenantID string) []*platform.Volume
	ListVolumesByVMID(tenantID, vmID string) []*platform.Volume
	GetVolume(id string) (*platform.Volume, bool)
	DeleteVolume(id string) error

	SaveSnapshot(s *platform.Snapshot) error
	ListSnapshots(tenantID string) []*platform.Snapshot

	SaveVMSnapshot(s *platform.VMSnapshot) error
	ListVMSnapshots(tenantID string) []*platform.VMSnapshot
	GetVMSnapshot(id string) (*platform.VMSnapshot, bool)
	DeleteVMSnapshot(id string) error

	SaveVM(vm *platform.PlatformVM) error
	GetVM(id string) (*platform.PlatformVM, bool)
	GetVMByName(tenantID, name string) (*platform.PlatformVM, bool)
	GetVMByExternalUUID(source, externalUUID string) (*platform.PlatformVM, bool)
	ListVMs(tenantID string) []*platform.PlatformVM
	// NetworkInUse fails, instead of answering false, when VMs cannot be read.
	NetworkInUse(tenantID, networkID string) (bool, error)
	DeleteVM(id string) error

	SaveJob(j *platform.AsyncJob)
	GetJob(id string) (*platform.AsyncJob, bool)
	ListJobs(tenantID string) []*platform.AsyncJob
	ListPendingJobs(limit int) []*platform.AsyncJob

	SaveServiceOffering(o *platform.ServiceOffering) error
	GetServiceOffering(id string) (*platform.ServiceOffering, bool)
	GetServiceOfferingByName(name string) (*platform.ServiceOffering, bool)
	ListServiceOfferings(activeOnly bool) []*platform.ServiceOffering
	DeleteServiceOffering(id string) error

	SaveVMTemplate(t *platform.VMTemplate) error
	GetVMTemplate(id string) (*platform.VMTemplate, bool)
	ListVMTemplates(activeOnly bool) []*platform.VMTemplate
	ListVMTemplatesForTenant(tenantID string, activeOnly bool) []*platform.VMTemplate
	DeleteVMTemplate(id string) error

	SaveSSHKeyPair(k *platform.SSHKeyPair) error
	GetSSHKeyPair(id string) (*platform.SSHKeyPair, bool)
	ListSSHKeyPairs(tenantID string) []*platform.SSHKeyPair
	DeleteSSHKeyPair(id string) error

	SaveTargetGroup(tg *platform.TargetGroup) error
	GetTargetGroup(id string) (*platform.TargetGroup, bool)
	ListTargetGroups(tenantID string) ([]*platform.TargetGroup, error)
	DeleteTargetGroup(id string) error

	SaveLoadBalancer(lb *platform.LoadBalancer) error
	GetLoadBalancer(id string) (*platform.LoadBalancer, bool)
	ListLoadBalancers(tenantID string) ([]*platform.LoadBalancer, error)
	DeleteLoadBalancer(id string) error

	SaveLBListener(l *platform.LBListener) error
	GetLBListener(id string) (*platform.LBListener, bool)
	ListLBListeners(loadBalancerID string) []*platform.LBListener
	DeleteLBListener(id string) error

	SaveLBTarget(t *platform.LBTarget) error
	GetLBTarget(id string) (*platform.LBTarget, bool)
	ListLBTargets(targetGroupID string) []*platform.LBTarget
	DeleteLBTarget(id string) error
	DeleteLBTargetsByTargetGroup(targetGroupID string) error

	Close() error
}
