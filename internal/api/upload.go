package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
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
func respondSkippedOnly(w http.ResponseWriter, uploadID string, skipped []string) {
	resp := map[string]any{"success": true, "uploaded": []string{}, "skipped": skipped}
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
		respondSkippedOnly(w, uploadID, []string{active.Filename})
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
	if active.IfMatch != "" && active.DestDir != "" && active.Filename != "" {
		if _, ok := storage.MatchETag(active.IfMatch, filepath.Join(active.DestDir, active.Filename)); !ok {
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

	if err := os.MkdirAll(active.DestDir, 0755); err != nil {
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

	destFile, destFilename, ok := storage.ResolveConflictFilename(active.DestDir, active.Filename, active.Conflict)
	if !ok {
		s.dropUpload(active)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "skipped": true})
		return
	}

	if err := s.storage.MoveUploadIntoPlace(active.TmpPath, destFile); err != nil {
		s.dropUpload(active)
		s.failUpload(w, r, err)
		return
	}

	s.storage.RemoveActiveUpload(uploadID)
	storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())
	applyClientMtime(destFile, active.Mtimes, 0)
	if sum != "" {
		storage.RecordSHA256(destFile, sum)
	}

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
	if info, err := os.Stat(destFile); err == nil {
		tag := storage.FileETag(info)
		w.Header().Set("ETag", tag)
		resp["etag"] = tag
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
	uploadID := strings.TrimSpace(r.Header.Get("Upload-ID"))
	if uploadID == "" {
		uploadID = strings.TrimSpace(r.URL.Query().Get("upload_id"))
	}
	if uploadID != "" && !storage.IsValidUploadID(uploadID) {
		WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_id format", "invalid_upload_id")
		return
	}

	var uploadOffset int64
	if v := headerOrQuery(r, "Upload-Offset", "upload_offset"); v != "" {
		off, err := strconv.ParseInt(v, 10, 64)
		if err != nil || off < 0 {
			WriteError(w, r, http.StatusBadRequest, "Invalid Upload-Offset header")
			return
		}
		uploadOffset = off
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

	type spooledUpload struct {
		tmpPath  string
		filename string
		bytes    int64
	}
	var spooled []*spooledUpload
	// skipped names the files that were accepted but not stored.
	skipped := []string{}
	var targetDir string
	var conflictMode string = "overwrite"
	var ifMatch string
	formValues := make(map[string][]string)

	// sess is the resumable session this request writes, when it has an
	// Upload-ID. Its spool file survives a dropped connection.
	var sess *storage.ActiveUpload
	releaseSess := func() {}
	defer func() {
		if sess != nil {
			releaseSess()
		}
	}()

	cleanup := func() {
		for _, sp := range spooled {
			s.storage.RemoveSpool(sp.tmpPath)
		}
		if sess != nil {
			s.storage.RemoveActiveUpload(uploadID)
		}
	}

	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			if sess != nil && isNetworkError(err) && len(spooled) > 0 {
				s.keepInterruptedUpload(sess, spooled[0].tmpPath)
				return
			}
			cleanup()
			s.failUpload(w, r, err)
			return
		}

		formName := part.FormName()
		fileName := part.FileName()

		if fileName == "" {
			buf, readErr := io.ReadAll(io.LimitReader(part, maxFormFieldBytes))
			if readErr != nil {
				cleanup()
				s.failUpload(w, r, readErr)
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
			}
			continue
		}

		cleanFilename := filepath.Base(fileName)
		if cleanFilename == "." || cleanFilename == ".." || cleanFilename == string(filepath.Separator) {
			cleanup()
			WriteError(w, r, http.StatusBadRequest, "Invalid file name in upload")
			return
		}

		// Desktop junk (Thumbs.db, .DS_Store, ...) is read and dropped when the
		// filter is on; the client is told it was skipped.
		if junk.IsOSJunk(cleanFilename) {
			if _, err := io.Copy(io.Discard, part); err != nil {
				cleanup()
				s.failUpload(w, r, err)
				return
			}
			skipped = append(skipped, cleanFilename)
			continue
		}

		if uploadID != "" && len(spooled) > 0 {
			cleanup()
			WriteErrorCode(w, r, http.StatusBadRequest, "A resumable upload session carries a single file", "single_file_session")
			return
		}

		tmpFile, err := os.CreateTemp(spoolDir, storage.UploadTempPrefix+"*")
		if err != nil {
			cleanup()
			WriteError(w, r, http.StatusInternalServerError, "Failed to allocate temporary upload spool")
			return
		}
		sp := &spooledUpload{tmpPath: tmpFile.Name(), filename: cleanFilename}
		// Recorded before it is written to, so cleanup also removes a spool
		// that failed half way.
		spooled = append(spooled, sp)

		if uploadID != "" {
			started, code, msg := s.startSession(r, uploadID, sp.tmpPath, cleanFilename, targetDir, conflictMode, ifMatch, formValues, declSize, declSHA)
			if started == nil {
				_ = tmpFile.Close()
				cleanup()
				status := http.StatusBadRequest
				if code == "upload_in_progress" {
					status = http.StatusConflict
				} else if code == "internal_error" {
					status = http.StatusInternalServerError
				}
				WriteErrorCode(w, r, status, msg, code)
				return
			}
			sess = started
			releaseSess = holdUpload(w, sess)
		}

		sw := newSpoolWriter(tmpFile, res, s.storage, sess)
		written, copyErr := io.Copy(sw, part)
		var flushErr error
		if sess != nil {
			_, flushErr = sw.flush()
		}
		closeErr := tmpFile.Close()

		if copyErr != nil {
			if sess != nil && isNetworkError(copyErr) {
				diag.LogWarn("UPLOAD", "Network interrupted for resumable upload %s", uploadID)
				return
			}
			cleanup()
			s.failUpload(w, r, copyErr)
			return
		}
		if flushErr != nil || closeErr != nil {
			cleanup()
			s.failUpload(w, r, errors.Join(flushErr, closeErr))
			return
		}
		sp.bytes = written
	}

	if len(spooled) == 0 {
		if len(skipped) > 0 {
			respondSkippedOnly(w, uploadID, skipped)
			return
		}
		WriteError(w, r, http.StatusBadRequest, "No file uploaded")
		return
	}

	// Declarations that arrived as form fields after the file part.
	if sess != nil {
		size, sha, err := formDeclared(formValues, 0)
		if err != nil {
			cleanup()
			WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
			return
		}
		if sess.ExpectedSize == 0 {
			sess.ExpectedSize = size
		}
		if sess.ExpectedSHA256 == "" {
			sess.ExpectedSHA256 = sha
		}
		// An upload with a declared length is only complete when that many
		// bytes have arrived; keep what came and let the client continue.
		if sess.ExpectedSize > 0 && spooled[0].bytes < sess.ExpectedSize {
			if err := s.storage.CheckpointUpload(sess, spooled[0].bytes); err != nil {
				cleanup()
				WriteError(w, r, http.StatusInternalServerError, "Failed to record upload progress")
				return
			}
			respondPartialUpload(w, sess, spooled[0].bytes)
			return
		}
	}

	// Verify every file against its declaration before any of them is published.
	sums := make([]string, len(spooled))
	for i, sp := range spooled {
		var size int64
		var sha string
		switch {
		case sess != nil:
			size, sha = sess.ExpectedSize, sess.ExpectedSHA256
		default:
			var err error
			size, sha, err = formDeclared(formValues, i)
			if err != nil {
				cleanup()
				WriteErrorCode(w, r, http.StatusBadRequest, "Invalid upload_length or sha256 field", "invalid_checksum")
				return
			}
			if len(spooled) == 1 {
				if size == 0 {
					size = declSize
				}
				if sha == "" {
					sha = declSHA
				}
			}
		}
		sum, err := storage.VerifySpool(r.Context(), sp.tmpPath, size, sha)
		if err != nil {
			if errors.Is(err, context.Canceled) && sess != nil {
				return
			}
			cleanup()
			s.failVerify(w, r, err)
			return
		}
		sums[i] = sum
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

	mtimes := formValues["mtimes"]
	uploaded := []string{}
	checksums := map[string]string{}
	var lastDestFile string
	var lastDestFilename string
	var lastWritten int64
	var lastSum string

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
			s.storage.RemoveSpool(sp.tmpPath)
			skipped = append(skipped, sp.filename) // conflict=skip
			continue
		}

		if err := s.storage.MoveUploadIntoPlace(sp.tmpPath, destFile); err != nil {
			cleanup()
			s.failUpload(w, r, err)
			return
		}

		storage.SetFileCreatedAttr(destFile, time.Now().UnixMilli())

		// Preserve client mtime if provided
		applyClientMtime(destFile, mtimes, i)
		if sums[i] != "" {
			storage.RecordSHA256(destFile, sums[i])
			checksums[destFilename] = sums[i]
		}

		uploaded = append(uploaded, destFilename)
		lastDestFile = destFile
		lastDestFilename = destFilename
		lastWritten = sp.bytes
		lastSum = sums[i]
	}

	if sess != nil {
		s.storage.RemoveActiveUpload(uploadID)
	}

	resp := map[string]any{
		"success":   true,
		"uploaded":  uploaded,
		"skipped":   skipped,
		"bytes":     lastWritten,
		"filename":  lastDestFilename,
		"directory": targetDir,
	}
	if lastSum != "" {
		resp["sha256"] = lastSum
	}
	if len(checksums) > 0 {
		resp["checksums"] = checksums
	}
	if sess != nil {
		resp["upload_id"] = uploadID
		resp["complete"] = true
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

// startSession registers the resumable session for the file part that is
// about to be received. On failure it returns a nil session with the error
// code and message to answer with.
func (s *Server) startSession(r *http.Request, uploadID, tmpPath, filename, targetDir, conflictMode, ifMatch string,
	form map[string][]string, declSize int64, declSHA string) (*storage.ActiveUpload, string, string) {
	q := r.URL.Query()
	if targetDir == "" {
		targetDir = q.Get("path")
	}
	if targetDir == "" {
		return nil, "destination_required", "Destination path required for resumable upload"
	}
	destDir, err := s.storage.SafePath(targetDir)
	if err != nil {
		return nil, "invalid_path", "Invalid destination path"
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
