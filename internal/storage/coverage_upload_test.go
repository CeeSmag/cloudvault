package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestUploadSpool_TakeOverReconcileReapAndTargetPlacement(t *testing.T) {
	origWait, origGrace := uploadHandoverWait, uploadCancelGrace
	uploadHandoverWait = 50 * time.Millisecond
	uploadCancelGrace = 30 * time.Millisecond
	t.Cleanup(func() {
		uploadHandoverWait = origWait
		uploadCancelGrace = origGrace
	})

	// TakeOver & Acquire: active upload with cancel hook yields cleanly.
	u := &ActiveUpload{UploadID: "cov-up-1"}
	atomic.StoreInt32(&u.InProgress, 1)
	u.SetCancel(func() {
		atomic.StoreInt32(&u.InProgress, 0)
	})
	if !u.Acquire() {
		t.Fatal("Acquire should take over cancellable upload")
	}
	u.ClearCancel()

	// Uncancellable busy upload fails TakeOver and Acquire.
	uBusy := &ActiveUpload{UploadID: "cov-up-busy"}
	atomic.StoreInt32(&uBusy.InProgress, 1)
	if uBusy.Acquire() {
		t.Fatal("Acquire should fail when holder has no cancel func")
	}
	// Cancellable holder that refuses to release times out.
	uStuck := &ActiveUpload{UploadID: "cov-up-stuck"}
	atomic.StoreInt32(&uStuck.InProgress, 1)
	uStuck.SetCancel(func() {})
	if uStuck.TakeOver() {
		t.Fatal("TakeOver should time out when holder never clears InProgress")
	}

	st, root := newStorageWithIndex(t)
	ctx := context.Background()
	if err := st.Mkdir(ctx, "/uploads"); err != nil {
		t.Fatal(err)
	}
	dirRef := st.eventRef(filepath.Join(root, "uploads"))

	// Invalid IDs handled cleanly
	if _, err := st.LoadUploadMeta("../bad"); !errors.Is(err, ErrInvalidUploadID) {
		t.Fatalf("LoadUploadMeta bad id = %v", err)
	}
	if err := st.StartUpload(nil); !errors.Is(err, ErrInvalidUploadID) {
		t.Fatalf("StartUpload(nil) = %v", err)
	}
	if st.GetActiveUpload("../bad") != nil {
		t.Fatal("GetActiveUpload bad id should return nil")
	}
	st.DeleteUploadMeta("../bad")
	st.RegisterActiveUpload(nil)
	st.RemoveActiveUpload("../bad")

	// SaveUploadMeta + reconcileSpool (longer tail gets truncated, shorter spool gets dropped)
	spoolDir, err := st.UploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	tmpLong := filepath.Join(spoolDir, UploadTempPrefix+"long")
	if err := os.WriteFile(tmpLong, []byte("0123456789"), 0644); err != nil {
		t.Fatal(err)
	}
	uLong := &ActiveUpload{
		UploadID:     "cov-reconcile-long",
		TmpPath:      tmpLong,
		DestDir:      filepath.Join(root, "uploads"),
		Filename:     "long.bin",
		BytesRcvd:    4,
		LastActivity: time.Now(),
	}
	if err := st.SaveUploadMeta(uLong); err != nil {
		t.Fatal(err)
	}
	got := st.GetActiveUpload(uLong.UploadID)
	if got == nil {
		t.Fatal("expected recovered upload after truncating tail")
	}
	if fi, err := os.Stat(tmpLong); err != nil || fi.Size() != 4 {
		t.Fatalf("truncated spool size = %v, %v, want 4", fi, err)
	}
	st.RemoveActiveUpload(uLong.UploadID)
	st.RemoveSpool(tmpLong)

	// Shorter spool than sidecar claims -> dropped
	tmpShort := filepath.Join(spoolDir, UploadTempPrefix+"short")
	if err := os.WriteFile(tmpShort, []byte("12"), 0644); err != nil {
		t.Fatal(err)
	}
	uShort := &ActiveUpload{
		UploadID:     "cov-reconcile-short",
		TmpPath:      tmpShort,
		BytesRcvd:    10,
		LastActivity: time.Now(),
	}
	if err := st.SaveUploadMeta(uShort); err != nil {
		t.Fatal(err)
	}
	if st.GetActiveUpload(uShort.UploadID) != nil {
		t.Fatal("shorter spool should not recover")
	}

	// Expired sidecar & expired in-memory upload + ReapStaleUploadSpools
	tmpExp := filepath.Join(spoolDir, UploadTempPrefix+"expired")
	if err := os.WriteFile(tmpExp, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	uExp := &ActiveUpload{
		UploadID:     "cov-expired",
		TmpPath:      tmpExp,
		BytesRcvd:    3,
		LastActivity: oldTime,
	}
	if err := st.SaveUploadMeta(uExp); err != nil {
		t.Fatal(err)
	}
	if st.GetActiveUpload(uExp.UploadID) != nil {
		t.Fatal("expired sidecar should return nil")
	}

	// Orphaned spool file older than 30m gets reaped; fresh one stays.
	orphan := filepath.Join(spoolDir, UploadTempPrefix+"orphan")
	if err := os.WriteFile(orphan, []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(orphan, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	// Expired in-memory entry gets reaped too.
	st.RegisterActiveUpload(&ActiveUpload{
		UploadID:     "cov-mem-expired",
		TmpPath:      filepath.Join(spoolDir, UploadTempPrefix+"memexp"),
		LastActivity: oldTime,
	})
	st.ReapStaleUploadSpools()
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatal("expected old orphan spool to be reaped")
	}

	// StartUpload replacing an idle previous upload with different TmpPath + CheckpointUpload
	tmp1 := filepath.Join(spoolDir, UploadTempPrefix+"s1")
	tmp2 := filepath.Join(spoolDir, UploadTempPrefix+"s2")
	_ = os.WriteFile(tmp1, []byte("a"), 0644)
	_ = os.WriteFile(tmp2, []byte("ab"), 0644)
	u1 := &ActiveUpload{UploadID: "cov-replace", TmpPath: tmp1, LastActivity: time.Now()}
	if err := st.StartUpload(u1); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckpointUpload(u1, 1); err != nil {
		t.Fatal(err)
	}
	atomic.StoreInt32(&u1.InProgress, 0)
	u2 := &ActiveUpload{UploadID: "cov-replace", TmpPath: tmp2, LastActivity: time.Now()}
	if err := st.StartUpload(u2); err != nil {
		t.Fatal(err)
	}
	st.RemoveActiveUpload("cov-replace")

	// PlaceUploadByTarget, CheckUploadTarget, UploadTargetPath (ParentID, conflict=skip, ID overwrite, If-Match mismatch, non-file ID)
	tgt := UploadTarget{ParentID: dirRef.ID, Name: "target.txt"}
	if !tgt.IsSet() {
		t.Fatal("target should be set")
	}
	if err := st.CheckUploadTarget(tgt, "fallback.txt"); err != nil {
		t.Fatalf("CheckUploadTarget: %v", err)
	}
	if full, err := st.UploadTargetPath(tgt, "fallback.txt"); err != nil || filepath.Base(full) != "target.txt" {
		t.Fatalf("UploadTargetPath = (%q, %v)", full, err)
	}
	if err := st.CheckUploadTarget(UploadTarget{ParentID: dirRef.ID, Name: "../bad"}, ""); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("bad target name err = %v", err)
	}
	if err := st.CheckUploadTarget(UploadTarget{ID: dirRef.ID}, ""); !errors.Is(err, ErrNotAFile) {
		t.Fatalf("directory as file target err = %v, want ErrNotAFile", err)
	}

	tmpPlace := filepath.Join(spoolDir, UploadTempPrefix+"place1")
	if err := os.WriteFile(tmpPlace, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	placed, err := st.PlaceUploadByTarget(tmpPlace, tgt, "fallback.txt", "overwrite", "")
	if err != nil || placed.Path != "/uploads/target.txt" || placed.Replaced || placed.ID == "" {
		t.Fatalf("PlaceUploadByTarget = (%+v, %v)", placed, err)
	}

	// conflict=skip when file already exists
	tmpSkip := filepath.Join(spoolDir, UploadTempPrefix+"skip")
	_ = os.WriteFile(tmpSkip, []byte("v2"), 0644)
	skipped, err := st.PlaceUploadByTarget(tmpSkip, tgt, "target.txt", "skip", "")
	if err != nil || !skipped.Skipped {
		t.Fatalf("PlaceUploadByTarget skip = (%+v, %v)", skipped, err)
	}
	st.RemoveSpool(tmpSkip)

	// Overwrite by file ID with bad If-Match -> ErrETagMismatch; with empty If-Match -> Replaced=true
	tmpOv := filepath.Join(spoolDir, UploadTempPrefix+"ov")
	_ = os.WriteFile(tmpOv, []byte("v3"), 0644)
	if _, err := st.PlaceUploadByTarget(tmpOv, UploadTarget{ID: placed.ID}, "x", "overwrite", `"wrong-etag"`); !errors.Is(err, ErrETagMismatch) {
		t.Fatalf("bad If-Match err = %v, want ErrETagMismatch", err)
	}
	ov, err := st.PlaceUploadByTarget(tmpOv, UploadTarget{ID: placed.ID}, "x", "overwrite", "")
	if err != nil || !ov.Replaced || ov.ID != placed.ID {
		t.Fatalf("overwrite by ID = (%+v, %v)", ov, err)
	}

	// ActiveUpload.Target()
	au := &ActiveUpload{ParentID: dirRef.ID, FileID: placed.ID, TargetName: "target.txt"}
	if gotT := au.Target(); gotT.ParentID != dirRef.ID || gotT.ID != placed.ID || gotT.Name != "target.txt" {
		t.Fatalf("Target() = %+v", gotT)
	}
}
