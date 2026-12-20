package db

import "time"

// Table layout: doc/data-model.md#tables-direction-not-final. There are no
// foreign key constraints on purpose: sync may import a row before the row it
// refers to.
//
// Columns marked "local only" are derived on each instance and never synced.

// Task is one stored task row. A task merged into another (MergedInto set)
// is shown through the task it was merged into; see TaskInfo.
type Task struct {
	ID            string     `gorm:"primaryKey;size:36"`
	Name          string     `gorm:"not null"`
	Comment       string     `gorm:"not null"`
	Status        Status     `gorm:"not null;size:16"`
	ScheduledDate *Date      ``
	ScheduledTime *TimeOfDay ``
	WaitingUntil  *Date      ``
	Deadline      *Date      ``
	Deleted       bool       `gorm:"not null;index"`
	MergedInto    *string    `gorm:"size:36;index"`
	CreatedAt     time.Time
	UpdatedAt     time.Time

	// local only
	NormalizedName string `gorm:"not null"`
	// local only: hash of the normalized name and tag set
	IdentityKey string `gorm:"not null;index"`
}

// Tag ID is derived from the normalized name, so the same tag created on two
// instances is one row. Name is the display spelling.
type Tag struct {
	ID        string `gorm:"primaryKey;size:36"`
	Name      string `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TaskTag links a tag to a task. ID is derived from (TaskID, TagID).
type TaskTag struct {
	ID        string `gorm:"primaryKey;size:36"`
	TaskID    string `gorm:"size:36;not null;index"`
	TagID     string `gorm:"size:36;not null;index"`
	Deleted   bool   `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TaskDependency is one task a waiting task waits for. ID is derived from
// (TaskID, DependsOn).
type TaskDependency struct {
	ID        string `gorm:"primaryKey;size:36"`
	TaskID    string `gorm:"size:36;not null;index"`
	DependsOn string `gorm:"size:36;not null;index"`
	Deleted   bool   `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TimeEntry is one period of time spent on a task. End is nil while running.
// Times are UTC.
type TimeEntry struct {
	ID         string     `gorm:"primaryKey;size:36"`
	TaskID     string     `gorm:"size:36;not null;index"`
	Start      time.Time  `gorm:"column:start_at;not null;index"`
	End        *time.Time `gorm:"column:end_at;index"`
	Annotation string     `gorm:"not null"`
	Deleted    bool       `gorm:"not null;index"`
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// Meta holds instance-level settings (local only).
type Meta struct {
	Key   string `gorm:"primaryKey"`
	Value string `gorm:"not null"`
}

func (Meta) TableName() string { return "meta" }

const (
	EntityTask           = "task"
	EntityTag            = "tag"
	EntityTaskTag        = "task_tag"
	EntityTaskDependency = "task_dependency"
	EntityTimeEntry      = "time_entry"
)

func modelFor(entity string) any {
	switch entity {
	case EntityTask:
		return &Task{}
	case EntityTag:
		return &Tag{}
	case EntityTaskTag:
		return &TaskTag{}
	case EntityTaskDependency:
		return &TaskDependency{}
	case EntityTimeEntry:
		return &TimeEntry{}
	}
	panic("unknown entity " + entity)
}
