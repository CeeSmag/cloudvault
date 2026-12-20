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

// idHelpers are the item ID hooks (itemids.go). A function that changes the
// storage folder must call one of them, or be listed in idExempt with the reason
// it needs no ID handling.
func isIDHelper(name string) bool {
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return strings.HasPrefix(name, "idx") || name == "idBefore" || name == "idLookup" || name == "uploadID" ||
		name == "recheckUploadID" || name == "carryID" || name == "publishSaved" ||
		name == "mkdirAll" || name == "EnsureDir" || name == "moveReplacing" || name == "putInTrash" ||
		name == "copyTree" || name == "commitCopy" || name == "copyThenRemove"
}

// idExempt lists the functions that change files but need no ID handling.
var idExempt = map[string]string{
	"internal/storage/upload.go:Storage.UploadSpoolDir":            ".cache/uploads has no IDs",
	"internal/storage/upload.go:Storage.SaveUploadMeta":            "sidecar in .cache/uploads",
	"internal/storage/upload.go:Storage.DeleteUploadMeta":          "sidecar in .cache/uploads",
	"internal/storage/upload.go:Storage.reconcileSpool":            "spool file in .cache/uploads",
	"internal/storage/quota.go:Storage.RemoveSpool":                "spool file in .cache/uploads",
	"internal/storage/durable.go:SyncFile":                         "opens the file only to fsync it",
	"internal/storage/durable.go:WriteFileAtomic":                  "writes manifests and sidecars; items are saved by Storage.WriteFile",
	"internal/storage/durable.go:writeTemp":                        "hidden temp file; its callers tag it",
	"internal/storage/replace.go:Storage.rename":                   "the single os.Rename wrapper; the callers handle IDs",
	"internal/storage/replace.go:Storage.renameNoReplace":          "the single no-clobber rename wrapper; the callers handle IDs",
	"internal/storage/replace.go:Storage.moveNew":                  "moveReplacing places the moved item",
	"internal/storage/replace.go:Storage.restoreReplaced":          "puts back what putInTrash took away; the index was not told yet",
	"internal/storage/trash.go:Storage.discardTrashItem":           "undoes a hard link in .trash before the index was told",
	"internal/storage/ops.go:Storage.ReapDeleting":                 "finishes deletions in .cache/deleting, retired when parked",
	"internal/storage/copy_move.go:Storage.copyOnto":               "tags the copy (copyTree), writes its rows (idxPutTree)",
	"internal/storage/storage.go:New":                              "creates the root and the trash folder at startup",
	"internal/storage/copy_move.go:Storage.CopyInternal":           "copyTree with idsCarry",
	"internal/storage/copy_move.go:Storage.copyCounted":            "copyTree with idsFresh",
	"internal/storage/ops.go:Storage.SetTimes":                     "same inode: the ID stays",
	"internal/storage/trash.go:Storage.DeletePermanentlyFromTrash": "retires through idxRetireTrash",
	"internal/storage/checksum.go:RecordSHA256":                    "other attributes only",
	"internal/storage/syncdirs.go:Storage.copyThenRemove":          "CopyInternal carries the IDs",
	"internal/storage/upload.go:Storage.ReapStaleUploadSpools":     "reaps expired upload cache files and sidecars inside .cache/uploads",
	"internal/storage/upload.go:Storage.collectClaimedSpools":      "removes expired sidecars inside .cache/uploads",
	"internal/storage/copy_move.go:Storage.copyTree":               "tags every copied file/dir via tagCopiedItem",
	"internal/storage/copy_move.go:Storage.copySingleFile":         "tags the copied file via tagCopiedItem",
	"internal/storage/trash.go:Storage.loadTrashForRestore":        "removes orphan .meta.json inside .trash when its target is missing",
}

func TestItemIDs_EveryMutationPathHandlesIDsOrIsListed(t *testing.T) {
	var offenders []string
	seen := map[string]bool{}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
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
			mutates, handles := false, false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					name := callName(call)
					mutates = mutates || mutatingCalls[name]
					handles = handles || isIDHelper(name)
				}
				return true
			})
			key := funcKey("internal/storage/"+file, fd)
			if _, ok := idExempt[key]; ok {
				seen[key] = true
			}
			if mutates && !handles {
				if _, ok := idExempt[key]; !ok {
					offenders = append(offenders, key)
				}
			}
		}
	}
	sort.Strings(offenders)
	for _, key := range offenders {
		t.Errorf("%s changes files but never handles item IDs.\n"+
			"  Call the hooks of itemids.go (idBefore before the change, idxPlaceAs / idxTrashed / idxRetire after it), "+
			"or list it in `idExempt` with the reason.", key)
	}
	for key := range idExempt {
		if !seen[key] {
			t.Errorf("idExempt lists %s, which no longer exists: remove the entry", key)
		}
	}
}
