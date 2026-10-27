package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
	"cloudvault/internal/storage/junk"
)

const (
	maxFormFieldBytes = 1 << 20

	// spoolCheckpointInterval is how much of a resumable upload may arrive
	// before the spool file is flushed and its position recorded in the sidecar.
	// A crash loses at most this much progress, never the data before it.
	spoolCheckpointInterval = 64 << 20
)

// reserveUpload sets room aside for the bytes a request will add, before any
// of them is read: incoming is what the request declares (0 when it does not
// say). A file's size alone is never a reason to refuse, only the room is.
// It answers the request and returns nil when there is no room.
func (s *Server) reserveUpload(w http.ResponseWriter, r *http.Request, incoming int64) *storage.Reservation {
	res, err := s.storage.Reserve(incoming)
	if err != nil {
		s.writeNoRoom(w, r, err)
		return nil
	}
	return res
}

// writeNoRoom answers a write that does not fit, saying which bound it hit.
// It reports false for any other error.
func (s *Server) writeNoRoom(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, storage.ErrStorageFull):
		msg := "Storage is full: the storage limit is reached. Delete files or empty the trash to make room."
		if limit := s.storage.LimitBytes(); limit > 0 {
			msg = fmt.Sprintf("Storage is full: the storage limit of %s is reached. Delete files or empty the trash to make room.", formatBytes(limit))
		}
		WriteErrorCode(w, r, http.StatusInsufficientStorage, msg, "storage_full")
	case errors.Is(err, storage.ErrDiskUnreadable):
		diag.LogError("STORAGE", err, "a write was refused because the free disk space cannot be read")
		WriteErrorCode(w, r, http.StatusInsufficientStorage, "The free space of the server's storage disk cannot be read", "insufficient_storage")
	case errors.Is(err, storage.ErrReserveExhausted):
		WriteErrorCode(w, r, http.StatusInsufficientStorage, "Not enough free disk space on the server", "insufficient_storage")
	default:
		return false
	}
	return true
}

// formatBytes writes a size the way the dashboard does: "20 GB", "1.5 GB".
func formatBytes(n int64) string {
	return config.FormatMB(n >> 20)
}

func (s *Server) failUpload(w http.ResponseWriter, r *http.Request, err error) {
	if s.writeNoRoom(w, r, err) {
		return
	}
	switch {
	default:
		WriteError(w, r, http.StatusInternalServerError, "Failed to upload file")
	}
}

// failVerify answers a finished upload that did not match what the client
// declared. A cancelled request has no one to answer.
func (s *Server) failVerify(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, storage.ErrSizeMismatch):
		WriteErrorCode(w, r, http.StatusUnprocessableEntity, "Uploaded size does not match the declared Upload-Length", "size_mismatch")
	case errors.Is(err, storage.ErrChecksumMismatch):
		WriteErrorCode(w, r, http.StatusUnprocessableEntity, "Uploaded data does not match the declared SHA-256", "checksum_mismatch")
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	default:
		WriteError(w, r, http.StatusInternalServerError, "Failed to verify the upload")
	}
}

// headerOrQuery reads a value a client may send either as a header or as a
// query parameter.
func headerOrQuery(r *http.Request, header, query string) string {
	if v := strings.TrimSpace(r.Header.Get(header)); v != "" {
		return v
	}
	return strings.TrimSpace(r.URL.Query().Get(query))
}

func parseDeclaredSize(v string) (int64, error) {
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 {
		return 0, errors.New("invalid upload length")
	}
	return n, nil
}

// declaredUpload reads what the request says about the finished file: its
// length (Upload-Length) and its SHA-256 (X-Checksum-Sha256). Zero and empty
// mean nothing was declared. A malformed value is answered with 400.
func declaredUpload(w http.ResponseWriter, r *http.Request) (size int64, sha string, ok bool) {
	if v := headerOrQuery(r, "Upload-Length", "upload_length"); v != "" {
		n, err := parseDeclaredSize(v)
		if err != nil {
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid Upload-Length", "invalid_upload_length")
			return 0, "", false
		}
		size = n
	}
	if v := headerOrQuery(r, "X-Checksum-Sha256", "sha256"); v != "" {
		norm, err := storage.NormalizeSHA256(v)
		if err != nil {
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid X-Checksum-Sha256: expected 64 hexadecimal characters", "invalid_checksum")
			return 0, "", false
		}
		sha = norm
	}
	return size, sha, true
}

