package storage

import "testing"

// WithDirSeqValueForTest reads the number a WithDirSeq context carries.
func WithDirSeqValueForTest(ctx interface{ Value(any) any }) int64 {
	pre, _ := ctx.Value(dirPreKey{}).(dirPrecondition)
	return pre.seq
}

func TestDirSeqs_TheTableIsBoundedAndEvictionRaisesTheFloor(t *testing.T) {
	var d dirSeqs
	d.max = 10
	d.reset(0)
	for i := int64(1); i <= 100; i++ {
		d.note(i, "/f"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if len(d.m) > d.limit() {
		t.Fatalf("%d entries, limit %d", len(d.m), d.limit())
	}
	if d.floor == 0 {
		t.Fatal("evicting entries must raise the floor")
	}
	// something that was dropped reads at least as high as what was dropped
	if got := d.get("/fa" + "a"); got < d.floor {
		t.Fatalf("a dropped folder reads %d, below the floor %d", got, d.floor)
	}
	// an entry that is kept reads its own number
	last := "/f" + string(rune('a'+100%26)) + string(rune('a'+100/26))
	if d.get(last) != 100 {
		t.Fatalf("newest entry reads %d", d.get(last))
	}
	// and the root is always known
	if d.get("/") < d.floor {
		t.Fatal("root below the floor")
	}
}
