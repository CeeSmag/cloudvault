package api

import (
	"errors"
	"io/fs"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/idempotency"
	"cloudvault/internal/media"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

type ServerOptions struct {
	Storage     *storage.Storage
	AuthManager *auth.Manager
	Tailscale   *tailscale.Manager
	HLS         *media.HLSManager
	Thumbs      *media.Thumbnailer
	Config      *config.Config
	UIFS        fs.FS
	OnReset     func() error
	// OnUpdateConfig applies a change to the saved settings (see
	// config.Update): only the fields the change sets, never the whole
	// copy the server started with.
	OnUpdateConfig func(func(*config.Config)) error
}

type Server struct {
	storage        *storage.Storage
	authMgr        *auth.Manager
	tailscale      *tailscale.Manager
	hls            *media.HLSManager
	thumbs         *media.Thumbnailer
	cfgMu          sync.Mutex
	cfg            atomic.Pointer[config.Config]
	locked         atomic.Bool
	startTime      time.Time
	uiFS           fs.FS
	routesHandler  http.Handler
	onReset        func() error
	onUpdateConfig func(func(*config.Config)) error
	idem           *idempotency.Store
	// idemBeforeRun, set by tests only, runs just before an idempotent request.
	idemBeforeRun func()
}

// NewServer initializes a new Server instance.
func NewServer(opts ServerOptions) (*Server, error) {
	if opts.Storage == nil {
		return nil, errors.New("storage is required")
	}
	if opts.AuthManager == nil {
		return nil, errors.New("auth manager is required")
	}
	cfg := opts.Config
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	hlsMgr := opts.HLS
	if hlsMgr == nil {
		hlsMgr = media.NewHLSManager(media.HLSOptions{
			RegisterStream: diag.GlobalStreamTracker.RegisterStream,
			LogWarn:        func(f string, a ...any) { diag.LogWarn("VIDEO", f, a...) },
			LogError:       func(err error, f string, a ...any) { diag.LogError("VIDEO", err, f, a...) },
			LogDebug: func(f string, a ...any) {
				if diag.IsVerboseDebug() {
					diag.LogDebug("VIDEO", f, a...)
				}
			},
		})
	}
	thumbs := opts.Thumbs
	if thumbs == nil {
		thumbs = media.NewThumbnailer(0)
	}

	idemStore := idempotency.NewStore(idempotency.Options{
		SyncDir: storage.SyncDir,
		LogInfo: func(f string, a ...any) { diag.LogInfo("SYSTEM", f, a...) },
		LogWarn: func(f string, a ...any) { diag.LogWarn("SYSTEM", f, a...) },
		LogDebug: func(f string, a ...any) {
			if diag.IsVerboseDebug() {
				diag.LogDebug("SYSTEM", f, a...)
			}
		},
	})

	cfgCopy := *cfg
	s := &Server{
		storage:        opts.Storage,
		authMgr:        opts.AuthManager,
		tailscale:      opts.Tailscale,
		hls:            hlsMgr,
		thumbs:         thumbs,
		idem:           idemStore,
		startTime:      time.Now(),
		uiFS:           opts.UIFS,
		onReset:        opts.OnReset,
		onUpdateConfig: opts.OnUpdateConfig,
	}
	s.cfg.Store(&cfgCopy)

	// Answers of requests with an Idempotency-Key survive a restart. Without the
	// file they are kept in memory only and the feature is not announced.
	if err := s.OpenIdempotency(); err != nil {
		diag.LogWarn("SYSTEM", "Idempotency answers are memory-only this run: %v", err)
	}

	return s, nil
}

// Routes builds the hardened HTTP router for CloudVault.
func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Public auth endpoints
	mux.HandleFunc("/api/login", AllowMethods(s.handleLogin, http.MethodPost))
	mux.HandleFunc("/api/logout", AllowMethods(s.handleLogout, http.MethodPost))
	mux.HandleFunc("/api/ping", AllowMethods(s.handlePing, http.MethodGet, http.MethodHead))
	mux.Handle("/api/session", s.AuthMiddleware(AllowMethods(s.handleSession, http.MethodGet, http.MethodHead)))

	// Protected file system API sub-router
	fsHandler := s.AuthMiddleware(s.buildFSHandler())
	mux.Handle("/api/fs", fsHandler)
	mux.Handle("/api/fs/", fsHandler)

	// System diagnostics, logs, debug toggle and Tailscale control
	s.registerSystemRoutes(mux)

	// /dav/ was the WebDAV mount (removed 2026-10-19); old clients get a clear answer.
	mux.HandleFunc("/dav/", goneDAV)
	mux.HandleFunc("/dav", goneDAV)

	// Direct raw file access endpoint (with byte range streaming)
	mux.Handle("/files/", s.AuthMiddleware(AllowMethods(s.handleRawFile, http.MethodGet, http.MethodHead)))

	// Unknown API paths are JSON 404s, not the SPA shell
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, http.StatusNotFound, "Not found")
	})

	// Static UI assets from the embedded filesystem
	var uiRoot fs.FS
	if s.uiFS != nil {
		var err error
		uiRoot, err = fs.Sub(s.uiFS, "ui/dist")
		if err == nil {
			_, err = fs.Stat(uiRoot, "index.html")
		}
		if err != nil {
			diag.LogWarn("SYSTEM", "Web UI is not built into this binary; run scripts/build.sh")
			uiRoot, _ = fs.Sub(s.uiFS, "ui/fallback")
		}
	}
	mux.Handle("/", SPAHandler(uiRoot, func() bool { return s.configSnapshot().WebappEnabled }))

	handler := wrapMiddleware(mux)

	s.routesHandler = handler
	return handler
}