// formDeclared reads the declaration of the i-th uploaded file from the
// multipart form fields upload_length and sha256 (one value per file, in the
// order of the files, like mtimes).
func formDeclared(form map[string][]string, i int) (size int64, sha string, err error) {
	if vals := form["upload_length"]; i < len(vals) && strings.TrimSpace(vals[i]) != "" {
		if size, err = parseDeclaredSize(vals[i]); err != nil {
			return 0, "", err
		}
	}
	if vals := form["sha256"]; i < len(vals) && strings.TrimSpace(vals[i]) != "" {
		if sha, err = storage.NormalizeSHA256(vals[i]); err != nil {
			return 0, "", err
		}
	}
	return size, sha, nil
}

// spoolWriter appends an upload to its spool file. For a resumable upload it
// also flushes the file and records the position in the session sidecar every
// spoolCheckpointInterval bytes.
type spoolWriter struct {
	f       *os.File
	dst     storage.GuardedWriter
	store   *storage.Storage
	sess    *storage.ActiveUpload
	pending int64
}

func newSpoolWriter(f *os.File, res *storage.Reservation, store *storage.Storage, sess *storage.ActiveUpload) *spoolWriter {
	return &spoolWriter{f: f, dst: storage.GuardedWriter{W: f, G: res}, store: store, sess: sess}
}

func (w *spoolWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.pending += int64(n)
	if err != nil || w.sess == nil || w.pending < spoolCheckpointInterval {
		return n, err
	}
	if _, err := w.flush(); err != nil {
		return n, err
	}
	return n, nil
}

// flush makes everything written so far durable and, for a resumable upload,
// records it in the sidecar. The data is synced first so the sidecar never
// claims more than the disk holds. It returns the spool size.
func (w *spoolWriter) flush() (int64, error) {
	if err := w.f.Sync(); err != nil {
		return 0, fmt.Errorf("failed to sync upload spool: %w", err)
	}
	fi, err := w.f.Stat()
	if err != nil {
		return 0, fmt.Errorf("failed to stat upload spool: %w", err)
	}
	w.pending = 0
	if w.sess != nil {
		if err := w.store.CheckpointUpload(w.sess, fi.Size()); err != nil {
			return 0, fmt.Errorf("failed to record upload progress: %w", err)
		}
	}
	return fi.Size(), nil
}

// dropUpload ends a session and deletes what it received.
func (s *Server) dropUpload(u *storage.ActiveUpload) {
	s.storage.RemoveActiveUpload(u.UploadID)
	s.storage.RemoveSpool(u.TmpPath)
}

// respondSkippedOnly answers an upload whose files were all dropped (desktop
// junk, or a conflict=skip collision): a success with nothing stored.
func (s *Server) respondSkippedOnly(w http.ResponseWriter, uploadID string, skipped []string) {
	resp := map[string]any{"success": true, "uploaded": []string{}, "skipped": skipped, "etags": map[string]string{}}
	if s.storage.ItemIndex() != nil {
		resp["ids"] = map[string]string{}
	}
	if uploadID != "" {
		resp["upload_id"] = uploadID
		resp["complete"] = true
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func respondPartialUpload(w http.ResponseWriter, u *storage.ActiveUpload, size int64) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Upload-Offset", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":       true,
		"complete":      false,
		"upload_id":     u.UploadID,
		"offset":        size,
		"expected_size": u.ExpectedSize,
	})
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

// errBadResumeBody marks a continuation request whose multipart body cannot be
// used (as opposed to a connection that dropped).
var errBadResumeBody = errors.New("invalid multipart resume body")

// isMultipartBody reports whether the request body is multipart/form-data.
func isMultipartBody(r *http.Request) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return err == nil && mt == "multipart/form-data"
}

