package itemindex_test

import (
	"testing"

	"cloudvault/internal/storage/itemindex"
)

func TestChangedSince_PagesNeverSplitAGroup(t *testing.T) {
	root := t.TempDir()
	x, _ := openIndex(t, root, func(o *itemindex.Options) { o.DisableXattr = true })
	var ids []string
	for _, n := range []string{"a", "b", "c", "d", "e", "f"} {
		id := x.NewID()
		ids = append(ids, id)
		if _, err := x.Put(itemindex.Item{ID: id, ParentID: x.RootID(), Name: n}); err != nil {
			t.Fatal(err)
		}
	}
	// seq 3: a, b, c (one group); 4: d; 7: e; f never changed
	if err := x.SetChangedSeq(3, ids[0], ids[1], ids[2]); err != nil {
		t.Fatal(err)
	}
	if err := x.SetChangedSeq(4, ids[3]); err != nil {
		t.Fatal(err)
	}
	if err := x.SetChangedSeq(7, ids[4]); err != nil {
		t.Fatal(err)
	}

	rows, more, err := x.ChangedSince(0, 10)
	if err != nil || more || len(rows) != 5 {
		t.Fatalf("all: %d rows, more %v, %v", len(rows), more, err)
	}
	for i := 1; i < len(rows); i++ {
		a, b := rows[i-1], rows[i]
		if a.ChangedSeq > b.ChangedSeq || (a.ChangedSeq == b.ChangedSeq && a.ID >= b.ID) {
			t.Fatalf("order: %+v", rows)
		}
	}
	// limit 4 would cut the group... it does not: the cut falls after d
	rows, more, _ = x.ChangedSince(0, 4)
	if !more || len(rows) != 4 || rows[3].ChangedSeq != 4 {
		t.Fatalf("limit 4: %d rows, more %v", len(rows), more)
	}
	// limit 2 would split {a,b,c}: the group is returned whole
	rows, more, _ = x.ChangedSince(0, 2)
	if !more || len(rows) != 3 || rows[2].ChangedSeq != 3 {
		t.Fatalf("limit 2: %d rows, more %v", len(rows), more)
	}
	// limit 3 after the group: the cut falls between d and e
	rows, more, _ = x.ChangedSince(3, 1)
	if !more || len(rows) != 1 || rows[0].ChangedSeq != 4 {
		t.Fatalf("after 3, limit 1: %+v more %v", rows, more)
	}
	rows, more, _ = x.ChangedSince(4, 5)
	if more || len(rows) != 1 || rows[0].ChangedSeq != 7 {
		t.Fatalf("after 4: %+v", rows)
	}
	if rows, _, _ := x.ChangedSince(7, 5); len(rows) != 0 {
		t.Fatalf("after 7: %+v", rows)
	}
	if err := x.ClearChangedSeq(); err != nil {
		t.Fatal(err)
	}
	if rows, _, _ := x.ChangedSince(0, 5); len(rows) != 0 {
		t.Fatalf("after clearing: %+v", rows)
	}
}
