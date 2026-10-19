package storage

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func newRecoveryStorage(t *testing.T) *Storage {
	t.Helper()
	root := t.TempDir()
	s, err := New(Options{RootDir: root, TrashDir: filepath.Join(root, ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// forgetSessions drops the in-memory sessions, like a restart of the server.
func forgetSessions() {
	activeUploadsMu.Lock()
	activeUploads = make(map[string]*ActiveUpload)
	activeUploadsMu.Unlock()
}

func startSpool(t *testing.T, s *Storage, id string, content []byte) *ActiveUpload {
	t.Helper()
	spool, err := s.UploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(spool, UploadTempPrefix+id)
	if err := os.WriteFile(tmp, content, 0600); err != nil {
		t.Fatal(err)
	}
	u := &ActiveUpload{UploadID: id, TmpPath: tmp, DestDir: s.rootDir, Filename: id + ".bin", LastActivity: time.Now()}
	if err := s.StartUpload(u); err != nil {
		t.Fatal(err)
	}
	return u
}

// After a crash the spool can hold a tail the sidecar never counted. That tail
// may not have reached the disk, so it is cut off and the client resends it.
func TestRecoveryCutsSpoolTailPastLastCheckpoint(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	u := startSpool(t, s, "tail-1", []byte("0123456789AB"))
	if err := s.CheckpointUpload(u, 10); err != nil {
		t.Fatal(err)
	}
	forgetSessions()

	got := s.GetActiveUpload("tail-1")
	if got == nil {
		t.Fatal("session was not recovered from its sidecar")
	}
	if got.BytesRcvd != 10 {
		t.Fatalf("recovered offset %d, want 10", got.BytesRcvd)
	}
	data, err := os.ReadFile(got.TmpPath)
	if err != nil || string(data) != "0123456789" {
		t.Fatalf("spool holds %q (%v), want the checkpointed 10 bytes", data, err)
	}
}

// A spool shorter than the sidecar claims has lost data; resuming it would
// splice the client's next bytes onto a hole.
func TestRecoveryDropsSpoolThatLostData(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	u := startSpool(t, s, "lost-1", []byte("0123456789"))
	if err := s.CheckpointUpload(u, 10); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(u.TmpPath, 4); err != nil {
		t.Fatal(err)
	}
	forgetSessions()

	if got := s.GetActiveUpload("lost-1"); got != nil {
		t.Fatalf("session with a damaged spool was recovered: %+v", got)
	}
	if _, err := os.Stat(u.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("damaged spool was kept (stat err: %v)", err)
	}
	if _, err := s.LoadUploadMeta("lost-1"); err == nil {
		t.Fatal("sidecar of a damaged session was kept")
	}
}

func TestRecoveryKeepsConsistentSpool(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	u := startSpool(t, s, "ok-1", []byte("abcdef"))
	if err := s.CheckpointUpload(u, 6); err != nil {
		t.Fatal(err)
	}
	u.ExpectedSize, u.ExpectedSHA256 = 20, "aa"
	if err := s.CheckpointUpload(u, 6); err != nil {
		t.Fatal(err)
	}
	forgetSessions()

	got := s.GetActiveUpload("ok-1")
	if got == nil || got.BytesRcvd != 6 || got.ExpectedSize != 20 || got.ExpectedSHA256 != "aa" {
		t.Fatalf("recovered session lost its state: %+v", got)
	}
}

func TestStartUploadRefusesBusySessionAndReplacesIdleOne(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	first := startSpool(t, s, "dup-1", []byte("old"))

	spool, _ := s.UploadSpoolDir()
	second := &ActiveUpload{UploadID: "dup-1", TmpPath: filepath.Join(spool, UploadTempPrefix+"dup-1-new"), DestDir: s.rootDir, Filename: "x", LastActivity: time.Now()}
	if err := os.WriteFile(second.TmpPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.StartUpload(second); !errors.Is(err, ErrUploadInProgress) {
		t.Fatalf("starting over a busy session: %v, want ErrUploadInProgress", err)
	}

	first.InProgress = 0
	if err := s.StartUpload(second); err != nil {
		t.Fatalf("replacing an idle session: %v", err)
	}
	if _, err := os.Stat(first.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("spool of the replaced session was kept (stat err: %v)", err)
	}
}

// A session that sat idle for longer than the limit is gone, with its data,
// whether it is held in memory or only exists as a sidecar.
func TestIdleSessionsExpire(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	old := activeUploadIdleTTL
	activeUploadIdleTTL = time.Hour
	t.Cleanup(func() { activeUploadIdleTTL = old })

	// in memory
	u := startSpool(t, s, "idle-1", []byte("abc"))
	u.LastActivity = time.Now().Add(-2 * time.Hour)
	if got := s.GetActiveUpload("idle-1"); got != nil {
		t.Fatalf("idle session still served: %+v", got)
	}
	if _, err := os.Stat(u.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("idle session's spool was kept (%v)", err)
	}

	// only a sidecar, as after a restart
	u2 := startSpool(t, s, "idle-2", []byte("abc"))
	u2.LastActivity = time.Now().Add(-2 * time.Hour)
	if err := s.SaveUploadMeta(u2); err != nil {
		t.Fatal(err)
	}
	forgetSessions()
	if got := s.GetActiveUpload("idle-2"); got != nil {
		t.Fatalf("idle sidecar session still served: %+v", got)
	}
	if _, err := os.Stat(u2.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("idle sidecar session's spool was kept (%v)", err)
	}

	// the periodic reaper clears them too
	u3 := startSpool(t, s, "idle-3", []byte("abc"))
	u3.LastActivity = time.Now().Add(-2 * time.Hour)
	s.ReapStaleUploadSpools()
	if _, err := os.Stat(u3.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("reaper kept an idle session's spool (%v)", err)
	}
}

// A busy session whose request can be cancelled is handed to the new request
// once the old one has let go; the old session's spool file is deleted.
func TestStartUploadTakesOverCancellableSession(t *testing.T) {
	s := newRecoveryStorage(t)
	t.Cleanup(forgetSessions)
	first := startSpool(t, s, "dup-2", []byte("old"))
	first.SetCancel(func() {
		go func() {
			time.Sleep(30 * time.Millisecond)
			atomic.StoreInt32(&first.InProgress, 0)
		}()
	})

	spool, _ := s.UploadSpoolDir()
	second := &ActiveUpload{UploadID: "dup-2", TmpPath: filepath.Join(spool, UploadTempPrefix+"dup-2-new"), DestDir: s.rootDir, Filename: "x", LastActivity: time.Now()}
	if err := os.WriteFile(second.TmpPath, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.StartUpload(second); err != nil {
		t.Fatalf("taking over a cancellable session: %v", err)
	}
	if got := s.GetActiveUpload("dup-2"); got != second {
		t.Fatal("the new request does not own the session")
	}
	if _, err := os.Stat(first.TmpPath); !os.IsNotExist(err) {
		t.Fatalf("spool of the replaced session was kept (stat err: %v)", err)
	}

	// A holder that does not stop within the wait keeps the session.
	old := uploadHandoverWait
	uploadHandoverWait = 50 * time.Millisecond
	t.Cleanup(func() { uploadHandoverWait = old })
	second.SetCancel(func() {})
	third := &ActiveUpload{UploadID: "dup-2", TmpPath: second.TmpPath + "3", DestDir: s.rootDir, Filename: "x", LastActivity: time.Now()}
	if err := s.StartUpload(third); !errors.Is(err, ErrUploadInProgress) {
		t.Fatalf("a holder that never stops: %v, want ErrUploadInProgress", err)
	}
}
