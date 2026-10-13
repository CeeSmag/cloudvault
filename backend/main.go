package main

import (
	"bufio"
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// uiFS holds the web UI. scripts/build.sh (or `npm run build` in frontend/)
// writes the production bundle to backend/ui/dist before `go build`.
//
//go:embed all:ui
var uiFS embed.FS

var (
	masterPassword   string
	listenAddr       string
	rootDir          string
	trashDirPath     string
	maxUploadMB      int64
	diskReserveMB    int64
	forceDashboard   bool
	legacyTUI        bool
	forceServer      bool
	forceDebug       bool
	forceTray        bool
	flagIgnoreOSJunk bool
)

func main() {
	cfg := loadConfig()

	flag.StringVar(&masterPassword, "password", "", "Master password for web access")
	flag.StringVar(&listenAddr, "addr", "", "Network address and listening port")
	flag.StringVar(&rootDir, "dir", "", "Root directory path where files are hosted")
	flag.StringVar(&trashDirPath, "trash-dir", "", "Trash directory path (default: <dir>/.trash)")
	flag.Int64Var(&maxUploadMB, "max-upload", -1, "Maximum upload size in megabytes (0 = unlimited, bounded by free space)")
	flag.Int64Var(&diskReserveMB, "disk-reserve", -1, "Free disk space never used by uploads, in megabytes (0 = no reserve)")
	flag.BoolVar(&forceDashboard, "dashboard", false, "Open interactive terminal dashboard")
	flag.BoolVar(&legacyTUI, "legacy-tui", false, "Open the previous terminal dashboard instead of the current one")
	flag.BoolVar(&forceServer, "server", false, "Run server directly in headless/daemon mode")
	flag.BoolVar(&forceDebug, "debug", false, "Enable verbose debug and diagnostic logging")
	flag.BoolVar(&forceInstall, "install", false, "Install or update CloudVault to system PATH")
	flag.BoolVar(&noInstall, "no-install", false, "Skip self-installation check")
	flag.BoolVar(&forceTray, "tray", false, "Show the server status icon in the desktop system tray")
	flag.BoolVar(&flagIgnoreOSJunk, "ignore-os-junk", false, "Filter out OS metadata junk files like Thumbs.db and .DS_Store")
	flag.Parse()

	if forceTray {
		runTray()
		return
	}

	// Handle explicit install flag
	if forceInstall {
		checkAndPromptSelfInstall()
		return
	}

	// Apply CLI overrides if specified
	flagPasswordProvided := masterPassword != ""
	if masterPassword != "" {
		cfg.MasterPassword = masterPassword
	}
	if listenAddr != "" {
		cfg.ListenAddr = listenAddr
	}
	if rootDir != "" {
		cfg.StorageDir = rootDir
	}
	if trashDirPath != "" {
		cfg.TrashDir = trashDirPath
	}
	// -1 means the flag was not passed; --max-upload 0 asks for unlimited,
	// and --disk-reserve 0 for no reserve.
	if maxUploadMB >= 0 {
		cfg.MaxUploadMB = maxUploadMB
	}
	if diskReserveMB >= 0 {
		cfg.DiskReserveMB = diskReserveMB
	}
	if forceDebug {
		cfg.Debug = true
	}
	if forceDebug || cfg.Debug {
		SetVerboseDebug(true)
	}
	if flagIgnoreOSJunk {
		cfg.IgnoreOSJunk = true
	}
	setIgnoreOSJunk(cfg.IgnoreOSJunk)

	// Launch interactive dashboard if requested, or if not forcing server and no CLI password was provided
	if forceDashboard || legacyTUI || (!forceServer && !flagPasswordProvided) {
		checkAndPromptSelfInstall()
		if err := ensureMasterPassword(cfg, bufio.NewReader(os.Stdin), os.Stdout); err != nil {
			fmt.Fprintf(os.Stderr, "Setup was not completed: %v.\nCloudVault needs a master password before it serves any files.\n", err)
			os.Exit(1)
		}
		launchChecks(cfg, os.Stdout)
		if useLegacyDashboard(legacyTUI, cfg) {
			runInteractiveDashboard(cfg)
		} else {
			runBubbleDashboard(cfg)
		}
		return
	}

	// Server mode
	masterPassword = cfg.MasterPassword
	listenAddr = cfg.ListenAddr
	rootDir = cfg.StorageDir
	trashDirPath = cfg.TrashDir
	maxUploadMB = cfg.MaxUploadMB
	diskReserveMB = cfg.DiskReserveMB

	if masterPassword == "" {
		fmt.Fprintln(os.Stderr, "Error: Master password is required.")
		fmt.Fprintln(os.Stderr, "Run './cloudvault' in an interactive terminal to configure it, or pass --password <PASSWORD>.")
		os.Exit(1)
	}

	runServer()
}

func runServer() {
	// Resolve absolute paths
	rootDir = resolveStorageDir(rootDir)

	if trashDirPath == "" {
		trashDirPath = filepath.Join(rootDir, ".trash")
	} else {
		trashDirPath = resolveStorageDir(trashDirPath)
	}

	// Create root directory
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		log.Fatalf("Failed to initialize root storage directory %s: %v", rootDir, err)
	}

	// Create trash directory
	if err := os.MkdirAll(trashDirPath, 0755); err != nil {
		log.Fatalf("Failed to initialize trash directory %s: %v", trashDirPath, err)
	}

	// Initialize cryptographic session secret
	initAuth()

	// Start 30-day trash cleanup background worker
	startTrashCleanerBackgroundWorker()
	// Start stale upload spool reaper (every 5 minutes, 30m TTL for orphaned spools)
	startUploadSpoolReaper()

	mux := newRouter()

	cfg := loadConfig()
	if flagIgnoreOSJunk {
		cfg.IgnoreOSJunk = true
	}
	setIgnoreOSJunk(cfg.IgnoreOSJunk)
	ttlDays := cfg.TrashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	log.Printf("====================================================")
	log.Printf("  CloudVault File Manager is running!               ")
	log.Printf("  Address:    http://%s                             ", formatListenAddr(listenAddr))
	log.Printf("  Storage:    %s                                    ", rootDir)
	log.Printf("  Trash:      %s (%d-day TTL)                       ", trashDirPath, ttlDays)
	log.Printf("  Max Upload: %s                                    ", describeUploadLimit())
	log.Printf("  Debug Mode: %v                                    ", IsVerboseDebug())
	log.Printf("====================================================")

	LogInfo("SYSTEM", "CloudVault server started on http://%s (Storage: %s, Debug: %v)", formatListenAddr(listenAddr), rootDir, IsVerboseDebug())

	handler := newHTTPHandler(mux)
	setGlobalServerHandler(handler)

	// Initialize embedded Tailscale in-process node if configured
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		if err := startEmbeddedTailscale(handler, cfg); err != nil {
			LogWarn("TSNET", "Could not start embedded Tailscale: %v", err)
		} else {
			LogInfo("TSNET", "Embedded Tailscale initialized (Hostname: '%s', HTTPS: %v)", cfg.TailscaleHostname, cfg.TailscaleHTTPS)
		}
	}

	srv := newHTTPServer(listenAddr, handler)

	// On SIGTERM / Ctrl+C: stop accepting connections, let running requests
	// finish (up to shutdownTimeout), then stop the embedded tsnet node.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	done := make(chan struct{})
	go func() {
		<-sigChan
		LogInfo("SYSTEM", "Shutting down CloudVault server...")
		shutdownServer(srv)
		close(done)
	}()

	ln, err := listenTCPWithKeepAlive(listenAddr, 15*time.Second)
	if err != nil {
		log.Fatalf("Server failed to bind %s: %v", listenAddr, err)
	}
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("Server terminated: %v", err)
	}
	<-done
}

