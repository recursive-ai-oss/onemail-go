package mapi

import (
	"time"

	"recursiveai.org/go/onemail/item"
)

// TaskStatus is how far a task is (PidLidTaskStatus).
type TaskStatus int32

// The statuses.
const (
	TaskNotStarted TaskStatus = iota
	TaskInProgress
	TaskComplete
	TaskWaiting
	TaskDeferred
)

var taskStatusNames = [...]string{"not-started", "in-progress", "complete", "waiting", "deferred"}

// String returns a lower-case name such as "in-progress".
func (s TaskStatus) String() string {
	if s < 0 || int(s) >= len(taskStatusNames) {
		return ID(s).String()
	}
	return taskStatusNames[s]
}

// TaskState is whose copy of an assigned task the item is (PidLidTaskState,
// MS-OXOTASK section 2.2.2.2.14).
type TaskState int32

// The states.
const (
	TaskNotAssigned   TaskState = 1
	TaskAssigneeOwned TaskState = 2
	TaskAssignerCopy  TaskState = 3
	TaskDeclined      TaskState = 4
)

var taskStateNames = [...]string{"", "not-assigned", "assignee-owned", "assigner-copy", "declined"}

// String returns a lower-case name such as "not-assigned".
func (s TaskState) String() string {
	if s < 1 || int(s) >= len(taskStateNames) {
		return ID(s).String()
	}
	return taskStateNames[s]
}

// Task is what a task item says (MS-OXOTASK). It is read when [Message.Task] is
// called. Pointer fields are nil when the property is absent.
type Task struct {
	Subject string
	Status  *TaskStatus
	// PercentComplete runs from 0 to 1.
	PercentComplete *float64
	Complete        bool
	// StartDate, DueDate and DateCompleted are wall clock days of the task's
	// owner, zero when absent.
	StartDate, DueDate, DateCompleted time.Time
	// ActualEffort and EstimatedEffort are in minutes of work.
	ActualEffort, EstimatedEffort *int32
	State                         *TaskState
	Owner, Assigner               string
	Recurring                     bool
	ReminderSet                   bool
	// ReminderTime is an instant in UTC.
	ReminderTime            time.Time
	Importance, Sensitivity *int32
	Recurrence              *RecurrencePattern
	Defects                 []item.Defect
}

// Task returns the view of a task (IPM.Task), and false for any other item.
func (m *Message) Task() (*Task, bool) {
	if !m.classOneOf("IPM.Task") {
		return nil, false
	}
	t := &Task{
		Complete:        m.flag(PidLidTaskComplete),
		StartDate:       m.utc(PidLidTaskStartDate),
		DueDate:         m.utc(PidLidTaskDueDate),
		DateCompleted:   m.utc(PidLidTaskDateCompleted),
		ActualEffort:    m.optional(PidLidTaskActualEffort),
		EstimatedEffort: m.optional(PidLidTaskEstimatedEffort),
		Owner:           m.text(PidLidTaskOwner),
		Assigner:        m.text(PidLidTaskAssigner),
		Recurring:       m.flag(PidLidTaskFRecurring),
		ReminderSet:     m.flag(PidLidReminderSet),
		ReminderTime:    m.utc(PidLidReminderTime),
		Importance:      m.optional(PidTagImportance),
		Sensitivity:     m.optional(PidTagSensitivity),
	}
	t.Subject, _ = m.Subject()
	if v := m.optional(PidLidTaskStatus); v != nil {
		t.Status = (*TaskStatus)(v)
	}
	if v := m.optional(PidLidTaskState); v != nil {
		t.State = (*TaskState)(v)
	}
	if v, ok := m.Float64(PidLidPercentComplete); ok {
		t.PercentComplete = &v
	}
	if b, ok := m.Binary(PidLidTaskRecurrence); ok {
		t.Recurrence, t.Defects = ParseRecurrencePattern(b)
		t.Recurring = true
	}
	return t, true
}
