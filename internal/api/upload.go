package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
)

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	uploadID, uploadOffset, ok := uploadTarget(w, r)
	if !ok {
		return
	}
	if uploadID != "" && uploadOffset > 0 {
		if diag.IsVerboseDebug() {
			diag.LogDebug("UPLOAD", "Resuming upload %s at offset %d [request_id=%s]", uploadID, uploadOffset, RequestID(r))
		}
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
	if diag.IsVerboseDebug() {
		diag.LogDebug("UPLOAD", "Upload started (id=%q, bytes=%d) [request_id=%s]", uploadID, incoming, RequestID(r))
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
		ServerError(w, r, "Failed to create upload spool directory", err)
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
	if diag.IsVerboseDebug() {
		diag.LogDebug("UPLOAD", "Upload committed (%d file(s), dest=%q, skipped=%d, %s) [request_id=%s]",
			len(u.spooled), destDir, len(u.skipped), time.Since(started).Round(time.Millisecond), RequestID(r))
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
	formBytes    int64
	formParts    int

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
	if u.formParts >= maxFormParts || u.formBytes >= maxTotalFormBytes {
		u.cleanup()
		WriteError(u.w, u.r, http.StatusRequestEntityTooLarge, "Too many form fields in upload request")
		return false
	}
	rem := maxTotalFormBytes - u.formBytes
	if rem > maxFormFieldBytes {
		rem = maxFormFieldBytes
	}
	buf, err := io.ReadAll(io.LimitReader(part, rem+1))
	if err != nil {
		u.cleanup()
		u.s.failUpload(u.w, u.r, err)
		return false
	}
	if int64(len(buf)) > rem {
		u.cleanup()
		WriteError(u.w, u.r, http.StatusRequestEntityTooLarge, "Upload form metadata exceeds limit")
		return false
	}
	u.formParts++
	u.formBytes += int64(len(buf))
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
	if u.s.storage.IsOSJunk(cleanFilename) {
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
		ServerError(u.w, u.r, "Failed to allocate temporary upload spool", err)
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
			ServerError(u.w, u.r, "Failed to record upload progress", err)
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
			ServerError(u.w, u.r, "Failed to create destination directory", err)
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
