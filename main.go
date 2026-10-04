package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

//go:embed ui/*
var uiFS embed.FS

var (
	masterPassword string
	listenAddr     string
	rootDir        string
	trashDirPath   string
	maxUploadMB    int64
	forceDashboard bool
	forceServer    bool
)

func main() {
	cfg := loadConfig()

	flag.StringVar(&masterPassword, "password", "", "Master password for web access")
	flag.StringVar(&listenAddr, "addr", "", "Network address and listening port")
	flag.StringVar(&rootDir, "dir", "", "Root directory path where files are hosted")
	flag.StringVar(&trashDirPath, "trash-dir", "", "Trash directory path (default: <dir>/.trash)")
	flag.Int64Var(&maxUploadMB, "max-upload", 0, "Maximum upload size in megabytes")
	flag.BoolVar(&forceDashboard, "dashboard", false, "Open interactive terminal dashboard")
	flag.BoolVar(&forceServer, "server", false, "Run server directly in headless/daemon mode")
	flag.BoolVar(&forceInstall, "install", false, "Install or update CloudVault to system PATH")
	flag.BoolVar(&noInstall, "no-install", false, "Skip self-installation check")
	flag.Parse()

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
	if maxUploadMB > 0 {
		cfg.MaxUploadMB = maxUploadMB
	}

	// Launch interactive dashboard if requested, or if not forcing server and no CLI password was provided
	if forceDashboard || (!forceServer && !flagPasswordProvided) {
		checkAndPromptSelfInstall()
		runInteractiveDashboard(cfg)
		return
	}

	// Server mode
	masterPassword = cfg.MasterPassword
	listenAddr = cfg.ListenAddr
	rootDir = cfg.StorageDir
	trashDirPath = cfg.TrashDir
	maxUploadMB = cfg.MaxUploadMB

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

	// Setup HTTP routing
	mux := http.NewServeMux()

	// Public Auth endpoints
	mux.HandleFunc("/api/login", handleLogin)
	mux.HandleFunc("/api/logout", handleLogout)

	// Protected File System API dispatcher
	mux.Handle("/api/fs", authMiddleware(http.HandlerFunc(dispatchFSAPI)))
	mux.Handle("/api/fs/", authMiddleware(http.HandlerFunc(dispatchFSAPI)))

	// Desktop System Tray live control endpoint
	mux.HandleFunc("/api/system/tray", handleSystemTrayControl)

	// Direct raw file access endpoint (with byte range streaming)
	mux.Handle("/files/", authMiddleware(http.HandlerFunc(handleRawFile)))

	// Static UI assets from embedded filesystem
	uiRoot, err := fs.Sub(uiFS, "ui")
	if err != nil {
		log.Fatalf("Failed to locate embedded UI assets: %v", err)
	}
	mux.Handle("/", http.FileServer(http.FS(uiRoot)))

	cfg := loadConfig()
	ttlDays := cfg.TrashTTLDays
	if ttlDays <= 0 {
		ttlDays = 30
	}
	log.Printf("====================================================")
	log.Printf("  CloudVault File Manager is running!               ")
	log.Printf("  Address:    http://%s                             ", formatListenAddr(listenAddr))
	log.Printf("  Storage:    %s                                    ", rootDir)
	log.Printf("  Trash:      %s (%d-day TTL)                       ", trashDirPath, ttlDays)
	log.Printf("  Max Upload: %d MB                                 ", maxUploadMB)
	log.Printf("====================================================")

	// Initialize KDE Plasma system tray icon if enabled and supported
	if cfg.TrayEnabled {
		go startKDETray(listenAddr)
	}

	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		log.Fatalf("Server terminated: %v", err)
	}
}

func formatListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

func dispatchFSAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/fs")
	isGetOrHead := r.Method == http.MethodGet || r.Method == http.MethodHead

	if path == "" || path == "/" {
		if isGetOrHead {
			handleListDir(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}

	switch {
	case path == "/list" && isGetOrHead:
		handleListDir(w, r)
	case path == "/upload" && r.Method == http.MethodPost:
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
		handleTrashAPI(w, r)
	case (path == "/permanent" || path == "/delete"):
		handlePermanentDelete(w, r)
	case (path == "/abort-stream" || path == "/cancel-stream"):
		handleAbortStream(w, r)
	case path == "/raw" && isGetOrHead:
		handleRawFile(w, r)
	case path == "/thumbnail" && isGetOrHead:
		handleThumbnail(w, r)
	case path == "/properties" && isGetOrHead:
		handleProperties(w, r)
	case path == "/content":
		handleFileContent(w, r)
	case path == "/search" && isGetOrHead:
		handleSearch(w, r)
	case path == "/stats" && isGetOrHead:
		handleStats(w, r)
	default:
		http.NotFound(w, r)
	}
}

// handleSystemTrayControl dynamically toggles and synchronizes the KDE desktop system tray.
func handleSystemTrayControl(w http.ResponseWriter, r *http.Request) {
	isLoopback := false
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		ip := net.ParseIP(host)
		if ip != nil && ip.IsLoopback() {
			isLoopback = true
		}
	} else if r.RemoteAddr == "localhost" || r.RemoteAddr == "127.0.0.1" || r.RemoteAddr == "::1" {
		isLoopback = true
	}

	if !isLoopback && !hasValidSession(r) {
		http.Error(w, "Forbidden: loopback or authentication required", http.StatusForbidden)
		return
	}

	cfg := loadConfig()

	if r.Method == http.MethodPost {
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if r.Body != nil {
			_ = json.NewDecoder(r.Body).Decode(&req)
		}

		if req.Enabled != nil {
			cfg.TrayEnabled = *req.Enabled
			_ = saveConfig(cfg)
		}

		GlobalTrayManager.Sync(cfg.TrayEnabled, listenAddr)
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"success":      true,
		"tray_enabled": cfg.TrayEnabled,
		"active":       GlobalTrayManager.IsRunning(),
	})
}

