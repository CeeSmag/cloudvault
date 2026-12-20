package storage

import (
	"io/fs"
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
	return formatFileETag(info.Size(), info.ModTime().UnixNano())
}

func formatFileETag(size, mtimeNs int64) string {
	var buf [48]byte
	b := append(buf[:0], '"')
	b = strconv.AppendInt(b, size, 10)
	b = append(b, '-')
	b = strconv.AppendInt(b, mtimeNs, 10)
	b = append(b, '"')
	return string(b)
}

func formatDirETag(mtimeNs, size int64) string {
	var buf [48]byte
	b := append(buf[:0], `"dir-`...)
	b = strconv.AppendInt(b, mtimeNs, 16)
	b = append(b, '-')
	b = strconv.AppendInt(b, size, 10)
	b = append(b, '"')
	return string(b)
}

func formatFilePerm(m fs.FileMode) string {
	switch m {
	case 0o644:
		return "-rw-r--r-- (0644)"
	case fs.ModeDir | 0o755:
		return "drwxr-xr-x (0755)"
	case 0o600:
		return "-rw------- (0600)"
	case fs.ModeDir | 0o700:
		return "drwx------ (0700)"
	case 0o755:
		return "-rwxr-xr-x (0755)"
	case 0o664:
		return "-rw-rw-r-- (0664)"
	case fs.ModeDir | 0o775:
		return "drwxrwxr-x (0775)"
	}
	var buf [24]byte
	b := append(buf[:0], m.String()...)
	b = append(b, ' ', '(')
	perm := uint64(m.Perm())
	b = append(b, byte('0'+((perm>>9)&7)), byte('0'+((perm>>6)&7)), byte('0'+((perm>>3)&7)), byte('0'+(perm&7)))
	b = append(b, ')')
	return string(b)
}

type statxFileInfo struct {
	name    string
	size    int64
	mode    fs.FileMode
	modTime time.Time
	sys     syscall.Stat_t
}

func (s *statxFileInfo) Name() string       { return s.name }
func (s *statxFileInfo) Size() int64        { return s.size }
func (s *statxFileInfo) Mode() fs.FileMode  { return s.mode }
func (s *statxFileInfo) ModTime() time.Time { return s.modTime }
func (s *statxFileInfo) IsDir() bool        { return s.mode.IsDir() }
func (s *statxFileInfo) Sys() any           { return &s.sys }

func unixModeToFileMode(m uint16) fs.FileMode {
	fm := fs.FileMode(m & 0o777)
	switch m & unix.S_IFMT {
	case unix.S_IFDIR:
		fm |= fs.ModeDir
	case unix.S_IFLNK:
		fm |= fs.ModeSymlink
	case unix.S_IFIFO:
		fm |= fs.ModeNamedPipe
	case unix.S_IFSOCK:
		fm |= fs.ModeSocket
	case unix.S_IFCHR:
		fm |= fs.ModeDevice | fs.ModeCharDevice
	case unix.S_IFBLK:
		fm |= fs.ModeDevice
	}
	if m&unix.S_ISUID != 0 {
		fm |= fs.ModeSetuid
	}
	if m&unix.S_ISGID != 0 {
		fm |= fs.ModeSetgid
	}
	if m&unix.S_ISVTX != 0 {
		fm |= fs.ModeSticky
	}
	return fm
}

func statxToFileInfo(name string, stx *unix.Statx_t) os.FileInfo {
	dev := unix.Mkdev(stx.Dev_major, stx.Dev_minor)
	return &statxFileInfo{
		name:    name,
		size:    int64(stx.Size),
		mode:    unixModeToFileMode(stx.Mode),
		modTime: time.Unix(stx.Mtime.Sec, int64(stx.Mtime.Nsec)),
		sys: syscall.Stat_t{
			Dev:  dev,
			Ino:  stx.Ino,
			Size: int64(stx.Size),
			Mtim: syscall.Timespec{Sec: stx.Mtime.Sec, Nsec: int64(stx.Mtime.Nsec)},
			Ctim: syscall.Timespec{Sec: stx.Ctime.Sec, Nsec: int64(stx.Ctime.Nsec)},
		},
	}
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
	// 1. Try extended attribute user.cloudvault.created (stack-allocated buffer)
	var buf [64]byte
	sz, err := unix.Getxattr(fullPath, "user.cloudvault.created", buf[:])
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
