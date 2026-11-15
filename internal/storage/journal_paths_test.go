package storage_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// mutatingCalls are the calls that change the storage folder.
var mutatingCalls = map[string]bool{
	"os.Rename": true, "os.Remove": true, "os.RemoveAll": true, "os.WriteFile": true,
	"os.Create": true, "os.CreateTemp": true, "os.Mkdir": true, "os.MkdirAll": true,
	"os.OpenFile": true, "os.Truncate": true, "os.Chtimes": true, "os.Symlink": true,
	"os.Link": true, "syscall.Rename": true, "syscall.Unlink": true, "syscall.Mkdir": true,
	"syscall.Rmdir": true, "WriteFileAtomic": true,
	"s.rename": true, "s.renameNoReplace": true,
}

// recorders are the journal helpers (journal_record.go). A function that
// changes the storage folder must call one of them.
var recorders = map[string]bool{
	"record": true, "recordInfo": true, "recordRemovedRef": true, "recordRaw": true, "recordRename": true,
	"mkdirAll": true, "EnsureDir": true, "RecordUpload": true, "emit": true,
}

// unjournaled lists the functions that change files without journaling, each
// with the reason. A new mutation path is not on this list: the test below
// fails until it records an event or is added here with a reason.
var unjournaled = map[string]string{
	// spool, cache and metadata below .cache, which is never journaled
	"internal/storage/upload.go:Storage.UploadSpoolDir":            ".cache/uploads is not journaled",
	"internal/storage/upload.go:Storage.SaveUploadMeta":            "sidecar in .cache/uploads",
	"internal/storage/upload.go:Storage.DeleteUploadMeta":          "sidecar in .cache/uploads",
	"internal/storage/upload.go:Storage.reconcileSpool":            "spool file in .cache/uploads",
	"internal/storage/upload.go:Storage.PlaceUpload":               "the caller records after it set the final time and checksum (RecordUpload)",
	"internal/storage/upload.go:Storage.placeUpload":               "PlaceUpload and PlaceUploadByTarget: the caller records after it set the final time and checksum (RecordUpload)",
	"internal/storage/quota.go:Storage.RemoveSpool":                "spool file in .cache/uploads",
	"internal/api/upload_resume.go:Server.receiveResumeChunk":      "appends to the spool file in .cache/uploads; the publish records (RecordUpload)",
	"internal/api/upload.go:multipartUpload.receiveFile":           "writes the spool file in .cache/uploads; publish records (RecordUpload)",
	"internal/api/upload_spool.go:applyClientMtime":                "the caller records after it (RecordUpload)",
	"internal/storage/media.go:GenerateExternalThumb":              "thumbnail cache in .cache",
	"internal/storage/media.go:pdfThumb":                           "thumbnail cache in .cache",
	"internal/api/media.go:Server.handleThumbnail":                 "thumbnail cache in .cache",
	"internal/api/media.go:writeAndServeThumbnail":                 "thumbnail cache in .cache",
	"internal/api/media.go:Server.serveExternalThumb":              "thumbnail cache in .cache",
	"internal/api/hls.go:hlsManager.getOrCreateSession":            "HLS cache in .cache",
	"internal/api/hls.go:hlsSession.startFFmpegLocked":             "HLS cache in .cache",
	"internal/api/hls.go:hlsSession.stopAndRemove":                 "HLS cache in .cache",
	"internal/api/hls.go:hlsSession.trimBefore":                    "HLS cache in .cache",
	"internal/storage/durable.go:SyncFile":                         "opens the file only to fsync it, nothing changes",
	"internal/storage/journal.go:Journal.OpenJournalFile":          "the journal's own file in .cache/journal",
	"internal/storage/journal.go:rewriteJournal":                   "the journal's own file in .cache/journal",
	"internal/api/idempotency_store.go:idemStore.open":             "the idempotency answers' own file in .cache/idempotency",
	"internal/api/idempotency_store.go:writeIdemFile":              "the idempotency answers' own file in .cache/idempotency",
	"internal/storage/replace.go:Storage.rename":                   "the single os.Rename wrapper; the callers record",
	"internal/storage/replace.go:Storage.renameNoReplace":          "the single no-clobber rename wrapper; the callers record",
	"internal/storage/replace.go:Storage.moveNew":                  "the callers (moveReplacing) record the move",
	"internal/storage/replace.go:Storage.moveReplacing":            "the callers (Cut, CutMultiple, Copy) record the move and the removal of the replaced item",
	"internal/storage/replace.go:Storage.restoreReplaced":          "puts back what moveReplacing took away: the caller only reports the error",
	"internal/storage/trash.go:Storage.putInTrash":                 "the callers (MoveToTrash, Cut, Copy) record the removal",
	"internal/storage/trash.go:Storage.discardTrashItem":           "removes a trash link inside .trash, which is never journaled",
	"internal/storage/syncdirs.go:Storage.copyThenRemove":          "the callers (moveNew, putInTrash, RestoreTrash) record the move",
	"internal/storage/ops.go:Storage.ReapDeleting":                 "finishes deletions already parked in .cache/deleting, which is never journaled",
	"internal/storage/copy_move.go:Storage.commitCopy":             "copyOnto records the copy after the commit",
	"internal/storage/copy_move.go:Storage.copyOnto":               "Copy and CopyMultiple record the copy",
	"internal/storage/durable.go:WriteFileAtomic":                  "the callers record",
	"internal/storage/durable.go:writeTemp":                        "the temp file is hidden and not journaled; the callers (CreateFile, WriteFile) publish and record it",
	"internal/storage/ops.go:Storage.publishSaved":                 "WriteFile records the saved file after it",
	"internal/storage/storage.go:New":                              "creates the root and the trash folder at startup",
	"internal/storage/copy_move.go:Storage.CopyInternal":           "a move between file systems or the restore/trash fallback: the caller records the move",
	"internal/storage/copy_move.go:Storage.copyTree":               "the callers (Copy, CopyMultiple, the move fallbacks) record",
	"internal/storage/copy_move.go:Storage.copyCounted":            "the callers record",
	"internal/storage/trash.go:Storage.DeletePermanentlyFromTrash": "purging inside .trash is never journaled",
	"internal/storage/trash.go:Storage.EmptyTrash":                 "purging inside .trash is never journaled",
	"internal/storage/trash.go:Storage.PurgeExpiredTrash":          "purging inside .trash is never journaled",
	"internal/storage/checksum.go:RecordSHA256":                    "extended attributes only, the file content and times stay",
}

