package handlers

import (
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"auto-planner/internal/middleware"
	"auto-planner/internal/models"
	"auto-planner/internal/planner"
	"auto-planner/internal/storage"
)

// Handler структура обработчиков
type Handler struct {
	store  storage.Store
	planer *planner.Planner
}

// NewHandler создаёт новый обработчик
func NewHandler(store storage.Store) *Handler {
	return &Handler{
		store:  store,
		planer: planner.NewPlanner(planner.DefaultMaxBlockMin, planner.DefaultMinBlockMin, planner.DefaultBreakMin),
	}
}

// writeJSON пишет JSON-ответ
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// writeError пишет ошибку в JSON
func writeError(w http.ResponseWriter, status int, code, message, field string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(models.APIError{Code: code, Message: message, Field: field})
}

// parseTime парсит время в RFC3339 или YYYY-MM-DD
func parseTime(s string) (time.Time, error) {
	// Пробуем RFC3339
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	// Пробуем YYYY-MM-DD
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, nil
	}
	return time.Time{}, errors.New("invalid time format, use RFC3339 or YYYY-MM-DD")
}

// parseDate парсит дату YYYY-MM-DD
func parseDate(s string) (time.Time, error) {
	return time.Parse("2006-01-02", s)
}

// --- User handlers ---

// RegisterHandler POST /users
func (h *Handler) RegisterHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	// Ограничение размера тела
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20) // 1MB

	var req models.RegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Name cannot be empty", "name")
		return
	}

	// Генерируем токен
	token := generateToken()

	ctx := r.Context()
	user, err := h.store.CreateUser(ctx, req.Name, token)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeError(w, http.StatusConflict, "CONFLICT", "User already exists", "name")
			return
		}
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to create user", "")
		return
	}

	writeJSON(w, http.StatusCreated, models.RegisterResponse{
		Token: user.Token,
		User:  *user,
	})
}

// --- Availability handlers ---

// PutAvailabilityHandler PUT /me/availability
func (h *Handler) PutAvailabilityHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.AvailabilityRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	// Валидация
	if req.Weekday < 0 || req.Weekday > 6 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Weekday must be 0-6", "weekday")
		return
	}
	if req.StartMin < 0 || req.StartMin > 1439 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "StartMin must be 0-1439", "start_min")
		return
	}
	if req.EndMin < 0 || req.EndMin > 1439 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "EndMin must be 0-1439", "end_min")
		return
	}
	if req.StartMin >= req.EndMin {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "StartMin must be before EndMin", "start_min")
		return
	}

	ctx := r.Context()
	// Добавляем/обновляем окно (UNIQUE constraint на user_id, weekday, start_min, end_min)
	if err := h.store.UpsertAvailability(ctx, user.ID, req.Weekday, req.StartMin, req.EndMin); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to save availability", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// GetAvailabilitiesHandler GET /me/availability (дополнительно)
func (h *Handler) GetAvailabilitiesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	ctx := r.Context()
	avail, err := h.store.GetAvailabilities(ctx, user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get availabilities", "")
		return
	}

	writeJSON(w, http.StatusOK, avail)
}

// --- BusyBlock handlers ---

// PostBusyBlockHandler POST /me/busy
func (h *Handler) PostBusyBlockHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.BusyBlockRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	start, err := parseTime(req.Start)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid start time format", "start")
		return
	}
	end, err := parseTime(req.End)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid end time format", "end")
		return
	}

	if !start.Before(end) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Start must be before end", "start")
		return
	}

	ctx := r.Context()
	block, err := h.store.CreateBusyBlock(ctx, user.ID, start, end, req.Reason)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to create busy block", "")
		return
	}

	writeJSON(w, http.StatusCreated, block)
}

// GetBusyBlocksHandler GET /me/busy
func (h *Handler) GetBusyBlocksHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	// Парсим параметры from/to
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")

	var from, to time.Time
	var err error
	if fromStr != "" {
		from, err = parseTime(fromStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid from parameter", "from")
			return
		}
	} else {
		from = time.Now().AddDate(0, 0, -30) // по умолчанию 30 дней назад
	}
	if toStr != "" {
		to, err = parseTime(toStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid to parameter", "to")
			return
		}
	} else {
		to = time.Now().AddDate(0, 0, 30) // по умолчанию 30 дней вперёд
	}

	ctx := r.Context()
	blocks, err := h.store.GetBusyBlocks(ctx, user.ID, from, to)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get busy blocks", "")
		return
	}

	writeJSON(w, http.StatusOK, blocks)
}

