package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed ui/*
var uiFS embed.FS

var (
	masterPassword string
	listenAddr     string
	rootDir        string
	sessionSecret  []byte
)

func init() {
	sessionSecret = make([]byte, 32)
	rand.Read(sessionSecret)
}

func main() {
	flag.StringVar(&masterPassword, "password", "", "Master password for web access")
	flag.StringVar(&listenAddr, "addr", ":8080", "Network address and listening port")
	flag.StringVar(&rootDir, "dir", "./storage", "Root directory path where files are hosted")
	flag.Parse()

	if masterPassword == "" {
		log.Fatal("Error: --password flag is required.")
	}

	// Ensure root and trash dirs exist
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		log.Fatalf("Failed to create root dir: %v", err)
	}
	trashDir := filepath.Join(rootDir, ".trash")
	if err := os.MkdirAll(trashDir, 0755); err != nil {
		log.Fatalf("Failed to create trash dir: %v", err)
	}

	// Start trash cleanup cron
	go runTrashCleanupCron(trashDir)

	mux := http.NewServeMux()

	// API routes
	mux.HandleFunc("/api/login", handleLogin)
	mux.Handle("/api/", authMiddleware(http.HandlerFunc(handleAPI)))
	mux.Handle("/files/", authMiddleware(http.HandlerFunc(handleFiles)))

	// Static UI
	uiRoot, _ := fs.Sub(uiFS, "ui")
	mux.Handle("/", http.FileServer(http.FS(uiRoot)))

	log.Printf("CloudVault started on %s serving %s\n", listenAddr, rootDir)
	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}

// --- Auth ---

func createSessionToken() string {
	expires := time.Now().Add(24 * time.Hour).Unix()
	msg := fmt.Sprintf("session:%d", expires)
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(msg))
	sig := mac.Sum(nil)
	return base64.URLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%x", msg, sig)))
}

func verifySessionToken(token string) bool {
	parts := strings.SplitN(token, "|", 2)
	if len(parts) != 2 {
		return false
	}
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(parts[0]))
	expectedSig := fmt.Sprintf("%x", mac.Sum(nil))
	if parts[1] != expectedSig {
		return false
	}
	var expires int64
	fmt.Sscanf(parts[0], "session:%d", &expires)
	return time.Now().Unix() <= expires
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct{ Password string `json:"password"` }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	if req.Password != masterPassword {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	token := createSessionToken()
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400,
	})
	w.WriteHeader(http.StatusOK)
}

func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("cv_session")
		if err != nil || !verifySessionToken(cookie.Value) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- API Routing ---

func handleAPI(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/fs") {
		handleFS(w, r)
		return
	}
	http.NotFound(w, r)
}

// Ensure safe paths
func safePath(p string) (string, error) {
	clean := filepath.Clean(p)
	if strings.Contains(clean, "..") {
		return "", fmt.Errorf("invalid path")
	}
	full := filepath.Join(rootDir, clean)
	if !strings.HasPrefix(full, filepath.Clean(rootDir)) {
		return "", fmt.Errorf("path escapes root")
	}
	return full, nil
}

type FileInfo struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"isDir"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"modTime"`
}

func handleFS(w http.ResponseWriter, r *http.Request) {
	endpoint := strings.TrimPrefix(r.URL.Path, "/api/fs")
	if endpoint == "" || endpoint == "/" {
		if r.Method == http.MethodGet {
			listDir(w, r)
			return
		}
	} else if endpoint == "/mkdir" && r.Method == http.MethodPost {
		createDir(w, r)
	} else if endpoint == "/upload" && r.Method == http.MethodPost {
		uploadFile(w, r)
	} else if endpoint == "/rename" && r.Method == http.MethodPost {
		renameFile(w, r)
	} else if endpoint == "/copy" && r.Method == http.MethodPost {
		copyItem(w, r)
	} else if endpoint == "/cut" && r.Method == http.MethodPost {
		renameFile(w, r) // cut is essentially rename/move
	} else if endpoint == "/trash" && r.Method == http.MethodPost {
		trashFile(w, r)
	} else if endpoint == "/delete" && r.Method == http.MethodPost {
		deleteFile(w, r)
	} else if endpoint == "/properties" && r.Method == http.MethodGet {
		getFileProps(w, r)
	} else {
		http.NotFound(w, r)
	}
}

func listDir(w http.ResponseWriter, r *http.Request) {
	p, err := safePath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	
	entries, err := os.ReadDir(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var res []FileInfo
	for _, e := range entries {
		// hide .trash
		if e.Name() == ".trash" && p == filepath.Clean(rootDir) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		res = append(res, FileInfo{
			Name:    e.Name(),
			IsDir:   e.IsDir(),
			Size:    info.Size(),
			ModTime: info.ModTime().UnixMilli(),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func createDir(w http.ResponseWriter, r *http.Request) {
	var req struct{ Path string `json:"path"` }
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	p, err := safePath(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.Mkdir(p, 0755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func uploadFile(w http.ResponseWriter, r *http.Request) {
	err := r.ParseMultipartForm(100 << 20) // 100MB max in memory
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	targetPath := r.FormValue("path")
	if targetPath == "" {
		targetPath = "/"
	}
	destDir, err := safePath(targetPath)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	files := r.MultipartForm.File["files"]
	mtimes := r.MultipartForm.Value["mtimes"]
	
	for i, fileHeader := range files {
		file, err := fileHeader.Open()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		defer file.Close()

		destFile := filepath.Join(destDir, fileHeader.Filename)
		out, err := os.Create(destFile)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		if _, err := io.Copy(out, file); err != nil {
			out.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		out.Close()

		if i < len(mtimes) {
			var ts int64
			if _, err := fmt.Sscanf(mtimes[i], "%d", &ts); err == nil {
				mtime := time.UnixMilli(ts)
				os.Chtimes(destFile, mtime, mtime)
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

func renameFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  string `json:"src"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	srcP, err := safePath(req.Src)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	destP, err := safePath(req.Dest)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.Rename(srcP, destP); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func copyItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Src  string `json:"src"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	srcP, err := safePath(req.Src)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	destP, err := safePath(req.Dest)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = filepath.Walk(srcP, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcP, path)
		if err != nil {
			return err
		}
		d := filepath.Join(destP, rel)
		
		if info.IsDir() {
			return os.MkdirAll(d, info.Mode())
		}
		
		srcF, err := os.Open(path)
		if err != nil { return err }
		defer srcF.Close()
		
		dstF, err := os.OpenFile(d, os.O_CREATE|os.O_WRONLY, info.Mode())
		if err != nil { return err }
		defer dstF.Close()
		
		if _, err := io.Copy(dstF, srcF); err != nil { return err }
		
		// preserve times
		os.Chtimes(d, info.ModTime(), info.ModTime())
		return nil
	})
	
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func trashFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	p, err := safePath(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	
	trashDir := filepath.Join(rootDir, ".trash")
	fileName := filepath.Base(p)
	trashId := fmt.Sprintf("%d_%s", time.Now().Unix(), fileName)
	dest := filepath.Join(trashDir, trashId)
	
	if err := os.Rename(p, dest); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	
	// Create manifest
	manifest := filepath.Join(trashDir, trashId+".json")
	data := map[string]interface{}{
		"originalPath": req.Path,
		"deletedAt":    time.Now().Unix(),
	}
	b, _ := json.Marshal(data)
	os.WriteFile(manifest, b, 0644)
	
	w.WriteHeader(http.StatusOK)
}

func deleteFile(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	p, err := safePath(req.Path)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := os.RemoveAll(p); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func getFileProps(w http.ResponseWriter, r *http.Request) {
	p, err := safePath(r.URL.Query().Get("path"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	info, err := os.Stat(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	
	res := map[string]interface{}{
		"name":        info.Name(),
		"isDir":       info.IsDir(),
		"size":        info.Size(),
		"modTime":     info.ModTime().UnixMilli(),
		"createTime":  info.ModTime().UnixMilli(), // POSIX doesn't strictly have birth time in all OS, using mod
		"permissions": info.Mode().String(),
		"path":        r.URL.Query().Get("path"),
	}
	
	if !info.IsDir() {
		ext := filepath.Ext(info.Name())
		res["mimeType"] = mime.TypeByExtension(ext)
	} else {
		entries, _ := os.ReadDir(p)
		res["itemCount"] = len(entries)
	}
	
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

func handleFiles(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/files")
	fullPath, err := safePath(path)
	if err != nil {
		http.Error(w, "Invalid path", http.StatusBadRequest)
		return
	}
	http.ServeFile(w, r, fullPath)
}

// --- Trash Cleanup Cron ---
func runTrashCleanupCron(trashDir string) {
	ticker := time.NewTicker(1 * time.Hour)
	for {
		<-ticker.C
		entries, err := os.ReadDir(trashDir)
		if err != nil {
			continue
		}
		now := time.Now().Unix()
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".json") {
				manifestPath := filepath.Join(trashDir, e.Name())
				b, err := os.ReadFile(manifestPath)
				if err != nil { continue }
				
				var data map[string]interface{}
				if err := json.Unmarshal(b, &data); err != nil { continue }
				
				if deletedAt, ok := data["deletedAt"].(float64); ok {
					if now-int64(deletedAt) > 30*24*60*60 {
						// > 30 days
						targetName := strings.TrimSuffix(e.Name(), ".json")
						os.RemoveAll(filepath.Join(trashDir, targetName))
						os.Remove(manifestPath)
					}
				}
			}
		}
	}
}
