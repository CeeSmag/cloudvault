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
	ErrUploadNotFound    = errors.New("upload not found")
	ErrOffsetMismatch    = errors.New("upload offset mismatch")
	ErrReserveExhausted  = errors.New("disk reserve exhausted")
	ErrSpoolMissing      = errors.New("upload spool file missing")
	ErrDeleteRoot        = errors.New("cannot delete root storage directory")
	ErrCopyIntoSelf      = errors.New("cannot copy a folder into itself or a subfolder of itself")
)