func listenTCPWithKeepAlive(addr string, keepAlive time.Duration) (net.Listener, error) {
	lc := net.ListenConfig{
		KeepAlive: keepAlive,
	}
	ln, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return nil, err
	}
	return newKeepAliveListener(ln, keepAlive), nil
}

const shutdownTimeout = 5 * time.Second

// newHTTPServer returns the server with connection timeouts. There is no
// ReadTimeout or WriteTimeout: they would cut long uploads and video streams.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

// shutdownServer stops srv gracefully, then the embedded Tailscale node.
func shutdownServer(srv *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		LogWarn("SYSTEM", "Requests still running after %s were cut off: %v", shutdownTimeout, err)
	}
	stopEmbeddedTailscale()
}

// newRouter declares every route. Methods are enforced per route, the file
// API requires a session, and /api/system/* is additionally local-only.
func newRouter() *http.ServeMux {
	mux := http.NewServeMux()

	// Public auth endpoints
	mux.HandleFunc("/api/login", allowMethods(handleLogin, http.MethodPost))
	mux.HandleFunc("/api/logout", allowMethods(handleLogout, http.MethodPost))
	// Public identity check for clients: "is this a CloudVault server?"
	mux.HandleFunc("/api/ping", allowMethods(handlePing, http.MethodGet, http.MethodHead))
	mux.Handle("/api/session", authMiddleware(allowMethods(handleSession, http.MethodGet, http.MethodHead)))

	// Protected file system API dispatcher (methods enforced per route)
	mux.Handle("/api/fs", authMiddleware(http.HandlerFunc(dispatchFSAPI)))
	mux.Handle("/api/fs/", authMiddleware(http.HandlerFunc(dispatchFSAPI)))

	// System diagnostics, logs, debug toggle and Tailscale control: used by the
	// terminal dashboard on this machine only, never exposed remotely.
	system := func(h http.HandlerFunc) http.Handler { return localOnly(authMiddleware(h)) }
	mux.Handle("/api/system/health", system(allowMethods(handleSystemHealth, http.MethodGet, http.MethodHead)))
	mux.Handle("/api/system/debug", system(allowMethods(handleSystemDebug, http.MethodGet, http.MethodHead, http.MethodPost)))
	mux.Handle("/api/system/logs", system(allowMethods(handleSystemLogs, http.MethodGet, http.MethodHead)))
	mux.Handle("/api/system/logs/clear", system(allowMethods(handleSystemLogsClear, http.MethodPost)))
	mux.Handle("/api/system/tailscale", system(allowMethods(handleSystemTailscale, http.MethodGet, http.MethodHead, http.MethodPost)))
	mux.Handle("/api/system/tailscale/login", system(allowMethods(handleTailscaleLogin, http.MethodPost)))
	mux.Handle("/api/system/reset", system(allowMethods(handleSystemReset, http.MethodPost)))

	// WebDAV for the VaultDrive apps and any other WebDAV client. It takes the
	// master password, as HTTP Basic or in the JSON API's own headers.
	dav := newDAVHandler()
	mux.Handle(davPrefix, dav)
	mux.Handle(davPrefix+"/", dav)

	// Direct raw file access endpoint (with byte range streaming)
	mux.Handle("/files/", authMiddleware(allowMethods(handleRawFile, http.MethodGet, http.MethodHead)))

	// Unknown API paths are JSON 404s, not the SPA shell.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "Not found")
	})

	// Static UI assets from the embedded filesystem (no directory listings)
	uiRoot, err := fs.Sub(uiFS, "ui/dist")
	if err == nil {
		_, err = fs.Stat(uiRoot, "index.html")
	}
	if err != nil {
		LogWarn("SYSTEM", "Web UI is not built into this binary; run scripts/build.sh")
		uiRoot, _ = fs.Sub(uiFS, "ui/fallback")
	}
	mux.Handle("/", spaHandler(uiRoot))
	return mux
}

