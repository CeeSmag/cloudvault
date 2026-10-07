package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// App passwords let programs that cannot use the web login (the Windows
// drive app, WebDAV clients) sign in. Each is random, shown once, stored
// only as a SHA-256 hash in the config file, and can be revoked on its own
// without changing the master password.

// AppPassword is one named credential for drive / WebDAV access.
type AppPassword struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Hash      string `json:"hash"`
	CreatedAt int64  `json:"created_at"`
}

// newAppPassword creates a credential named name, adds it to cfg and returns
// the plain password (to be shown to the user once).
func newAppPassword(cfg *Config, name string) (string, AppPassword) {
	raw := make([]byte, 20) // 160 bits
	if _, err := rand.Read(raw); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	enc := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw))
	// Groups of four are easier to read and type: abcd-efgh-...
	var groups []string
	for i := 0; i < len(enc); i += 4 {
		groups = append(groups, enc[i:min(i+4, len(enc))])
	}
	plain := strings.Join(groups, "-")

	idRaw := make([]byte, 4)
	_, _ = rand.Read(idRaw)
	ap := AppPassword{
		ID:        hex.EncodeToString(idRaw),
		Name:      name,
		Hash:      hashAppPassword(plain),
		CreatedAt: time.Now().Unix(),
	}
	cfg.AppPasswords = append(cfg.AppPasswords, ap)
	return plain, ap
}

func hashAppPassword(plain string) string {
	// Dashes and case are cosmetic, so "ABCD EFGH" and "abcd-efgh" both work.
	norm := strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(plain))
	sum := sha256.Sum256([]byte("cloudvault-app-password:" + norm))
	return hex.EncodeToString(sum[:])
}

// revokeAppPassword removes the credential with the given ID.
func revokeAppPassword(cfg *Config, id string) bool {
	for i, ap := range cfg.AppPasswords {
		if ap.ID == id {
			cfg.AppPasswords = append(cfg.AppPasswords[:i], cfg.AppPasswords[i+1:]...)
			return true
		}
	}
	return false
}

// The server re-reads the list when the config file changes, so passwords
// created or revoked in the dashboard apply without a restart.
var appPassCache struct {
	sync.Mutex
	modTime time.Time
	size    int64
	list    []AppPassword
	loaded  bool
}

func currentAppPasswords() []AppPassword {
	appPassCache.Lock()
	defer appPassCache.Unlock()
	st, err := os.Stat(configFilePath())
	if err == nil && appPassCache.loaded && st.ModTime().Equal(appPassCache.modTime) && st.Size() == appPassCache.size {
		return appPassCache.list
	}
	appPassCache.list = loadConfig().AppPasswords
	appPassCache.loaded = true
	if err == nil {
		appPassCache.modTime, appPassCache.size = st.ModTime(), st.Size()
	}
	return appPassCache.list
}

// checkAppPassword reports whether plain matches a configured app password
// and returns its name.
func checkAppPassword(plain string) (string, bool) {
	if plain == "" {
		return "", false
	}
	h := []byte(hashAppPassword(plain))
	name, ok := "", false
	for _, ap := range currentAppPasswords() {
		// Compare against every entry so timing does not reveal which matched.
		if subtle.ConstantTimeCompare(h, []byte(ap.Hash)) == 1 {
			name, ok = ap.Name, true
		}
	}
	return name, ok
}

func describeAppPassword(ap AppPassword) string {
	return fmt.Sprintf("%s  %-24s created %s", ap.ID, ap.Name, time.Unix(ap.CreatedAt, 0).Format("2006-01-02"))
}
