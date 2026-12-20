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
	"strconv"
	"strings"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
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
	ServerError(w, r, "Failed to upload file", err)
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
		ServerError(w, r, "Failed to verify the upload", err)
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
	files, formParts := 0, 0
	var formBytes int64
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if part.FileName() == "" {
			if err := readResumeFormPart(part, form, &formParts, &formBytes); err != nil {
				return err
			}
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

func readResumeFormPart(part *multipart.Part, form map[string][]string, formParts *int, formBytes *int64) error {
	if *formParts >= maxFormParts || *formBytes >= maxTotalFormBytes {
		return fmt.Errorf("%w: form metadata exceeds limit", errBadResumeBody)
	}
	rem := min(maxTotalFormBytes-*formBytes, maxFormFieldBytes)
	buf, err := io.ReadAll(io.LimitReader(part, rem+1))
	if err != nil {
		return err
	}
	if int64(len(buf)) > rem {
		return fmt.Errorf("%w: form metadata exceeds limit", errBadResumeBody)
	}
	*formParts++
	*formBytes += int64(len(buf))
	form[part.FormName()] = append(form[part.FormName()], string(buf))
	return nil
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
