package itemindex

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	_ "modernc.org/sqlite" // pure Go driver: CGO_ENABLED=0 builds keep working
)

// schemaVersion is bumped when the tables change; a different version is
// rebuilt from the disk like a damaged database.
const schemaVersion = "1"

// State says where an item is. Retired and lost items are never answered.
type State int

const (
	// StateLive: the item is in the storage folder (or below a folder that is).
	StateLive State = 0
	// StateTrash: the item is the root of a trashed tree; everything below it
	// stays StateLive and is in the trash through its parent.
	StateTrash State = 1
	// StateGone: the item was deleted for good. Its ID is never handed out again.
	StateGone State = 2
	// StateLost: a change made outside the API took the item's name and its
	// whereabouts are unknown. It comes back if the ID is found on disk again.
	StateLost State = 3
)

// goneKeep is how long a retired ID is remembered; after it the row is removed.
const goneKeep = 30 * 24 * time.Hour

// ErrRetired is returned when a retired ID would be put back.
var ErrRetired = errors.New("the item id was retired")

// Options configures Open.
type Options struct {
	// Root is the storage folder. Its extended attributes carry the vault ID.
	Root string
	// Dir is the folder of items.db; default <Root>/.cache/index.
	Dir string
	// Logf receives the messages worth reading in the log; default log.Printf.
	Logf func(format string, args ...any)
	// DisableXattr makes the index behave as on a file system without user
	// extended attributes (tests, and rule 8 of the design).
	DisableXattr bool
}

// Index is the SQLite index of the item IDs. Its methods are safe for
// concurrent use.
type Index struct {
	db      *sql.DB
	root    string
	path    string
	logf    func(string, ...any)
	noXattr bool

	vaultID string
	rootID  string
	durable bool

	// reason is why the disk has to be walked before the index can be trusted:
	// "new", "damaged", "foreign", "unclean", "schema", "xattrs-lost"; "" when it
	// need not.
	reason string
	// xattrsLost: the storage folder had lost its marks, so the items have too
	// (set whatever the reason is).
	xattrsLost bool
	ready      atomic.Bool

	wmu      sync.Mutex // one writer at a time
	walkGen  atomic.Int64
	degraded atomic.Bool // a write failed: the next start walks the disk
	closed   atomic.Bool
}

func (x *Index) printf(format string, args ...any) { x.logf(format, args...) }

