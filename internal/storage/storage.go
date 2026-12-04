package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"auto-planner/internal/models"

	_ "modernc.org/sqlite"
)

// Store интерфейс хранилища
type Store interface {
	// User
	CreateUser(ctx context.Context, name, token string) (*models.User, error)
	GetUserByToken(ctx context.Context, token string) (*models.User, error)
	GetUserByID(ctx context.Context, id int64) (*models.User, error)

	// Availability
	UpsertAvailability(ctx context.Context, userID int64, weekday, startMin, endMin int) error
	GetAvailabilities(ctx context.Context, userID int64) ([]models.Availability, error)
	DeleteAvailabilities(ctx context.Context, userID int64) error

	// BusyBlock
	CreateBusyBlock(ctx context.Context, userID int64, start, end time.Time, reason string) (*models.BusyBlock, error)
	GetBusyBlocks(ctx context.Context, userID int64, from, to time.Time) ([]models.BusyBlock, error)
	GetBusyBlockByID(ctx context.Context, id, userID int64) (*models.BusyBlock, error)
	DeleteBusyBlock(ctx context.Context, id, userID int64) error

	// Task
	CreateTask(ctx context.Context, task *models.Task) (*models.Task, error)
	GetTaskByID(ctx context.Context, id, userID int64) (*models.Task, error)
	GetTasks(ctx context.Context, userID int64, subject, status string, dueBefore *time.Time) ([]models.Task, error)
	UpdateTask(ctx context.Context, task *models.Task) error
	DeleteTask(ctx context.Context, id, userID int64) error
	LogTaskTime(ctx context.Context, id, userID int64, minutes int) error

	// PlanBlock
	CreatePlanBlock(ctx context.Context, block *models.PlanBlock) (*models.PlanBlock, error)
	GetPlanBlocks(ctx context.Context, userID int64, from, to time.Time) ([]models.PlanBlock, error)
	GetPlanBlocksByTask(ctx context.Context, taskID, userID int64) ([]models.PlanBlock, error)
	DeletePlanBlocks(ctx context.Context, userID int64, from time.Time) error
	DeletePlanBlocksByTask(ctx context.Context, taskID, userID int64) error

	// Group
	CreateGroup(ctx context.Context, createdBy int64, name string) (*models.Group, error)
	GetGroupByID(ctx context.Context, id int64) (*models.Group, error)
	GetGroupByInviteCode(ctx context.Context, code string) (*models.Group, error)
	GetUserGroups(ctx context.Context, userID int64) ([]models.Group, error)
	AddGroupMember(ctx context.Context, groupID, userID int64) error
	GetGroupMembers(ctx context.Context, groupID int64) ([]models.GroupMember, error)
	IsGroupMember(ctx context.Context, groupID, userID int64) (bool, error)

	// Health
	Health(ctx context.Context) error

	// Transactions
	WithTx(ctx context.Context, fn func(*sql.Tx) error) error

	Close() error
}

// SQLiteStore реализация на SQLite
type SQLiteStore struct {
	db *sql.DB
}

// NewSQLiteStore создаёт новое хранилище и инициализирует схему
func NewSQLiteStore(dbPath string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", dbPath+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	s := &SQLiteStore{db: db}
	if err := s.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return s, nil
}

