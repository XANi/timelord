// Package db stores tasks and time entries in SQLite.
//
// Data model: doc/data-model.md. Every write goes through a writer, which
// applies the change and hands the matching op to the OpRecorder in the same
// transaction (doc/sync.md#writing-per-event-logically-batched-physically).
package db

// for cgo-less driver: "github.com/glebarez/sqlite"
import (
	"errors"
	"fmt"
	"maps"
	"strconv"
	"time"

	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// SchemaVersion is the version of the local database schema
// (doc/sync.md#versioning). Increase it when a migration is needed.
const SchemaVersion = 1

const (
	metaInstanceID    = "instance_id"
	metaSchemaVersion = "db_schema_version"
)

type Config struct {
	// Path is the SQLite database file.
	Path   string
	Logger *zap.SugaredLogger
	// Recorder receives every local change; nil means NopRecorder.
	Recorder OpRecorder
	// GormLogger overrides the SQL logger, which is silent by default.
	GormLogger logger.Interface
}

type DB struct {
	d          *gorm.DB
	l          *zap.SugaredLogger
	rec        OpRecorder
	instanceID string
}

func New(cfg Config) (*DB, error) {
	if cfg.Path == "" {
		return nil, errors.New("database path is empty")
	}
	gl := cfg.GormLogger
	if gl == nil {
		gl = logger.Default.LogMode(logger.Silent)
	}
	// immediate transactions and a busy timeout let the CLI and the web
	// server use the same database at the same time
	dsn := cfg.Path + "?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate"
	conn, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger:                 gl,
		NowFunc:                func() time.Time { return dbTime(time.Now()) },
		SkipDefaultTransaction: true,
	})
	if err != nil {
		return nil, fmt.Errorf("opening database %s: %w", cfg.Path, err)
	}
	d := &DB{d: conn, l: cfg.Logger, rec: cfg.Recorder}
	if d.l == nil {
		d.l = zap.S()
	}
	if d.rec == nil {
		d.rec = NopRecorder{}
	}
	if err := d.migrate(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *DB) migrate() error {
	if err := d.d.AutoMigrate(&Meta{}); err != nil {
		return fmt.Errorf("migrating meta: %w", err)
	}
	if v, ok, err := d.getMeta(metaSchemaVersion); err != nil {
		return err
	} else if ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("invalid database schema version %q", v)
		}
		if n > SchemaVersion {
			return fmt.Errorf("database schema version %d is newer than this program supports (%d), upgrade timelord", n, SchemaVersion)
		}
	}
	for _, m := range []any{&Task{}, &Tag{}, &TaskTag{}, &TaskDependency{}, &TimeEntry{}, &StoredAlias{}} {
		if err := d.d.AutoMigrate(m); err != nil {
			return fmt.Errorf("migrating %T: %w", m, err)
		}
	}
	if err := d.setMeta(metaSchemaVersion, strconv.Itoa(SchemaVersion)); err != nil {
		return err
	}
	// the instance ID is generated once and never recomputed (doc/sync.md#layout)
	id, ok, err := d.getMeta(metaInstanceID)
	if err != nil {
		return err
	}
	if !ok {
		id = newInstanceID()
		if err := d.setMeta(metaInstanceID, id); err != nil {
			return err
		}
	}
	d.instanceID = id
	return nil
}

// InstanceID is "<hostname>-<uuid>", fixed when the database was created.
func (d *DB) InstanceID() string { return d.instanceID }

func (d *DB) getMeta(key string) (string, bool, error) {
	var m Meta
	err := d.d.Where("key = ?", key).Take(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading %s: %w", key, err)
	}
	return m.Value, true, nil
}

func (d *DB) setMeta(key, value string) error {
	if err := d.d.Save(&Meta{Key: key, Value: value}).Error; err != nil {
		return fmt.Errorf("writing %s: %w", key, err)
	}
	return nil
}

// Close closes the database.
func (d *DB) Close() error {
	sqlDB, err := d.d.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// writer applies changes inside one transaction and records an op for each.
type writer struct {
	tx  *gorm.DB
	rec OpRecorder
}

func (d *DB) write(fn func(w *writer) error) error {
	return d.d.Transaction(func(tx *gorm.DB) error {
		return fn(&writer{tx: tx, rec: d.rec})
	})
}

func (w *writer) create(entity, id string, row any, fields map[string]any) error {
	if err := w.tx.Create(row).Error; err != nil {
		return fmt.Errorf("creating %s %s: %w", entity, id, err)
	}
	return w.rec.RecordOp(w.tx, Op{Entity: entity, ID: id, Fields: fields})
}

// update sets synced fields, recorded as an op, and local-only fields, not
// recorded, of one row.
func (w *writer) update(entity, id string, fields, local map[string]any) error {
	all := make(map[string]any, len(fields)+len(local))
	maps.Copy(all, fields)
	maps.Copy(all, local)
	res := w.tx.Model(modelFor(entity)).Where("id = ?", id).Updates(all)
	if res.Error != nil {
		return fmt.Errorf("updating %s %s: %w", entity, id, res.Error)
	}
	if res.RowsAffected == 0 {
		return notFound(entity, id)
	}
	if len(fields) == 0 {
		return nil
	}
	return w.rec.RecordOp(w.tx, Op{Entity: entity, ID: id, Fields: fields})
}

// nullable turns a nil pointer into an untyped nil so it is stored as NULL.
func nullable[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}
