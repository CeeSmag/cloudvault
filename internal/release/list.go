// Package release knows what a version of CloudVault consists of, and tells a right one from a
// wrong one.
package release

import (
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// Computer is the kind of computer this is, as a List names it.
const Computer = runtime.GOOS + "-" + runtime.GOARCH

// keys are the public halves of the keys that sign a release. scripts/release.sh adds one.
//
//go:embed keys.pem
var keys []byte

// List is what a release says of itself. scripts/release.sh writes it.
type List struct {
	Version string          `json:"version"`
	Commit  string          `json:"commit"`
	Date    string          `json:"date"` // 2027-01-05
	News    []string        `json:"news"`
	Files   map[string]File `json:"files"` // by the kind of computer
}

// ErrNotSigned is what Open says of a list that may come from anybody.
var ErrNotSigned = errors.New("the new version cannot be trusted: it is not signed with a key that this CloudVault knows")

// Open reads a list that one of the keys has signed, and in which all is there that this
// computer needs. Whether the version is newer than this one, Newer says.
func Open(list, signature []byte) (List, error) { return open(keys, list, signature) }

func open(keys, list, signature []byte) (List, error) {
	if !slices.ContainsFunc(known(keys), func(key ed25519.PublicKey) bool { return ed25519.Verify(key, list, signature) }) {
		return List{}, ErrNotSigned
	}
	var l List
	if err := json.Unmarshal(list, &l); err != nil {
		return List{}, fmt.Errorf("reading what the new version consists of: %w", err)
	}
	if numbers(l.Version) == nil {
		return List{}, fmt.Errorf("the new version has no right number: %q", l.Version)
	}
	f, ok := l.Files[Computer] // a later version may name others, which are nothing to this computer
	if !ok {
		return List{}, fmt.Errorf("there is no version %s for this kind of computer (%s)", l.Version, Computer)
	}
	if hash, err := hex.DecodeString(f.SHA256); err != nil || len(hash) != 32 || f.Size <= 0 || f.Size > 1<<30 || f.Name != "cloudvault-"+Computer {
		return List{}, fmt.Errorf("version %s does not say all about its file for this computer", l.Version)
	}
	return l, nil
}

// known are the keys in the text of keys.pem. The stand-in there is none.
func known(text []byte) (found []ed25519.PublicKey) {
	for block, rest := pem.Decode(text); block != nil; block, rest = pem.Decode(rest) {
		key, _ := x509.ParsePKIXPublicKey(block.Bytes) // what cannot be read is no key
		if key, ok := key.(ed25519.PublicKey); ok {
			found = append(found, key)
		}
	}
	return found
}

// Newer says whether version came after than. Both have to be like 2027.1.5.2: what somebody
// built from changed files (0.0.0-dev, ...-dirty) is never newer, and nothing is newer than it.
func Newer(than, version string) bool {
	a, b := numbers(than), numbers(version)
	return a != nil && b != nil && slices.Compare(a, b) < 0
}

// numbers are the four of a version, or nil.
func numbers(version string) (n []int) {
	for part := range strings.SplitSeq(version, ".") {
		i, err := strconv.Atoi(part)
		if err != nil || i < 1 || strconv.Itoa(i) != part {
			return nil
		}
		n = append(n, i)
	}
	if len(n) != 4 {
		return nil
	}
	return n
}
