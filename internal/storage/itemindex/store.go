package itemindex

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
)

// Item is one row of the index. The path of an item is not stored: it is found
// by following ParentID up to the root, so renaming a folder changes one row.
type Item struct {
	ID string
	// ParentID is empty for the storage root. For the root of a trashed tree
	// it is where the tree came from, if that is known.
	ParentID string
	// Name is exactly as on disk (the server is case-sensitive).
	Name  string
	IsDir bool
	Size  int64
	// MtimeNs, Dev and Ino describe the inode the ID was last seen on. They
	// are hints: Dev and Ino follow renames made outside the API when the file
	// system cannot hold the ID itself.
	MtimeNs int64
	Dev     uint64
	Ino     uint64
	State   State
	// TrashID names the trash item that holds the tree (StateTrash only).
	TrashID string
	// ChangedSeq is the journal seq of the item's last change.
	ChangedSeq int64
	// GoneAt is when the item was retired (Unix seconds).
	GoneAt int64
}

const itemColumns = `id, parent_id, name, is_dir, size, mtime_ns, dev, ino, state, trash_id, changed_seq, gone_at`

type scanner interface{ Scan(dest ...any) error }

func scanItem(r scanner) (Item, error) {
	var (
		it                                 Item
		parent, trash                      sql.NullString
		isDir                              int
		size, mtime, dev, ino, seq, goneAt sql.NullInt64
	)
	if err := r.Scan(&it.ID, &parent, &it.Name, &isDir, &size, &mtime, &dev, &ino, &it.State, &trash, &seq, &goneAt); err != nil {
		return Item{}, err
	}
	it.ParentID, it.TrashID = parent.String, trash.String
	it.IsDir = isDir != 0
	it.Size, it.MtimeNs, it.ChangedSeq, it.GoneAt = size.Int64, mtime.Int64, seq.Int64, goneAt.Int64
	it.Dev, it.Ino = uint64(dev.Int64), uint64(ino.Int64)
	return it, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// statIDs returns the device and inode numbers of an os.FileInfo.
func statIDs(fi os.FileInfo) (dev, ino uint64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev), st.Ino
	}
	return 0, 0
}

// StatIDs returns the device and inode numbers of fi (0, 0 when unknown).
func StatIDs(fi os.FileInfo) (dev, ino uint64) { return statIDs(fi) }

// newID returns a random ID that no row, retired ones included, uses.
func (x *Index) newID() string {
	for {
		id := randomID()
		var n int
		if err := x.db.QueryRow(`SELECT COUNT(*) FROM items WHERE id = ?`, id).Scan(&n); err != nil || n == 0 {
			return id
		}
	}
}

// NewID returns an ID no item has ever had in this index.
func (x *Index) NewID() string { return x.newID() }

// Put writes the row of an item: it inserts it or changes the row with the
// same ID. A live item takes its name from whatever other live row holds it
// (that row becomes StateLost and its ID is returned in displaced): the disk
// has one item per name, so a row that disagrees is out of date. Putting an ID
// that was retired is ErrRetired.
func (x *Index) Put(it Item) (displaced []string, err error) {
	if it.ID == "" {
		return nil, errors.New("putting an item without an id")
	}
	x.wmu.Lock()
	defer x.wmu.Unlock()
	return x.putLocked(it)
}

func (x *Index) putLocked(it Item) (displaced []string, err error) {
	tx, err := x.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("writing the item index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	displaced, err = x.putTx(tx, it)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("writing the item index: %w", err)
	}
	return displaced, nil
}

func (x *Index) putTx(tx *sql.Tx, it Item) (displaced []string, err error) {
	if err := checkNotRetiredTx(tx, it); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	if it.State == StateLive && it.ParentID != "" {
		if displaced, err = displaceExistingTx(tx, it, now); err != nil {
			return nil, err
		}
	}
	goneAt := any(nil)
	if it.State == StateGone || it.State == StateLost {
		goneAt = it.GoneAt
		if it.GoneAt == 0 {
			goneAt = now
		}
	}
	_, err = tx.Exec(`INSERT INTO items(`+itemColumns+`, seen) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET parent_id = excluded.parent_id, name = excluded.name, is_dir = excluded.is_dir,
  size = excluded.size, mtime_ns = excluded.mtime_ns, dev = excluded.dev, ino = excluded.ino,
  state = excluded.state, trash_id = excluded.trash_id, gone_at = excluded.gone_at, seen = excluded.seen,
  changed_seq = CASE WHEN excluded.changed_seq IS NOT NULL THEN excluded.changed_seq ELSE items.changed_seq END`,
		it.ID, nullable(it.ParentID), it.Name, boolInt(it.IsDir), it.Size, it.MtimeNs, int64(it.Dev), int64(it.Ino),
		int(it.State), nullable(it.TrashID), seqArg(it.ChangedSeq), goneAt, x.walkGen.Load())
	if err != nil {
		return nil, fmt.Errorf("writing the item index: %w", err)
	}
	return displaced, nil
}