func (s *SQLiteStore) initSchema() error {
	schema := `
	-- Пользователи
	CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		token TEXT NOT NULL UNIQUE,
		created_at DATETIME NOT NULL DEFAULT (datetime('now'))
	);
	CREATE INDEX IF NOT EXISTS idx_users_token ON users(token);

	-- Недельные свободные окна
	CREATE TABLE IF NOT EXISTS availabilities (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		weekday INTEGER NOT NULL CHECK (weekday BETWEEN 0 AND 6),
		start_min INTEGER NOT NULL CHECK (start_min BETWEEN 0 AND 1439),
		end_min INTEGER NOT NULL CHECK (end_min BETWEEN 0 AND 1439),
		created_at DATETIME NOT NULL DEFAULT (datetime('now')),
		UNIQUE(user_id, weekday, start_min, end_min)
	);
	CREATE INDEX IF NOT EXISTS idx_avail_user ON availabilities(user_id);

	-- Занятые блоки
	CREATE TABLE IF NOT EXISTS busy_blocks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		start DATETIME NOT NULL,
		end DATETIME NOT NULL,
		reason TEXT,
		created_at DATETIME NOT NULL DEFAULT (datetime('now'))
	);
	CREATE INDEX IF NOT EXISTS idx_busy_user_time ON busy_blocks(user_id, start, end);

	-- Задачи
	CREATE TABLE IF NOT EXISTS tasks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		title TEXT NOT NULL,
		subject TEXT,
		due_date DATE NOT NULL,
		estimated_min INTEGER NOT NULL CHECK (estimated_min > 0),
		priority INTEGER NOT NULL DEFAULT 3 CHECK (priority BETWEEN 1 AND 4),
		spent_min INTEGER NOT NULL DEFAULT 0 CHECK (spent_min >= 0),
		status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','in_progress','done','dropped')),
		created_at DATETIME NOT NULL DEFAULT (datetime('now')),
		updated_at DATETIME NOT NULL DEFAULT (datetime('now'))
	);
	CREATE INDEX IF NOT EXISTS idx_tasks_user_due ON tasks(user_id, due_date);
	CREATE INDEX IF NOT EXISTS idx_tasks_user_status ON tasks(user_id, status);

	-- Блоки плана
	CREATE TABLE IF NOT EXISTS plan_blocks (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		task_id INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		start DATETIME NOT NULL,
		end DATETIME NOT NULL,
		is_fixed BOOLEAN NOT NULL DEFAULT 0,
		created_at DATETIME NOT NULL DEFAULT (datetime('now'))
	);
	CREATE INDEX IF NOT EXISTS idx_plan_user_time ON plan_blocks(user_id, start, end);
	CREATE INDEX IF NOT EXISTS idx_plan_task ON plan_blocks(task_id);

	-- Группы
	CREATE TABLE IF NOT EXISTS groups (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		invite_code TEXT NOT NULL UNIQUE,
		created_by INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at DATETIME NOT NULL DEFAULT (datetime('now'))
	);
	CREATE INDEX IF NOT EXISTS idx_groups_invite ON groups(invite_code);

	-- Участники групп
	CREATE TABLE IF NOT EXISTS group_members (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		group_id INTEGER NOT NULL REFERENCES groups(id) ON DELETE CASCADE,
		user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		joined_at DATETIME NOT NULL DEFAULT (datetime('now')),
		UNIQUE(group_id, user_id)
	);
	CREATE INDEX IF NOT EXISTS idx_group_members_group ON group_members(group_id);
	CREATE INDEX IF NOT EXISTS idx_group_members_user ON group_members(user_id);
	`

	_, err := s.db.Exec(schema)
	return err
}

// User methods
func (s *SQLiteStore) CreateUser(ctx context.Context, name, token string) (*models.User, error) {
	const q = `INSERT INTO users(name, token) VALUES(?, ?) RETURNING id, name, token, created_at`
	u := &models.User{}
	err := s.db.QueryRowContext(ctx, q, name, token).Scan(&u.ID, &u.Name, &u.Token, &u.CreatedAt)
	return u, err
}