// DeleteBusyBlockHandler DELETE /me/busy/{id}
func (h *Handler) DeleteBusyBlockHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/me/busy/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid ID", "id")
		return
	}

	ctx := r.Context()
	err = h.store.DeleteBusyBlock(ctx, id, user.ID)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Busy block not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to delete busy block", "")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// --- Task handlers ---

// PostTaskHandler POST /tasks
func (h *Handler) PostTaskHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.TaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	// Валидация
	if strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Title cannot be empty", "title")
		return
	}
	if req.EstimatedMin <= 0 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "EstimatedMin must be positive", "estimated_min")
		return
	}
	if req.Priority < 1 || req.Priority > 4 {
		req.Priority = 3 // default
	}
	if req.Status == "" {
		req.Status = models.TaskStatusPending
	}
	if !models.ValidTaskStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid status", "status")
		return
	}

	dueDate, err := parseDate(req.DueDate)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid due_date format (YYYY-MM-DD)", "due_date")
		return
	}
	// Проверка: дедлайн не в прошлом
	if dueDate.Before(time.Now().Truncate(24 * time.Hour)) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Deadline cannot be in the past", "due_date")
		return
	}

	task := &models.Task{
		UserID:       user.ID,
		Title:        req.Title,
		Subject:      req.Subject,
		DueDate:      dueDate,
		EstimatedMin: req.EstimatedMin,
		Priority:     req.Priority,
		SpentMin:     0,
		Status:       req.Status,
	}

	ctx := r.Context()
	created, err := h.store.CreateTask(ctx, task)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to create task", "")
		return
	}

	writeJSON(w, http.StatusCreated, created)
}

// GetTasksHandler GET /tasks
func (h *Handler) GetTasksHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	subject := r.URL.Query().Get("subject")
	status := r.URL.Query().Get("status")
	dueBeforeStr := r.URL.Query().Get("due_before")

	var dueBefore *time.Time
	if dueBeforeStr != "" {
		t, err := parseDate(dueBeforeStr)
		if err != nil {
			writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid due_before format", "due_before")
			return
		}
		dueBefore = &t
	}

	ctx := r.Context()
	tasks, err := h.store.GetTasks(ctx, user.ID, subject, status, dueBefore)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get tasks", "")
		return
	}

	writeJSON(w, http.StatusOK, tasks)
}

// GetTaskHandler GET /tasks/{id}
func (h *Handler) GetTaskHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/tasks/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid ID", "id")
		return
	}

	ctx := r.Context()
	task, err := h.store.GetTaskByID(ctx, id, user.ID)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Task not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get task", "")
		return
	}

	writeJSON(w, http.StatusOK, task)
}

// PutTaskHandler PUT /tasks/{id}
func (h *Handler) PutTaskHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/tasks/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid ID", "id")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.TaskRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	if strings.TrimSpace(req.Title) == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Title cannot be empty", "title")
		return
	}
	if req.EstimatedMin <= 0 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "EstimatedMin must be positive", "estimated_min")
		return
	}
	if req.Priority < 1 || req.Priority > 4 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Priority must be 1-4", "priority")
		return
	}
	if req.Status != "" && !models.ValidTaskStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid status", "status")
		return
	}

	dueDate, err := parseDate(req.DueDate)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid due_date format", "due_date")
		return
	}

	ctx := r.Context()
	// Проверяем владение
	existing, err := h.store.GetTaskByID(ctx, id, user.ID)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Task not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get task", "")
		return
	}

	existing.Title = req.Title
	existing.Subject = req.Subject
	existing.DueDate = dueDate
	existing.EstimatedMin = req.EstimatedMin
	existing.Priority = req.Priority
	if req.Status != "" {
		existing.Status = req.Status
	}

	if err := h.store.UpdateTask(ctx, existing); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to update task", "")
		return
	}

	writeJSON(w, http.StatusOK, existing)
}

// DeleteTaskHandler DELETE /tasks/{id}
func (h *Handler) DeleteTaskHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/tasks/")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid ID", "id")
		return
	}

	ctx := r.Context()
	err = h.store.DeleteTask(ctx, id, user.ID)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Task not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to delete task", "")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// LogTaskTimeHandler POST /tasks/{id}/log
func (h *Handler) LogTaskTimeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	idStr := strings.TrimPrefix(r.URL.Path, "/tasks/")
	idStr = strings.TrimSuffix(idStr, "/log")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid ID", "id")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.LogTimeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	if req.Minutes <= 0 {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Minutes must be positive", "minutes")
		return
	}

	ctx := r.Context()
	// Проверяем владение
	_, err = h.store.GetTaskByID(ctx, id, user.ID)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Task not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get task", "")
		return
	}

	if err := h.store.LogTaskTime(ctx, id, user.ID, req.Minutes); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to log time", "")
		return
	}

	// Возвращаем обновлённую задачу
	task, _ := h.store.GetTaskByID(ctx, id, user.ID)
	writeJSON(w, http.StatusOK, task)
}

