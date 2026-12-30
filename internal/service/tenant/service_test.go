package tenant

import (
	"context"
	"errors"
	"testing"

	"github.com/virtfoundry/core/internal/auth"
	iaerrors "github.com/virtfoundry/core/internal/pkg/errors"
	"github.com/virtfoundry/core/internal/platform"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

func TestCreateTenantRejectsEmptyAdminPassword(t *testing.T) {
	st := store.NewMemory()
	svc := New(st, nil)

	for _, pw := range []string{"", "   "} {
		_, _, err := svc.CreateTenant(context.Background(), "Acme", "acme", pw, nil)
		if err == nil {
			t.Fatalf("password %q: expected error", pw)
		}
		var bad *iaerrors.IaaSError
		if !errors.As(err, &bad) || bad.HTTPStatus() != 400 {
			t.Fatalf("password %q: got %v, want bad request", pw, err)
		}
		if len(st.ListTenants()) != 0 {
			t.Fatal("empty password must not create a tenant")
		}
	}
}

func TestCreateTenantRefusesExistingSlugAndAdmin(t *testing.T) {
	st := store.NewMemory()
	client := fake.NewClientset()
	for _, ns := range []string{"acme", "beta", "default"} {
		if _, err := client.CoreV1().Namespaces().Create(context.Background(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "virtfoundry-tenant-" + ns}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(st, &platformk8s.Manager{Clientset: client})
	svc.SetOperatorReconcile(true)
	create := func(slug, pw string, prepare func(string) error) error {
		_, _, err := svc.CreateTenant(context.Background(), slug, slug, pw, prepare)
		return err
	}

	// A creation that failed half way can be repeated.
	if err := create("acme", "first-password", func(string) error { return errors.New("boom") }); err == nil {
		t.Fatal("expected the prepare error")
	}
	if err := create("acme", "first-password", nil); err != nil {
		t.Fatalf("retry of a failed creation: %v", err)
	}

	// The admin of an existing tenant, or any user with that name, is never replaced.
	if err := st.SaveUser(&platform.User{ID: "u1", Username: "beta-admin", TenantID: "other", PasswordHash: "kept"}); err != nil {
		t.Fatal(err)
	}
	// The default tenant has no admin user, but it is not a half-finished creation.
	if _, err := svc.EnsureTenant(context.Background(), "default", "default"); err != nil {
		t.Fatal(err)
	}
	for _, slug := range []string{"acme", "ACME", "beta", "default"} {
		var conflict *iaerrors.IaaSError
		if err := create(slug, "second-password", nil); !errors.As(err, &conflict) || conflict.HTTPStatus() != 409 {
			t.Fatalf("%s: got %v, want 409", slug, err)
		}
	}
	if u, _ := st.GetUserByUsername("acme-admin"); !auth.CheckPassword(u.PasswordHash, "first-password") {
		t.Fatal("password of the existing admin changed")
	}
	if u, _ := st.GetUserByUsername("beta-admin"); u.PasswordHash != "kept" {
		t.Fatal("user of another tenant was replaced")
	}
}