// copyMultipartChunk appends the single "files" part of a multipart
// continuation request to dst and collects its form fields. Clients written
// before raw continuation chunks existed send their chunk this way; copying the
// body as it is would write the multipart framing into the file.
func copyMultipartChunk(dst io.Writer, r *http.Request, form map[string][]string) error {
	reader, err := r.MultipartReader()
	if err != nil {
		return fmt.Errorf("%w: %v", errBadResumeBody, err)
	}
	files := 0
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if part.FileName() == "" {
			buf, err := io.ReadAll(io.LimitReader(part, maxFormFieldBytes))
			if err != nil {
				return err
			}
			form[part.FormName()] = append(form[part.FormName()], string(buf))
			continue
		}
		if part.FormName() != "files" {
			continue
		}
		if files++; files > 1 {
			return fmt.Errorf("%w: more than one file part", errBadResumeBody)
		}
		if _, err := io.Copy(dst, part); err != nil {
			return err
		}
	}
	if files == 0 {
		return fmt.Errorf("%w: no file part", errBadResumeBody)
	}
	return nil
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

	fi, err := os.Stat(active.TmpPath)
	if err != nil {
		s.storage.RemoveActiveUpload(uploadID)
		WriteErrorCode(w, r, http.StatusNotFound, "Upload spool file missing", "spool_missing")
		return
	}

	// The filter may have been switched on after the session started.
	if junk.IsOSJunk(active.Filename) {
		s.dropUpload(active)
		s.respondSkippedOnly(w, uploadID, []string{active.Filename})
		return
	}

	if fi.Size() != uploadOffset {
		WriteErrorCode(w, r, http.StatusConflict,
			fmt.Sprintf("Upload-Offset mismatch: client has %d, server has %d", uploadOffset, fi.Size()),
			"offset_mismatch")
		return
	}

	if !adoptDeclared(w, r, active, declSize, declSHA) {
		return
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
			return
		}
	}
	if active.IfMatch != "" && target.IsSet() {
		// the target is found again now; if it cannot be, the session is kept
		// (the target may come back) and the chunk is not taken
		full, err := s.storage.UploadTargetPath(target, active.Filename)
		if err != nil {
			s.failResumedPlacement(w, r, active, err)
			return
		}
		if _, ok := storage.MatchETag(active.IfMatch, full); !ok {
			s.dropUpload(active)
			WriteETagMismatch(w, r)
			return
		}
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

	f, err := os.OpenFile(active.TmpPath, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to open upload spool file")
		return
	}

	sw := newSpoolWriter(f, res, s.storage, active)

	// The chunk is the raw body, or the single file part of a multipart body.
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
			diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s (saved %d bytes)", uploadID, size)
			return
		}
		s.dropUpload(active)
		if errors.Is(copyErr, errBadResumeBody) {
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid multipart request", "invalid_multipart")
			return
		}
		s.failUpload(w, r, copyErr)
		return
	}
	if flushErr != nil || closeErr != nil {
		s.dropUpload(active)
		s.failUpload(w, r, errors.Join(flushErr, closeErr))
		return
	}

	// Declarations sent as form fields, possibly after the file part.
	if form != nil {
		fsize, fsha, err := formDeclared(form, 0)
		if err != nil {
			s.dropUpload(active)
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
			return
		}
		if !adoptDeclared(w, r, active, fsize, fsha) {
			return
		}
		if err := s.storage.CheckpointUpload(active, size); err != nil {
			s.dropUpload(active)
			WriteError(w, r, http.StatusInternalServerError, "Failed to record upload progress")
			return
		}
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

	var (
		destFile, destFilename string
		replaced               bool
		placed                 storage.ItemRef
	)
	if target.IsSet() {
		// Named by id: the folder or file is found again now, so a folder renamed
		// during the upload still gets it. The If-Match (check 2 of 2) and the
		// conflict mode are applied in the same critical section as the rename.
		put, err := s.storage.PlaceUploadByTarget(active.TmpPath, target, active.Filename, active.Conflict, active.IfMatch)
		switch {
		case err == nil && put.Skipped:
			s.dropUpload(active)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
			return
		case err != nil:
			s.failResumedPlacement(w, r, active, err)
			return
		}
		if destFile, err = s.storage.SafePath(put.Path); err != nil {
			s.dropUpload(active)
			s.failUpload(w, r, err)
			return
		}
		destFilename, replaced, placed = put.Name, put.Replaced, put.ItemRef
	} else {
		if err := s.storage.EnsureDir(active.DestDir); err != nil {
			s.dropUpload(active)
			WriteError(w, r, http.StatusInternalServerError, "Failed to create destination directory")
			return
		}

		// Check 2 of 2: If-Match again, right before the file becomes visible.
		if active.IfMatch != "" {
			if _, ok := storage.MatchETag(active.IfMatch, filepath.Join(active.DestDir, active.Filename)); !ok {
				s.dropUpload(active)
				WriteETagMismatch(w, r)
				return
			}
		}

		var ok bool
		destFile, destFilename, ok = storage.ResolveConflictFilename(active.DestDir, active.Filename, active.Conflict)
		if !ok {
			s.dropUpload(active)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
			return
		}

		_, statErr := os.Lstat(destFile)
		replaced = statErr == nil
		var err error
		placed, err = s.storage.PlaceUpload(active.TmpPath, destFile)
		if err != nil {
			s.dropUpload(active)
			s.failUpload(w, r, err)
			return
		}
	}

	s.storage.RemoveActiveUpload(uploadID)
	storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())
	applyClientMtime(destFile, active.Mtimes, 0)
	if sum != "" {
		storage.RecordSHA256(destFile, sum)
	}
	s.storage.RecordUpload(destFile, replaced)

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
	if placed.ID != "" { // the ID the operation put on the file, not a second look
		resp["id"] = placed.ID
		resp["ids"] = map[string]string{destFilename: placed.ID}
	} else if s.storage.ItemIndex() != nil {
		resp["ids"] = map[string]string{}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// applyClientMtime sets the modification time the client sent for the i-th file.
func applyClientMtime(destFile string, mtimes []string, i int) {
	if i >= len(mtimes) || mtimes[i] == "" {
		return
	}
	var ts int64
	if _, err := fmt.Sscanf(mtimes[i], "%d", &ts); err == nil && ts > 0 {
		mtime := time.UnixMilli(ts)
		_ = os.Chtimes(destFile, mtime, mtime)
	}
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	uploadID, uploadOffset, ok := uploadTarget(w, r)
	if !ok {
		return
	}
	if uploadID != "" && uploadOffset > 0 {
		s.handleResumeUpload(w, r, uploadID, uploadOffset)
		return
	}

	declSize, declSHA, ok := declaredUpload(w, r)
	if !ok {
		return
	}

	// Room for the whole file when its length is declared, else for the body.
	incoming := max(r.ContentLength, 0)
	if declSize > 0 {
		incoming = declSize
	}
	res := s.reserveUpload(w, r, incoming)
	if res == nil {
		return
	}
	defer res.Release()

	reader, err := r.MultipartReader()
	if err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid multipart request")
		return
	}

	spoolDir, err := s.storage.UploadSpoolDir()
	if err != nil {
		WriteError(w, r, http.StatusInternalServerError, "Failed to create upload spool directory")
		return
	}

	u := &multipartUpload{
		s:            s,
		w:            w,
		r:            r,
		res:          res,
		spoolDir:     spoolDir,
		uploadID:     uploadID,
		declSize:     declSize,
		declSHA:      declSHA,
		skipped:      []string{},
		conflictMode: "overwrite",
		form:         make(map[string][]string),
		target:       uploadTargetFrom(r.URL.Query().Get("parent_id"), r.URL.Query().Get("id"), r.URL.Query().Get("name")),
	}
	defer u.release()

	if !u.receive(reader) {
		return
	}
	if len(u.spooled) == 0 {
		if len(u.skipped) > 0 {
			s.respondSkippedOnly(w, uploadID, u.skipped)
			return
		}
		WriteError(w, r, http.StatusBadRequest, "No file uploaded")
		return
	}
	if u.sess != nil && !u.adoptLateDeclarations() {
		return
	}
	sums, ok := u.verify()
	if !ok {
		return
	}
	destDir, ok := u.destination()
	if !ok {
		return
	}
	result, ok := u.publish(destDir, sums)
	if !ok {
		return
	}
	if u.sess != nil {
		s.storage.RemoveActiveUpload(uploadID)
	}
	u.respond(result)
}

