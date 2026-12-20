package db

import "gorm.io/gorm"

// Op is one change of a synced entity, as it will go to the sync log
// (doc/sync.md#operations). Fields holds the changed synced columns by column
// name; local-only columns are never included. Instance, sequence number and
// clock are added by the sync implementation.
type Op struct {
	Entity string // one of the Entity* constants
	ID     string
	Fields map[string]any
}

// OpRecorder is the hook through which local changes reach the sync log.
// RecordOp runs inside the transaction that applies the change, so a change
// and its op are committed together or not at all.
//
// Sync is not implemented yet; NopRecorder discards the ops.
type OpRecorder interface {
	RecordOp(tx *gorm.DB, op Op) error
}

// NopRecorder is the OpRecorder used until sync is implemented.
type NopRecorder struct{}

func (NopRecorder) RecordOp(*gorm.DB, Op) error { return nil }
