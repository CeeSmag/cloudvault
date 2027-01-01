package release

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"cloudvault/internal/config"
)

const (
	site    = "https://github.com/CeeSmag/cloudvault/releases/"
	maxText = 64 << 10 // bytes of a release.txt, of which nothing is known before it is there; it has some hundred
)

// Found is what somebody has found who looked for a new version, and when that was.
type Found struct {
	Looked time.Time `json:"looked"`
	Failed string    `json:"failed"` // the version that did not work here
	Said   string    `json:"said"`   // the version that has said that it is installed, or did not have to
	List
}

// FoundPath is where that is noted: whoever shows it asks nobody.
func FoundPath() string { return filepath.Join(config.StateDir(), "update.json") }

// ReadFound is what was found last, and the zero one when nobody has looked yet.
func ReadFound() Found {
	var found Found
	data, err := os.ReadFile(FoundPath())
	if err != nil || json.Unmarshal(data, &found) != nil {
		return Found{}
	}
	return found
}

// Look asks for the newest version, whatever this one is, and notes it. GitHub is told nothing
// about this computer, and has no longer than patience for all of it. An error is a sentence
// for the user, and leaves the note as it was.
func Look(ctx context.Context) (List, error) {
	short, stop := context.WithTimeout(ctx, patience)
	defer stop()
	req, err := http.NewRequestWithContext(short, http.MethodGet, site+"latest/download/release.txt", nil)
	if err != nil {
		return List{}, err
	}
	req.Header.Set("User-Agent", "CloudVault") // and no version
	resp, err := ask(req)
	if err != nil {
		return List{}, explain(ctx, unreached(req, err))
	}
	defer resp.Body.Close()
	text, err := io.ReadAll(io.LimitReader(resp.Body, maxText))
	if err != nil {
		return List{}, explain(ctx, unreached(req, err))
	}
	l, err := Open(text)
	if err != nil {
		return List{}, err
	}
	found := ReadFound()
	if found.Looked.IsZero() { // this is the first version here, and comes after none
		found.Said = config.Version
	}
	found.Looked, found.List = time.Now(), l
	return l, explain(ctx, found.note())
}

func (f Found) note() error {
	data, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(FoundPath(), data, 0o600)
}

// NoteFailed notes that version did not work on this computer.
func NoteFailed(version string) {
	found := ReadFound()
	found.Failed, found.Said = version, ""
	_ = found.note() // else it is offered as if it were not known
}

// SayInstalled reports whether this version has come after another one and has not said so yet,
// and notes that it says so now.
func SayInstalled() bool {
	found := ReadFound()
	if found.Version != config.Version || found.Said == config.Version {
		return false
	}
	found.Said = config.Version
	return found.note() == nil // else it would say it again each time
}

// Size says how large the program is.
func (l List) Size() string { return megabytes(l.Files[Computer].Size) }

// FetchProgram puts the program of this version in the place to, as Fetch does.
func (l List) FetchProgram(ctx context.Context, to string, progress io.Writer) error {
	f := l.Files[Computer]
	if err := Fetch(ctx, site+"download/v"+l.Version+"/"+f.Name, f, to, progress); err != nil {
		return err
	}
	return explain(ctx, os.Chmod(to, 0o755))
}