// uploadTarget reads the Upload-ID and Upload-Offset of an upload request,
// from the headers or the query. A malformed value is answered with 400.
func uploadTarget(w http.ResponseWriter, r *http.Request) (uploadID string, uploadOffset int64, ok bool) {
	uploadID = strings.TrimSpace(r.Header.Get("Upload-ID"))
	if uploadID == "" {
		uploadID = strings.TrimSpace(r.URL.Query().Get("upload_id"))
	}
	if uploadID != "" && !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return "", 0, false
	}

	if v := headerOrQuery(r, "Upload-Offset", "upload_offset"); v != "" {
		off, err := strconv.ParseInt(v, 10, 64)
		if err != nil || off < 0 {
			WriteError(w, r, http.StatusBadRequest, "Invalid Upload-Offset header")
			return "", 0, false
		}
		uploadOffset = off
	}
	return uploadID, uploadOffset, true
}

// spooledUpload is a received file part waiting in the spool directory.
type spooledUpload struct {
	tmpPath  string
	filename string
	bytes    int64
}

// multipartUpload is one multipart POST /api/fs/upload (a plain upload, or the
// first request of a resumable session) while it is received, verified and
// published. A step that fails answers the request itself and reports false.
type multipartUpload struct {
	s        *Server
	w        http.ResponseWriter
	r        *http.Request
	res      *storage.Reservation
	spoolDir string

	uploadID string
	declSize int64  // Upload-Length (header or query)
	declSHA  string // X-Checksum-Sha256 (header or query)

	spooled []*spooledUpload
	// skipped names the files that were accepted but not stored.
	skipped      []string
	targetDir    string
	target       storage.UploadTarget // the folder or file named by id (`ops-by-id`), else empty
	conflictMode string
	ifMatch      string
	form         map[string][]string

	// sess is the resumable session this request writes, when it has an
	// Upload-ID. Its spool file survives a dropped connection.
	sess        *storage.ActiveUpload
	releaseSess func()
}

// release lets go of the resumable session, if the request started one.
func (u *multipartUpload) release() {
	if u.sess != nil {
		u.releaseSess()
	}
}

// cleanup deletes the spooled files and the session of a failed upload.
func (u *multipartUpload) cleanup() {
	for _, sp := range u.spooled {
		u.s.storage.RemoveSpool(sp.tmpPath)
	}
	if u.sess != nil {
		u.s.storage.RemoveActiveUpload(u.uploadID)
	}
}

// receive reads every part of the request: form fields are collected and file
// parts are spooled.
func (u *multipartUpload) receive(reader *multipart.Reader) bool {
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			return true
		}
		if err != nil {
			if u.sess != nil && isNetworkError(err) && len(u.spooled) > 0 {
				u.s.keepInterruptedUpload(u.sess, u.spooled[0].tmpPath)
				return false
			}
			u.cleanup()
			u.s.failUpload(u.w, u.r, err)
			return false
		}

		ok := false
		if part.FileName() == "" {
			ok = u.readField(part)
		} else {
			ok = u.receiveFile(part)
		}
		if !ok {
			return false
		}
	}
}

// readField records a form field; the destination, conflict mode and If-Match
// are also kept on their own.
func (u *multipartUpload) readField(part *multipart.Part) bool {
	buf, err := io.ReadAll(io.LimitReader(part, maxFormFieldBytes))
	if err != nil {
		u.cleanup()
		u.s.failUpload(u.w, u.r, err)
		return false
	}
	name, val := part.FormName(), string(buf)
	u.form[name] = append(u.form[name], val)
	switch name {
	case "dir", "path":
		u.targetDir = val
	case "parent_id":
		u.target.ParentID = strings.TrimSpace(val)
	case "id":
		u.target.ID = strings.TrimSpace(val)
	case "name":
		u.target.Name = strings.TrimSpace(val)
	case "conflict":
		u.conflictMode = val
	case "if_match", "If-Match":
		u.ifMatch = val
	}
	return true
}

// receiveFile writes a file part to a new spool file. A resumable upload
// registers its session first, so the spool survives a dropped connection.
func (u *multipartUpload) receiveFile(part *multipart.Part) bool {
	cleanFilename := filepath.Base(part.FileName())
	if cleanFilename == "." || cleanFilename == ".." || cleanFilename == string(filepath.Separator) {
		u.cleanup()
		WriteError(u.w, u.r, http.StatusBadRequest, "Invalid file name in upload")
		return false
	}
	if u.target.IsSet() && !u.checkTarget(cleanFilename) {
		return false
	}
	if u.target.Name != "" {
		cleanFilename = u.target.Name // the file is stored under the name the request gave
	}

	// Desktop junk (Thumbs.db, .DS_Store, ...) is read and dropped when the
	// filter is on; the client is told it was skipped.
	if junk.IsOSJunk(cleanFilename) {
		if _, err := io.Copy(io.Discard, part); err != nil {
			u.cleanup()
			u.s.failUpload(u.w, u.r, err)
			return false
		}
		u.skipped = append(u.skipped, cleanFilename)
		return true
	}

	if u.uploadID != "" && len(u.spooled) > 0 {
		u.cleanup()
		WriteErrorCode(u.w, u.r, http.StatusBadRequest, "A resumable upload session carries a single file", "single_file_session")
		return false
	}

	tmpFile, err := os.CreateTemp(u.spoolDir, storage.UploadTempPrefix+"*")
	if err != nil {
		u.cleanup()
		WriteError(u.w, u.r, http.StatusInternalServerError, "Failed to allocate temporary upload spool")
		return false
	}
	sp := &spooledUpload{tmpPath: tmpFile.Name(), filename: cleanFilename}
	// Recorded before it is written to, so cleanup also removes a spool
	// that failed half way.
	u.spooled = append(u.spooled, sp)

	if u.uploadID != "" && !u.beginSession(tmpFile, sp) {
		return false
	}

	sw := newSpoolWriter(tmpFile, u.res, u.s.storage, u.sess)
	written, copyErr := io.Copy(sw, part)
	var flushErr error
	if u.sess != nil {
		_, flushErr = sw.flush()
	}
	closeErr := tmpFile.Close()

	if copyErr != nil {
		if u.sess != nil && isNetworkError(copyErr) {
			diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s", u.uploadID)
			return false
		}
		u.cleanup()
		u.s.failUpload(u.w, u.r, copyErr)
		return false
	}
	if flushErr != nil || closeErr != nil {
		u.cleanup()
		u.s.failUpload(u.w, u.r, errors.Join(flushErr, closeErr))
		return false
	}
	sp.bytes = written
	return true
}