func checkNotRetiredTx(tx *sql.Tx, it Item) error {
	var cur State
	err := tx.QueryRow(`SELECT state FROM items WHERE id = ?`, it.ID).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading the item index: %w", err)
	}
	if cur == StateGone && it.State != StateGone {
		return ErrRetired
	}
	return nil
}

func displaceExistingTx(tx *sql.Tx, it Item, now int64) ([]string, error) {
	rows, err := tx.Query(`SELECT id FROM items WHERE parent_id = ? AND name = ? AND state = 0 AND id <> ?`, it.ParentID, it.Name, it.ID)
	if err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	var displaced []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("reading the item index: %w", err)
		}
		displaced = append(displaced, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	for _, id := range displaced {
		if _, err := tx.Exec(`UPDATE items SET state = 3, gone_at = ?, seen = NULL WHERE id = ?`, now, id); err != nil {
			return nil, fmt.Errorf("writing the item index: %w", err)
		}
	}
	return displaced, nil
}

func seqArg(seq int64) any {
	if seq <= 0 {
		return nil
	}
	return seq
}

// PutAll is Put for many items in one transaction, in order.
func (x *Index) PutAll(items []Item) error {
	if len(items) == 0 {
		return nil
	}
	x.wmu.Lock()
	defer x.wmu.Unlock()
	tx, err := x.db.Begin()
	if err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, it := range items {
		if _, err := x.putTx(tx, it); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	return nil
}

// Get returns the row of id in whatever state it is in.
func (x *Index) Get(id string) (Item, bool, error) {
	it, err := scanItem(x.db.QueryRow(`SELECT `+itemColumns+` FROM items WHERE id = ?`, id))
	switch {
	case err == nil:
		return it, true, nil
	case errors.Is(err, sql.ErrNoRows):
		return Item{}, false, nil
	}
	return Item{}, false, fmt.Errorf("reading the item index: %w", err)
}

// Child returns the live item called name directly in the folder parentID.
func (x *Index) Child(parentID, name string) (Item, bool, error) {
	it, err := scanItem(x.db.QueryRow(`SELECT `+itemColumns+` FROM items WHERE parent_id = ? AND name = ? AND state = 0`, parentID, name))
	switch {
	case err == nil:
		return it, true, nil
	case errors.Is(err, sql.ErrNoRows):
		return Item{}, false, nil
	}
	return Item{}, false, fmt.Errorf("reading the item index: %w", err)
}

// Children returns the live items directly in the folder parentID, by name.
func (x *Index) Children(parentID string) ([]Item, error) {
	rows, err := x.db.Query(`SELECT `+itemColumns+` FROM items WHERE parent_id = ? AND state = 0 ORDER BY name`, parentID)
	if err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("reading the item index: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// ByInode returns the live items last seen on the inode (dev, ino).
func (x *Index) ByInode(dev, ino uint64) ([]Item, error) {
	rows, err := x.db.Query(`SELECT `+itemColumns+` FROM items WHERE dev = ? AND ino = ? AND state IN (0, 1)`, int64(dev), int64(ino))
	if err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("reading the item index: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// LostByInode returns the lost items last seen on the inode (dev, ino): the
// ones a file system without attributes can still recognise when they turn up.
func (x *Index) LostByInode(dev, ino uint64) ([]Item, error) {
	rows, err := x.db.Query(`SELECT `+itemColumns+` FROM items WHERE dev = ? AND ino = ? AND state = 3`, int64(dev), int64(ino))
	if err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, fmt.Errorf("reading the item index: %w", err)
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// maxDepth stops the climb up the parents when the rows form a loop.
const maxDepth = 4096

// Chain returns the item id and its parents up to the top, the item first. The
// last element is the storage root when the chain is whole. ok is false when id
// is unknown.
func (x *Index) Chain(id string) (chain []Item, ok bool, err error) {
	rows, err := x.db.Query(`WITH RECURSIVE up(lvl, `+strings.ReplaceAll(itemColumns, " ", "")+`) AS (
  SELECT 0, `+itemColumns+` FROM items WHERE id = ?1
  UNION ALL
  SELECT up.lvl + 1, i.id, i.parent_id, i.name, i.is_dir, i.size, i.mtime_ns, i.dev, i.ino, i.state, i.trash_id, i.changed_seq, i.gone_at
  FROM items i JOIN up ON i.id = up.parent_id WHERE up.lvl < ?2
) SELECT `+itemColumns+` FROM up ORDER BY lvl`, id, maxDepth)
	if err != nil {
		return nil, false, fmt.Errorf("reading the item index: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, false, fmt.Errorf("reading the item index: %w", err)
		}
		chain = append(chain, it)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("reading the item index: %w", err)
	}
	return chain, len(chain) > 0, nil
}

// Trash marks the live item id as the root of a trashed tree. Everything below
// it stays as it is and is in the trash through its parent. It reports whether
// a row was changed.
func (x *Index) Trash(id, trashID string) (bool, error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	res, err := x.db.Exec(`UPDATE items SET state = 1, trash_id = ?, seen = ? WHERE id = ? AND state IN (0, 3)`, trashID, x.walkGen.Load(), id)
	if err != nil {
		return false, fmt.Errorf("writing the item index: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// Lose marks the live item id as lost: it was found missing and where it went
// is not known (a move out of the folders that are watched, or a delete made
// outside the API). Its ID is not retired: the row comes back when the ID
// shows up again, and is removed after 30 days. What is below a lost folder
// stays as it is. It reports whether a row was changed.
func (x *Index) Lose(id string) (bool, error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	res, err := x.db.Exec(`UPDATE items SET state = 3, gone_at = ?, seen = NULL WHERE id = ? AND state = 0`, time.Now().Unix(), id)
	if err != nil {
		return false, fmt.Errorf("writing the item index: %w", err)
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// TrashItem returns the root of the tree held by the trash item trashID.
func (x *Index) TrashItem(trashID string) (Item, bool, error) {
	it, err := scanItem(x.db.QueryRow(`SELECT `+itemColumns+` FROM items WHERE trash_id = ? AND state = 1`, trashID))
	switch {
	case err == nil:
		return it, true, nil
	case errors.Is(err, sql.ErrNoRows):
		return Item{}, false, nil
	}
	return Item{}, false, fmt.Errorf("reading the item index: %w", err)
}

// retireSQL retires an item and everything below it.
const retireSQL = `WITH RECURSIVE sub(id, lvl) AS (
  SELECT id, 0 FROM items WHERE id = ?1
  UNION ALL
  SELECT i.id, sub.lvl + 1 FROM items i JOIN sub ON i.parent_id = sub.id WHERE i.state IN (0, 1, 3) AND sub.lvl < ?3
) UPDATE items SET state = 2, gone_at = ?2, trash_id = NULL, seen = ?4 WHERE state <> 2 AND id IN (SELECT id FROM sub)`

// Retire retires the item id and everything below it: their IDs are never
// handed out again. It returns how many rows were retired.
func (x *Index) Retire(id string) (int, error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	return x.retireLocked(id)
}

func (x *Index) retireLocked(id string) (int, error) {
	res, err := x.db.Exec(retireSQL, id, time.Now().Unix(), maxDepth, x.walkGen.Load())
	if err != nil {
		return 0, fmt.Errorf("writing the item index: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// RetireTrash retires the tree held by the trash item trashID (it was deleted
// from the trash or purged).
func (x *Index) RetireTrash(trashID string) (int, error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	rows, err := x.db.Query(`SELECT id FROM items WHERE trash_id = ? AND state = 1`, trashID)
	if err != nil {
		return 0, fmt.Errorf("reading the item index: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("reading the item index: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("reading the item index: %w", err)
	}
	total := 0
	for _, id := range ids {
		n, err := x.retireLocked(id)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// RetireAllTrash retires every trashed tree (the trash was emptied).
func (x *Index) RetireAllTrash() (int, error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	rows, err := x.db.Query(`SELECT id FROM items WHERE state = 1`)
	if err != nil {
		return 0, fmt.Errorf("reading the item index: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("reading the item index: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("reading the item index: %w", err)
	}
	total := 0
	for _, id := range ids {
		n, err := x.retireLocked(id)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// TrashIDs returns the trash item IDs of every trashed tree.
func (x *Index) TrashIDs() ([]string, error) {
	rows, err := x.db.Query(`SELECT trash_id FROM items WHERE state = 1 AND trash_id IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("reading the item index: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("reading the item index: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// PurgeGone removes the retired and lost rows older than 30 days, and the live
// rows that were left below a lost folder that is removed with them (nothing
// can reach them any more; the next walk finds them again if they exist).
func (x *Index) PurgeGone(now time.Time) (int, error) {
	n, _, err := x.PurgeGoneSeq(now)
	return n, err
}

// PurgeGoneSeq is PurgeGone that also returns the highest changed_seq of the
// rows it deleted: a change feed catch-up cannot name those rows any more, so
// it cannot answer for clients older than that.
func (x *Index) PurgeGoneSeq(now time.Time) (n int, maxSeq int64, err error) {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	cutoff := now.Add(-goneKeep).Unix()
	var top sql.NullInt64
	if err := x.db.QueryRow(`SELECT MAX(changed_seq) FROM items WHERE state IN (2, 3) AND gone_at < ?`, cutoff).Scan(&top); err != nil {
		return 0, 0, fmt.Errorf("reading the item index: %w", err)
	}
	res, err := x.db.Exec(`DELETE FROM items WHERE state IN (2, 3) AND gone_at < ?`, cutoff)
	if err != nil {
		return 0, 0, fmt.Errorf("writing the item index: %w", err)
	}
	total, _ := res.RowsAffected()
	if total == 0 {
		return 0, 0, nil
	}
	const orphans = `FROM items WHERE state = 0 AND parent_id IS NOT NULL AND parent_id NOT IN (SELECT id FROM items)`
	for i := 0; i < maxDepth; i++ { // one level of orphans per pass
		var seq sql.NullInt64
		if err := x.db.QueryRow(`SELECT MAX(changed_seq) ` + orphans).Scan(&seq); err == nil && seq.Int64 > top.Int64 {
			top = seq
		}
		res, err := x.db.Exec(`DELETE ` + orphans)
		if err != nil {
			return int(total), top.Int64, fmt.Errorf("writing the item index: %w", err)
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			break
		}
		total += n
	}
	return int(total), top.Int64, nil
}

// ChangedSince returns the rows whose last change has a journal seq above
// since, in the order of (changed_seq, id). With more than limit rows it
// returns at most limit and never splits the rows of one changed_seq across
// the cut (a group bigger than limit is returned whole); more says rows are
// left.
func (x *Index) ChangedSince(since int64, limit int) (rows []Item, more bool, err error) {
	if limit < 1 {
		limit = 1
	}
	q, err := x.db.Query(`SELECT `+itemColumns+` FROM items WHERE changed_seq > ? ORDER BY changed_seq, id LIMIT ?`, since, limit+1)
	if err != nil {
		return nil, false, fmt.Errorf("reading the item index: %w", err)
	}
	defer q.Close()
	for q.Next() {
		it, err := scanItem(q)
		if err != nil {
			return nil, false, fmt.Errorf("reading the item index: %w", err)
		}
		rows = append(rows, it)
	}
	if err := q.Err(); err != nil {
		return nil, false, fmt.Errorf("reading the item index: %w", err)
	}
	if len(rows) <= limit {
		return rows, false, nil
	}
	boundary := rows[limit].ChangedSeq
	rows = rows[:limit]
	cut := len(rows)
	for cut > 0 && rows[cut-1].ChangedSeq == boundary {
		cut--
	}
	if cut > 0 {
		return rows[:cut], true, nil
	}
	// one group fills the page: return all of it
	whole, err := x.db.Query(`SELECT `+itemColumns+` FROM items WHERE changed_seq = ? ORDER BY id`, boundary)
	if err != nil {
		return nil, false, fmt.Errorf("reading the item index: %w", err)
	}
	defer whole.Close()
	rows = rows[:0]
	for whole.Next() {
		it, err := scanItem(whole)
		if err != nil {
			return nil, false, fmt.Errorf("reading the item index: %w", err)
		}
		rows = append(rows, it)
	}
	if err := whole.Err(); err != nil {
		return nil, false, err
	}
	var dummy int
	hasMore := x.db.QueryRow(`SELECT 1 FROM items WHERE changed_seq > ? LIMIT 1`, boundary).Scan(&dummy) == nil
	return rows, hasMore, nil
}

// ClearChangedSeq forgets every row's changed_seq: the numbers belong to a
// journal epoch that is over.
func (x *Index) ClearChangedSeq() error {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	if _, err := x.db.Exec(`UPDATE items SET changed_seq = NULL WHERE changed_seq IS NOT NULL`); err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	return nil
}

// SetChangedSeq records the journal seq of the last change of each item.
func (x *Index) SetChangedSeq(seq int64, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	x.wmu.Lock()
	defer x.wmu.Unlock()
	if len(ids) == 1 { // the common case, one event: no transaction
		if _, err := x.db.Exec(`UPDATE items SET changed_seq = ? WHERE id = ?`, seq, ids[0]); err != nil {
			return fmt.Errorf("writing the item index: %w", err)
		}
		return nil
	}
	tx, err := x.db.Begin()
	if err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE items SET changed_seq = ? WHERE id = ?`, seq, id); err != nil {
			return fmt.Errorf("writing the item index: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	return nil
}

// Count returns how many rows are in state st.
func (x *Index) Count(st State) (int, error) {
	var n int
	if err := x.db.QueryRow(`SELECT COUNT(*) FROM items WHERE state = ?`, int(st)).Scan(&n); err != nil {
		return 0, fmt.Errorf("reading the item index: %w", err)
	}
	return n, nil
}
