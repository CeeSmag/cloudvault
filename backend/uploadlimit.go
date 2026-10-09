package main

import (
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"syscall"
)

// How much of an upload may be written between two free-space checks. The
// request-time check uses Content-Length, which chunked uploads do not send
// and which says nothing about the uploads running in parallel, so the write
// path re-reads the free space as it goes.
const reserveGuardInterval = 64 << 20

// errReserveExhausted stops an upload that would eat into the space kept
// free for the system.
var errReserveExhausted = errors.New("free space reserve exhausted")

// diskUsage reports the total and the available bytes of the filesystem that
// holds path. It is a package variable so tests can fake a full disk.
var diskUsage = func(path string) (total, avail uint64, err error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return stat.Blocks * uint64(stat.Bsize), stat.Bavail * uint64(stat.Bsize), nil
}

// clampUint64 converts a filesystem size to int64 without overflowing.
func clampUint64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

// reserveBytes is the space kept free for the system, so a full storage disk
// never takes the machine down with it.
func reserveBytes() int64 {
	if diskReserveMB <= 0 {
		return 0
	}
	return diskReserveMB * 1024 * 1024
}

// uploadAvailableBytes is the space uploads may still use: the free space of
// the storage disk minus the system reserve, never below zero. It returns -1
// when the free space could not be read, so callers fall back to the
// configured limit alone.
func uploadAvailableBytes() int64 {
	_, avail, err := diskUsage(rootDir)
	if err != nil {
		return -1
	}
	free := clampUint64(avail)
	reserve := reserveBytes()
	if free <= reserve {
		return 0
	}
	return free - reserve
}

// configuredUploadBytes is max_upload_mb in bytes, or 0 when the setting is
// "unlimited".
func configuredUploadBytes() int64 {
	if maxUploadMB <= 0 {
		return 0
	}
	return maxUploadMB * 1024 * 1024
}

// uploadLimit reports the largest upload the server accepts right now.
// effective is the smaller of max_upload_mb and the available space, and is
// -1 when nothing bounds the upload (unlimited setting and unreadable free
// space). available is uploadAvailableBytes.
func uploadLimit() (effective, available int64) {
	available = uploadAvailableBytes()
	configured := configuredUploadBytes()
	if configured <= 0 {
		return available, available
	}
	if available >= 0 && available < configured {
		return available, available
	}
	return configured, available
}

// describeMB spells out a size in megabytes, in GB when it divides evenly.
func describeMB(mb int64) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

// describeReserve names the system reserve, e.g. "10 GB".
func describeReserve() string {
	return describeMB(diskReserveMB)
}

// describeConfiguredUpload is the stored upload limit in words, for the
// dashboard, which reads the config file instead of the server's own values.
func describeConfiguredUpload(cfg *Config) string {
	if cfg.MaxUploadMB > 0 {
		return fmt.Sprintf("%d MB", cfg.MaxUploadMB)
	}
	if cfg.DiskReserveMB <= 0 {
		return "Unlimited (free space)"
	}
	return fmt.Sprintf("Unlimited (free − %s)", describeMB(cfg.DiskReserveMB))
}

// describeUploadLimit is the upload limit in words, for logs and the
// dashboard: either the configured size or what is left of the free space.
func describeUploadLimit() string {
	if maxUploadMB > 0 {
		return fmt.Sprintf("%d MB", maxUploadMB)
	}
	if reserveBytes() <= 0 {
		return "unlimited (free space)"
	}
	return fmt.Sprintf("unlimited (free space − %s)", describeReserve())
}

// reserveMessage describes the system reserve for an error message.
func reserveMessage() string {
	reserve := reserveBytes()
	if reserve <= 0 {
		return "Not enough free space to store the upload"
	}
	return fmt.Sprintf("Not enough free space to store the upload (%s is kept free for the system)", describeReserve())
}

// rejectOversizeUpload answers an upload that does not fit: 413 when
// max_upload_mb is the binding limit, and 507 "insufficient_storage" when the
// free space is, so clients can tell a policy limit from a full disk.
func rejectOversizeUpload(w http.ResponseWriter, r *http.Request, available int64) {
	configured := configuredUploadBytes()
	if configured > 0 && (available < 0 || configured <= available) {
		writeError(w, r, http.StatusRequestEntityTooLarge, fmt.Sprintf("Upload exceeds the %d MB limit", maxUploadMB))
		return
	}
	writeErrorCode(w, r, http.StatusInsufficientStorage, reserveMessage(), "insufficient_storage")
}

// reserveGuard watches the free space while a file is written and fails the
// write once the storage disk has reached the system reserve.
type reserveGuard struct {
	written int64
	next    int64
}

func newReserveGuard() *reserveGuard {
	return &reserveGuard{next: reserveGuardInterval}
}

// track records n freshly written bytes and returns errReserveExhausted when
// the next check finds no space left above the reserve.
func (g *reserveGuard) track(n int) error {
	g.written += int64(n)
	if g.written < g.next {
		return nil
	}
	g.next = g.written + reserveGuardInterval
	if uploadAvailableBytes() == 0 {
		return errReserveExhausted
	}
	return nil
}

// guardedWriter applies a reserveGuard to every write it passes through.
type guardedWriter struct {
	w io.Writer
	g *reserveGuard
}

func (gw guardedWriter) Write(p []byte) (int, error) {
	n, err := gw.w.Write(p)
	if err != nil {
		return n, err
	}
	return n, gw.g.track(n)
}
