package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cloudvault/internal/storage"
)

func treePaths(items []storage.TreeEntry) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Path)
	}
	return out
}

func buildTree(t *testing.T, root string) {
	t.Helper()
	for rel, content := range map[string]string{
		"a/1.txt": "one", "a/b/x.txt": "xx", "a/b/y.txt": "yyy", "a/c.txt": "c", "a.txt": "top", "z/.keep": "",
		// never listed
		".trash/gone.txt": "t", ".cache/thumbs/t.jpg": "c", "Thumbs.db": "junk", "a/.cv-upload-abc": "tmp", "a/.cv-write-1": "tmp",
	} {
		write(t, root, rel, content)
	}
	must(t, os.Remove(filepath.Join(root, "z", ".keep"))) // z stays as an empty folder
}

var wantTree = []string{"/a", "/a/1.txt", "/a/b", "/a/b/x.txt", "/a/b/y.txt", "/a/c.txt", "/a.txt", "/z"}

func TestWalkTree_IsDepthFirstInNameOrderAndLeavesOutTheHiddenAndJunk(t *testing.T) {
	st, root := newTestStorage(t)
	buildTree(t, root)
	items, next, err := st.WalkTree("/", "", 0)
	must(t, err)
	if got := treePaths(items); !slices.Equal(got, wantTree) || next != "" {
		t.Fatalf("tree = %v (next %q), want %v", got, next, wantTree)
	}
	byPath := map[string]storage.TreeEntry{}
	for _, it := range items {
		byPath[it.Path] = it
	}
	info, err := os.Stat(filepath.Join(root, "a", "b", "y.txt"))
	must(t, err)
	y := byPath["/a/b/y.txt"]
	if y.Name != "y.txt" || y.IsDir || y.Size != 3 || y.MtimeMs != info.ModTime().UnixMilli() || y.ETag != storage.FileETag(info) {
		t.Fatalf("file entry = %+v", y)
	}
	if a := byPath["/a"]; !a.IsDir || a.ETag != "" || a.Name != "a" {
		t.Fatalf("folder entry = %+v", a)
	}
}

func TestWalkTree_PagesJoinUpToTheWholeTreeForEveryLimit(t *testing.T) {
	st, root := newTestStorage(t)
	buildTree(t, root)
	for limit := 1; limit <= len(wantTree)+2; limit++ {
		var got []string
		cursor := ""
		for page := 0; page < 50; page++ {
			items, next, err := st.WalkTree("/", cursor, limit)
			must(t, err)
			if len(items) > limit {
				t.Fatalf("limit %d: page of %d", limit, len(items))
			}
			got = append(got, treePaths(items)...)
			if next == "" {
				break
			}
			if len(items) == 0 || next != items[len(items)-1].Path {
				t.Fatalf("limit %d: next cursor %q is not the last entry of the page", limit, next)
			}
			cursor = next
		}
		if !slices.Equal(got, wantTree) {
			t.Fatalf("limit %d: pages give %v, want %v", limit, got, wantTree)
		}
	}
	// a page that ends exactly at the last entry has no next page
	items, next, err := st.WalkTree("/", "", len(wantTree))
	must(t, err)
	if len(items) != len(wantTree) || next != "" {
		t.Fatalf("exact page: %d items, next %q", len(items), next)
	}
}

func TestWalkTree_ResumesAfterTheCursorEvenIfItWasRemoved(t *testing.T) {
	st, root := newTestStorage(t)
	buildTree(t, root)
	items, next, err := st.WalkTree("/", "", 3) // /a, /a/1.txt, /a/b
	must(t, err)
	if next != "/a/b" || len(items) != 3 {
		t.Fatalf("first page %v next %q", treePaths(items), next)
	}
	must(t, os.RemoveAll(filepath.Join(root, "a", "b")))
	items, _, err = st.WalkTree("/", next, 0)
	must(t, err)
	if got, want := treePaths(items), []string{"/a/c.txt", "/a.txt", "/z"}; !slices.Equal(got, want) {
		t.Fatalf("after the cursor entry was removed: %v, want %v", got, want)
	}
	// a cursor on a folder continues inside it
	buildTree(t, root)
	items, _, err = st.WalkTree("/", "/a", 2)
	must(t, err)
	if got, want := treePaths(items), []string{"/a/1.txt", "/a/b"}; !slices.Equal(got, want) {
		t.Fatalf("cursor on a folder: %v, want %v", got, want)
	}
}

func TestWalkTree_StartsAtAnyFolderAndRefusesStrayCursors(t *testing.T) {
	st, root := newTestStorage(t)
	buildTree(t, root)
	items, _, err := st.WalkTree("/a", "", 0)
	must(t, err)
	if got, want := treePaths(items), []string{"/a/1.txt", "/a/b", "/a/b/x.txt", "/a/b/y.txt", "/a/c.txt"}; !slices.Equal(got, want) {
		t.Fatalf("tree of /a = %v, want %v", got, want)
	}
	for _, cursor := range []string{"/z", "/a", "/ab/x", "/a/../z"} {
		if _, _, err := st.WalkTree("/a", cursor, 0); !errors.Is(err, storage.ErrInvalidPath) {
			t.Errorf("cursor %q: err = %v, want ErrInvalidPath", cursor, err)
		}
	}
	if _, _, err := st.WalkTree("/nope", "", 0); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("missing folder: %v", err)
	}
	if _, _, err := st.WalkTree("/a.txt", "", 0); !errors.Is(err, storage.ErrInvalidPath) {
		t.Errorf("a file: %v", err)
	}
	if _, _, err := st.WalkTree("/../etc", "", 0); !errors.Is(err, storage.ErrInvalidPath) {
		t.Errorf("escape: %v", err)
	}
}

func TestWalkTree_ListsLinksToFoldersButDoesNotEnterThem(t *testing.T) {
	st, root := newTestStorage(t)
	buildTree(t, root)
	must(t, os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "link")))
	items, _, err := st.WalkTree("/", "", 0)
	must(t, err)
	got := treePaths(items)
	if !slices.Contains(got, "/link") {
		t.Fatalf("link not listed: %v", got)
	}
	for _, p := range got {
		if len(p) > 6 && p[:6] == "/link/" {
			t.Fatalf("a link was entered: %v", got)
		}
	}
}
