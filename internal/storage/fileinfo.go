package storage

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// FileInfo represents the metadata of a file or directory item.
type FileInfo struct {
	// ID is the item's permanent ID and ParentID the ID of the folder holding
	// it (`item-ids`); both are omitted while item IDs are off, for an item
	// that has none (a symbolic link) and, for ParentID, for the storage root.
	ID          string `json:"id,omitempty"`
	ParentID    string `json:"parent_id,omitempty"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"is_dir"`
	IsDirCamel  bool   `json:"isDir"`
	SizeBytes   int64  `json:"size_bytes"`
	Size        int64  `json:"size"`
	MimeType    string `json:"mime_type"`
	MimeTypeAlt string `json:"mimeType"`
	CreatedAt   int64  `json:"created_at"`
	CreateTime  int64  `json:"createTime"`
	ModifiedAt  int64  `json:"modified_at"`
	ModTime     int64  `json:"modTime"`
	Permissions string `json:"permissions"`
	ItemCount   int    `json:"item_count,omitempty"`
	ETag        string `json:"etag,omitempty"`
	DirETag     string `json:"dir_etag,omitempty"`
	// SHA256 is the file's checksum when the server could give it without a
	// long read; see GET /api/fs/checksum for the rest.
	SHA256 string `json:"sha256,omitempty"`
	// Damaged is set (properties only) when the file's bytes were found not to
	// match the checksum recorded for them; see GET /api/fs/checksum.
	Damaged bool `json:"damaged,omitempty"`
	// DirSeq is the highest journal seq of any event at or below the item
	// (properties only, `dir-seq`); see Storage.DirSeq.
	DirSeq *int64 `json:"dir_seq,omitempty"`
}

// FileETag produces a strong version tag for a file based on size and modtime.
func FileETag(info os.FileInfo) string {
	return fmt.Sprintf("\"%d-%d\"", info.Size(), info.ModTime().UnixNano())
}

// MatchETag checks an If-Match header value against the item at fullPath.
func MatchETag(header, fullPath string) (etag string, ok bool) {
	header = strings.TrimSpace(header)
	info, statErr := os.Stat(fullPath)
	if statErr == nil {
		etag = FileETag(info)
	}
	if header == "" {
		return etag, true
	}
	if statErr != nil {
		return "", false // tag was given for something missing
	}
	if header == "*" {
		return etag, true
	}
	for _, tag := range strings.Split(header, ",") {
		cleanTag := strings.TrimSpace(tag)
		if strings.TrimPrefix(cleanTag, "W/") == etag || cleanTag == etag {
			return etag, true
		}
	}
	return etag, false
}

// CheckNoneMatch checks an If-None-Match header value against the provided etag.
func CheckNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" {
		return false
	}
	if header == "*" {
		return true
	}
	cleanETag := strings.TrimPrefix(etag, "W/")
	for _, tag := range strings.Split(header, ",") {
		cleanTag := strings.TrimPrefix(strings.TrimSpace(tag), "W/")
		if cleanTag == cleanETag || cleanTag == etag {
			return true
		}
	}
	return false
}

// SetFileCreatedAttr sets the upload/creation timestamp in an extended attribute.
func SetFileCreatedAttr(fullPath string, t int64) {
	if t <= 0 {
		t = time.Now().UnixMilli()
	}
	val := []byte(strconv.FormatInt(t, 10))
	_ = unix.Setxattr(fullPath, "user.cloudvault.created", val, 0)
}

// GetFileBirthtime determines the true upload/creation time using xattr, statx btime, or fallback.
func GetFileBirthtime(fullPath string, fi os.FileInfo) int64 {
	// 1. Try extended attribute user.cloudvault.created
	buf := make([]byte, 64)
	sz, err := unix.Getxattr(fullPath, "user.cloudvault.created", buf)
	if err == nil && sz > 0 {
		if t, err := strconv.ParseInt(string(buf[:sz]), 10, 64); err == nil && t > 0 {
			return t
		}
	}

	// 2. Try Linux statx for true birth time (Btrfs, Ext4, XFS, ZFS, F2FS, etc.)
	var stx unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, fullPath, unix.AT_SYMLINK_NOFOLLOW, unix.STATX_BTIME, &stx); err == nil {
		if (stx.Mask&unix.STATX_BTIME) != 0 && stx.Btime.Sec > 0 {
			return time.Unix(stx.Btime.Sec, int64(stx.Btime.Nsec)).UnixMilli()
		}
	}

	// 3. Fallback to stat.Ctim or ModTime
	if stat, ok := fi.Sys().(*syscall.Stat_t); ok {
		csec := stat.Ctim.Sec
		cnsec := stat.Ctim.Nsec
		msec := stat.Mtim.Sec
		mnsec := stat.Mtim.Nsec
		if csec < msec || (csec == msec && cnsec <= mnsec) {
			return time.Unix(csec, cnsec).UnixMilli()
		}
	}
	return fi.ModTime().UnixMilli()
}
