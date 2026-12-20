package api

import (
	"errors"
	"mime"
	"net/http"
	"os"
	"path/filepath"

	"cloudvault/internal/storage"
)

func (s *Server) handleRawFile(w http.ResponseWriter, r *http.Request) {
	file, fullPath, ok := s.openRawFile(w, r)
	if !ok {
		return
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		ServerError(w, r, "Failed to read file", err)
		return
	}
	if info.IsDir() {
		WriteError(w, r, http.StatusBadRequest, "Cannot download directory directly")
		return
	}

	name := filepath.Base(fullPath)
	writeRawFileHeaders(w, r, fullPath, name, info)
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) openRawFile(w http.ResponseWriter, r *http.Request) (*os.File, string, bool) {
	relPath := rawRelPath(r)
	if id := queryID(r); id != "" {
		return s.openRawFileByID(w, r, relPath, id)
	}
	file, fullPath, err := s.storage.Open(relPath)
	if err != nil {
		writeRawOpenError(w, r, err)
		return nil, "", false
	}
	return file, fullPath, true
}

func rawRelPath(r *http.Request) string {
	if relPath := r.URL.Query().Get("path"); relPath != "" {
		return relPath
	}
	relPath := r.URL.Path
	if len(relPath) >= 6 && relPath[:6] == "/files" {
		return relPath[6:]
	}
	if len(relPath) >= 11 && relPath[:11] == "/api/fs/raw" {
		return relPath[11:]
	}
	return relPath
}

func (s *Server) openRawFileByID(w http.ResponseWriter, r *http.Request, relPath, id string) (*os.File, string, bool) {
	hasPath := r.URL.Query().Get("path") != "" || (relPath != "" && relPath != "/")
	if pathAndID(w, r, hasPath, id) || !s.checkIDs(w, r, id) {
		return nil, "", false
	}
	var (
		fullPath string
		file     *os.File
	)
	err := s.storage.WithItem(id, func(_, full string) error {
		f, oerr := s.storage.OpenFull(full)
		if oerr != nil {
			return oerr
		}
		fullPath, file = full, f
		return nil
	})
	if err != nil {
		if isNotFound(err) && !errors.Is(err, storage.ErrNotFound) {
			err = storage.ErrIDStale
		}
		WriteFSError(w, r, err, "File not found")
		return nil, "", false
	}
	return file, fullPath, true
}

func writeRawOpenError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, storage.ErrInvalidPath):
		WriteError(w, r, http.StatusBadRequest, "Invalid path")
	case os.IsNotExist(err) || errors.Is(err, storage.ErrNotFound):
		WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
	default:
		ServerError(w, r, "Failed to open file", err)
	}
}

func writeRawFileHeaders(w http.ResponseWriter, r *http.Request, fullPath, name string, info os.FileInfo) {
	w.Header().Set("Content-Type", storage.ResolveMimeType(name))
	w.Header().Set("Content-Security-Policy", RawFileCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.URL.Query().Get("download") == "true" {
		if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
			w.Header().Set("Content-Disposition", disp)
		}
	}

	w.Header().Set("ETag", storage.FileETag(info))
	if rec := storage.RecordedChecksum(fullPath, info); rec.SHA256 != "" {
		w.Header().Set("X-Checksum-Sha256", rec.SHA256)
		w.Header().Set("Repr-Digest", storage.ReprDigest(rec.SHA256))
		if rec.Damaged {
			w.Header().Set("X-CloudVault-Damaged", "1")
		}
	}
}
