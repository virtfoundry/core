package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	vfgrpc "github.com/virtfoundry/core/internal/api/grpc"
	"github.com/virtfoundry/core/internal/api/handler"
	"github.com/virtfoundry/core/internal/api/middleware"
	"github.com/virtfoundry/core/internal/api/ws"
	"github.com/virtfoundry/core/internal/auth"
	"github.com/virtfoundry/core/internal/config"
	"github.com/virtfoundry/core/internal/infra/hypervisor"
	"github.com/virtfoundry/core/internal/pkg/logger"
	"github.com/virtfoundry/core/internal/platform/branding"
	platformk8s "github.com/virtfoundry/core/internal/platform/k8s"
	"github.com/virtfoundry/core/internal/platform/store"
	"github.com/virtfoundry/core/internal/platform/watch"
	"github.com/virtfoundry/core/internal/service"
	"github.com/virtfoundry/core/internal/service/compute"
	"github.com/virtfoundry/core/internal/service/identity"
	vkssvc "github.com/virtfoundry/core/internal/service/vks"
	"go.uber.org/zap"
)

const (
	serverReadHeaderTimeout = 10 * time.Second
	serverReadTimeout       = 30 * time.Second
	serverIdleTimeout       = 60 * time.Second
)

func main() {
	cfg, jwtSecret := loadConfig()
	logger.Init(cfg.Logger.Level, cfg.Logger.Format != "json")
	log := logger.Get()
	if config.AllowInsecureDefaults() {
		log.Warn("VF_ALLOW_INSECURE_DEFAULTS=1: JWT/root password validation is skipped; do NOT use this in production")
	}
	log.Info("starting VirtFoundry", zap.Int("port", cfg.Server.Port))

	hub := ws.NewHub()

	inCluster := os.Getenv("KUBERNETES_SERVICE_HOST") != ""
	k8sMgr, err := platformk8s.NewManager(platformk8s.Options{
		Kubeconfig: cfg.KubeVirt.Kubeconfig,
		InCluster:  inCluster,
	})
	if err != nil {
		log.Fatal("k8s manager", zap.Error(err))
	}

	kvDriver, err := hypervisor.NewKubeVirtDriver(hypervisor.KubeVirtConfig{
		Kubeconfig: cfg.KubeVirt.Kubeconfig,
		Namespace:  cfg.KubeVirt.Namespace,
	})
	if err != nil {
		log.Fatal("kubevirt driver", zap.Error(err))
	}

	repo, err := store.Open(*cfg)
	if err != nil {
		log.Fatal("open store", zap.Error(err))
	}
	defer repo.Close()

	authSvc := auth.NewService(jwtSecret, cfg.Security.JWTExpire)
	platformSvc := service.NewPlatformService(repo, k8sMgr, kvDriver, hub)
	vksSvc := vkssvc.New(repo, k8sMgr.Dynamic, k8sMgr.Clientset)
	if cfg.Observability.VelasExploreURL != "" {
		compute.SetVelasConfig(compute.VelasConfig{ExploreURLTemplate: cfg.Observability.VelasExploreURL})
	}
	if v := os.Getenv("VELAS_EXPLORE_URL"); v != "" {
		compute.SetVelasConfig(compute.VelasConfig{ExploreURLTemplate: v})
	}

	rootPass, rootPassGenerated, err := resolveRootPassword(repo)
	if err != nil {
		log.Fatal("resolve root password", zap.Error(err))
	}
	if !repo.HasRootUser() {
		if _, err := platformSvc.BootstrapRoot("root", rootPass); err != nil {
			log.Fatal("bootstrap root", zap.Error(err))
		}
		if rootPassGenerated {
			log.Warn("root user bootstrapped with a one-time generated password; save it now, it will not be shown again",
				zap.String("username", "root"),
				zap.String("one_time_root_password", rootPass))
		} else {
			log.Info("root user bootstrapped", zap.String("username", "root"))
		}
	} else {
		restored, err := platformSvc.EnsureRootPasswordHash("root", rootPass)
		if err != nil {
			log.Fatal("verify root credential hash", zap.Error(err), zap.String("username", "root"))
		}
		if restored {
			log.Warn("root credential Secret was missing or unreadable and has been restored from ROOT_PASSWORD",
				zap.String("username", "root"),
				zap.String("secret", "vf-user-root"),
				zap.String("key", "password_hash"))
		}
	}

	if tenant, err := platformSvc.BootstrapRootDefaultTenant(context.Background()); err != nil {
		log.Fatal("bootstrap default tenant", zap.Error(err))
	} else {
		log.Info("default tenant ready", zap.String("slug", tenant.Slug), zap.String("id", tenant.ID))
	}

	if err := platformSvc.BootstrapDefaultSecurityGroups(context.Background()); err != nil {
		log.Fatal("bootstrap default security groups", zap.Error(err))
	}

	if err := platformSvc.BootstrapNetworking(context.Background(), cfg.Networking); err != nil {
		log.Fatal("bootstrap networking", zap.Error(err))
	}
	platformSvc.BootstrapStorage(cfg.Storage)
	isoImportHosts := platformSvc.BootstrapISOImport(cfg.Security.ISOImport)
	log.Info("iso import allowlist", zap.Strings("allowed_hosts", isoImportHosts))
	containerImagePrefixes := platformSvc.BootstrapContainerImageAllowlist(cfg.Security.ContainerImageAllowlist)
	log.Info("container disk image allowlist", zap.Strings("allowed_prefixes", containerImagePrefixes))
	if cfg.Networking.Public.Enabled {
		log.Info("public network enabled",
			zap.String("cidr", cfg.Networking.Public.CIDR),
			zap.String("pool", cfg.Networking.Public.IPPoolStart+"-"+cfg.Networking.Public.IPPoolEnd))
	}

	router := mux.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.Logger)
	cors := middleware.CORS(cfg.Security.AllowedOrigins)
	router.Use(cors)
	router.Use(middleware.MaxBodyBytes(middleware.DefaultMaxBodyBytes))
	// gorilla/mux Use() only wraps matched routes. OPTIONS on POST-only paths
	// (e.g. /api/v1/auth/login) is a method mismatch and would skip CORS,
	// returning 404/405 with no ACAO (core#120). Wire fallbacks through CORS.
	router.MethodNotAllowedHandler = cors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}))
	router.NotFoundHandler = cors(http.NotFoundHandler())

	// /health serves the kubelet probes; /api/v1/healthz is the same answer under /api/, the only
	// prefix the UI proxy forwards, so a user can check the API through the UI (quickstart).
	router.HandleFunc("/health", healthHandler).Methods("GET")
	router.HandleFunc("/api/v1/healthz", healthHandler).Methods("GET")

	loginThrottle := auth.NewLoginThrottle(auth.ThrottleParams{
		UserMaxFailures: cfg.Security.LoginThrottle.UserMaxFailures,
		IPMaxFailures:   cfg.Security.LoginThrottle.IPMaxFailures,
		Window:          cfg.Security.LoginThrottle.Window,
		Lockout:         cfg.Security.LoginThrottle.Lockout,
	})
	platformHandler := handler.NewPlatformHandler(authSvc, repo, platformSvc, loginThrottle)
	iamHandler := handler.NewIAMHandler(repo, platformSvc)
	vksHandler := handler.NewVKSHandler(platformSvc, vksSvc)
	identitySvc := identity.New(repo)
	consoleTickets := auth.NewConsoleTicketStore(auth.DefaultConsoleTicketTTL, []byte(jwtSecret))
	consoleHandler := handler.NewConsoleHandler(kvDriver, repo, platformSvc, consoleTickets, cfg.Security.AllowedOrigins)
	eventsHandler := handler.NewEventsHandler(hub, platformSvc, consoleTickets, cfg.Security.AllowedOrigins)
	authenticate := middleware.Authenticate(authSvc, repo, identitySvc)

	// The browser cannot set headers on a WebSocket, so /ws/console and
	// /ws/events are entered with a short-lived signed ticket instead of a
	// long-lived JWT in the URL. Header auth still works for non-browser clients.
	// Tickets are HMAC-signed with JWT_SECRET so any API replica can redeem them.
	router.Handle("/ws/console", middleware.ConsoleTicketAuth(consoleTickets, authenticate)(
		middleware.RequirePermission(auth.PermVMsConsole)(http.HandlerFunc(consoleHandler.VNCConsole))))
	router.Handle("/ws/events", middleware.EventsTicketAuth(consoleTickets, authenticate)(
		http.HandlerFunc(eventsHandler.Events)))

	v1 := router.PathPrefix("/api/v1").Subrouter()
	v1.HandleFunc("/auth/login", platformHandler.Login).Methods("POST")

	// Registered before the generic protected subrouter so it keeps its own
	// authorization: vms:console alone is enough, vms:write is not required.
	consoleAPI := v1.NewRoute().Subrouter()
	consoleAPI.Use(middleware.Authenticate(authSvc, repo, identitySvc))
	consoleAPI.Use(middleware.AuditRootImpersonation())
	consoleAPI.Use(middleware.RequirePermission(auth.PermVMsConsole))
	consoleAPI.HandleFunc("/vms/{name}/console-ticket", consoleHandler.IssueConsoleTicket).Methods("POST")

	vksKubeconfigAPI := v1.NewRoute().Subrouter()
	vksKubeconfigAPI.Use(middleware.Authenticate(authSvc, repo, identitySvc))
	vksKubeconfigAPI.Use(middleware.AuditRootImpersonation())
	vksKubeconfigAPI.Use(middleware.RequirePermission(auth.PermVKSKubeconfig))
	vksKubeconfigAPI.HandleFunc("/vks/clusters/{name}/kubeconfig", vksHandler.GetKubeconfig).Methods("GET")

	eventsAPI := v1.NewRoute().Subrouter()
	eventsAPI.Use(middleware.Authenticate(authSvc, repo, identitySvc))
	eventsAPI.Use(middleware.AuditRootImpersonation())
	eventsAPI.HandleFunc("/events-ticket", eventsHandler.IssueEventsTicket).Methods("POST")

	protected := v1.NewRoute().Subrouter()
	protected.Use(middleware.Authenticate(authSvc, repo, identitySvc))
	protected.Use(middleware.AutoPermission)
	protected.Use(middleware.AuditRootImpersonation())
	protected.HandleFunc("/auth/me", platformHandler.Me).Methods("GET")
	protected.HandleFunc("/dashboard/summary", platformHandler.DashboardSummary).Methods("GET")
	protected.HandleFunc("/search", platformHandler.Search).Methods("GET")
	protected.HandleFunc("/notifications", platformHandler.Notifications).Methods("GET")
	protected.HandleFunc("/users", iamHandler.ListUsers).Methods("GET")
	protected.HandleFunc("/users", iamHandler.CreateUser).Methods("POST")
	protected.HandleFunc("/users/{id}", iamHandler.UpdateUser).Methods("PATCH")
	protected.HandleFunc("/users/{id}", iamHandler.DeleteUser).Methods("DELETE")
	protected.HandleFunc("/roles", iamHandler.ListRoles).Methods("GET")
	protected.HandleFunc("/roles", iamHandler.CreateRole).Methods("POST")
	protected.HandleFunc("/roles/{id}", iamHandler.UpdateRole).Methods("PATCH")
	protected.HandleFunc("/roles/{id}", iamHandler.DeleteRole).Methods("DELETE")
	protected.HandleFunc("/api-keys", iamHandler.ListAPIKeys).Methods("GET")
	protected.HandleFunc("/api-keys", iamHandler.CreateAPIKey).Methods("POST")
	protected.HandleFunc("/api-keys/{id}", iamHandler.DeleteAPIKey).Methods("DELETE")
	protected.HandleFunc("/api-keys/{id}", iamHandler.UpdateAPIKey).Methods("PATCH")
	protected.HandleFunc("/vpcs", platformHandler.ListVPCs).Methods("GET")
	protected.HandleFunc("/vpcs/cidr-plan", platformHandler.VPCCIDRPlan).Methods("GET")
	protected.HandleFunc("/vpcs", platformHandler.CreateVPC).Methods("POST")
	protected.HandleFunc("/vpcs/{id}", platformHandler.UpdateVPC).Methods("PATCH")
	protected.HandleFunc("/vpcs/{id}", platformHandler.DeleteVPC).Methods("DELETE")
	protected.HandleFunc("/security-groups", platformHandler.ListSecurityGroups).Methods("GET")
	protected.HandleFunc("/security-groups", platformHandler.CreateSecurityGroup).Methods("POST")
	protected.HandleFunc("/security-groups/{id}", platformHandler.UpdateSecurityGroup).Methods("PATCH")
	protected.HandleFunc("/security-groups/{id}", platformHandler.DeleteSecurityGroup).Methods("DELETE")
	protected.HandleFunc("/networks", platformHandler.ListNetworks).Methods("GET")
	protected.HandleFunc("/networks/cidr-plan", platformHandler.NetworkCIDRPlan).Methods("GET")
	protected.HandleFunc("/networks", platformHandler.CreateNetwork).Methods("POST")
	protected.HandleFunc("/networks/{id}", platformHandler.UpdateNetwork).Methods("PATCH")
	protected.HandleFunc("/networks/{id}", platformHandler.DeleteNetwork).Methods("DELETE")
	protected.HandleFunc("/volumes", platformHandler.ListVolumes).Methods("GET")
	protected.HandleFunc("/volumes", platformHandler.CreateVolume).Methods("POST")
	protected.HandleFunc("/volumes/{id}", platformHandler.UpdateVolume).Methods("PATCH")
	protected.HandleFunc("/volumes/{id}", platformHandler.DeleteVolume).Methods("DELETE")
	protected.HandleFunc("/snapshots", platformHandler.ListSnapshots).Methods("GET")
	protected.HandleFunc("/snapshots", platformHandler.CreateSnapshot).Methods("POST")
	protected.HandleFunc("/snapshots/{id}", platformHandler.UpdateSnapshot).Methods("PATCH")
	protected.HandleFunc("/vm-snapshots", platformHandler.ListVMSnapshots).Methods("GET")
	protected.HandleFunc("/vm-snapshots", platformHandler.CreateVMSnapshot).Methods("POST")
	protected.HandleFunc("/vm-snapshots/{id}", platformHandler.UpdateVMSnapshot).Methods("PATCH")
	protected.HandleFunc("/vm-snapshots/delete", platformHandler.DeleteVMSnapshot).Methods("POST")
	protected.HandleFunc("/vm-snapshots/restore", platformHandler.RestoreVMSnapshot).Methods("POST")
	protected.HandleFunc("/service-offerings", platformHandler.ListServiceOfferings).Methods("GET")
	protected.HandleFunc("/vm-templates", platformHandler.ListVMTemplates).Methods("GET")
	protected.HandleFunc("/vm-templates", platformHandler.CreateVMTemplate).Methods("POST")
	protected.HandleFunc("/vm-templates/{id}", platformHandler.UpdateVMTemplate).Methods("PATCH")
	protected.HandleFunc("/vm-templates/{id}", platformHandler.DeleteVMTemplate).Methods("DELETE")
	protected.HandleFunc("/vms", platformHandler.ListVMs).Methods("GET")
	protected.HandleFunc("/vms", platformHandler.DeployVM).Methods("POST")
	protected.HandleFunc("/vms/{name}/logs", platformHandler.GetVMLogs).Methods("GET")
	protected.HandleFunc("/vms/{name}", platformHandler.GetVM).Methods("GET")
	protected.HandleFunc("/vms/{name}", platformHandler.UpdateVM).Methods("PATCH")
	protected.HandleFunc("/vms/{name}/volumes", platformHandler.ListVMVolumes).Methods("GET")
	protected.HandleFunc("/vms/{name}/volumes", platformHandler.AttachVolumeToVM).Methods("POST")
	protected.HandleFunc("/vms/{name}/volumes/{volume_id}", platformHandler.DetachVolumeFromVM).Methods("DELETE")
	protected.HandleFunc("/vms/start", platformHandler.StartVM).Methods("POST")
	protected.HandleFunc("/vms/stop", platformHandler.StopVM).Methods("POST")
	protected.HandleFunc("/vms/delete", platformHandler.DeleteVM).Methods("POST")
	// SSH keys: list/register return public material only. private_key_pem is
	// emitted once on POST /ssh-keys (generate). No GET re-fetch of private keys.
	protected.HandleFunc("/ssh-keys", platformHandler.ListSSHKeys).Methods("GET")
	protected.HandleFunc("/ssh-keys", platformHandler.CreateSSHKey).Methods("POST")
	protected.HandleFunc("/ssh-keys/register", platformHandler.RegisterSSHKey).Methods("POST")
	protected.HandleFunc("/ssh-keys/{id}", platformHandler.UpdateSSHKey).Methods("PATCH")
	protected.HandleFunc("/ssh-keys/{id}", platformHandler.DeleteSSHKey).Methods("DELETE")
	protected.HandleFunc("/vks/clusters", vksHandler.ListClusters).Methods("GET")
	protected.HandleFunc("/vks/clusters", vksHandler.CreateCluster).Methods("POST")
	protected.HandleFunc("/vks/clusters/{name}", vksHandler.GetCluster).Methods("GET")
	protected.HandleFunc("/vks/clusters/{name}/summary", vksHandler.GetClusterSummary).Methods("GET")
	protected.HandleFunc("/vks/clusters/{name}", vksHandler.DeleteCluster).Methods("DELETE")
	protected.HandleFunc("/vks/clusters/{name}", vksHandler.UpdateCluster).Methods("PATCH")
	protected.HandleFunc("/vms/{name}/ssh", platformHandler.GetVMSSH).Methods("GET")
	protected.HandleFunc("/vms/{name}/ssh", platformHandler.ExposeVMSSH).Methods("POST")
	protected.HandleFunc("/target-groups", platformHandler.ListTargetGroups).Methods("GET")
	protected.HandleFunc("/target-groups", platformHandler.CreateTargetGroup).Methods("POST")
	protected.HandleFunc("/target-groups/{id}", platformHandler.DeleteTargetGroup).Methods("DELETE")
	protected.HandleFunc("/target-groups/{id}/targets", platformHandler.RegisterLBTarget).Methods("POST")
	protected.HandleFunc("/target-groups/{id}/targets/{target_id}", platformHandler.DeregisterLBTarget).Methods("DELETE")
	protected.HandleFunc("/load-balancers", platformHandler.ListLoadBalancers).Methods("GET")
	protected.HandleFunc("/load-balancers", platformHandler.CreateLoadBalancer).Methods("POST")
	protected.HandleFunc("/load-balancers/{id}", platformHandler.DeleteLoadBalancer).Methods("DELETE")
	protected.HandleFunc("/load-balancers/{id}/listeners", platformHandler.CreateLBListener).Methods("POST")
	protected.HandleFunc("/load-balancers/{id}/listeners/{listener_id}", platformHandler.DeleteLBListener).Methods("DELETE")

	rootOnly := protected.NewRoute().Subrouter()
	rootOnly.Use(middleware.RequireRoot)
	rootOnly.HandleFunc("/nodes", platformHandler.ListNodes).Methods("GET")
	rootOnly.HandleFunc("/tenants", platformHandler.ListTenants).Methods("GET")
	rootOnly.HandleFunc("/tenants", platformHandler.CreateTenant).Methods("POST")
	rootOnly.HandleFunc("/tenants/{id}", platformHandler.DeleteTenant).Methods("DELETE")
	rootOnly.HandleFunc("/service-offerings", platformHandler.CreateServiceOffering).Methods("POST")
	rootOnly.HandleFunc("/service-offerings/{id}", platformHandler.UpdateServiceOffering).Methods("PATCH")
	rootOnly.HandleFunc("/service-offerings/{id}", platformHandler.DeleteServiceOffering).Methods("DELETE")

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)

	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			platformSvc.SyncAllVMStates(context.Background())
		}
	}()

	// Phase 2 (core#172): Instance CR SharedInformer → hub with full
	// power_state + phase semantics. Default on when store=kubernetes;
	// VF_INSTANCE_INFORMER=0 disables.
	_, kubernetesStore := repo.(*store.Kubernetes)
	var stopInformer context.CancelFunc
	if watch.InstanceInformerEnabled(kubernetesStore) && k8sMgr != nil && k8sMgr.Dynamic != nil {
		informerCtx, cancel := context.WithCancel(context.Background())
		stopInformer = cancel
		go func() {
			if err := watch.StartInstanceInformer(informerCtx, watch.Options{
				Dynamic: k8sMgr.Dynamic,
				Hub:     hub,
				Resolve: watch.TenantResolverFromStore(repo),
				Log:     log,
			}); err != nil && err != context.Canceled {
				log.Warn("instance informer stopped", zap.Error(err))
			}
		}()
		log.Info("instance informer enabled", zap.Bool("kubernetes_store", kubernetesStore))
	} else {
		log.Info("instance informer disabled",
			zap.Bool("kubernetes_store", kubernetesStore),
			zap.Bool("flag", watch.InstanceInformerEnabled(kubernetesStore)))
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatal("listen", zap.Error(err))
	}

	// gRPC spike (#135): cmux dual-stack on the same :8080 as REST.
	// Opt-in: set VIRTFOUNDRY_GRPC=1 to enable; default is HTTP-only.
	// Timeouts from #161 apply to HTTP-only, cmux HTTP, and fallback paths.
	grpcEnabled := os.Getenv("VIRTFOUNDRY_GRPC") == "1"
	srv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: serverReadHeaderTimeout,
		ReadTimeout:       serverReadTimeout,
		IdleTimeout:       serverIdleTimeout,
	}

	go func() {
		if !grpcEnabled {
			log.Info("server listening (HTTP only; gRPC spike disabled)", zap.String("addr", addr))
			if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
				log.Fatal("server error", zap.Error(err))
			}
			return
		}
		log.Info("server listening (HTTP+gRPC cmux)", zap.String("addr", addr))
		err := vfgrpc.ServeDualStack(vfgrpc.DualStackOptions{
			Listener: ln,
			HTTP:     srv,
			Auth: vfgrpc.AuthDeps{
				Auth: authSvc, Store: repo, Identity: identitySvc,
			},
			Backend:  platformSvc,
			Clusters: vksSvc,
			Hub:      hub,
			Log:      log,
		})
		if err != nil {
			log.Error("cmux dual-stack failed; falling back to HTTP-only", zap.Error(err))
			fallback, ferr := net.Listen("tcp", addr)
			if ferr != nil {
				log.Fatal("http fallback listen", zap.Error(ferr))
			}
			if serr := srv.Serve(fallback); serr != nil && serr != http.ErrServerClosed {
				log.Fatal("server error", zap.Error(serr))
			}
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	if stopInformer != nil {
		stopInformer()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
	_ = ln.Close()
	log.Info("shutdown complete")
}

func loadConfig() (*config.Config, string) {
	cfgPath := os.Getenv("CONFIG_PATH")
	if cfgPath == "" {
		cfgPath = config.DefaultConfigPath
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config %q: %v\n", cfgPath, err)
		os.Exit(1)
	}
	if v := os.Getenv("JWT_SECRET"); v != "" {
		cfg.Security.JWTSecret = v
	}
	config.ApplyISOImportEnv(cfg)
	config.ApplyContainerImageAllowlistEnv(cfg)
	config.ApplyAllowedOriginsEnv(cfg)
	if err := config.Validate(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "insecure configuration rejected: %v\n", err)
		os.Exit(1)
	}
	return cfg, cfg.Security.JWTSecret
}

func resolveRootPassword(repo store.Repository) (string, bool, error) {
	rootPass := os.Getenv("ROOT_PASSWORD")
	if rootPass != "" {
		if err := config.ValidateRootPassword(rootPass); err != nil {
			return "", false, err
		}
		return rootPass, false, nil
	}
	if config.AllowInsecureDefaults() {
		logger.Get().Warn("ROOT_PASSWORD not set; using known default because VF_ALLOW_INSECURE_DEFAULTS=1 (dev only)",
			zap.String("default_username", "root"))
		return branding.DefaultRootPassword, false, nil
	}
	if repo.HasRootUser() {
		return "", false, nil
	}
	generated, err := config.GenerateRootPassword()
	if err != nil {
		return "", false, err
	}
	return generated, true, nil
}

func healthHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"status":"ok","service":"virtfoundry-iaas","hypervisor":"kubevirt"}`))
}
