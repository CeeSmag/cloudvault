package config

import (
	"encoding/json"
	"fmt"
)

// The two storage settings.
//
// storage_limit_mb caps what the storage folder may hold (its files and its
// trash). 0 is "Max Storage": no cap of its own, the folder may grow until
// the disk's free space is down to the reserve.
//
// disk_reserve_mb is the free disk space CloudVault never fills, so a full
// storage folder cannot take the machine down with it.
//
// Both are at least MinStorageMB. When they are saved from the dashboard they
// are also checked against the disk as it is right now (see CheckStorageLimit
// and CheckReserve); a value read from the file is only kept in range,
// because the disk may not even be mounted yet when the server starts. The
// server enforces whichever of the cap and the disk leaves less room, so a
// value that no longer fits the disk is safe, just not reachable.

// MinStorageMB is the smallest storage limit and the smallest reserve.
const MinStorageMB = 500

// DefaultDiskReserveMB is the reserve of a new configuration: 1 GB.
const DefaultDiskReserveMB = 1024

// NormalizeStorage brings the two storage settings into range and says what
// it changed. It never fails: a bad value is replaced, not refused, so a
// hand-edited file cannot keep the server from starting.
func (c *Config) NormalizeStorage() []string {
	var warnings []string
	switch {
	case c.StorageLimitMB < 0:
		warnings = append(warnings, fmt.Sprintf("storage_limit_mb %d is negative; using Max Storage (0)", c.StorageLimitMB))
		c.StorageLimitMB = 0
	case c.StorageLimitMB > 0 && c.StorageLimitMB < MinStorageMB:
		warnings = append(warnings, fmt.Sprintf("storage_limit_mb %d is below the %d MB minimum; using %d", c.StorageLimitMB, MinStorageMB, MinStorageMB))
		c.StorageLimitMB = MinStorageMB
	case c.StorageLimitMB > MaxSizeMB:
		c.StorageLimitMB = MaxSizeMB
	}
	switch {
	case c.DiskReserveMB < MinStorageMB:
		warnings = append(warnings, fmt.Sprintf("disk_reserve_mb %d is below the %d MB minimum; using %d", c.DiskReserveMB, MinStorageMB, MinStorageMB))
		c.DiskReserveMB = MinStorageMB
	case c.DiskReserveMB > MaxSizeMB:
		c.DiskReserveMB = MaxSizeMB
	}
	return warnings
}

// decodeStorageSizes re-reads the two storage settings from the raw file so
// a size written by hand as text ("20GB") is understood instead of being
// dropped by the JSON decoder. A value that is neither a number nor a size
// keeps the default, with a warning.
func decodeStorageSizes(data []byte, c *Config) []string {
	var raw struct {
		StorageLimitMB json.RawMessage `json:"storage_limit_mb"`
		DiskReserveMB  json.RawMessage `json:"disk_reserve_mb"`
	}
	if json.Unmarshal(data, &raw) != nil {
		return nil
	}
	var warnings []string
	read := func(key string, msg json.RawMessage, into *int64, fallback int64, fallbackName string) {
		if len(msg) == 0 || string(msg) == "null" {
			return
		}
		var n float64
		if json.Unmarshal(msg, &n) == nil {
			// Clamped before converting: a float outside int64 does not
			// convert to anything useful. NormalizeStorage handles the rest.
			*into = int64(min(max(n, -float64(MaxSizeMB)), float64(MaxSizeMB)))
			return
		}
		var text string
		if json.Unmarshal(msg, &text) == nil {
			if mb, err := ParseSizeMB(text); err == nil {
				*into = mb
				return
			}
		}
		warnings = append(warnings, fmt.Sprintf("%s %s is not a size; using %s", key, string(msg), fallbackName))
		*into = fallback
	}
	read("storage_limit_mb", raw.StorageLimitMB, &c.StorageLimitMB, 0, "Max Storage (0)")
	read("disk_reserve_mb", raw.DiskReserveMB, &c.DiskReserveMB, DefaultDiskReserveMB, FormatMB(DefaultDiskReserveMB))
	return warnings
}

// SpaceFacts is what the storage checks need to know about the disk the
// storage folder is on, measured just before the check.
type SpaceFacts struct {
	FreeBytes int64 // free disk space
	UsedBytes int64 // what the storage folder holds (files and trash); -1 while unknown
}

// RangeError says a typed value is outside what is allowed right now, and
// what is. Max < Min means no value fits at the moment.
type RangeError struct {
	What   string // "storage limit" or "reserve"
	Value  int64  // MB, as typed
	Min    int64  // MB
	Max    int64  // MB
	Reason string // why Max is what it is
}

func (e *RangeError) Error() string {
	if e.Max < e.Min {
		return fmt.Sprintf("no %s fits right now: %s", e.What, e.Reason)
	}
	if e.Value < e.Min {
		return fmt.Sprintf("the %s cannot be lower than %s", e.What, FormatMB(e.Min))
	}
	return fmt.Sprintf("the %s cannot be more than %s (%s)", e.What, FormatMB(e.Max), e.Reason)
}

// Fits reports whether some value is allowed at all.
func (e *RangeError) Fits() bool { return e.Max >= e.Min }

// Nearest is the allowed value closest to what was typed. Only meaningful
// when Fits.
func (e *RangeError) Nearest() int64 {
	return min(max(e.Value, e.Min), e.Max)
}

// StorageLimitMax is the largest storage limit the disk can hold now: what
// the folder already has plus the free space, minus the reserve. While the
// folder's size is unknown only the free space counts, which is never more
// than the truth.
func StorageLimitMax(reserveMB int64, f SpaceFacts) int64 {
	reachable := max(f.FreeBytes, 0)
	if f.UsedBytes > 0 {
		reachable += f.UsedBytes
	}
	return reachable/bytesPerMB - reserveMB
}

// CheckStorageLimit checks a storage limit (> 0) against the disk as it is now.
func CheckStorageLimit(limitMB, reserveMB int64, f SpaceFacts) error {
	hi := StorageLimitMax(reserveMB, f)
	if limitMB >= MinStorageMB && limitMB <= hi {
		return nil
	}
	reason := fmt.Sprintf("%s free on the disk", FormatMB(max(f.FreeBytes, 0)/bytesPerMB))
	if f.UsedBytes > 0 {
		reason += fmt.Sprintf(" + %s already stored", FormatMB(f.UsedBytes/bytesPerMB))
	}
	reason += fmt.Sprintf(" − %s reserve", FormatMB(reserveMB))
	return &RangeError{What: "storage limit", Value: limitMB, Min: MinStorageMB, Max: hi, Reason: reason}
}

// LimitBelowUsed reports whether a storage limit is already used up by what
// the folder holds, so no new file would be accepted.
func LimitBelowUsed(limitMB int64, f SpaceFacts) bool {
	return limitMB > 0 && f.UsedBytes >= 0 && f.UsedBytes >= limitMB*bytesPerMB
}

// CheckReserve checks a reserve against the disk as it is now: it cannot be
// more than the free space.
func CheckReserve(reserveMB int64, f SpaceFacts) error {
	hi := max(f.FreeBytes, 0) / bytesPerMB
	if reserveMB >= MinStorageMB && reserveMB <= hi {
		return nil
	}
	return &RangeError{What: "reserve", Value: reserveMB, Min: MinStorageMB, Max: hi,
		Reason: fmt.Sprintf("%s free on the disk", FormatMB(hi))}
}
