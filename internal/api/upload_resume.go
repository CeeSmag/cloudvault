package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
)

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
		// A poll keeps an idle session alive, but must not touch one that a
		// request is writing right now.
		if atomic.CompareAndSwapInt32(&active.InProgress, 0, 1) {
			_ = s.storage.CheckpointUpload(active, receivedBytes)
			atomic.StoreInt32(&active.InProgress, 0)
		}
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
		"offset":         receivedBytes,
		"expected_size":  active.ExpectedSize,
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
		s.storage.RemoveSpool(active.TmpPath)
		diag.LogInfo("UPLOAD", "Aborted upload session %s (%s removed)", uploadID, active.TmpPath)
	} else {
		if spoolDir, err := s.storage.UploadSpoolDir(); err == nil {
			defensivePath := filepath.Join(spoolDir, uploadID+".tmp")
			if _, err := os.Stat(defensivePath); err == nil {
				s.storage.RemoveSpool(defensivePath)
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

// holdUpload lets a newer request for the same upload ID cancel this one: its
// read of the request body ends at once, so the session is not busy until the
// dead connection of a client that gave up times out. The returned function
// releases the session and must be called when the request is done.
func holdUpload(w http.ResponseWriter, u *storage.ActiveUpload) func() {
	rc := http.NewResponseController(w)
	var cancelled atomic.Bool
	u.SetCancel(func() {
		cancelled.Store(true)
		_ = rc.SetReadDeadline(time.Now())
	})
	return func() {
		u.ClearCancel()
		if cancelled.Load() {
			_ = rc.SetReadDeadline(time.Time{})
		}
		atomic.StoreInt32(&u.InProgress, 0)
	}
}

// adoptDeclared records the length and checksum a resume request declares on
// the session, or refuses a declaration that contradicts the one made earlier.
func adoptDeclared(w http.ResponseWriter, r *http.Request, u *storage.ActiveUpload, size int64, sha string) bool {
	if size > 0 {
		switch {
		case u.ExpectedSize == 0:
			u.ExpectedSize = size
		case u.ExpectedSize != size:
			WriteErrorCode(w, r, http.StatusConflict, "Upload-Length differs from the one declared when the upload started", "declared_mismatch")
			return false
		}
	}
	if sha != "" {
		switch {
		case u.ExpectedSHA256 == "":
			u.ExpectedSHA256 = sha
		case u.ExpectedSHA256 != sha:
			WriteErrorCode(w, r, http.StatusConflict, "X-Checksum-Sha256 differs from the one declared when the upload started", "declared_mismatch")
			return false
		}
	}
	return true
}

func (s *Server) handleResumeUpload(w http.ResponseWriter, r *http.Request, uploadID string, uploadOffset int64) {
	if !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}
	declSize, declSHA, ok := declaredUpload(w, r)
	if !ok {
		return
	}

	active := s.storage.GetActiveUpload(uploadID)
	if active == nil {
		WriteErrorCode(w, r, http.StatusNotFound, "Upload session not found", "upload_not_found")
		return
	}

	if !active.Acquire() {
		WriteErrorCode(w, r, http.StatusConflict, "Upload session is currently in progress", "upload_in_progress")
		return
	}
	defer holdUpload(w, active)()

	if !s.validateResumePreconditions(w, r, active, uploadID, uploadOffset, declSize, declSHA) {
		return
	}

	// The bytes before uploadOffset are already stored and counted; only what
	// is still to come needs room. A refusal here keeps the session, so the
	// client can continue once there is room again.
	incoming := max(r.ContentLength, 0)
	if active.ExpectedSize > 0 {
		incoming = max(active.ExpectedSize-uploadOffset, 0)
	}
	res := s.reserveUpload(w, r, incoming)
	if res == nil {
		return
	}
	defer res.Release()

	size, ok := s.receiveResumeChunk(w, r, active, res)
	if !ok {
		return
	}

	// An upload with a declared length is only complete when that many bytes
	// have arrived; a shorter request that ended cleanly is just one more chunk.
	if active.ExpectedSize > 0 && size < active.ExpectedSize {
		respondPartialUpload(w, active, size)
		return
	}

	sum, err := storage.VerifySpool(r.Context(), active.TmpPath, active.ExpectedSize, active.ExpectedSHA256)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			s.dropUpload(active)
		}
		s.failVerify(w, r, err)
		return
	}

	destFile, destFilename, replaced, placed, ok := s.placeResumedUpload(w, r, active, active.Target())
	if !ok {
		return
	}

	s.storage.RemoveActiveUpload(uploadID)
	storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())
	applyClientMtime(destFile, active.Mtimes, 0)
	if sum != "" {
		storage.RecordSHA256(destFile, sum)
	}
	s.storage.RecordUpload(destFile, replaced)
	s.respondCompletedResume(w, uploadID, destFile, destFilename, sum, size, placed)
}

