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
	relPath := r.URL.Query().Get("path")
	if relPath == "" {
		relPath = r.URL.Path
		if len(relPath) >= 6 && relPath[:6] == "/files" {
			relPath = relPath[6:]
		} else if len(relPath) >= 11 && relPath[:11] == "/api/fs/raw" {
			relPath = relPath[11:]
		}
	}

	var (
		fullPath string
		file     *os.File
	)
	if id := queryID(r); id != "" {
		// Named by id (`ops-by-id`): the path is found and the file opened under
		// the namespace lock, so a rename cannot slip in between.
		if pathAndID(w, r, r.URL.Query().Get("path") != "" || (relPath != "" && relPath != "/"), id) || !s.checkIDs(w, r, id) {
			return
		}
		err := s.storage.WithItem(id, func(_, full string) error {
			f, err := s.storage.OpenFull(full)
			if err != nil {
				return err
			}
			fullPath, file = full, f
			return nil
		})
		if err != nil {
			if isNotFound(err) && !errors.Is(err, storage.ErrNotFound) {
				// the disk lost the file while the lookup was running: the row is stale
				err = storage.ErrIDStale
			}
			WriteFSError(w, r, err, "File not found")
			return
		}
	} else {
		var err error
		if file, fullPath, err = s.storage.Open(relPath); err != nil {
			if errors.Is(err, storage.ErrInvalidPath) {
				WriteError(w, r, http.StatusBadRequest, "Invalid path")
				return
			}
			if os.IsNotExist(err) || errors.Is(err, storage.ErrNotFound) {
				WriteErrorCode(w, r, http.StatusNotFound, "File not found", "not_found")
				return
			}
			ServerError(w, r, "Failed to open file", err)
			return
		}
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

	// the name asked for: an opened link reports its target's name
	name := filepath.Base(fullPath)
	mimeType := storage.ResolveMimeType(name)
	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Content-Security-Policy", RawFileCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if r.URL.Query().Get("download") == "true" {
		if disp := mime.FormatMediaType("attachment", map[string]string{"filename": name}); disp != "" {
			w.Header().Set("Content-Disposition", disp)
		}
	}

	w.Header().Set("ETag", storage.FileETag(info))
	// The recorded SHA-256 of the whole file lets a client check what it got,
	// also from a ranged or resumed download. It is only sent when it is already
	// known: a download never waits for a hash.
	if rec := storage.RecordedChecksum(fullPath, info); rec.SHA256 != "" {
		w.Header().Set("X-Checksum-Sha256", rec.SHA256)
		w.Header().Set("Repr-Digest", storage.ReprDigest(rec.SHA256))
		// The bytes were found not to match that checksum. They are still
		// served, so a client can warn about or refuse even a ranged read.
		if rec.Damaged {
			w.Header().Set("X-CloudVault-Damaged", "1")
		}
	}

	http.ServeContent(w, r, name, info.ModTime(), file)
}
