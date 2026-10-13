package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

const maxUploadFieldBytes = 1 << 20

func (s *Server) rejectOversizeUpload(w http.ResponseWriter, r *http.Request, available int64) {
	configured := s.storage.ConfiguredUploadBytes()
	if configured > 0 && (available < 0 || configured <= available) {
		WriteError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Upload exceeds configured limit"))
		return
	}
	WriteErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free space to store the upload", "insufficient_storage")
}

func (s *Server) failUpload(w http.ResponseWriter, r *http.Request, available int64, err error) {
	var maxErr *http.MaxBytesError
	switch {
	case errors.As(err, &maxErr):
		s.rejectOversizeUpload(w, r, available)
	case errors.Is(err, storage.ErrReserveExhausted):
		WriteErrorCode(w, r, http.StatusInsufficientStorage, "Free space reserve exhausted", "insufficient_storage")
	default:
		WriteError(w, r, http.StatusInternalServerError, "Failed to upload file")
	}
}

func (s *Server) handleUploadStatus(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	if uploadID == "" {
		uploadID = r.Header.Get("Upload-ID")
	}
	if uploadID == "" {
		WriteError(w, r, http.StatusBadRequest, "Missing upload_id parameter or Upload-ID header")
		return
	}
	if !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	active := s.storage.GetActiveUpload(uploadID)
	if active == nil {
		WriteErrorCode(w, r, http.StatusNotFound, "Upload session not found", "upload_not_found")
		return
	}

	var receivedBytes int64 = active.BytesRcvd
	if fi, err := os.Stat(active.TmpPath); err == nil {
		receivedBytes = fi.Size()
		active.BytesRcvd = receivedBytes
		active.LastActivity = time.Now()
		_ = s.storage.SaveUploadMeta(active)
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Upload-Offset", strconv.FormatInt(receivedBytes, 10))

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]any{
		"upload_id":      uploadID,
		"received_bytes": receivedBytes,
	})
}

func (s *Server) handleUploadAbort(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	if uploadID == "" {
		uploadID = r.Header.Get("Upload-ID")
	}
	if uploadID == "" {
		WriteError(w, r, http.StatusBadRequest, "Missing upload_id parameter or Upload-ID header")
		return
	}
	if !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	active := s.storage.GetActiveUpload(uploadID)
	if active != nil {
		s.storage.RemoveActiveUpload(uploadID)
		_ = os.Remove(active.TmpPath)
		diag.LogInfo("UPLOAD", "Aborted upload session %s (%s removed)", uploadID, active.TmpPath)
	} else {
		if spoolDir, err := s.storage.UploadSpoolDir(); err == nil {
			defensivePath := filepath.Join(spoolDir, uploadID+".tmp")
			if _, err := os.Stat(defensivePath); err == nil {
				_ = os.Remove(defensivePath)
				diag.LogInfo("UPLOAD", "Aborted upload session %s (%s removed)", uploadID, defensivePath)
			}
			s.storage.DeleteUploadMeta(uploadID)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"aborted":   true,
		"upload_id": uploadID,
	})
}