func (s *Server) validateResumePreconditions(w http.ResponseWriter, r *http.Request, active *storage.ActiveUpload, uploadID string, uploadOffset, declSize int64, declSHA string) bool {
	fi, err := os.Stat(active.TmpPath)
	if err != nil {
		s.storage.RemoveActiveUpload(uploadID)
		WriteErrorCode(w, r, http.StatusNotFound, "Upload spool file missing", "spool_missing")
		return false
	}

	if junk.IsOSJunk(active.Filename) {
		s.dropUpload(active)
		s.respondSkippedOnly(w, uploadID, []string{active.Filename})
		return false
	}

	if fi.Size() != uploadOffset {
		WriteErrorCode(w, r, http.StatusConflict,
			fmt.Sprintf("Upload-Offset mismatch: client has %d, server has %d", uploadOffset, fi.Size()),
			"offset_mismatch")
		return false
	}

	if !adoptDeclared(w, r, active, declSize, declSHA) {
		return false
	}

	// Check 1 of 2: If-Match is validated before any chunk bytes are accepted.
	if reqMatch := strings.TrimSpace(r.Header.Get("If-Match")); reqMatch != "" {
		active.IfMatch = reqMatch
	}
	target := active.Target()
	if active.IfMatch != "" && active.DestDir != "" && active.Filename != "" {
		if _, ok := storage.MatchETag(active.IfMatch, filepath.Join(active.DestDir, active.Filename)); !ok {
			s.dropUpload(active)
			WriteETagMismatch(w, r)
			return false
		}
	}
	if active.IfMatch != "" && target.IsSet() {
		full, err := s.storage.UploadTargetPath(target, active.Filename)
		if err != nil {
			s.failResumedPlacement(w, r, active, err)
			return false
		}
		if _, ok := storage.MatchETag(active.IfMatch, full); !ok {
			s.dropUpload(active)
			WriteETagMismatch(w, r)
			return false
		}
	}
	return true
}

func (s *Server) receiveResumeChunk(w http.ResponseWriter, r *http.Request, active *storage.ActiveUpload, res *storage.Reservation) (int64, bool) {
	f, err := os.OpenFile(active.TmpPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to open upload spool file")
		return 0, false
	}

	sw := newSpoolWriter(f, res, s.storage, active)

	var form map[string][]string
	var copyErr error
	if isMultipartBody(r) {
		form = map[string][]string{}
		copyErr = copyMultipartChunk(sw, r, form)
	} else {
		_, copyErr = io.Copy(sw, r.Body)
	}
	size, flushErr := sw.flush()
	closeErr := f.Close()

	if copyErr != nil {
		if isNetworkError(copyErr) {
			diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s (saved %d bytes)", active.UploadID, size)
			return 0, false
		}
		s.dropUpload(active)
		if errors.Is(copyErr, errBadResumeBody) {
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid multipart request", "invalid_multipart")
			return 0, false
		}
		s.failUpload(w, r, copyErr)
		return 0, false
	}
	if flushErr != nil || closeErr != nil {
		s.dropUpload(active)
		s.failUpload(w, r, errors.Join(flushErr, closeErr))
		return 0, false
	}

	if form != nil {
		fsize, fsha, err := formDeclared(form, 0)
		if err != nil {
			s.dropUpload(active)
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
			return 0, false
		}
		if !adoptDeclared(w, r, active, fsize, fsha) {
			return 0, false
		}
		if err := s.storage.CheckpointUpload(active, size); err != nil {
			s.dropUpload(active)
			WriteError(w, r, http.StatusInternalServerError, "Failed to record upload progress")
			return 0, false
		}
	}
	return size, true
}

func (s *Server) placeResumedUpload(w http.ResponseWriter, r *http.Request, active *storage.ActiveUpload, target storage.UploadTarget) (destFile, destFilename string, replaced bool, placed storage.ItemRef, ok bool) {
	if target.IsSet() {
		put, err := s.storage.PlaceUploadByTarget(active.TmpPath, target, active.Filename, active.Conflict, active.IfMatch)
		switch {
		case err == nil && put.Skipped:
			s.dropUpload(active)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
			return "", "", false, storage.ItemRef{}, false
		case err != nil:
			s.failResumedPlacement(w, r, active, err)
			return "", "", false, storage.ItemRef{}, false
		}
		if destFile, err = s.storage.SafePath(put.Path); err != nil {
			s.dropUpload(active)
			s.failUpload(w, r, err)
			return "", "", false, storage.ItemRef{}, false
		}
		return destFile, put.Name, put.Replaced, put.ItemRef, true
	}

	if err := s.storage.EnsureDir(active.DestDir); err != nil {
		s.dropUpload(active)
		WriteError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
		return "", "", false, storage.ItemRef{}, false
	}

	// Check 2 of 2: If-Match again, right before the file becomes visible.
	if active.IfMatch != "" {
		if _, ok := storage.MatchETag(active.IfMatch, filepath.Join(active.DestDir, active.Filename)); !ok {
			s.dropUpload(active)
			WriteETagMismatch(w, r)
			return "", "", false, storage.ItemRef{}, false
		}
	}

	var resolved bool
	destFile, destFilename, resolved = storage.ResolveConflictFilename(active.DestDir, active.Filename, active.Conflict)
	if !resolved {
		s.dropUpload(active)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
		return "", "", false, storage.ItemRef{}, false
	}

	_, statErr := os.Lstat(destFile)
	replaced = statErr == nil
	var err error
	placed, err = s.storage.PlaceUpload(active.TmpPath, destFile)
	if err != nil {
		s.dropUpload(active)
		s.failUpload(w, r, err)
		return "", "", false, storage.ItemRef{}, false
	}
	return destFile, destFilename, replaced, placed, true
}