// newHTTPHandler wraps the router with the hardening middleware chain.
func newHTTPHandler(mux http.Handler) http.Handler {
	return requestIDMiddleware(securityHeadersMiddleware(debugLoggingMiddleware(
		recoverMiddleware(sameOriginWritesMiddleware(mux)))))
}

func formatListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

// dialListenAddr is the address the dashboard uses to reach the local
// service: a wildcard listen address (0.0.0.0, ::, ":port") is dialled on
// 127.0.0.1, so the service sees a direct local request.
func dialListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return formatListenAddr(addr)
	}
	switch host {
	case "", "0.0.0.0", "::", "localhost":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func dispatchFSAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/fs")
	isGetOrHead := r.Method == http.MethodGet || r.Method == http.MethodHead

	if path == "" || path == "/" {
		if isGetOrHead {
			handleListDir(w, r)
			return
		}
		writeError(w, r, http.StatusNotFound, "Not found")
		return
	}

	switch {
	case path == "/list" && isGetOrHead:
		handleListDir(w, r)
	case (path == "/upload" || path == "/upload/abort") && (r.Method == http.MethodDelete || (r.Method == http.MethodPost && path == "/upload/abort")):
		handleUploadAbort(w, r)
	case (path == "/upload/status" || path == "/upload/resume") && isGetOrHead:
		handleUploadStatus(w, r)
	case path == "/upload" && r.Method == http.MethodHead:
		handleUploadStatus(w, r)
	case (path == "/upload" || path == "/upload/resume") && r.Method == http.MethodPost:
		handleUpload(w, r)
	case (path == "/new" || path == "/mkdir") && r.Method == http.MethodPost:
		handleNewItem(w, r)
	case path == "/rename" && r.Method == http.MethodPost:
		handleRename(w, r)
	case path == "/copy" && r.Method == http.MethodPost:
		handleCopy(w, r)
	case path == "/cut" && r.Method == http.MethodPost:
		handleCut(w, r)
	case strings.HasPrefix(path, "/trash"):
		allowMethods(handleTrashAPI, http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete)(w, r)
	case (path == "/permanent" || path == "/delete"):
		allowMethods(handlePermanentDelete, http.MethodPost, http.MethodDelete)(w, r)
	case (path == "/abort-stream" || path == "/cancel-stream"):
		allowMethods(handleAbortStream, http.MethodPost, http.MethodDelete)(w, r)
	case (path == "/download" || path == "/archive") && isGetOrHead:
		handleDownloadArchive(w, r)
	case path == "/raw" && isGetOrHead:
		handleRawFile(w, r)
	case path == "/thumbnail" && isGetOrHead:
		handleThumbnail(w, r)
	case (path == "/touch" || path == "/times") && r.Method == http.MethodPost:
		handleSetTimes(w, r)
	case path == "/properties" && isGetOrHead:
		handleProperties(w, r)
	case path == "/content":
		allowMethods(handleFileContent, http.MethodGet, http.MethodPost)(w, r)
	case (path == "/video/stream" || path == "/stream") && isGetOrHead:
		handleVideoStream(w, r)
	case (path == "/video/info" || path == "/video-info") && isGetOrHead:
		handleVideoInfo(w, r)
	case (path == "/video/optimize" || path == "/video-optimize"):
		if isGetOrHead {
			handleVideoOptimizeStatus(w, r)
		} else if r.Method == http.MethodPost {
			handleVideoOptimize(w, r)
		} else if r.Method == http.MethodDelete {
			handleVideoOptimizeCancel(w, r)
		} else {
			writeError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
		}
	case path == "/search" && isGetOrHead:
		handleSearch(w, r)
	case path == "/stats" && isGetOrHead:
		handleStats(w, r)
	default:
		writeError(w, r, http.StatusNotFound, "Not found")
	}
}

// useLegacyDashboard reports whether to open the previous terminal dashboard
// instead of the current one: --legacy-tui asks for it once, legacy_tui in the
// config asks for it every time.
func useLegacyDashboard(flagSet bool, cfg *Config) bool {
	return flagSet || (cfg != nil && cfg.LegacyTUI)
}