// --- Plan handlers ---

// RebuildPlanHandler POST /plan/rebuild
func (h *Handler) RebuildPlanHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	ctx := r.Context()

	// Получаем данные для планирования
	availabilities, err := h.store.GetAvailabilities(ctx, user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get availabilities", "")
		return
	}

	// Горизонт 14 дней
	now := time.Now()
	horizonEnd := now.AddDate(0, 0, planner.PlanningHorizonDays)

	busyBlocks, err := h.store.GetBusyBlocks(ctx, user.ID, now, horizonEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get busy blocks", "")
		return
	}

	tasks, err := h.store.GetTasks(ctx, user.ID, "", "", &horizonEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get tasks", "")
		return
	}

	existingBlocks, err := h.store.GetPlanBlocks(ctx, user.ID, now, horizonEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get existing plan", "")
		return
	}

	// Конвертируем availabilities в TimeWindow на 14 дней
	windows := expandAvailabilities(availabilities, now, horizonEnd)

	// Конвертируем busy blocks
	busy := make([]planner.BusyBlock, len(busyBlocks))
	for i, b := range busyBlocks {
		busy[i] = planner.BusyBlock{Start: b.Start, End: b.End}
	}

	// Конвертируем задачи
	planTasks := make([]planner.Task, len(tasks))
	for i, t := range tasks {
		planTasks[i] = planner.Task{
			ID:           t.ID,
			Title:        t.Title,
			Subject:      t.Subject,
			DueDate:      t.DueDate,
			EstimatedMin: t.EstimatedMin,
			Priority:     t.Priority,
			SpentMin:     t.SpentMin,
			Status:       string(t.Status),
		}
	}

	// Конвертируем существующие блоки
	existing := make([]planner.PlanBlock, len(existingBlocks))
	for i, b := range existingBlocks {
		existing[i] = planner.PlanBlock{
			TaskID:  b.TaskID,
			Start:   b.Start,
			End:     b.End,
			IsFixed: b.IsFixed,
		}
	}

	// Строим план
	input := planner.PlannerInput{
		Now:            now,
		Availabilities: windows,
		BusyBlocks:     busy,
		Tasks:          planTasks,
		ExistingBlocks: existing,
		MaxBlockMin:    h.planer.MaxBlockMin,
		MinBlockMin:    h.planer.MinBlockMin,
		BreakMin:       h.planer.BreakMin,
	}

	result := h.planer.BuildPlan(input)

	// Удаляем старые блоки плана (с now и дальше) и сохраняем новые
	err = h.store.WithTx(ctx, func(tx *sql.Tx) error {
		// Удаляем старые
		if _, err := tx.ExecContext(ctx, `DELETE FROM plan_blocks WHERE user_id = ? AND end > ?`, user.ID, now); err != nil {
			return err
		}
		// Вставляем новые
		for _, b := range result.Blocks {
			_, err := tx.ExecContext(ctx,
				`INSERT INTO plan_blocks(task_id, user_id, start, end, is_fixed) VALUES(?, ?, ?, ?, ?)`,
				b.TaskID, user.ID, b.Start, b.End, b.IsFixed)
			if err != nil {
				return err
			}
		}
		return nil
	})

	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to save plan", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"blocks_created": len(result.Blocks),
		"warnings":       result.Warnings,
	})
}

// GetPlanHandler GET /plan?date=YYYY-MM-DD
func (h *Handler) GetPlanHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	dateStr := r.URL.Query().Get("date")
	if dateStr == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "date parameter required", "date")
		return
	}

	date, err := parseDate(dateStr)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid date format", "date")
		return
	}

	dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
	dayEnd := dayStart.Add(24 * time.Hour)

	ctx := r.Context()
	blocks, err := h.store.GetPlanBlocks(ctx, user.ID, dayStart, dayEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get plan", "")
		return
	}

	writeJSON(w, http.StatusOK, models.PlanDayResponse{
		Date:   dateStr,
		Blocks: blocks,
	})
}

