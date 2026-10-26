package storage

import "context"

type originKey struct{}

// WithOrigin returns a context that makes the namespace operations run with it
// (Mkdir, CreateFile, Rename, Copy, CopyMultiple, Cut, CutMultiple, MoveToTrash,
// RestoreTrash, RemovePermanently) stamp the journal events they record with
// origin: the Idempotency-Key of the request that caused the change. Events
// from other sources (the rescan, uploads, saves) have no origin.
func WithOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// OriginFrom is the origin WithOrigin put in ctx ("" if none).
func OriginFrom(ctx context.Context) string {
	origin, _ := ctx.Value(originKey{}).(string)
	return origin
}
