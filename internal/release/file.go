package release

// File is one file of a release: how large it is, and its fingerprint.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}
