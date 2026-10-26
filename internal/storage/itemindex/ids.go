// Package itemindex gives every file and folder of the storage folder a
// permanent ID and keeps an SQLite index of them.
//
// The files on disk are the truth. An ID lives in the extended attribute
// user.cloudvault.id of the item itself (see xattr.go), so rename(2) keeps it,
// also a `mv` the server never saw. The database (<root>/.cache/index/items.db)
// only answers "where is item X" and "what is in folder Y" quickly; it can
// always be rebuilt from the disk (see walk.go) and is checked against it at
// every start.
package itemindex

import (
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"strings"
)

// idLen is the length of an ID: 64 random bits in lowercase base32.
const idLen = 13

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// randomID returns 13 lowercase base32 characters made of 64 random bits.
func randomID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(fmt.Sprintf("item id: no randomness: %v", err)) // the system's random source is broken
	}
	return idEncoding.EncodeToString(b[:])
}

// ValidID reports whether s has the shape of an item ID (or a vault ID).
func ValidID(s string) bool {
	if len(s) != idLen {
		return false
	}
	return strings.Trim(s, "abcdefghijklmnopqrstuvwxyz234567") == ""
}
