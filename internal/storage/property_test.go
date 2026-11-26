package storage_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"cloudvault/internal/storage"
	"pgregory.net/rapid"
)

type storageModel struct {
	store     *storage.Storage
	rootDir   string
	files     map[string]string // relPath -> content
	trashed   map[string]string // trashID -> content
	lastSeq   int64
	opCounter int
}

func (m *storageModel) init(t *rapid.T, baseDir string) {
	dir, err := os.MkdirTemp(baseDir, "rapid-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	root := filepath.Join(dir, "vault")
	trash := filepath.Join(dir, "trash")
	st, err := storage.New(storage.Options{RootDir: root, TrashDir: trash})
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	if err := st.OpenJournal(storage.JournalOptions{}); err != nil {
		t.Fatalf("OpenJournal: %v", err)
	}
	if err := st.OpenIndex(storage.IndexOptions{}); err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	if err := st.WaitIndex(); err != nil {
		t.Fatalf("WaitIndex: %v", err)
	}
	t.Cleanup(func() {
		_ = st.CloseIndex()
		_ = st.CloseJournal()
		_ = st.Close()
		_ = os.RemoveAll(dir)
	})

	m.store = st
	m.rootDir = root
	m.files = make(map[string]string)
	m.trashed = make(map[string]string)
	_, m.lastSeq = st.Journal().State()
}

func (m *storageModel) CreateFile(t *rapid.T) {
	m.opCounter++
	name := fmt.Sprintf("/f_%d_%s.txt", m.opCounter, rapid.StringMatching(`[a-z0-9]{2,6}`).Draw(t, "suffix"))
	content := rapid.StringMatching(`[a-zA-Z0-9 _-]{0,64}`).Draw(t, "content")

	if err := m.store.CreateFile(context.Background(), name, []byte(content)); err != nil {
		t.Fatalf("CreateFile(%q): %v", name, err)
	}
	m.files[name] = content
}

func (m *storageModel) CopyFile(t *rapid.T) {
	if len(m.files) == 0 {
		t.Skip("no live files to copy")
	}
	src := pickSortedKey(t, m.files, "src")
	m.opCounter++
	dest := fmt.Sprintf("/cp_%d.txt", m.opCounter)
	if _, _, err := m.store.Copy(context.Background(), src, dest, ""); err != nil {
		t.Fatalf("Copy(%q -> %q): %v", src, dest, err)
	}
	m.files[dest] = m.files[src]
}

func (m *storageModel) MoveFile(t *rapid.T) {
	if len(m.files) == 0 {
		t.Skip("no live files to move")
	}
	src := pickSortedKey(t, m.files, "src")
	m.opCounter++
	dest := fmt.Sprintf("/mv_%d.txt", m.opCounter)
	if _, _, err := m.store.Cut(context.Background(), src, dest, false, ""); err != nil {
		t.Fatalf("Cut(%q -> %q): %v", src, dest, err)
	}
	m.files[dest] = m.files[src]
	delete(m.files, src)
}

func (m *storageModel) TrashFile(t *rapid.T) {
	if len(m.files) == 0 {
		t.Skip("no live files to trash")
	}
	src := pickSortedKey(t, m.files, "trash_src")
	item, err := m.store.MoveToTrash(context.Background(), src, "")
	if err != nil {
		t.Fatalf("MoveToTrash(%q): %v", src, err)
	}
	m.trashed[item.ID] = m.files[src]
	delete(m.files, src)
}

func (m *storageModel) RestoreTrashed(t *rapid.T) {
	if len(m.trashed) == 0 {
		t.Skip("no trashed items to restore")
	}
	id := pickSortedKey(t, m.trashed, "trash_id")
	res, err := m.store.RestoreTrash(context.Background(), id)
	if err != nil {
		t.Fatalf("RestoreTrash(%q): %v", id, err)
	}
	m.files[res.Path] = m.trashed[id]
	delete(m.trashed, id)
}

func (m *storageModel) Check(t *rapid.T) {
	// 1. Journal seq never goes backwards.
	_, seq := m.store.Journal().State()
	if seq < m.lastSeq {
		t.Fatalf("journal seq regressed: %d < %d", seq, m.lastSeq)
	}
	m.lastSeq = seq

	// 2. Listing matches model files, contents match byte-for-byte, and all item IDs are unique.
	items, _, _, err := m.store.ListDir("/", false, "", 0)
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	if len(items) != len(m.files) {
		t.Fatalf("ListDir count = %d, model count = %d", len(items), len(m.files))
	}
	seenIDs := make(map[string]string, len(items))
	for _, it := range items {
		wantContent, ok := m.files[it.Path]
		if !ok {
			t.Fatalf("unexpected file %q in storage", it.Path)
		}
		if it.ID == "" {
			t.Fatalf("file %q has empty item ID", it.Path)
		}
		if prev, dup := seenIDs[it.ID]; dup {
			t.Fatalf("duplicate item ID %q for %q and %q", it.ID, prev, it.Path)
		}
		seenIDs[it.ID] = it.Path

		full, err := m.store.SafePath(it.Path)
		if err != nil {
			t.Fatalf("SafePath(%q): %v", it.Path, err)
		}
		gotBytes, err := os.ReadFile(full)
		if err != nil {
			t.Fatalf("ReadFile(%q): %v", full, err)
		}
		if string(gotBytes) != wantContent {
			t.Fatalf("file %q content = %q, want %q", it.Path, string(gotBytes), wantContent)
		}
	}

	// 3. Trash listing count matches model.
	trashItems, err := m.store.ListTrash()
	if err != nil {
		t.Fatalf("ListTrash: %v", err)
	}
	if len(trashItems) != len(m.trashed) {
		t.Fatalf("ListTrash count = %d, model count = %d", len(trashItems), len(m.trashed))
	}
}

func pickSortedKey(t *rapid.T, m map[string]string, label string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return rapid.SampledFrom(keys).Draw(t, label)
}

func TestStorageStateMachineProperties(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping stateful storage property test in -short mode")
	}
	baseDir := t.TempDir()
	rapid.Check(t, func(rt *rapid.T) {
		m := &storageModel{}
		m.init(rt, baseDir)
		steps := rapid.IntRange(3, 6).Draw(rt, "steps")
		for range steps {
			switch rapid.IntRange(0, 4).Draw(rt, "op") {
			case 0:
				m.CreateFile(rt)
			case 1:
				if len(m.files) > 0 {
					m.CopyFile(rt)
				} else {
					m.CreateFile(rt)
				}
			case 2:
				if len(m.files) > 0 {
					m.MoveFile(rt)
				} else {
					m.CreateFile(rt)
				}
			case 3:
				if len(m.files) > 0 {
					m.TrashFile(rt)
				} else {
					m.CreateFile(rt)
				}
			case 4:
				if len(m.trashed) > 0 {
					m.RestoreTrashed(rt)
				} else {
					m.CreateFile(rt)
				}
			}
			m.Check(rt)
		}
	})
}
