package storage

import (
	"errors"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrPermission        = errors.New("permission denied")
	ErrDestinationExists = errors.New("destination exists")
	ErrETagMismatch      = errors.New("etag mismatch")
	ErrInvalidPath       = errors.New("invalid path")
	ErrUploadInProgress  = errors.New("upload in progress")
	ErrInvalidUploadID   = errors.New("invalid upload id")
	ErrReserveExhausted  = errors.New("disk reserve exhausted")
	ErrDeleteRoot        = errors.New("cannot delete root storage directory")
	ErrCopyIntoSelf      = errors.New("cannot copy a folder into itself or a subfolder of itself")
	ErrSizeMismatch      = errors.New("upload size does not match the declared length")
	ErrChecksumMismatch  = errors.New("upload does not match the declared SHA-256")
	ErrInvalidChecksum   = errors.New("checksum must be 64 hexadecimal characters (SHA-256)")
	ErrNotAFile          = errors.New("not a regular file")
)