func (s *SQLiteStore) GetUserByToken(ctx context.Context, token string) (*models.User, error) {
	const q = `SELECT id, name, token, created_at FROM users WHERE token = ?`
	u := &models.User{}
	err := s.db.QueryRowContext(ctx, q, token).Scan(&u.ID, &u.Name, &u.Token, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return u, err
}

func (s *SQLiteStore) GetUserByID(ctx context.Context, id int64) (*models.User, error) {
	const q = `SELECT id, name, token, created_at FROM users WHERE id = ?`
	u := &models.User{}
	err := s.db.QueryRowContext(ctx, q, id).Scan(&u.ID, &u.Name, &u.Token, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return u, err
}

// Availability methods
func (s *SQLiteStore) UpsertAvailability(ctx context.Context, userID int64, weekday, startMin, endMin int) error {
	const q = `INSERT INTO availabilities(user_id, weekday, start_min, end_min) VALUES(?, ?, ?, ?)`
	_, err := s.db.ExecContext(ctx, q, userID, weekday, startMin, endMin)
	return err
}

func (s *SQLiteStore) GetAvailabilities(ctx context.Context, userID int64) ([]models.Availability, error) {
	const q = `SELECT id, user_id, weekday, start_min, end_min, created_at FROM availabilities WHERE user_id = ? ORDER BY weekday, start_min`
	rows, err := s.db.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.Availability
	for rows.Next() {
		var a models.Availability
		if err := rows.Scan(&a.ID, &a.UserID, &a.Weekday, &a.StartMin, &a.EndMin, &a.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) DeleteAvailabilities(ctx context.Context, userID int64) error {
	const q = `DELETE FROM availabilities WHERE user_id = ?`
	_, err := s.db.ExecContext(ctx, q, userID)
	return err
}

// BusyBlock methods
func (s *SQLiteStore) CreateBusyBlock(ctx context.Context, userID int64, start, end time.Time, reason string) (*models.BusyBlock, error) {
	const q = `INSERT INTO busy_blocks(user_id, start, end, reason) VALUES(?, ?, ?, ?) RETURNING id, user_id, start, end, reason, created_at`
	b := &models.BusyBlock{}
	err := s.db.QueryRowContext(ctx, q, userID, start, end, reason).Scan(&b.ID, &b.UserID, &b.Start, &b.End, &b.Reason, &b.CreatedAt)
	return b, err
}

func (s *SQLiteStore) GetBusyBlocks(ctx context.Context, userID int64, from, to time.Time) ([]models.BusyBlock, error) {
	const q = `SELECT id, user_id, start, end, reason, created_at FROM busy_blocks WHERE user_id = ? AND start < ? AND end > ? ORDER BY start`
	rows, err := s.db.QueryContext(ctx, q, userID, to, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.BusyBlock
	for rows.Next() {
		var b models.BusyBlock
		if err := rows.Scan(&b.ID, &b.UserID, &b.Start, &b.End, &b.Reason, &b.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) GetBusyBlockByID(ctx context.Context, id, userID int64) (*models.BusyBlock, error) {
	const q = `SELECT id, user_id, start, end, reason, created_at FROM busy_blocks WHERE id = ? AND user_id = ?`
	b := &models.BusyBlock{}
	err := s.db.QueryRowContext(ctx, q, id, userID).Scan(&b.ID, &b.UserID, &b.Start, &b.End, &b.Reason, &b.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return b, err
}

func (s *SQLiteStore) DeleteBusyBlock(ctx context.Context, id, userID int64) error {
	const q = `DELETE FROM busy_blocks WHERE id = ? AND user_id = ?`
	res, err := s.db.ExecContext(ctx, q, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return models.ErrNotFound
	}
	return nil
}

// Task methods
func (s *SQLiteStore) CreateTask(ctx context.Context, task *models.Task) (*models.Task, error) {
	const q = `INSERT INTO tasks(user_id, title, subject, due_date, estimated_min, priority, spent_min, status) VALUES(?, ?, ?, ?, ?, ?, ?, ?) RETURNING id, user_id, title, subject, due_date, estimated_min, priority, spent_min, status, created_at, updated_at`
	err := s.db.QueryRowContext(ctx, q,
		task.UserID, task.Title, task.Subject, task.DueDate,
		task.EstimatedMin, task.Priority, task.SpentMin, task.Status,
	).Scan(&task.ID, &task.UserID, &task.Title, &task.Subject, &task.DueDate,
		&task.EstimatedMin, &task.Priority, &task.SpentMin, &task.Status,
		&task.CreatedAt, &task.UpdatedAt)
	return task, err
}

func (s *SQLiteStore) GetTaskByID(ctx context.Context, id, userID int64) (*models.Task, error) {
	const q = `SELECT id, user_id, title, subject, due_date, estimated_min, priority, spent_min, status, created_at, updated_at FROM tasks WHERE id = ? AND user_id = ?`
	t := &models.Task{}
	err := s.db.QueryRowContext(ctx, q, id, userID).Scan(&t.ID, &t.UserID, &t.Title, &t.Subject, &t.DueDate,
		&t.EstimatedMin, &t.Priority, &t.SpentMin, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return t, err
}

func (s *SQLiteStore) GetTasks(ctx context.Context, userID int64, subject, status string, dueBefore *time.Time) ([]models.Task, error) {
	query := `SELECT id, user_id, title, subject, due_date, estimated_min, priority, spent_min, status, created_at, updated_at FROM tasks WHERE user_id = ?`
	args := []any{userID}

	if subject != "" {
		query += ` AND subject = ?`
		args = append(args, subject)
	}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	if dueBefore != nil {
		query += ` AND due_date <= ?`
		args = append(args, dueBefore.Format("2006-01-02"))
	}
	query += ` ORDER BY priority, due_date, created_at`

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.Task
	for rows.Next() {
		var t models.Task
		if err := rows.Scan(&t.ID, &t.UserID, &t.Title, &t.Subject, &t.DueDate,
			&t.EstimatedMin, &t.Priority, &t.SpentMin, &t.Status, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, t)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) UpdateTask(ctx context.Context, task *models.Task) error {
	const q = `UPDATE tasks SET title = ?, subject = ?, due_date = ?, estimated_min = ?, priority = ?, spent_min = ?, status = ?, updated_at = datetime('now') WHERE id = ? AND user_id = ?`
	res, err := s.db.ExecContext(ctx, q, task.Title, task.Subject, task.DueDate, task.EstimatedMin, task.Priority, task.SpentMin, task.Status, task.ID, task.UserID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return models.ErrNotFound
	}
	return nil
}

func (s *SQLiteStore) DeleteTask(ctx context.Context, id, userID int64) error {
	const q = `DELETE FROM tasks WHERE id = ? AND user_id = ?`
	res, err := s.db.ExecContext(ctx, q, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return models.ErrNotFound
	}
	return nil
}

func (s *SQLiteStore) LogTaskTime(ctx context.Context, id, userID int64, minutes int) error {
	const q = `UPDATE tasks SET spent_min = spent_min + ?, updated_at = datetime('now') WHERE id = ? AND user_id = ?`
	res, err := s.db.ExecContext(ctx, q, minutes, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return models.ErrNotFound
	}
	return nil
}

// PlanBlock methods
func (s *SQLiteStore) CreatePlanBlock(ctx context.Context, block *models.PlanBlock) (*models.PlanBlock, error) {
	const q = `INSERT INTO plan_blocks(task_id, user_id, start, end, is_fixed) VALUES(?, ?, ?, ?, ?) RETURNING id, task_id, user_id, start, end, is_fixed, created_at`
	err := s.db.QueryRowContext(ctx, q, block.TaskID, block.UserID, block.Start, block.End, block.IsFixed).
		Scan(&block.ID, &block.TaskID, &block.UserID, &block.Start, &block.End, &block.IsFixed, &block.CreatedAt)
	return block, err
}

func (s *SQLiteStore) GetPlanBlocks(ctx context.Context, userID int64, from, to time.Time) ([]models.PlanBlock, error) {
	const q = `SELECT id, task_id, user_id, start, end, is_fixed, created_at FROM plan_blocks WHERE user_id = ? AND start < ? AND end > ? ORDER BY start`
	rows, err := s.db.QueryContext(ctx, q, userID, to, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.PlanBlock
	for rows.Next() {
		var b models.PlanBlock
		if err := rows.Scan(&b.ID, &b.TaskID, &b.UserID, &b.Start, &b.End, &b.IsFixed, &b.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) GetPlanBlocksByTask(ctx context.Context, taskID, userID int64) ([]models.PlanBlock, error) {
	const q = `SELECT id, task_id, user_id, start, end, is_fixed, created_at FROM plan_blocks WHERE task_id = ? AND user_id = ? ORDER BY start`
	rows, err := s.db.QueryContext(ctx, q, taskID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.PlanBlock
	for rows.Next() {
		var b models.PlanBlock
		if err := rows.Scan(&b.ID, &b.TaskID, &b.UserID, &b.Start, &b.End, &b.IsFixed, &b.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) DeletePlanBlocks(ctx context.Context, userID int64, from time.Time) error {
	const q = `DELETE FROM plan_blocks WHERE user_id = ? AND end > ?`
	_, err := s.db.ExecContext(ctx, q, userID, from)
	return err
}

func (s *SQLiteStore) DeletePlanBlocksByTask(ctx context.Context, taskID, userID int64) error {
	const q = `DELETE FROM plan_blocks WHERE task_id = ? AND user_id = ?`
	_, err := s.db.ExecContext(ctx, q, taskID, userID)
	return err
}

// Group methods
func (s *SQLiteStore) CreateGroup(ctx context.Context, createdBy int64, name string) (*models.Group, error) {
	// Генерируем код приглашения
	inviteCode := generateInviteCode()
	const q = `INSERT INTO groups(invite_code, created_by) VALUES(?, ?) RETURNING id, invite_code, created_by, created_at`
	g := &models.Group{}
	err := s.db.QueryRowContext(ctx, q, inviteCode, createdBy).Scan(&g.ID, &g.InviteCode, &g.CreatedBy, &g.CreatedAt)
	return g, err
}

func (s *SQLiteStore) GetGroupByID(ctx context.Context, id int64) (*models.Group, error) {
	const q = `SELECT id, invite_code, created_by, created_at FROM groups WHERE id = ?`
	g := &models.Group{}
	err := s.db.QueryRowContext(ctx, q, id).Scan(&g.ID, &g.InviteCode, &g.CreatedBy, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return g, err
}

func (s *SQLiteStore) GetGroupByInviteCode(ctx context.Context, code string) (*models.Group, error) {
	const q = `SELECT id, invite_code, created_by, created_at FROM groups WHERE invite_code = ?`
	g := &models.Group{}
	err := s.db.QueryRowContext(ctx, q, code).Scan(&g.ID, &g.InviteCode, &g.CreatedBy, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, models.ErrNotFound
	}
	return g, err
}

func (s *SQLiteStore) GetUserGroups(ctx context.Context, userID int64) ([]models.Group, error) {
	const q = `SELECT g.id, g.invite_code, g.created_by, g.created_at FROM groups g JOIN group_members gm ON g.id = gm.group_id WHERE gm.user_id = ?`
	rows, err := s.db.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.Group
	for rows.Next() {
		var g models.Group
		if err := rows.Scan(&g.ID, &g.InviteCode, &g.CreatedBy, &g.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, g)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) AddGroupMember(ctx context.Context, groupID, userID int64) error {
	const q = `INSERT INTO group_members(group_id, user_id) VALUES(?, ?)`
	_, err := s.db.ExecContext(ctx, q, groupID, userID)
	return err
}

func (s *SQLiteStore) GetGroupMembers(ctx context.Context, groupID int64) ([]models.GroupMember, error) {
	const q = `SELECT id, group_id, user_id, joined_at FROM group_members WHERE group_id = ?`
	rows, err := s.db.QueryContext(ctx, q, groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.GroupMember
	for rows.Next() {
		var m models.GroupMember
		if err := rows.Scan(&m.ID, &m.GroupID, &m.UserID, &m.JoinedAt); err != nil {
			return nil, err
		}
		result = append(result, m)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) IsGroupMember(ctx context.Context, groupID, userID int64) (bool, error) {
	const q = `SELECT 1 FROM group_members WHERE group_id = ? AND user_id = ?`
	var dummy int
	err := s.db.QueryRowContext(ctx, q, groupID, userID).Scan(&dummy)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Health
func (s *SQLiteStore) Health(ctx context.Context) error {
	return s.db.PingContext(ctx)
}

// Transactions
func (s *SQLiteStore) WithTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

// generateInviteCode генерирует случайный код приглашения
func generateInviteCode() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // без похожих символов
	b := make([]byte, 8)
	for i := range b {
		b[i] = chars[time.Now().UnixNano()%int64(len(chars))]
		time.Sleep(time.Nanosecond)
	}
	return string(b)
}