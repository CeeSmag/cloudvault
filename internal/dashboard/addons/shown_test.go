package addons

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"testing"

	"github.com/CeeSmag/dashygotui/dashtest"
)

// This file knows nothing of CloudVault: it is to move into dashtest.
// dashygotui:gap GAPS.md#a-change-that-nobody-sees

// requireShown changes something and complains when row number, on the page or in the window
// that is open, looks the same right after it, without another look at the computer.
func requireShown(tb testing.TB, d *dashtest.Driver, number int, change func()) {
	tb.Helper()
	row := func() string {
		m := regexp.MustCompile(fmt.Sprintf(`[│|] [❯> ] *\[%d\] ([^│|]*)`, number)).FindStringSubmatch(d.Screen())
		if m == nil {
			tb.Fatalf("no row [%d] on the screen:\n%s", number, d.Screen())
		}
		return m[1]
	}
	before := row()
	change()
	if row() == before {
		tb.Errorf("row [%d] was changed, and goes on saying %s\n%s", number, before, d.Screen())
	}
}

// requireListed complains about each method of the interface T that does something, which is
// one that takes a context, and is not in list.
func requireListed[T, V any](tb testing.TB, list map[string]V) {
	tb.Helper()
	for m := range reflect.TypeFor[T]().Methods() {
		if _, there := list[m.Name]; !there && m.Type.NumIn() > 0 && m.Type.In(0) == reflect.TypeFor[context.Context]() {
			tb.Errorf("%s is not in the list: which row shows what it has changed?", m.Name)
		}
	}
}