// ControlRoutes returns an HTTP handler restricted to local control-plane
// endpoints (/api/ping, /api/system/*, and /api/fs/trash) for the Unix domain
// socket listener. Both SO_PEERCRED UID verification and HMAC Bearer auth apply.
func (s *Server) ControlRoutes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", AllowMethods(s.handlePing, http.MethodGet, http.MethodHead))
	s.registerSystemRoutes(mux)
	mux.Handle("/api/fs/trash", s.LocalOnly(s.AuthMiddleware(AllowMethods(
		s.idempotent(s.handleTrashAPI), http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete,
	))))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, http.StatusNotFound, "Not found")
	})
	return wrapMiddleware(mux)
}

func (s *Server) registerSystemRoutes(mux *http.ServeMux) {
	system := func(h http.HandlerFunc) http.Handler { return s.LocalOnly(s.AuthMiddleware(h)) }
	mux.Handle("/api/system/health", system(AllowMethods(s.handleSystemHealth, http.MethodGet, http.MethodHead)))
	mux.Handle("/api/system/debug", system(AllowMethods(s.handleSystemDebug, http.MethodGet, http.MethodHead, http.MethodPost)))
	mux.Handle("/api/system/logs", system(AllowMethods(s.handleSystemLogs, http.MethodGet, http.MethodHead)))
	mux.Handle("/api/system/settings", system(AllowMethods(s.handleSystemSettings, http.MethodGet, http.MethodHead, http.MethodPost)))
	mux.Handle("/api/system/logs/clear", system(AllowMethods(s.handleSystemLogsClear, http.MethodPost)))
	mux.Handle("/api/system/tailscale", system(AllowMethods(s.handleSystemTailscale, http.MethodGet, http.MethodHead, http.MethodPost)))
	mux.Handle("/api/system/tailscale/login", system(AllowMethods(s.handleTailscaleLogin, http.MethodPost)))
	mux.Handle("/api/system/reset", system(AllowMethods(s.handleSystemReset, http.MethodPost)))
}

func wrapMiddleware(mux http.Handler) http.Handler {
	return RequestIDMiddleware(SecurityHeadersMiddleware(DebugLoggingMiddleware(
		RecoverMiddleware(SameOriginWritesMiddleware(mux)))))
}

// config returns a read-only immutable snapshot of the active server configuration
// without locks or heap allocations.
func (s *Server) configSnapshot() *config.Config {
	if cur := s.cfg.Load(); cur != nil {
		return cur
	}
	return config.DefaultConfig()
}

// updateConfig applies mut to the settings the server runs with and to the
// saved file. The file gets only mut's changes: a setting the dashboard saved
// while the server keeps its older copy (waiting for a restart) stays saved.
func (s *Server) updateConfig(mut func(*config.Config)) error {
	s.cfgMu.Lock()
	cur := s.cfg.Load()
	var cp config.Config
	if cur != nil {
		cp = *cur
	} else {
		cp = *config.DefaultConfig()
	}
	mut(&cp)
	s.cfg.Store(&cp)
	s.cfgMu.Unlock()
	if s.onUpdateConfig != nil {
		return s.onUpdateConfig(mut)
	}
	return nil
}

func (s *Server) masterPassword() string {
	if cur := s.cfg.Load(); cur != nil {
		return cur.MasterPassword
	}
	return ""
}

func (s *Server) isLocked() bool {
	return s.locked.Load()
}

// ReloadConfig applies hot-reloadable configuration fields (triggered by
// SIGHUP) without dropping active HTTP connections or uploads. It returns the
// names of any fields that changed on disk but require a full service restart.
func (s *Server) ReloadConfig(fresh *config.Config) []string {
	if fresh == nil {
		return nil
	}
	s.cfgMu.Lock()
	cur := s.cfg.Load()
	var cp config.Config
	if cur != nil {
		cp = *cur
	} else {
		cp = *config.DefaultConfig()
	}

	var restartNeeded []string
	if fresh.ListenAddr != "" && fresh.ListenAddr != cp.ListenAddr {
		restartNeeded = append(restartNeeded, "listen_addr")
	}
	if fresh.StorageDir != "" && config.ResolveStorageDir(fresh.StorageDir) != config.ResolveStorageDir(cp.StorageDir) {
		restartNeeded = append(restartNeeded, "storage_dir")
	}
	if fresh.MasterPassword != "" {
		cp.MasterPassword = fresh.MasterPassword
	}
	cp.Debug = fresh.Debug
	cp.StorageLimitMB = fresh.StorageLimitMB
	cp.DiskReserveMB = fresh.DiskReserveMB
	cp.TrashTTLDays = fresh.TrashTTLDays
	cp.IgnoreOSJunk = fresh.IgnoreOSJunk
	cp.WebappEnabled = fresh.WebappEnabled
	cp.HardwareAccel = fresh.HardwareAccel
	cp.UploadWorkers = fresh.UploadWorkers
	cp.UploadWorkersMode = fresh.UploadWorkersMode
	cp.RescanMinutes = fresh.RescanMinutes
	s.cfg.Store(&cp)
	s.cfgMu.Unlock()

	diag.SetVerboseDebug(cp.Debug)
	if s.storage != nil {
		s.storage.SetIgnoreOSJunk(cp.IgnoreOSJunk)
		s.storage.SetQuotaLimits(cp.StorageLimitMB, cp.DiskReserveMB)
	}
	return restartNeeded
}

// goneDAV answers the removed WebDAV mount with a JSON 404, not the web app.
func goneDAV(w http.ResponseWriter, r *http.Request) {
	WriteErrorCode(w, r, http.StatusNotFound, "WebDAV was removed from CloudVault; use the JSON API under /api/fs", "not_found")
}