// beginSession registers the resumable session for the file part that is
// about to be spooled.
func (u *multipartUpload) beginSession(tmpFile *os.File, sp *spooledUpload) bool {
	started, code, msg := u.s.startSession(u.r, u.uploadID, sp.tmpPath, sp.filename, u.targetDir, u.target, u.conflictMode, u.ifMatch, u.form, u.declSize, u.declSHA)
	if started == nil {
		_ = tmpFile.Close()
		u.cleanup()
		status := http.StatusBadRequest
		if code == "upload_in_progress" {
			status = http.StatusConflict
		} else if code == "internal_error" {
			status = http.StatusInternalServerError
		}
		WriteErrorCode(u.w, u.r, status, msg, code)
		return false
	}
	u.sess = started
	u.releaseSess = holdUpload(u.w, u.sess)
	return true
}

// adoptLateDeclarations takes the length and checksum a resumable upload sent
// as form fields after its file part. A file that has not fully arrived yet is
// kept and answered with 202, so the client can continue.
func (u *multipartUpload) adoptLateDeclarations() bool {
	size, sha, err := formDeclared(u.form, 0)
	if err != nil {
		u.cleanup()
		WriteErrorCode(u.w, u.r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
		return false
	}
	if u.sess.ExpectedSize == 0 {
		u.sess.ExpectedSize = size
	}
	if u.sess.ExpectedSHA256 == "" {
		u.sess.ExpectedSHA256 = sha
	}
	// An upload with a declared length is only complete when that many
	// bytes have arrived; keep what came and let the client continue.
	if u.sess.ExpectedSize > 0 && u.spooled[0].bytes < u.sess.ExpectedSize {
		if err := u.s.storage.CheckpointUpload(u.sess, u.spooled[0].bytes); err != nil {
			u.cleanup()
			WriteError(u.w, u.r, http.StatusInternalServerError, "Failed to record upload progress")
			return false
		}
		respondPartialUpload(u.w, u.sess, u.spooled[0].bytes)
		return false
	}
	return true
}

// declared is what the client declared for the i-th spooled file: the
// session's declaration, else the form fields, else (for a single file) the
// Upload-Length and X-Checksum-Sha256 of the request.
func (u *multipartUpload) declared(i int) (int64, string, error) {
	if u.sess != nil {
		return u.sess.ExpectedSize, u.sess.ExpectedSHA256, nil
	}
	size, sha, err := formDeclared(u.form, i)
	if err != nil {
		return 0, "", err
	}
	if len(u.spooled) == 1 {
		if size == 0 {
			size = u.declSize
		}
		if sha == "" {
			sha = u.declSHA
		}
	}
	return size, sha, nil
}

// verify checks every file against its declaration before any of them is
// published. It returns the SHA-256 of each file that declared one.
func (u *multipartUpload) verify() ([]string, bool) {
	sums := make([]string, len(u.spooled))
	for i, sp := range u.spooled {
		size, sha, err := u.declared(i)
		if err != nil {
			u.cleanup()
			WriteErrorCode(u.w, u.r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
			return nil, false
		}
		sum, err := storage.VerifySpool(u.r.Context(), sp.tmpPath, size, sha)
		if err != nil {
			if errors.Is(err, context.Canceled) && u.sess != nil {
				return nil, false
			}
			u.cleanup()
			u.s.failVerify(u.w, u.r, err)
			return nil, false
		}
		sums[i] = sum
	}
	return sums, true
}

// destination resolves and creates the folder the files go to, and settles
// which If-Match applies (a form field, else the header; single file only).
func (u *multipartUpload) destination() (string, bool) {
	var destDirFullPath string
	if !u.target.IsSet() { // a target named by id is found when the file is placed
		if u.targetDir == "" {
			u.targetDir = "/"
		}
		var err error
		destDirFullPath, err = u.s.storage.SafePath(u.targetDir)
		if err != nil {
			u.cleanup()
			WriteError(u.w, u.r, http.StatusBadRequest, "Invalid upload destination directory")
			return "", false
		}
		if err := u.s.storage.EnsureDir(destDirFullPath); err != nil {
			u.cleanup()
			WriteError(u.w, u.r, http.StatusInternalServerError, "Failed to create destination directory")
			return "", false
		}
	}

	if u.ifMatch == "" {
		u.ifMatch = strings.TrimSpace(u.r.Header.Get("If-Match"))
	}
	if u.ifMatch != "" && len(u.spooled) > 1 {
		u.cleanup()
		WriteError(u.w, u.r, http.StatusBadRequest, "If-Match works on a single-file upload only")
		return "", false
	}
	return destDirFullPath, true
}

// uploadResult is what publish stored, for the answer.
type uploadResult struct {
	uploaded         []string
	checksums        map[string]string
	etags            map[string]string // name -> ETag of every stored file
	ids              map[string]string // name -> item ID of every stored file (item IDs on)
	lastID           string
	lastDestFile     string
	lastDestFilename string
	lastWritten      int64
	lastSum          string
}

// publish moves each verified file to its final name in destDir (applying
// If-Match and the conflict mode), with its upload time, client mtime and
// checksum record.
func (u *multipartUpload) publish(destDir string, sums []string) (*uploadResult, bool) {
	mtimes := u.form["mtimes"]
	res := &uploadResult{uploaded: []string{}, checksums: map[string]string{}, etags: map[string]string{}, ids: map[string]string{}}

	for i, sp := range u.spooled {
		var (
			destFile, destFilename string
			replaced               bool
			placed                 storage.ItemRef
		)
		if u.target.IsSet() {
			// Named by id: the target is found, checked and filled in one critical
			// section (If-Match and the conflict mode included).
			put, err := u.s.storage.PlaceUploadByTarget(sp.tmpPath, u.target, sp.filename, u.conflictMode, u.ifMatch)
			switch {
			case err == nil && put.Skipped:
				u.s.storage.RemoveSpool(sp.tmpPath)
				u.skipped = append(u.skipped, sp.filename) // conflict=skip
				continue
			case err != nil:
				u.failPlacement(err)
				return nil, false
			}
			if destFile, err = u.s.storage.SafePath(put.Path); err != nil {
				u.cleanup()
				u.s.failUpload(u.w, u.r, err)
				return nil, false
			}
			destFilename, placed = put.Name, put.ItemRef
			u.targetDir = path.Dir(put.Path)
			replaced = put.Replaced
		} else {
			if u.ifMatch != "" {
				if _, ok := storage.MatchETag(u.ifMatch, filepath.Join(destDir, sp.filename)); !ok {
					u.cleanup()
					WriteErrorCode(u.w, u.r, http.StatusPreconditionFailed, "ETag mismatch", "etag_mismatch")
					return nil, false
				}
			}

			var ok bool
			destFile, destFilename, ok = storage.ResolveConflictFilename(destDir, sp.filename, u.conflictMode)
			if !ok {
				u.s.storage.RemoveSpool(sp.tmpPath)
				u.skipped = append(u.skipped, sp.filename) // conflict=skip
				continue
			}

			_, statErr := os.Lstat(destFile)
			replaced = statErr == nil
			var err error
			placed, err = u.s.storage.PlaceUpload(sp.tmpPath, destFile)
			if err != nil {
				u.cleanup()
				u.s.failUpload(u.w, u.r, err)
				return nil, false
			}
		}

		storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())

		// Preserve client mtime if provided
		applyClientMtime(destFile, mtimes, i)
		if sums[i] != "" {
			storage.RecordSHA256(destFile, sums[i])
			res.checksums[destFilename] = sums[i]
		}
		u.s.storage.RecordUpload(destFile, replaced)

		res.uploaded = append(res.uploaded, destFilename)
		// The new tag is read after the mtime was applied, so a client
		// does not have to re-list to learn it.
		if info, err := os.Stat(destFile); err == nil {
			res.etags[destFilename] = storage.FileETag(info)
		}
		res.lastID = ""
		if placed.ID != "" {
			res.ids[destFilename] = placed.ID
			res.lastID = placed.ID
		}
		res.lastDestFile = destFile
		res.lastDestFilename = destFilename
		res.lastWritten = sp.bytes
		res.lastSum = sums[i]
	}
	return res, true
}

// respond answers a finished multipart upload.
func (u *multipartUpload) respond(res *uploadResult) {
	resp := map[string]any{
		"success":   true,
		"uploaded":  res.uploaded,
		"skipped":   u.skipped,
		"bytes":     res.lastWritten,
		"filename":  res.lastDestFilename,
		"directory": u.targetDir,
		"etags":     res.etags,
	}
	if u.s.storage.ItemIndex() != nil {
		resp["ids"] = res.ids
		if res.lastID != "" {
			resp["id"] = res.lastID
		}
	}
	if res.lastSum != "" {
		resp["sha256"] = res.lastSum
	}
	if len(res.checksums) > 0 {
		resp["checksums"] = res.checksums
	}
	if u.sess != nil {
		resp["upload_id"] = u.uploadID
		resp["complete"] = true
	}
	if res.lastDestFile != "" {
		if info, err := os.Stat(res.lastDestFile); err == nil {
			tag := storage.FileETag(info)
			u.w.Header().Set("ETag", tag)
			resp["etag"] = tag
		}
	}

	u.w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(u.w).Encode(resp)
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
	// A target named by id is kept in the session as it is and found again when
	// the file is placed (a folder renamed meanwhile still gets the file).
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

// uploadTargetFrom builds the upload target of the parameters a request gave.
func uploadTargetFrom(parentID, id, name string) storage.UploadTarget {
	return storage.UploadTarget{ParentID: strings.TrimSpace(parentID), ID: strings.TrimSpace(id), Name: strings.TrimSpace(name)}
}

// checkTarget validates an upload target named by id before the file is
// received: not combined with a path, a single file, a folder (or file) that can
// be found right now. It answers the request and reports false when not.
func (u *multipartUpload) checkTarget(filename string) bool {
	t := u.target
	fail := func(status int, msg, code string) bool {
		u.cleanup()
		WriteErrorCode(u.w, u.r, status, msg, code)
		return false
	}
	if u.targetDir != "" || u.r.URL.Query().Get("path") != "" || (t.ParentID != "" && t.ID != "") {
		return fail(http.StatusBadRequest, "Give the target either by path or by id, not both", codePathAndID)
	}
	if !storage.ValidItemID(t.ParentID) && t.ParentID != "" || !storage.ValidItemID(t.ID) && t.ID != "" {
		return fail(http.StatusBadRequest, "Invalid item id", codeInvalidID)
	}
	if !u.s.itemsOn() {
		return fail(http.StatusBadRequest, "This server does not keep item ids", "ids_unsupported")
	}
	if t.ID != "" && t.Name != "" {
		return fail(http.StatusBadRequest, "name goes with parent_id; an upload by id keeps the file's name", "invalid_request")
	}
	if t.Name != "" && !storage.ValidItemName(t.Name) {
		return fail(http.StatusBadRequest, "A single, valid file name is required", "invalid_name")
	}
	if len(u.spooled) > 0 && (t.ID != "" || t.Name != "") {
		return fail(http.StatusBadRequest, "id and name work on a single file", "invalid_request")
	}
	if err := u.s.storage.CheckUploadTarget(t, filename); err != nil {
		u.cleanup()
		WriteFSError(u.w, u.r, err, "Upload destination not found")
		return false
	}
	return true
}

// retryablePlacement reports whether an upload that could not be placed should
// keep its data: the target may be found again shortly.
func retryablePlacement(err error) bool {
	return errors.Is(err, storage.ErrIDStale) || errors.Is(err, storage.ErrIndexRebuilding)
}

// failPlacement answers an upload (the first request) whose target named by id
// could not be resolved or filled. A resumable session whose target is only
// stale for the moment is kept.
func (u *multipartUpload) failPlacement(err error) {
	if u.sess == nil || !retryablePlacement(err) {
		u.cleanup()
	}
	if errors.Is(err, storage.ErrETagMismatch) {
		WriteETagMismatch(u.w, u.r)
		return
	}
	if _, _, ok := storage.IDErrorCode(err); ok || errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrNotAFile) || errors.Is(err, storage.ErrInvalidPath) {
		WriteFSError(u.w, u.r, err, "Upload destination not found")
		return
	}
	u.s.failUpload(u.w, u.r, err)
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