// GetTodayHandler GET /today
func (h *Handler) GetTodayHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	now := time.Now()
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayEnd := todayStart.Add(24 * time.Hour)
	horizonEnd := now.AddDate(0, 0, planner.PlanningHorizonDays)

	ctx := r.Context()

	// Блоки на сегодня
	todayBlocks, err := h.store.GetPlanBlocks(ctx, user.ID, todayStart, todayEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get today blocks", "")
		return
	}

	// Все задачи для проверки просроченных и предупреждений
	tasks, err := h.store.GetTasks(ctx, user.ID, "", "", &horizonEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get tasks", "")
		return
	}

	// Доступные окна для расчёта предупреждений
	availabilities, _ := h.store.GetAvailabilities(ctx, user.ID)
	windows := expandAvailabilities(availabilities, now, horizonEnd)

	busyBlocks, _ := h.store.GetBusyBlocks(ctx, user.ID, now, horizonEnd)
	busy := make([]planner.BusyBlock, len(busyBlocks))
	for i, b := range busyBlocks {
		busy[i] = planner.BusyBlock{Start: b.Start, End: b.End}
	}

	planTasks := make([]planner.Task, len(tasks))
	for i, t := range tasks {
		planTasks[i] = planner.Task{
			ID:           t.ID,
			Title:        t.Title,
			Subject:      t.Subject,
			DueDate:      t.DueDate,
			EstimatedMin: t.EstimatedMin,
			Priority:     t.Priority,
			SpentMin:     t.SpentMin,
			Status:       string(t.Status),
		}
	}

	existingBlocks, _ := h.store.GetPlanBlocks(ctx, user.ID, now, horizonEnd)
	existing := make([]planner.PlanBlock, len(existingBlocks))
	for i, b := range existingBlocks {
		existing[i] = planner.PlanBlock{TaskID: b.TaskID, Start: b.Start, End: b.End, IsFixed: b.IsFixed}
	}

	input := planner.PlannerInput{
		Now:            now,
		Availabilities: windows,
		BusyBlocks:     busy,
		Tasks:          planTasks,
		ExistingBlocks: existing,
		MaxBlockMin:    h.planer.MaxBlockMin,
		MinBlockMin:    h.planer.MinBlockMin,
		BreakMin:       h.planer.BreakMin,
	}

	_, overduePlanner, warnings := h.planer.GetTodayPlan(input)

	// Конвертируем planner.Task в models.Task
	overdue := make([]models.Task, len(overduePlanner))
	for i, t := range overduePlanner {
		overdue[i] = models.Task{
			ID:           t.ID,
			UserID:       user.ID,
			Title:        t.Title,
			Subject:      t.Subject,
			DueDate:      t.DueDate,
			EstimatedMin: t.EstimatedMin,
			Priority:     t.Priority,
			SpentMin:     t.SpentMin,
			Status:       models.TaskStatus(t.Status),
			CreatedAt:    time.Time{},
			UpdatedAt:    time.Time{},
		}
	}

	writeJSON(w, http.StatusOK, models.TodayResponse{
		Date:        todayStart.Format("2006-01-02"),
		TodayBlocks: todayBlocks,
		Overdue:     overdue,
		Warnings:    warnings,
	})
}

// GetPlanCSVHandler GET /plan.csv
func (h *Handler) GetPlanCSVHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	now := time.Now()
	horizonEnd := now.AddDate(0, 0, planner.PlanningHorizonDays)

	ctx := r.Context()
	blocks, err := h.store.GetPlanBlocks(ctx, user.ID, now, horizonEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get plan", "")
		return
	}

	// Получаем названия задач
	taskTitles := make(map[int64]string)
	for _, b := range blocks {
		if _, ok := taskTitles[b.TaskID]; !ok {
			task, _ := h.store.GetTaskByID(ctx, b.TaskID, user.ID)
			if task != nil {
				taskTitles[b.TaskID] = task.Title
			}
		}
	}

	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=plan.csv")
	writer := csv.NewWriter(w)
	defer writer.Flush()

	// Header
	writer.Write([]string{"Task ID", "Task Title", "Start", "End", "Duration (min)", "Fixed"})

	for _, b := range blocks {
		duration := int(b.End.Sub(b.Start).Minutes())
		fixed := "false"
		if b.IsFixed {
			fixed = "true"
		}
		writer.Write([]string{
			strconv.FormatInt(b.TaskID, 10),
			taskTitles[b.TaskID],
			b.Start.Format(time.RFC3339),
			b.End.Format(time.RFC3339),
			strconv.Itoa(duration),
			fixed,
		})
	}
}

// --- Group handlers ---

// CreateGroupHandler POST /groups
func (h *Handler) CreateGroupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.GroupCreateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	ctx := r.Context()
	group, err := h.store.CreateGroup(ctx, user.ID, req.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to create group", "")
		return
	}

	// Автоматически добавляем создателя в группу
	h.store.AddGroupMember(ctx, group.ID, user.ID)

	writeJSON(w, http.StatusCreated, group)
}

