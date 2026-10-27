package storage

import "context"

// OpResult collects what the namespace operations say about the item they made
// or moved, for the answer of the request that called them: the IDs the item
// has at its final place (empty while item IDs are off). The final place is
// not always the path the request named (a copy or move onto an existing folder
// goes into it), so the operation itself reports it.
type OpResult struct {
	// ItemRef is that of the last item the operation placed.
	ItemRef
	// Path is where that item is, relative to the storage folder (the
	// operation resolved it, which a request that named an ID cannot know).
	Path string
	// Items holds the same by source path for the operations that take many
	// (CutMultiple, CopyMultiple).
	Items map[string]ItemRef
}

type opResultKey struct{}

// WithOpResult returns a context that makes Mkdir, CreateFile, Rename, Copy,
// CopyMultiple, Cut and CutMultiple fill the returned OpResult.
func WithOpResult(ctx context.Context) (context.Context, *OpResult) {
	res := &OpResult{Items: map[string]ItemRef{}}
	return context.WithValue(ctx, opResultKey{}, res), res
}

// noteResult records the IDs of the item now at full. It only reads the index.
func (s *Storage) noteResult(ctx context.Context, full string) {
	if res, _ := ctx.Value(opResultKey{}).(*OpResult); res != nil {
		res.ItemRef = s.eventRef(full)
		res.Path = s.ToRelPath(full)
	}
}

// noteResultFor files the last item placed under its source path.
func noteResultFor(ctx context.Context, src string) {
	if res, _ := ctx.Value(opResultKey{}).(*OpResult); res != nil && res.ID != "" {
		res.Items[src] = res.ItemRef
	}
}

// noteRef records ref as the result (the item an operation retired, for
// instance), as the operation itself saw it.
func noteRef(ctx context.Context, ref ItemRef) {
	if res, _ := ctx.Value(opResultKey{}).(*OpResult); res != nil {
		res.ItemRef = ref
	}
}
