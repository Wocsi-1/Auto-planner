package models

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// User представляет пользователя
type User struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
}

// Availability — недельное свободное окно пользователя
type Availability struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Weekday   int       `json:"weekday"`   // 0=Вс, 1=Пн, ..., 6=Сб
	StartMin  int       `json:"start_min"` // минут от полуночи
	EndMin    int       `json:"end_min"`   // минут от полуночи
	CreatedAt time.Time `json:"created_at"`
}

// BusyBlock — разовый занятый блок
type BusyBlock struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

// TaskStatus статус задачи
type TaskStatus string

const (
	TaskStatusPending    TaskStatus = "pending"
	TaskStatusInProgress TaskStatus = "in_progress"
	TaskStatusDone       TaskStatus = "done"
	TaskStatusDropped    TaskStatus = "dropped"
)

var validTaskStatuses = map[TaskStatus]bool{
	TaskStatusPending:    true,
	TaskStatusInProgress: true,
	TaskStatusDone:       true,
	TaskStatusDropped:    true,
}

// Task представляет задачу
type Task struct {
	ID            int64      `json:"id"`
	UserID        int64      `json:"user_id"`
	Title         string     `json:"title"`
	Subject       string     `json:"subject"`
	DueDate       time.Time  `json:"due_date"`        // дедлайн (включительно)
	EstimatedMin  int        `json:"estimated_min"`   // оценочное время в минутах
	Priority      int        `json:"priority"`        // 1=высший, 2=высокий, 3=обычный, 4=низкий
	SpentMin      int        `json:"spent_min"`       // уже потрачено
	Status        TaskStatus `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// PlanBlock — кусок задачи в плане
type PlanBlock struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	UserID    int64     `json:"user_id"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	IsFixed   bool      `json:"is_fixed"` // true если пользователь зафиксировал вручную
	CreatedAt time.Time `json:"created_at"`
}

// Group — группа пользователей
type Group struct {
	ID          int64     `json:"id"`
	InviteCode  string    `json:"invite_code"`
	CreatedBy   int64     `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// GroupMember — участник группы
type GroupMember struct {
	ID        int64     `json:"id"`
	GroupID   int64     `json:"group_id"`
	UserID    int64     `json:"user_id"`
	JoinedAt  time.Time `json:"joined_at"`
}

// CommonFreeSlot — общее свободное окно для группы
type CommonFreeSlot struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// API ошибки
var (
	ErrNotFound           = errors.New("not found")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrForbidden          = errors.New("forbidden")
	ErrInvalidInput       = errors.New("invalid input")
	ErrConflict           = errors.New("conflict")
	ErrPastDeadline       = errors.New("deadline in the past")
	ErrInvalidTimeRange   = errors.New("invalid time range")
	ErrOverlappingWindows = errors.New("overlapping windows in same day")
	ErrEmptyTitle         = errors.New("title cannot be empty")
	ErrInvalidStatus      = errors.New("invalid status")
	ErrNegativeDuration   = errors.New("duration must be positive")
	ErrWindowEmpty        = errors.New("window cannot be empty")
)

// APIError структура для JSON-ответов об ошибках
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

func (e APIError) Error() string {
	b, _ := json.Marshal(e)
	return string(b)
}

// NewAPIError создаёт ошибку с кодом
func NewAPIError(code, message, field string) APIError {
	return APIError{Code: code, Message: message, Field: field}
}

// ValidTaskStatus проверяет валидность статуса
func ValidTaskStatus(status TaskStatus) bool {
	return validTaskStatuses[status]
}

// Request/Response DTOs

// RegisterRequest запрос на регистрацию
type RegisterRequest struct {
	Name string `json:"name"`
}

// RegisterResponse ответ на регистрацию
type RegisterResponse struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

// AvailabilityRequest запрос на установку окон
type AvailabilityRequest struct {
	Weekday  int `json:"weekday"`  // 0-6
	StartMin int `json:"start_min"` // 0-1439
	EndMin   int `json:"end_min"`   // 0-1439
}

// BusyBlockRequest запрос на создание занятого блока
type BusyBlockRequest struct {
	Start  string `json:"start"`  // RFC3339
	End    string `json:"end"`    // RFC3339
	Reason string `json:"reason"`
}

// TaskRequest запрос на создание/обновление задачи
type TaskRequest struct {
	Title        string     `json:"title"`
	Subject      string     `json:"subject"`
	DueDate      string     `json:"due_date"`      // YYYY-MM-DD
	EstimatedMin int        `json:"estimated_min"`
	Priority     int        `json:"priority"`      // 1-4
	Status       TaskStatus `json:"status"`
}

// LogTimeRequest запрос на запись потраченного времени
type LogTimeRequest struct {
	Minutes int `json:"minutes"`
}

// GroupCreateRequest запрос на создание группы
type GroupCreateRequest struct {
	Name string `json:"name"`
}

// GroupJoinRequest запрос на вступление в группу
type GroupJoinRequest struct {
	InviteCode string `json:"invite_code"`
}

// PlanQuery параметры запроса плана
type PlanQuery struct {
	Date string `form:"date"` // YYYY-MM-DD
}

// CommonFreeQuery параметры общего свободного времени
type CommonFreeQuery struct {
	From string `form:"from"` // YYYY-MM-DD
	To   string `form:"to"`   // YYYY-MM-DD
	Min  int    `form:"min"`  // минут
}

// PlanDayResponse план на день
type PlanDayResponse struct {
	Date   string      `json:"date"`
	Blocks []PlanBlock `json:"blocks"`
}

// TodayResponse ответ /today
type TodayResponse struct {
	Date        string         `json:"date"`
	TodayBlocks []PlanBlock    `json:"today_blocks"`
	Overdue     []Task         `json:"overdue"`
	Warnings    []string       `json:"warnings"`
}

// ScanNullTime сканирует время из БД (может быть NULL)
func ScanNullTime(rows *sql.Rows, dest *time.Time) error {
	var nullTime sql.NullTime
	if err := rows.Scan(&nullTime); err != nil {
		return err
	}
	if nullTime.Valid {
		*dest = nullTime.Time
	}
	return nil
}

// ScanNullString сканирует строку из БД (может быть NULL)
func ScanNullString(rows *sql.Rows, dest *string) error {
	var nullStr sql.NullString
	if err := rows.Scan(&nullStr); err != nil {
		return err
	}
	if nullStr.Valid {
		*dest = nullStr.String
	}
	return nil
}