// Open opens (or creates) the index of the storage folder opts.Root. A missing,
// damaged or foreign database (its vault ID differs from the one on the storage
// folder) or one with another schema is replaced by an empty one. One that was
// not closed cleanly is kept. In all these cases, and when the storage folder
// lost its extended attributes, NeedsWalk says why and the caller runs
// Reconcile before it trusts the rows.
func Open(opts Options) (*Index, error) {
	if opts.Root == "" {
		return nil, errors.New("opening the item index: no storage root")
	}
	x := &Index{root: filepath.Clean(opts.Root), logf: opts.Logf, noXattr: opts.DisableXattr}
	if x.logf == nil {
		x.logf = log.Printf
	}
	dir := opts.Dir
	if dir == "" {
		dir = filepath.Join(x.root, ".cache", "index")
	}
	if err := makeIndexDir(dir); err != nil {
		return nil, fmt.Errorf("creating the index folder: %w", err)
	}
	x.path = filepath.Join(dir, "items.db")

	diskVault := x.readVault()
	db, reason, err := x.openDatabase(diskVault)
	if err != nil {
		return nil, err
	}
	x.db = db
	x.reason = reason
	if err := x.settleVault(diskVault); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := x.settleRoot(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := x.setMeta("clean_shutdown", "0"); err != nil {
		_ = db.Close()
		return nil, err
	}
	x.ready.Store(x.reason == "")
	return x, nil
}

// makeIndexDir creates the folder of the database. On btrfs a new folder is
// marked no-copy-on-write, so that the database does not fragment.
func makeIndexDir(dir string) error {
	_, statErr := os.Stat(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if statErr != nil {
		setNoCOW(dir)
	}
	return nil
}

// setNoCOW is chattr +C, which only matters on btrfs. Every failure is
// ignored: a database that fragments still works.
func setNoCOW(dir string) {
	f, err := os.Open(dir)
	if err != nil {
		return
	}
	defer f.Close()
	flags, err := unix.IoctlGetInt(int(f.Fd()), unix.FS_IOC_GETFLAGS)
	if err != nil {
		return
	}
	const fsNoCOWFl = 0x00800000
	_ = unix.IoctlSetPointerInt(int(f.Fd()), unix.FS_IOC_SETFLAGS, flags|fsNoCOWFl)
}

func dsn(path string) string {
	esc := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23").Replace(path)
	return "file:" + esc + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)&_pragma=mmap_size(67108864)"
}

const schemaSQL = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT);
CREATE TABLE items (
  id          TEXT PRIMARY KEY,
  parent_id   TEXT,
  name        TEXT NOT NULL,
  is_dir      INTEGER NOT NULL,
  size        INTEGER,
  mtime_ns    INTEGER,
  dev         INTEGER,
  ino         INTEGER,
  state       INTEGER NOT NULL,
  trash_id    TEXT,
  changed_seq INTEGER,
  gone_at     INTEGER,
  seen        INTEGER
);
CREATE UNIQUE INDEX items_name       ON items(parent_id, name) WHERE state = 0;
CREATE INDEX        items_parent     ON items(parent_id);
CREATE INDEX        items_inode      ON items(dev, ino);
CREATE INDEX        items_seq        ON items(changed_seq);
CREATE INDEX        items_trash      ON items(trash_id) WHERE trash_id IS NOT NULL;
CREATE INDEX        items_state_gone ON items(state, gone_at);
CREATE INDEX        items_seq_live   ON items(changed_seq, id) WHERE changed_seq IS NOT NULL;
`

const ensureIndexesSQL = `
CREATE INDEX IF NOT EXISTS items_state_gone ON items(state, gone_at);
CREATE INDEX IF NOT EXISTS items_seq_live   ON items(changed_seq, id) WHERE changed_seq IS NOT NULL;
`

// openDatabase opens items.db and checks it. It returns an empty, new database
// (and the reason) when there was none, it is damaged, has another schema, or
// belongs to another vault.
func (x *Index) openDatabase(diskVault string) (*sql.DB, string, error) {
	reason := ""
	if _, err := os.Stat(x.path); err != nil {
		reason = "new"
	} else {
		db, err := x.openFile()
		if err == nil {
			reason, err = x.verify(db, diskVault)
			if err == nil {
				_, _ = db.Exec(ensureIndexesSQL)
				return db, reason, nil
			}
			_ = db.Close()
		}
		x.printf("Item index: %v; it is rebuilt from the files", err)
		reason = classify(err)
		x.setAside()
	}
	db, err := x.openFile()
	if err != nil {
		return nil, "", fmt.Errorf("creating the item index: %w", err)
	}
	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, "", fmt.Errorf("creating the item index tables: %w", err)
	}
	if _, err := db.Exec(`INSERT INTO meta(key, value) VALUES('schema', ?)`, schemaVersion); err != nil {
		_ = db.Close()
		return nil, "", fmt.Errorf("creating the item index tables: %w", err)
	}
	return db, reason, nil
}

func (x *Index) openFile() (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(x.path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetMaxIdleConns(8)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

var (
	errForeign = errors.New("the database belongs to another vault")
	errSchema  = errors.New("the database has another schema")
)

func classify(err error) string {
	switch {
	case errors.Is(err, errForeign):
		return "foreign"
	case errors.Is(err, errSchema):
		return "schema"
	}
	return "damaged"
}

// verify checks an existing database: it must be readable, have the schema
// this code writes, and belong to the vault on the disk. The returned reason
// is "unclean" when the last run did not close it.
func (x *Index) verify(db *sql.DB, diskVault string) (string, error) {
	var check string
	if err := db.QueryRow(`PRAGMA quick_check(1)`).Scan(&check); err != nil {
		return "", fmt.Errorf("checking the database: %w", err)
	}
	if check != "ok" {
		return "", fmt.Errorf("the database is damaged (%s)", check)
	}
	meta := map[string]string{}
	rows, err := db.Query(`SELECT key, value FROM meta`)
	if err != nil {
		return "", fmt.Errorf("reading the database: %w", err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			_ = rows.Close()
			return "", fmt.Errorf("reading the database: %w", err)
		}
		meta[k] = v
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("reading the database: %w", err)
	}
	if meta["schema"] != schemaVersion {
		return "", errSchema
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM items`).Scan(&n); err != nil {
		return "", fmt.Errorf("reading the database: %w", err)
	}
	if v := meta["vault_id"]; diskVault != "" && v != "" && v != diskVault {
		return "", errForeign
	}
	if meta["clean_shutdown"] != "1" {
		return "unclean", nil
	}
	return "", nil
}

// setAside moves a database that cannot be used out of the way (one copy is
// kept for a look), together with its write-ahead log.
func (x *Index) setAside() {
	_ = os.Remove(x.path + ".old")
	if err := os.Rename(x.path, x.path+".old"); err != nil {
		_ = os.Remove(x.path)
	}
	_ = os.Remove(x.path + "-wal")
	_ = os.Remove(x.path + "-shm")
}

// readVault reads the vault ID from the storage folder ("" when it has none or
// cannot hold one).
func (x *Index) readVault() string {
	v, err := x.ReadAttr(x.root, VaultAttr)
	if err != nil || !ValidID(v) {
		return ""
	}
	return v
}

// vaultFile holds the vault ID beside the database when the folder itself cannot.
const vaultFile = "vault"

// VaultOf reads the vault ID of a storage folder without opening its index ("" when it
// has none).
func VaultOf(root string) string {
	v := (&Index{root: root}).readVault()
	if data, err := os.ReadFile(filepath.Join(root, ".cache", "index", vaultFile)); v == "" && err == nil && ValidID(string(data)) {
		v = string(data)
	}
	return v
}