func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func (s *Server) handleResumeUpload(w http.ResponseWriter, r *http.Request, uploadID string, uploadOffset int64) {
	if !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	effective, available := s.storage.UploadLimit()
	if effective >= 0 {
		if r.ContentLength > 0 && uploadOffset+r.ContentLength > effective {
			s.rejectOversizeUpload(w, r, available)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, effective)
	}

	active := s.storage.GetActiveUpload(uploadID)
	if active == nil {
		WriteErrorCode(w, r, http.StatusNotFound, "Upload session not found", "upload_not_found")
		return
	}

	if !atomic.CompareAndSwapInt32(&active.InProgress, 0, 1) {
		WriteErrorCode(w, r, http.StatusConflict, "Upload session is currently in progress", "upload_in_progress")
		return
	}
	defer atomic.StoreInt32(&active.InProgress, 0)

	active.LastActivity = time.Now()

	fi, err := os.Stat(active.TmpPath)
	if err != nil {
		s.storage.RemoveActiveUpload(uploadID)
		WriteErrorCode(w, r, http.StatusNotFound, "Upload spool file missing", "spool_missing")
		return
	}

	if fi.Size() != uploadOffset {
		WriteErrorCode(w, r, http.StatusConflict,
			fmt.Sprintf("Upload-Offset mismatch: client has %d, server has %d", uploadOffset, fi.Size()),
			"offset_mismatch")
		return
	}

	f, err := os.OpenFile(active.TmpPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to open upload spool file")
		return
	}
	defer f.Close()

	guard := s.storage.NewReserveGuard()
	guardedDst := storage.GuardedWriter{W: f, G: guard}

	written, copyErr := io.Copy(guardedDst, r.Body)
	active.BytesRcvd += written
	active.LastActivity = time.Now()
	_ = s.storage.SaveUploadMeta(active)

	if copyErr != nil {
		if isNetworkError(copyErr) {
			diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s (saved %d bytes)", uploadID, active.BytesRcvd)
			return
		}
		s.failUpload(w, r, available, copyErr)
		return
	}

	destFile, destFilename, ok := storage.ResolveConflictFilename(active.DestDir, active.Filename, active.Conflict)
	if !ok {
		s.storage.RemoveActiveUpload(uploadID)
		_ = os.Remove(active.TmpPath)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
		return
	}

	_ = f.Close()
	if err := s.storage.MoveUploadIntoPlace(active.TmpPath, destFile, guard); err != nil {
		s.storage.RemoveActiveUpload(uploadID)
		_ = os.Remove(active.TmpPath)
		s.failUpload(w, r, available, err)
		return
	}

	s.storage.RemoveActiveUpload(uploadID)
	storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())

	resp := map[string]any{
		"success":   true,
		"upload_id": uploadID,
		"filename":  destFilename,
	}
	if info, err := os.Stat(destFile); err == nil {
		tag := storage.FileETag(info)
		w.Header().Set("ETag", tag)
		resp["etag"] = tag
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	effective, available := s.storage.UploadLimit()
	if effective >= 0 {
		if r.ContentLength > effective {
			s.rejectOversizeUpload(w, r, available)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, effective)
	}

	uploadID := r.Header.Get("Upload-ID")
	if uploadID == "" {
		uploadID = r.URL.Query().Get("upload_id")
	}
	uploadOffsetStr := r.Header.Get("Upload-Offset")
	if uploadOffsetStr == "" {
		uploadOffsetStr = r.URL.Query().Get("upload_offset")
	}

	if uploadID != "" && uploadOffsetStr != "" {
		if offset, err := strconv.ParseInt(uploadOffsetStr, 10, 64); err == nil && offset >= 0 {
			s.handleResumeUpload(w, r, uploadID, offset)
			return
		}
	}

	reader, err := r.MultipartReader()
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid multipart request")
		return
	}

	guard := s.storage.NewReserveGuard()

	type spooledUpload struct {
		tmpPath  string
		filename string
		bytes    int64
	}
	var spooled []spooledUpload
	var targetDir string
	var conflictMode string = "overwrite"
	var ifMatch string
	var uploadIDParam string
	formValues := make(map[string][]string)

	spoolDir, err := s.storage.UploadSpoolDir()
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to create upload spool directory")
		return
	}

	cleanup := func() {
		for _, sp := range spooled {
			_ = os.Remove(sp.tmpPath)
		}
	}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanup()
			s.failUpload(w, r, available, err)
			return
		}

		formName := part.FormName()
		fileName := part.FileName()

		if fileName == "" {
			buf, readErr := io.ReadAll(io.LimitReader(part, maxUploadFieldBytes))
			if readErr != nil {
				cleanup()
				s.failUpload(w, r, available, readErr)
				return
			}
			val := string(buf)
			formValues[formName] = append(formValues[formName], val)
			switch formName {
			case "dir", "path":
				targetDir = val
			case "conflict":
				conflictMode = val
			case "if_match", "If-Match":
				ifMatch = val
			case "upload_id":
				uploadIDParam = val
			}
			continue
		}

		cleanFilename := filepath.Base(fileName)
		if cleanFilename == "." || cleanFilename == ".." || cleanFilename == string(filepath.Separator) {
			cleanup()
			WriteError(w, r, http.StatusBadRequest, "Invalid file name in upload")
			return
		}

		tmpFile, err := os.CreateTemp(spoolDir, storage.UploadTempPrefix+"*")
		if err != nil {
			cleanup()
			WriteError(w, r, http.StatusInternalServerError, "Failed to allocate temporary upload spool")
			return
		}
		tmpPath := tmpFile.Name()

		guardedDst := storage.GuardedWriter{W: tmpFile, G: guard}
		written, copyErr := io.Copy(guardedDst, part)
		closeErr := tmpFile.Close()
		if copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			_ = os.Remove(tmpPath)
			cleanup()
			s.failUpload(w, r, available, copyErr)
			return
		}

		spooled = append(spooled, spooledUpload{
			tmpPath:  tmpPath,
			filename: cleanFilename,
			bytes:    written,
		})
	}

	if len(spooled) == 0 {
		WriteError(w, r, http.StatusBadRequest, "No file uploaded")
		return
	}

	if targetDir == "" {
		targetDir = "/"
	}
	destDirFullPath, err := s.storage.SafePath(targetDir)
	if err != nil {
		cleanup()
		WriteError(w, r, http.StatusBadRequest, "Invalid upload destination directory")
		return
	}
	if err := os.MkdirAll(destDirFullPath, 0755); err != nil {
		cleanup()
		WriteError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
		return
	}

	if ifMatch == "" {
		ifMatch = strings.TrimSpace(r.Header.Get("If-Match"))
	}
	if ifMatch != "" && len(spooled) > 1 {
		cleanup()
		WriteError(w, r, http.StatusBadRequest, "If-Match works on a single-file upload only")
		return
	}
	_ = uploadIDParam

	mtimes := formValues["mtimes"]
	uploaded := []string{}
	var lastDestFile string
	var lastDestFilename string
	var lastWritten int64

	for i, sp := range spooled {
		if ifMatch != "" {
			if _, ok := storage.MatchETag(ifMatch, filepath.Join(destDirFullPath, sp.filename)); !ok {
				cleanup()
				WriteErrorCode(w, r, http.StatusPreconditionFailed, "ETag mismatch", "etag_mismatch")
				return
			}
		}

		destFile, destFilename, ok := storage.ResolveConflictFilename(destDirFullPath, sp.filename, conflictMode)
		if !ok {
			_ = os.Remove(sp.tmpPath)
			continue
		}

		if err := s.storage.MoveUploadIntoPlace(sp.tmpPath, destFile, guard); err != nil {
			cleanup()
			s.failUpload(w, r, available, err)
			return
		}

		storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())

		// Preserve client mtime if provided
		if i < len(mtimes) && mtimes[i] != "" {
			var ts int64
			if _, err := fmt.Sscanf(mtimes[i], "%d", &ts); err == nil && ts > 0 {
				mtime := time.UnixMilli(ts)
				_ = os.Chtimes(destFile, mtime, mtime)
			}
		}

		uploaded = append(uploaded, destFilename)
		lastDestFile = destFile
		lastDestFilename = destFilename
		lastWritten = sp.bytes
	}

	resp := map[string]any{
		"success":   true,
		"uploaded":  uploaded,
		"bytes":     lastWritten,
		"filename":  lastDestFilename,
		"directory": targetDir,
	}
	if lastDestFile != "" {
		if info, err := os.Stat(lastDestFile); err == nil {
			tag := storage.FileETag(info)
			w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}
