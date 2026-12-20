package db

import "fmt"

// ReconcileResult counts the operations Reconcile wrote.
type ReconcileResult struct {
	// Merged is the number of tasks merged into another.
	Merged int
	// Stopped is the number of running time entries stopped.
	Stopped int
}

// Reconcile writes the derived operations of doc/sync.md#derived-operations:
// it merges duplicate active tasks and stops every running time entry except
// the latest. Sync will run it after each import; it is safe at any time.
func (d *DB) Reconcile() (*ReconcileResult, error) {
	res := &ReconcileResult{}
	err := d.write(func(w *writer) error {
		var keys []string
		err := w.tx.Model(&Task{}).
			Where("merged_into IS NULL AND deleted = ? AND status <> ?", false, StatusDone).
			Group("identity_key").Having("COUNT(*) > 1").Pluck("identity_key", &keys).Error
		if err != nil {
			return fmt.Errorf("looking up duplicate tasks: %w", err)
		}
		for _, key := range keys {
			var dups []Task
			err := w.tx.Where("identity_key = ? AND merged_into IS NULL AND deleted = ? AND status <> ?",
				key, false, StatusDone).Order("id").Find(&dups).Error
			if err != nil {
				return fmt.Errorf("reading duplicate tasks: %w", err)
			}
			if err := w.merge(dups); err != nil {
				return err
			}
			res.Merged += len(dups) - 1
		}

		var running []TimeEntry
		err = w.tx.Where("end_at IS NULL AND deleted = ?", false).Order("start_at DESC, id DESC").Find(&running).Error
		if err != nil {
			return fmt.Errorf("reading running time entries: %w", err)
		}
		if len(running) < 2 {
			return nil
		}
		latest := running[0].Start
		for _, e := range running[1:] {
			if err := w.update(EntityTimeEntry, e.ID, map[string]any{"end_at": latest}, nil); err != nil {
				return err
			}
			res.Stopped++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}
