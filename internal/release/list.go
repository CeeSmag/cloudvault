package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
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

// maxProgram is how large a program can be; one has some 40 MB.
const maxProgram = 200 << 20

// keys are the public halves of the keys that sign a release. scripts/release.sh adds one.
//
//go:embed keys.pem
var keys []byte

// List is what a release says of itself. scripts/release.sh writes it.
type List struct {
	Version string   `json:"version"`
	News    []string `json:"news"`
	Files   Files    `json:"files"`
}

// Files are the programs of a version, by the kind of computer.
type Files map[string]File

// UnmarshalJSON reads only the one for this computer: a later version may say the others in a
// way that nobody has thought of yet.
func (f *Files) UnmarshalJSON(data []byte) error {
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil || all[Computer] == nil {
		return err
	}
	var mine File
	err := json.Unmarshal(all[Computer], &mine)
	*f = Files{Computer: mine}
	return err
}

// ErrNotSigned is what Open says of a list that may come from anybody.
var ErrNotSigned = errors.New("release signature verification failed: the release is not signed with a key that this CloudVault version trusts")

// Open reads a release.txt: on its first line signatures in base64, with spaces between them,
// and after that the list, in which all is there that this computer needs. One of them has to be
// of a key that this CloudVault knows; the others may be of any kind. Whether the version is
// newer than this one, Newer says.
func Open(text []byte) (List, error) { return open(keys, text) }

func open(keys, text []byte) (List, error) {
	first, list, _ := bytes.Cut(text, []byte("\n"))
	if !slices.ContainsFunc(strings.Fields(string(first)), func(word string) bool {
		signature, err := base64.StdEncoding.DecodeString(word)
		return err == nil && slices.ContainsFunc(known(keys), func(key ed25519.PublicKey) bool { return ed25519.Verify(key, list, signature) })
	}) {
		return List{}, ErrNotSigned
	}
	var l List
	if err := json.Unmarshal(list, &l); err != nil {
		return List{}, fmt.Errorf("parsing the release manifest: %w", err)
	}
	if numbers(l.Version) == nil {
		return List{}, fmt.Errorf("invalid version number in the release manifest: %q", l.Version)
	}
	f, ok := l.Files[Computer]
	if !ok {
		return List{}, fmt.Errorf("version %s has no binary for this platform (%s)", l.Version, Computer)
	}
	if hash, err := hex.DecodeString(f.SHA256); err != nil || len(hash) != 32 || f.Size <= 0 || f.Size > maxProgram || f.Name != "cloudvault-"+Computer {
		return List{}, fmt.Errorf("the release manifest of version %s has an incomplete entry for this platform", l.Version)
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

// Numbered says whether version is one that others can be newer than.
func Numbered(version string) bool { return numbers(version) != nil }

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
