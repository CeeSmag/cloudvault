package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// readConfigFile reads the settings file into cfg and changes nothing. found is
// false when there is none; a link that leads nowhere is one that cannot be read.
func readConfigFile(path string, cfg *Config) (found bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if _, lerr := os.Lstat(path); lerr != nil {
			return false, nil
		}
	}
	if err == nil {
		err = understand(data, cfg)
	}
	if err != nil {
		return true, fmt.Errorf("the settings file %s cannot be used: %w. Nothing was changed: correct the file, then try again", path, err)
	}
	return true, nil
}

// understand reads data, the text of a settings file, into cfg. A value that is
// out of its range is understood; one of another kind, such as "365" in quotes,
// is not.
func understand(data []byte, cfg *Config) error {
	type settings Config
	var asText json.RawMessage // the two sizes may be written as text: decodeStorageSizes reads them
	err := json.Unmarshal(data, &struct {
		*settings
		StorageLimitMB *json.RawMessage `json:"storage_limit_mb"`
		DiskReserveMB  *json.RawMessage `json:"disk_reserve_mb"`
	}{(*settings)(cfg), &asText, &asText})
	var syntax *json.SyntaxError
	var kind *json.UnmarshalTypeError
	switch text := bytes.TrimSpace(data); {
	case len(text) == 0:
		return errors.New("it is empty")
	case errors.As(err, &syntax):
		return fmt.Errorf("line %d, or the one before it, has a comma, a quote or a bracket too many or too few (%w)", lineAt(data, syntax.Offset), err)
	case text[0] != '{':
		return errors.New("it does not begin with a {, as settings do")
	case errors.As(err, &kind):
		return fmt.Errorf("line %d: %s has %s where %s belongs", lineAt(data, kind.Offset), kind.Field, kindWords(kind.Value), kindWords(kind.Type.Kind().String()))
	case err != nil:
		return err
	}
	return decodeStorageSizes(data, cfg)
}

// lineAt is the number of the line that the byte before offset is in.
func lineAt(data []byte, offset int64) int {
	return 1 + bytes.Count(data[:max(min(offset, int64(len(data)))-1, 0)], []byte("\n"))
}

// kindWords says what kind of value it is, by its name in JSON or in Go.
func kindWords(kind string) string {
	switch {
	case kind == "string":
		return "a text in quotes"
	case kind == "bool":
		return "true or false"
	case strings.HasPrefix(kind, "int"):
		return "a whole number"
	}
	return "a " + kind // a number 1.5, an array, an object
}

// ServedFoldersPath is the note of the folders a server has served here. An
// uninstall and a reset delete it with the settings.
func ServedFoldersPath() string { return filepath.Join(StateDir(), "served-folders.json") }

// LoggedOutPath is the note of the logins that were ended before they expired.
func LoggedOutPath() string { return filepath.Join(StateDir(), "logged-out.json") }

// neverServed reports whether no server has run here, as far as is known.
func neverServed() bool {
	_, err := os.Lstat(ServedFoldersPath())
	return err != nil
}