// settleVault decides the vault ID: the one on the storage folder, else the one
// in the database, else a new one, and writes it to both places.
func (x *Index) settleVault(diskVault string) error {
	dbVault, _ := x.getMeta("vault_id")
	vault := diskVault
	if vault == "" {
		vault = dbVault
	}
	if !ValidID(vault) {
		vault = randomID()
		if x.reason == "" {
			x.reason = "damaged" // an index without a vault ID cannot be trusted
		}
	}
	x.vaultID = vault
	if err := x.setMeta("vault_id", vault); err != nil {
		return err
	}
	if diskVault == vault {
		x.durable = true // read just now, so the file system keeps attributes
		return nil
	}
	switch err := x.setAttr(x.root, VaultAttr, vault, false); {
	case err == nil:
		x.durable = true
		if diskVault == "" && dbVault == vault {
			// The database knows this storage folder, the folder has lost its
			// marks: the items have lost theirs too. The walk gives them back
			// the IDs the database holds.
			x.xattrsLost = true
			if x.reason == "" {
				x.reason = "xattrs-lost"
			}
			x.printf("Item index: the storage folder lost its extended attributes; the walk restores the item ids from the index")
		}
	case errors.Is(err, ErrXattrUnsupported):
		x.durable = false
		if err := os.WriteFile(filepath.Join(filepath.Dir(x.path), vaultFile), []byte(vault), 0o600); err != nil {
			return fmt.Errorf("writing the vault id: %w", err)
		}
		x.printf("Item index: this file system keeps no user extended attributes; item ids are kept in the index only and last as long as the index does")
	default:
		return fmt.Errorf("marking the storage folder with its vault id: %w", err)
	}
	return nil
}

// settleRoot gives the storage root its ID and its row.
func (x *Index) settleRoot() error {
	id := ""
	saved, _ := x.getMeta("root_id")
	if x.durable {
		cur, err := x.ReadID(x.root)
		switch {
		case err == nil:
			id = cur
		case errors.Is(err, ErrNoID) && ValidID(saved):
			// the mark was lost: the folder is the one the index knows
			if err := x.WriteID(x.root, saved); err != nil {
				return fmt.Errorf("tagging the storage folder: %w", err)
			}
			id = saved
		default:
			if id, _, err = x.TagID(x.root); err != nil {
				return fmt.Errorf("tagging the storage folder: %w", err)
			}
		}
	} else if ValidID(saved) {
		id = saved
	}
	if id == "" {
		id = x.newID()
	}
	x.rootID = id
	if err := x.setMeta("root_id", id); err != nil {
		return err
	}
	var dev, ino uint64
	if st, err := os.Stat(x.root); err == nil {
		dev, ino = statIDs(st)
	}
	_, err := x.Put(Item{ID: id, Name: "", IsDir: true, Dev: dev, Ino: ino})
	return err
}

// VaultID identifies this storage folder; it moves with it.
func (x *Index) VaultID() string { return x.vaultID }

// RootID is the ID of the storage folder itself.
func (x *Index) RootID() string { return x.rootID }

// Durable reports whether IDs are kept on the items themselves (extended
// attributes work). When false they last as long as the database does.
func (x *Index) Durable() bool { return x.durable }

// NeedsWalk says why the disk had to be walked (Reconcile) when the index was
// opened; "" when it did not.
func (x *Index) NeedsWalk() string { return x.reason }

// Ready reports whether the index can answer lookups by ID: no walk is needed
// or it has finished.
func (x *Index) Ready() bool { return x.ready.Load() }

// Path is where the database file is.
func (x *Index) Path() string { return x.path }

// Close marks the index as cleanly closed (unless a write failed since it was
// opened) and closes the database.
func (x *Index) Close() error {
	if !x.closed.CompareAndSwap(false, true) {
		return nil
	}
	x.wmu.Lock()
	defer x.wmu.Unlock()
	if !x.degraded.Load() && x.ready.Load() {
		if _, err := x.db.Exec(`INSERT INTO meta(key, value) VALUES('clean_shutdown', '1') ON CONFLICT(key) DO UPDATE SET value = excluded.value`); err != nil {
			x.printf("Item index: could not mark it closed: %v", err)
		}
		_, _ = x.db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	return x.db.Close()
}

// Degrade records that a write to the index failed; the next start walks the
// disk. Callers log the error themselves.
func (x *Index) Degrade() { x.degraded.Store(true) }

// Meta reads a value of the meta table ("" if there is none).
func (x *Index) Meta(key string) string {
	v, _ := x.getMeta(key)
	return v
}

// SetMeta writes a value of the meta table.
func (x *Index) SetMeta(key, value string) error { return x.setMeta(key, value) }

func (x *Index) getMeta(key string) (string, bool) {
	var v string
	if err := x.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v); err != nil {
		return "", false
	}
	return v, true
}

func (x *Index) setMeta(key, value string) error {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	_, err := x.db.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("writing %s to the item index: %w", key, err)
	}
	return nil
}