func (s *Server) respondCompletedResume(w http.ResponseWriter, uploadID, destFile, destFilename, sum string, size int64, placed storage.ItemRef) {
	resp := map[string]any{
		"success":   true,
		"complete":  true,
		"upload_id": uploadID,
		"filename":  destFilename,
		"bytes":     size,
	}
	if sum != "" {
		resp["sha256"] = sum
	}
	etags := map[string]string{}
	if info, err := os.Stat(destFile); err == nil {
		tag := storage.FileETag(info)
		w.Header().Set("ETag", tag)
		resp["etag"] = tag
		etags[destFilename] = tag
	}
	resp["etags"] = etags
	if placed.ID != "" {
		resp["id"] = placed.ID
		resp["ids"] = map[string]string{destFilename: placed.ID}
	} else if s.storage.ItemIndex() != nil {
		resp["ids"] = map[string]string{}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// startSession registers the resumable session for the file part that is
// about to be received. On failure it returns a nil session with the error
// code and message to answer with.
func (s *Server) startSession(r *http.Request, uploadID, tmpPath, filename, targetDir string, target storage.UploadTarget, conflictMode, ifMatch string,
	form map[string][]string, declSize int64, declSHA string) (*storage.ActiveUpload, string, string) {
	q := r.URL.Query()
	if targetDir == "" {
		targetDir = q.Get("path")
	}
	var destDir string
	if !target.IsSet() {
		if targetDir == "" {
			return nil, "destination_required", "Destination path required for resumable upload"
		}
		var err error
		if destDir, err = s.storage.SafePath(targetDir); err != nil {
			return nil, "invalid_path", "Invalid destination path"
		}
	}
	if conflictMode == "" {
		conflictMode = q.Get("conflict")
	}
	mtimes := form["mtimes"]
	if len(mtimes) == 0 && q.Get("mtimes") != "" {
		mtimes = []string{q.Get("mtimes")}
	}
	if ifMatch == "" {
		ifMatch = strings.TrimSpace(r.Header.Get("If-Match"))
	}
	formSize, formSHA, err := formDeclared(form, 0)
	if err != nil {
		return nil, "invalid_checksum", "Invalid upload_length or sha256 field"
	}
	if declSize == 0 {
		declSize = formSize
	}
	if declSHA == "" {
		declSHA = formSHA
	}

	now := time.Now()
	u := &storage.ActiveUpload{
		UploadID:       uploadID,
		TmpPath:        tmpPath,
		DestDir:        destDir,
		Filename:       filename,
		ParentID:       target.ParentID,
		FileID:         target.ID,
		TargetName:     target.Name,
		CreatedAt:      now,
		LastActivity:   now,
		IfMatch:        ifMatch,
		Mtimes:         mtimes,
		Conflict:       conflictMode,
		ExpectedSize:   declSize,
		ExpectedSHA256: declSHA,
	}
	if err := s.storage.StartUpload(u); err != nil {
		if errors.Is(err, storage.ErrUploadInProgress) {
			return nil, "upload_in_progress", "Upload session is currently in progress"
		}
		return nil, "internal_error", "Failed to start the upload session"
	}
	return u, "", ""
}

// keepInterruptedUpload records how far an interrupted first request got, so
// the client can ask for the offset and carry on.
func (s *Server) keepInterruptedUpload(u *storage.ActiveUpload, tmpPath string) {
	if err := storage.SyncFile(tmpPath); err != nil {
		return
	}
	if fi, err := os.Stat(tmpPath); err == nil {
		_ = s.storage.CheckpointUpload(u, fi.Size())
		diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s (saved %d bytes)", u.UploadID, fi.Size())
	}
}

// failResumedPlacement answers a resumed upload whose target named by id could
// not be found or filled at the end. The session and the data are kept while the
// target may come back (the index and the disk disagree for the moment, or the
// index is being rebuilt); otherwise (the target is gone, in the trash, no longer
// a folder, If-Match did not match) they are dropped.
func (s *Server) failResumedPlacement(w http.ResponseWriter, r *http.Request, active *storage.ActiveUpload, err error) {
	if !retryablePlacement(err) {
		s.dropUpload(active)
	}
	if errors.Is(err, storage.ErrETagMismatch) {
		WriteETagMismatch(w, r)
		return
	}
	if _, _, ok := storage.IDErrorCode(err); ok || errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrNotAFile) || errors.Is(err, storage.ErrInvalidPath) {
		WriteFSError(w, r, err, "Upload destination not found")
		return
	}
	s.failUpload(w, r, err)
}