// JoinGroupHandler POST /groups/join
func (h *Handler) JoinGroupHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req models.GroupJoinRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON body", "")
		return
	}

	if strings.TrimSpace(req.InviteCode) == "" {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invite code required", "invite_code")
		return
	}

	ctx := r.Context()
	group, err := h.store.GetGroupByInviteCode(ctx, req.InviteCode)
	if err == models.ErrNotFound {
		writeError(w, http.StatusNotFound, "NOT_FOUND", "Group not found", "")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to find group", "")
		return
	}

	// Проверяем, не в группе ли уже
	isMember, _ := h.store.IsGroupMember(ctx, group.ID, user.ID)
	if isMember {
		writeError(w, http.StatusConflict, "CONFLICT", "Already a member", "")
		return
	}

	if err := h.store.AddGroupMember(ctx, group.ID, user.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to join group", "")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "joined", "group_id": strconv.FormatInt(group.ID, 10)})
}

// CommonFreeHandler GET /groups/{id}/common-free?from=&to=&min=60
func (h *Handler) CommonFreeHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	user := getUser(r)
	if user == nil {
		writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "Unauthorized", "")
		return
	}

	// Парсим ID группы из пути
	path := strings.TrimPrefix(r.URL.Path, "/groups/")
	path = strings.TrimSuffix(path, "/common-free")
	groupID, err := strconv.ParseInt(path, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid group ID", "id")
		return
	}

	// Проверяем членство
	ctx := r.Context()
	isMember, err := h.store.IsGroupMember(ctx, groupID, user.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to check membership", "")
		return
	}
	if !isMember {
		writeError(w, http.StatusForbidden, "FORBIDDEN", "Not a member of this group", "")
		return
	}

	// Параметры
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")
	minStr := r.URL.Query().Get("min")

	from, err := parseTime(fromStr)
	if err != nil {
		from = time.Now()
	}
	to, err := parseTime(toStr)
	if err != nil {
		to = from.AddDate(0, 0, 14)
	}
	minMinutes := 60
	if minStr != "" {
		minMinutes, _ = strconv.Atoi(minStr)
	}

	// Получаем участников
	members, err := h.store.GetGroupMembers(ctx, groupID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "Failed to get members", "")
		return
	}

	// Собираем доступности всех участников
	var allAvailabilities [][]planner.TimeWindow
	for _, m := range members {
		avail, err := h.store.GetAvailabilities(ctx, m.UserID)
		if err != nil {
			continue
		}
		windows := expandAvailabilities(avail, from, to)
		allAvailabilities = append(allAvailabilities, windows)
	}

	// Находим общее свободное время
	common := planner.FindCommonFreeTime(allAvailabilities, from, to, minMinutes)

	// Конвертируем в ответ
	response := make([]models.CommonFreeSlot, len(common))
	for i, w := range common {
		response[i] = models.CommonFreeSlot{Start: w.Start, End: w.End}
	}

	writeJSON(w, http.StatusOK, response)
}

// HealthHandler GET /health
func (h *Handler) HealthHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed", "")
		return
	}

	ctx := r.Context()
	if err := h.store.Health(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unhealthy"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// --- Helpers ---

func getUser(r *http.Request) *models.User {
	if user, ok := r.Context().Value(middleware.UserContextKey).(*models.User); ok {
		return user
	}
	return nil
}

func generateToken() string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 32)
	for i := range b {
		b[i] = chars[time.Now().UnixNano()%int64(len(chars))]
		time.Sleep(time.Nanosecond)
	}
	return string(b)
}

// expandAvailabilities разворачивает недельные окна в конкретные даты
func expandAvailabilities(availabilities []models.Availability, from, to time.Time) []planner.TimeWindow {
	var windows []planner.TimeWindow

	// Нормализуем from/to к началу/концу дня
	fromDay := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, from.Location())
	toDay := time.Date(to.Year(), to.Month(), to.Day(), 23, 59, 59, 0, to.Location())

	for d := fromDay; !d.After(toDay); d = d.Add(24 * time.Hour) {
		weekday := int(d.Weekday()) // 0=Вс
		for _, av := range availabilities {
			if av.Weekday != weekday {
				continue
			}
			start := d.Add(time.Duration(av.StartMin) * time.Minute)
			end := d.Add(time.Duration(av.EndMin) * time.Minute)
			// Если окно в прошлом относительно from - обрезаем
			if end.Before(from) {
				continue
			}
			if start.Before(from) {
				start = from
			}
			if end.After(to) {
				end = to
			}
			if start.Before(end) {
				windows = append(windows, planner.TimeWindow{Start: start, End: end})
			}
		}
	}

	return windows
}