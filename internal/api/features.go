package api

// advertisedFeatures is the feature list /api/ping announces. Clients gate
// behaviour on these exact strings, so an entry means the behaviour works and a
// test pins it (ping_features_test.go); a behaviour that was lost is not listed.
//
// The dashed names are the ones docs/client-api.md documents. The underscored
// names are older and stay so that existing clients keep working.
//
// "os-junk-filter" is not in this list: it is announced only while the
// ignore_os_junk setting is on (see handlePing), because only then do listings,
// search and uploads treat desktop junk differently.
// featureOSJunkFilter is announced only while ignore_os_junk is enabled.
const featureOSJunkFilter = "os-junk-filter"

// featureIdempotencyPersistent is announced while the idempotency answers are
// saved to disk (24 h, across restarts); without their file the server keeps
// them in memory only and does not announce it.
const featureIdempotencyPersistent = "idempotency-persistent"

// featureItemIDs is announced while the item index is open: every file and
// folder has a permanent id, and answers and feed events carry it.
// featureItemIDsDurable is announced when the ids are kept on the items
// themselves (the file system holds user extended attributes), so they survive
// the loss of the index; without it they last as long as the index does.
//
// featureOpsByID is announced with it: every route that takes a path also takes
// the item's id (`id`, `dest_parent_id`, `parent_id`, `ids`), resolved under the
// namespace lock.
//
// featureFeedCatchup is announced with them: GET /api/fs/changes?catchup=1 can
// answer a position older than the journal's ring from the index.
const (
	featureFeedCatchup    = "feed-catchup"
	featureOpsByID        = "ops-by-id"
	featureItemIDs        = "item-ids"
	featureItemIDsDurable = "item-ids-durable"
)

var advertisedFeatures = []string{
	"resumable_uploads",
	"video_streaming",
	"trash_management",
	"extended_thumbnails",
	"directory_etags",
	"sha256_checksums",

	"token-expired-code",
	"token-expiry",
	"not-found-codes",
	"resume-if-match",
	"upload-session-idle-expiry",
	"upload-session-persistent",
	"cut-no-overwrite",
	"dir-etag",
	"list-paging",

	"upload-length",
	"upload-checksum",
	"download-digest",
	"checksum-endpoint",
	"durable-writes",
	"resume-multipart",
	"damage-detection",
	"upload-takeover",
	"storage-limit",
	"changes-feed",
	"idempotency-key",
	"safe-replace",
	"trash-restore-info",
	"batch-ops",
	"event-origin",
	"dir-seq",
	"tree-listing",
	"batch-stat",
}
