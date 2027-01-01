// Package release is about what CloudVault fetches: which versions there are, the program and
// the web app. Each comes over https, and is used only when it is the right one: a list is
// signed, and names the fingerprint of the files.
package release

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"syscall"
	"time"

	"cloudvault/internal/fsatomic"
)

// patience is how long a download waits for the next byte (a variable for tests).
var patience = 30 * time.Second

// sentence is an error that needs no other words.
type sentence string

func (s sentence) Error() string { return string(s) }

const (
	errStopped = sentence("it was stopped, and nothing was changed")
	errUnsafe  = sentence("nothing was fetched, because the way there leads over an address without https")
	errWrong   = sentence("what came is not the right file and was thrown away; try again later")
	errFull    = sentence("the disk is full; make room on it, then try again")
)

// Fetch puts the file want, which is at address, in the place to. Until all of it has come and
// is the right one, that place stays as it is. An error is a sentence for the user. progress
// is told where the file comes from and, when it has a method Progress, how much has come.
func Fetch(ctx context.Context, address string, want File, to string, progress io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("reading the address of the file: %w", err)
	}
	fmt.Fprintf(progress, "Downloading from %s (%s)\n", req.URL.Host, megabytes(want.Size))
	data, err := download(req, want, progress)
	if err == nil {
		err = fsatomic.WriteFileAtomic(to, data, 0o644)
	} else {
		err = unreached(req, err)
	}
	return explain(ctx, err)
}

// unreached makes a sentence of err, why nothing has come of req, if it is none.
func unreached(req *http.Request, err error) error {
	if _, said := errors.AsType[sentence](err); said {
		return err
	}
	return sentence(req.URL.Host + " could not be reached, or the connection broke off; look at the internet connection and the clock of this computer, then try again")
}

// Plain is err without what was done to which file, when it comes from the system.
func Plain(err error) error {
	if short, ok := errors.AsType[syscall.Errno](err); ok {
		return short
	}
	return err
}

// explain makes a sentence of err, if it is none. What has no other reason comes from the disk.
func explain(ctx context.Context, err error) error {
	said, ok := errors.AsType[sentence](err)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return errStopped
	case ok:
		return said
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return errFull
	}
	return sentence(fmt.Sprintf("it could not be saved on this computer: %v", Plain(err)))
}

// download is what req brings, when that is the file want.
func download(req *http.Request, want File, progress io.Writer) ([]byte, error) {
	ctx, giveUp := context.WithCancel(req.Context())
	defer giveUp()
	silence := time.AfterFunc(patience, giveUp)
	defer silence.Stop()

	resp, err := ask(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data := make([]byte, want.Size) // and not a byte more, whatever comes
	done := int64(0)
	shown, _ := progress.(interface{ Progress(done, total int64) }) // not everybody shows it
	body := io.TeeReader(resp.Body, arrival(func(n int) {
		silence.Reset(patience)
		if done += int64(n); shown != nil {
			shown.Progress(done, want.Size)
		}
	}))
	if _, err := io.ReadFull(body, data); err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(data); hex.EncodeToString(sum[:]) != want.SHA256 {
		return nil, errWrong
	}
	return data, nil
}

// ask is the answer to req, whose Body is to be closed.
func ask(req *http.Request) (*http.Response, error) {
	client := http.Client{CheckRedirect: onlyHTTPS}
	if err := onlyHTTPS(req, nil); err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close() // nothing in it is wanted
		return nil, sentence(fmt.Sprintf("%s does not give it out now (%s); try again later", req.URL.Host, resp.Status))
	}
	return resp, err
}

// onlyHTTPS is the CheckRedirect of a client. GitHub sends everybody on to its file server.
func onlyHTTPS(req *http.Request, via []*http.Request) error {
	switch {
	case req.URL.Scheme != "https":
		return errUnsafe
	case len(via) >= 10:
		return errors.New("it leads on and on")
	}
	return nil
}

// arrival is told how much has come, each time that something does.
type arrival func(n int)

func (a arrival) Write(p []byte) (int, error) { a(len(p)); return len(p), nil }

func megabytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }
