package storage_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"cloudvault/internal/storage"
)

func origins(evs []storage.ChangeEvent) []string {
	var out []string
	for _, ev := range evs {
		out = append(out, ev.Op+" "+ev.Path+" origin="+ev.Origin)
	}
	return out
}

func wantOrigins(t *testing.T, evs []storage.ChangeEvent, origin string, wantEvents int) {
	t.Helper()
	if len(evs) != wantEvents {
		t.Fatalf("%d events, want %d: %v", len(evs), wantEvents, origins(evs))
	}
	for _, ev := range evs {
		if ev.Origin != origin {
			t.Fatalf("event %v has origin %q, want %q (all: %v)", ev, ev.Origin, origin, origins(evs))
		}
	}
}

func TestOrigin_EveryNamespaceOperationStampsItsEvents(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "src.txt"), "s")
	writeText(t, filepath.Join(root, "other.txt"), "o")
	writeText(t, filepath.Join(root, "victim.txt"), "v")
	writeText(t, filepath.Join(root, "multi", "a.txt"), "a")
	writeText(t, filepath.Join(root, "multi", "b.txt"), "b")
	writeText(t, filepath.Join(root, "gone.txt"), "g")
	ctx := storage.WithOrigin(context.Background(), "key-123")

	for _, tc := range []struct {
		name   string
		events int
		fn     func() error
	}{
		{"mkdir (and its new parents)", 2, func() error { return st.Mkdir(ctx, "/p/q") }},
		{"new file", 1, func() error { return st.CreateFile(ctx, "/p/q/f.txt", []byte("x")) }},
		{"rename", 1, func() error { _, err := st.Rename(ctx, "/src.txt", "/renamed.txt", ""); return err }},
		{"copy file", 1, func() error { _, _, err := st.Copy(ctx, "/renamed.txt", "/copy.txt", ""); return err }},
		{"copy folder into new parents", 3, func() error {
			_, _, err := st.Copy(ctx, "/multi", "/x/y/multi-copy", "")
			return err
		}},
		{"copy several", 1, func() error { _, _, err := st.CopyMultiple(ctx, []string{"/other.txt"}, "/p"); return err }},
		{"cut", 1, func() error { _, _, err := st.Cut(ctx, "/copy.txt", "/p", false, ""); return err }},
		{"cut with overwrite (remove + rename)", 2, func() error {
			_, _, err := st.Cut(ctx, "/renamed.txt", "/victim.txt", true, "")
			return err
		}},
		{"cut several", 2, func() error {
			moved, failed, _ := st.CutMultiple(ctx, []string{"/multi/a.txt", "/multi/b.txt"}, "/p/q", false)
			if len(moved) != 2 || len(failed) != 0 {
				return os.ErrInvalid
			}
			return nil
		}},
		{"trash", 1, func() error { _, err := st.MoveToTrash(ctx, "/p/q/a.txt", ""); return err }},
		{"permanent", 1, func() error { return st.RemovePermanently(ctx, "/gone.txt") }},
	} {
		name := tc.name
		evs := eventsAfter(t, st, func() {
			if err := tc.fn(); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		})
		if len(evs) != tc.events {
			t.Fatalf("%s: %d events, want %d: %v", name, len(evs), tc.events, origins(evs))
		}
		for _, ev := range evs {
			if ev.Origin != "key-123" {
				t.Fatalf("%s: event %v has origin %q", name, ev, ev.Origin)
			}
		}
	}

	item, err := st.MoveToTrash(context.Background(), "/p/q/b.txt", "")
	must(t, err)
	evs := eventsAfter(t, st, func() { _, err := st.RestoreTrash(ctx, item.ID); must(t, err) })
	wantOrigins(t, evs, "key-123", 1)
}

func TestOrigin_IsEmptyWithoutOneAndForOtherSources(t *testing.T) {
	st, root := newTestStorage(t)
	evs := eventsAfter(t, st, func() {
		must(t, st.Mkdir(context.Background(), "/a"))
		must(t, st.CreateFile(bg, "/a/f.txt", []byte("x")))
		_, err := st.WriteFile("/a/f.txt", []byte("changed"), "")
		must(t, err)
		st.RecordUpload(filepath.Join(root, "a", "f.txt"), true)
	})
	wantOrigins(t, evs, "", 4)

	// what the rescan finds has no origin
	write(t, root, "a/outside.txt", "made outside")
	listed(t, st, "/a")
	write(t, root, "a/outside2.txt", "made outside too")
	evs = eventsAfter(t, st, func() { rescan(st) })
	wantOrigins(t, evs, "", 1)
	if evs[0].Path != "/a/outside2.txt" {
		t.Fatalf("rescan event = %v", evs[0])
	}
}

func TestOrigin_IsKeptInTheJournalFileAndOldFilesStillLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changes.log")
	j := openJournalAt(t, path, storage.JournalOptions{})
	j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/mine", Origin: "key-1"})
	j.Append(storage.ChangeEvent{Op: storage.OpAdd, Path: "/found"})
	epoch, _ := j.State()
	must(t, j.Close())

	raw, err := os.ReadFile(path)
	must(t, err)
	if !contains(string(raw), `"origin":"key-1"`) || contains(string(raw), `"origin":""`) {
		t.Fatalf("file = %s", raw)
	}
	j2 := openJournalAt(t, path, storage.JournalOptions{})
	defer j2.Close()
	if e2, seq := j2.State(); e2 != epoch || seq != 2 {
		t.Fatalf("reopened: epoch %q seq %d", e2, seq)
	}
	zero := int64(0)
	res := j2.Read(&zero, "", 10)
	if len(res.Events) != 2 || res.Events[0].Origin != "key-1" || res.Events[1].Origin != "" {
		t.Fatalf("events after reopen: %+v", res.Events)
	}

	// a file written before origins existed (version 1, no such field) loads as before
	old := filepath.Join(t.TempDir(), "old.log")
	content := `{"v":1,"epoch":"00112233445566778899aabbccddeeff"}` + "\n" +
		`{"seq":1,"op":"add","path":"/a.txt","is_dir":false,"size":3,"mtime_ms":1,"etag":"\"x\""}` + "\n" +
		`{"seq":2,"op":"rename","path":"/b.txt","from":"/a.txt","is_dir":false,"size":3,"mtime_ms":1}` + "\n" +
		`{"closed":true}` + "\n"
	must(t, os.WriteFile(old, []byte(content), 0600))
	j3 := openJournalAt(t, old, storage.JournalOptions{})
	defer j3.Close()
	e3, s3 := j3.State()
	res = j3.Read(&zero, "", 10)
	if e3 != "00112233445566778899aabbccddeeff" || s3 != 2 || len(res.Events) != 2 || res.Events[1].From != "/a.txt" || res.Events[0].Origin != "" {
		t.Fatalf("old file: epoch %q seq %d events %+v", e3, s3, res.Events)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
