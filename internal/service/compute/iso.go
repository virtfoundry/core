package compute

import (
	"context"
	"fmt"
	"strings"
	"time"

	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	"github.com/virtfoundry/core/internal/platform/importurl"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/service/shared"
)

const isoImportTimeout = 45 * time.Minute

// ConfigureISOImport installs the admin allowlist applied to tenant-supplied ISO
// URLs. A nil policy keeps the built-in defaults.
func (s *Service) ConfigureISOImport(policy *importurl.Policy) {
	if policy == nil {
		return
	}
	s.isoImport = policy
}

// validateISOImportURL rejects ISO URLs that CDI must not fetch. It runs on the
// synchronous create path so the tenant gets a 400 instead of a background
// import that reaches into the cluster network.
func (s *Service) validateISOImportURL(raw string) error {
	policy := s.isoImport
	if policy == nil {
		policy = importurl.NewPolicy(nil)
	}
	if err := policy.Validate(raw); err != nil {
		return iaerrors.NewBadRequestError(err.Error())
	}
	return nil
}

func (s *Service) resolveISOPVC(tenantID string, tmpl *platform.VMTemplate) (string, error) {
	if tmpl.ISOVolumeID != "" {
		vol, ok := s.store.GetVolume(tmpl.ISOVolumeID)
		if !ok || vol.TenantID != tenantID {
			return "", fmt.Errorf("ISO volume not found for template")
		}
		return vol.PVCName, nil
	}
	if tmpl.ImportState != "" && tmpl.ImportState != "ready" {
		return "", fmt.Errorf("ISO import not ready (state=%s)", tmpl.ImportState)
	}
	dvName := templateISOName(tmpl.Name)
	return dvName, nil
}

func templateISOName(templateName string) string {
	return shared.SanitizeSlug(templateName) + "-iso"
}

func (s *Service) provisionWindowsDisks(ctx context.Context, ns, vmName string, tmpl *platform.VMTemplate, isoPVC string) (bootPVC string, err error) {
	storageClass := tmpl.StorageClass
	if storageClass == "" {
		storageClass = s.storageClass
	}
	bootSize := tmpl.BootDiskSizeGi
	if bootSize <= 0 {
		bootSize = s.windowsBootSizeGi
	}
	if bootSize <= 0 {
		bootSize = 32
	}

	bootPVC = vmName + "-boot"
	if err := s.k8s.CreateBlankDataVolume(ctx, ns, bootPVC, storageClass, bootSize); err != nil {
		return "", fmt.Errorf("create boot disk: %w", err)
	}
	if err := s.k8s.WaitDataVolumeReady(ctx, ns, bootPVC, 5*time.Minute); err != nil {
		return "", fmt.Errorf("wait boot disk: %w", err)
	}
	if isoPVC == "" {
		return "", fmt.Errorf("ISO PVC not available")
	}
	if phase, err := s.k8s.GetDataVolumePhase(ctx, ns, isoPVC); err == nil && phase != "" && phase != "Succeeded" && phase != "Ready" {
		if err := s.k8s.WaitDataVolumeReady(ctx, ns, isoPVC, isoImportTimeout); err != nil {
			return "", fmt.Errorf("wait ISO import: %w", err)
		}
	}
	return bootPVC, nil
}

func (s *Service) startISOImport(tenantID, templateID, ns string, tmpl *platform.VMTemplate) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), isoImportTimeout)
		defer cancel()

		dvName := templateISOName(tmpl.Name)
		isoSize := tmpl.ISOSizeGi
		if isoSize <= 0 {
			isoSize = s.windowsISOSizeGi
		}
		if isoSize <= 0 {
			isoSize = 8
		}
		storageClass := tmpl.StorageClass
		if storageClass == "" {
			storageClass = s.storageClass
		}

		t, ok := s.store.GetVMTemplate(templateID)
		if !ok {
			return
		}
		t.ImportState = "importing"
		_ = s.store.SaveVMTemplate(t) // progress only; the store logs the failure

		if err := s.validateISOImportURL(tmpl.Image); err != nil {
			s.markISOImportFailed(templateID, err)
			return
		}
		if err := s.k8s.CreateHTTPImportDataVolume(ctx, ns, dvName, tmpl.Image, storageClass, isoSize); err != nil {
			s.markISOImportFailed(templateID, err)
			return
		}
		if err := s.k8s.WaitDataVolumeReady(ctx, ns, dvName, isoImportTimeout); err != nil {
			s.markISOImportFailed(templateID, err)
			return
		}

		vol := &platform.Volume{
			ID: store.NewID(), TenantID: tenantID, Name: dvName + "-iso",
			SizeGi: isoSize, Namespace: ns, PVCName: dvName,
			State: "ready", CreatedAt: store.Now(),
		}
		if err := s.store.SaveVolume(vol); err != nil {
			s.markISOImportFailed(templateID, err)
			return
		}

		t, ok = s.store.GetVMTemplate(templateID)
		if !ok {
			return
		}
		t.ISOVolumeID = vol.ID
		t.ImportState = "ready"
		t.State = "Active"
		if err := s.store.SaveVMTemplate(t); err != nil {
			s.markISOImportFailed(templateID, err)
		}
	}()
}

func (s *Service) markISOImportFailed(templateID string, err error) {
	t, ok := s.store.GetVMTemplate(templateID)
	if !ok {
		return
	}
	t.ImportState = "failed"
	t.State = "Inactive"
	if t.Description == "" {
		t.Description = err.Error()
	} else {
		t.Description = strings.TrimSpace(t.Description + " — import failed: " + err.Error())
	}
	_ = s.store.SaveVMTemplate(t) // background job: the store logs the failure
}
