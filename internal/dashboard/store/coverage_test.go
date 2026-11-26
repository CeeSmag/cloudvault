package store

import (
	"os"
	"path/filepath"
	"testing"

	"cloudvault/internal/config"
)

func TestStore_ErrorAndZeroValuePaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	st := Store{}
	if err := st.Set(KeyPalette, "nord"); err != nil {
		t.Fatal(err)
	}
	// Type mismatch on Get triggers convert decode error.
	var wrong int
	if ok, err := st.Get(KeyPalette, &wrong); ok || err == nil {
		t.Fatalf("Get type mismatch = (%v, %v), want error", ok, err)
	}
	// Unmarshalable value triggers convert encode error.
	if err := st.Set(KeyPalette, make(chan int)); err == nil {
		t.Fatal("expected encode error for chan value")
	}

	// Zero TrashTTLDays reports absent.
	if err := config.Update(func(c *config.Config) { c.TrashTTLDays = 0 }); err != nil {
		t.Fatal(err)
	}
	var days int
	if ok, err := st.Get(KeyTrashDays, &days); err != nil || ok {
		t.Fatalf("Get(KeyTrashDays=0) = (%v, %v), want (false, nil)", ok, err)
	}

	// Unwritable config directory surfaces config.Update error on Set.
	badHome := t.TempDir()
	t.Setenv("HOME", badHome)
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.WriteFile(filepath.Join(badHome, ".config"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.Set(KeyPalette, "dracula"); err == nil {
		t.Fatal("expected Set error when .config is a file")
	}
}