func funcKey(rel string, fd *ast.FuncDecl) string {
	name := fd.Name.Name
	if fd.Recv != nil && len(fd.Recv.List) == 1 {
		t := fd.Recv.List[0].Type
		if star, ok := t.(*ast.StarExpr); ok {
			t = star.X
		}
		if id, ok := t.(*ast.Ident); ok {
			name = id.Name + "." + name
		}
	}
	return rel + ":" + name
}

func callName(call *ast.CallExpr) string {
	switch f := call.Fun.(type) {
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			return id.Name + "." + f.Sel.Name
		}
		return "." + f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return ""
}

func TestJournal_EveryMutationPathRecordsOrIsListed(t *testing.T) {
	var offenders []string
	seenListed := map[string]bool{}
	for _, dir := range []string{".", "../api"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			rel := "internal/storage/" + filepath.Base(file)
			if dir != "." {
				rel = "internal/api/" + filepath.Base(file)
			}
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Body == nil {
					continue
				}
				mutates, records := false, false
				ast.Inspect(fd.Body, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					name := callName(call)
					if mutatingCalls[name] {
						mutates = true
					}
					if i := strings.LastIndex(name, "."); i >= 0 && recorders[name[i+1:]] {
						records = true
					} else if recorders[name] {
						records = true
					}
					return true
				})
				key := funcKey(rel, fd)
				if _, listed := unjournaled[key]; listed {
					seenListed[key] = true
				}
				if mutates && !records {
					if _, listed := unjournaled[key]; !listed {
						offenders = append(offenders, key)
					}
				}
			}
		}
	}
	sort.Strings(offenders)
	for _, key := range offenders {
		t.Errorf("%s changes files but never records a journal event.\n"+
			"  Call s.record*/RecordUpload (journal_record.go) after the operation succeeded, "+
			"or list it in `unjournaled` with the reason it needs no event.", key)
	}
	for key := range unjournaled {
		if !seenListed[key] {
			t.Errorf("unjournaled lists %s, which no longer exists: remove the entry", key)
		}
	}
}
