package planner

import (
	"errors"
	"sort"
	"strconv"
	"time"
)

// Константы планировщика
const (
	DefaultMaxBlockMin   = 120 // максимальный размер блока в минутах
	DefaultMinBlockMin   = 30  // минимальный размер блока
	DefaultBreakMin      = 10  // перерыв между блоками
	PlanningHorizonDays  = 14  // горизонт планирования
)

// TimeWindow временное окно
type TimeWindow struct {
	Start time.Time
	End   time.Time
}

// Duration возвращает длительность окна в минутах
func (w TimeWindow) Duration() int {
	return int(w.End.Sub(w.Start).Minutes())
}

// Overlaps проверяет пересечение с другим окном
func (w TimeWindow) Overlaps(other TimeWindow) bool {
	return w.Start.Before(other.End) && other.Start.Before(w.End)
}

// Contains проверяет, содержит ли окно заданное время
func (w TimeWindow) Contains(t time.Time) bool {
	return !t.Before(w.Start) && t.Before(w.End)
}

// Intersect возвращает пересечение двух окон
func (w TimeWindow) Intersect(other TimeWindow) TimeWindow {
	start := w.Start
	if other.Start.After(start) {
		start = other.Start
	}
	end := w.End
	if other.End.Before(end) {
		end = other.End
	}
	if start.Before(end) {
		return TimeWindow{Start: start, End: end}
	}
	return TimeWindow{}
}

// Task задача для планирования
type Task struct {
	ID           int64
	Title        string
	Subject      string
	DueDate      time.Time // дедлайн (включительно, конец дня)
	EstimatedMin int       // общее время в минутах
	Priority     int       // 1=высший, 2=высокий, 3=обычный, 4=низкий
	SpentMin     int       // уже потрачено
	Status       string    // pending, in_progress, done, dropped
}

// PlanBlock запланированный блок
type PlanBlock struct {
	TaskID  int64
	Start   time.Time
	End     time.Time
	IsFixed bool
}

// BusyBlock занятый блок
type BusyBlock struct {
	Start time.Time
	End   time.Time
}

// PlannerInput входные данные для планировщика
type PlannerInput struct {
	Now            time.Time       // "текущее" время (для тестов)
	Availabilities []TimeWindow    // свободные окна на горизонт
	BusyBlocks     []BusyBlock     // занятые блоки
	Tasks          []Task          // задачи для планирования
	ExistingBlocks []PlanBlock     // уже запланированные блоки (не пересчитываем)
	MaxBlockMin    int             // макс. размер блока
	MinBlockMin    int             // мин. размер блока
	BreakMin       int             // перерыв между блоками
}

// PlannerResult результат планирования
type PlannerResult struct {
	Blocks   []PlanBlock // новые блоки плана
	Warnings []string    // предупреждения о неучащихся задачах
}

// Planner основной планировщик
type Planner struct {
	MaxBlockMin int
	MinBlockMin int
	BreakMin    int
}

// NewPlanner создаёт планировщик с настройками
func NewPlanner(maxBlock, minBlock, breakMin int) *Planner {
	if maxBlock <= 0 {
		maxBlock = DefaultMaxBlockMin
	}
	if minBlock <= 0 {
		minBlock = DefaultMinBlockMin
	}
	if breakMin < 0 {
		breakMin = DefaultBreakMin
	}
	return &Planner{
		MaxBlockMin: maxBlock,
		MinBlockMin: minBlock,
		BreakMin:    breakMin,
	}
}

// BuildPlan строит план на горизонт
func (p *Planner) BuildPlan(input PlannerInput) PlannerResult {
	// Фильтруем задачи: только pending/in_progress, с дедлайном >= now
	var activeTasks []Task
	for _, t := range input.Tasks {
		if t.Status == "done" || t.Status == "dropped" {
			continue
		}
		// Дедлайн - конец дня
		deadlineEnd := time.Date(t.DueDate.Year(), t.DueDate.Month(), t.DueDate.Day(), 23, 59, 59, 0, t.DueDate.Location())
		if deadlineEnd.Before(input.Now) {
			continue // просроченные не планируем (будут в предупреждениях)
		}
		remaining := t.EstimatedMin - t.SpentMin
		if remaining <= 0 {
			continue
		}
		activeTasks = append(activeTasks, t)
	}

	// Сортируем задачи: приоритет (1 первым), потом дедлайн, потом создано
	sort.Slice(activeTasks, func(i, j int) bool {
		if activeTasks[i].Priority != activeTasks[j].Priority {
			return activeTasks[i].Priority < activeTasks[j].Priority
		}
		if !activeTasks[i].DueDate.Equal(activeTasks[j].DueDate) {
			return activeTasks[i].DueDate.Before(activeTasks[j].DueDate)
		}
		return activeTasks[i].ID < activeTasks[j].ID
	})

	// Строим доступные окна: свободные окна минус занятые блоки минус существующие планы
	availableWindows := p.buildAvailableWindows(input)

	// Планируем каждую задачу
	var newBlocks []PlanBlock
	var warnings []string

	for _, task := range activeTasks {
		remaining := task.EstimatedMin - task.SpentMin
		blocks, scheduled := p.scheduleTask(task, remaining, availableWindows, input.Now)
		newBlocks = append(newBlocks, blocks...)

		if !scheduled {
			missing := remaining
			for _, b := range blocks {
				missing -= int(b.End.Sub(b.Start).Minutes())
			}
			warnings = append(warnings,
				"Задача \""+task.Title+"\" (ID "+strconv.FormatInt(task.ID, 10)+") не успевается: не хватает "+itoa(missing)+" мин до дедлайна "+task.DueDate.Format("2006-01-02"))
		}
	}

	// Сортируем блоки по времени
	sort.Slice(newBlocks, func(i, j int) bool {
		return newBlocks[i].Start.Before(newBlocks[j].Start)
	})

	return PlannerResult{
		Blocks:   newBlocks,
		Warnings: warnings,
	}
}

// buildAvailableWindows строит доступные окна для планирования
func (p *Planner) buildAvailableWindows(input PlannerInput) []TimeWindow {
	// Определяем горизонт: от now до now+14 дней (конец дня)
	horizonEnd := time.Date(input.Now.Year(), input.Now.Month(), input.Now.Day(), 23, 59, 59, 0, input.Now.Location()).
		AddDate(0, 0, PlanningHorizonDays)

	var windows []TimeWindow

	// Добавляем свободные окна из availabilities, ограниченные горизонтом
	for _, av := range input.Availabilities {
		if av.End.Before(input.Now) || av.Start.After(horizonEnd) {
			continue
		}
		start := av.Start
		if start.Before(input.Now) {
			start = input.Now
		}
		end := av.End
		if end.After(horizonEnd) {
			end = horizonEnd
		}
		if start.Before(end) {
			windows = append(windows, TimeWindow{Start: start, End: end})
		}
	}

	// Вычитаем занятые блоки
	windows = p.subtractBlocks(windows, input.BusyBlocks)

	// Вычитаем существующие блоки плана
	existingBlocks := make([]BusyBlock, len(input.ExistingBlocks))
	for i, b := range input.ExistingBlocks {
		existingBlocks[i] = BusyBlock{Start: b.Start, End: b.End}
	}
	windows = p.subtractBlocks(windows, existingBlocks)

	// Сортируем
	sort.Slice(windows, func(i, j int) bool {
		return windows[i].Start.Before(windows[j].Start)
	})

	return windows
}

// subtractBlocks вычитает блоки из окон
func (p *Planner) subtractBlocks(windows []TimeWindow, blocks []BusyBlock) []TimeWindow {
	if len(blocks) == 0 {
		return windows
	}

	// Сортируем блоки
	sort.Slice(blocks, func(i, j int) bool {
		return blocks[i].Start.Before(blocks[j].Start)
	})

	var result []TimeWindow
	for _, w := range windows {
		currentStart := w.Start
		for _, b := range blocks {
			if !b.End.After(currentStart) { // b.End <= currentStart
				continue // блок до текущего начала
			}
			if !b.Start.Before(w.End) { // b.Start >= w.End
				break // блок после окна
			}
			// Есть пересечение
			if b.Start.After(currentStart) { // b.Start > currentStart
				// Добавляем кусок до блока
				result = append(result, TimeWindow{Start: currentStart, End: b.Start})
			}
			// Перепрыгиваем блок
			if b.End.After(currentStart) { // b.End > currentStart
				currentStart = b.End
			}
			if !currentStart.Before(w.End) { // currentStart >= w.End
				break
			}
		}
		if currentStart.Before(w.End) { // currentStart < w.End
			result = append(result, TimeWindow{Start: currentStart, End: w.End})
		}
	}

	// Фильтруем слишком короткие окна
	var filtered []TimeWindow
	for _, w := range result {
		if w.Duration() >= p.MinBlockMin {
			filtered = append(filtered, w)
		}
	}
	return filtered
}

// scheduleTask планирует одну задачу
func (p *Planner) scheduleTask(task Task, remainingMin int, windows []TimeWindow, now time.Time) ([]PlanBlock, bool) {
	var blocks []PlanBlock
	deadlineEnd := time.Date(task.DueDate.Year(), task.DueDate.Month(), task.DueDate.Day(), 23, 59, 59, 0, task.DueDate.Location())

	for _, w := range windows {
		if remainingMin <= 0 {
			break
		}
		// Окно не должно выходить за дедлайн
		if w.Start.After(deadlineEnd) {
			break
		}
		windowEnd := w.End
		if windowEnd.After(deadlineEnd) {
			windowEnd = deadlineEnd
		}
		if windowEnd.Sub(w.Start) <= 0 {
			continue
		}

		availableMin := int(windowEnd.Sub(w.Start).Minutes())
		if availableMin < p.MinBlockMin {
			continue
		}

		blockMin := remainingMin
		if blockMin > p.MaxBlockMin {
			blockMin = p.MaxBlockMin
		}
		if blockMin > availableMin {
			blockMin = availableMin
		}
		if blockMin < p.MinBlockMin {
			continue
		}

		blockEnd := w.Start.Add(time.Duration(blockMin) * time.Minute)
		blocks = append(blocks, PlanBlock{
			TaskID:  task.ID,
			Start:   w.Start,
			End:     blockEnd,
			IsFixed: false,
		})

		remainingMin -= blockMin

		// Следующее окно начинается после перерыва
		nextStart := blockEnd.Add(time.Duration(p.BreakMin) * time.Minute)
		if nextStart.Before(windowEnd) {
			// Обновляем текущее окно для следующей итерации (но это сложно в цикле)
			// Проще: оставляем как есть, следующий цикл возьмёт следующее окно
		}
	}

	scheduled := remainingMin <= 0
	return blocks, scheduled
}

// GetTodayPlan возвращает план на сегодня и просроченные задачи
func (p *Planner) GetTodayPlan(input PlannerInput) (todayBlocks []PlanBlock, overdue []Task, warnings []string) {
	now := input.Now
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	todayEnd := todayStart.Add(24 * time.Hour)

	// Блоки на сегодня
	for _, b := range input.ExistingBlocks {
		if b.Start.Before(todayEnd) && b.End.After(todayStart) {
			todayBlocks = append(todayBlocks, b)
		}
	}
	sort.Slice(todayBlocks, func(i, j int) bool {
		return todayBlocks[i].Start.Before(todayBlocks[j].Start)
	})

	// Просроченные задачи
	for _, t := range input.Tasks {
		deadlineEnd := time.Date(t.DueDate.Year(), t.DueDate.Month(), t.DueDate.Day(), 23, 59, 59, 0, t.DueDate.Location())
		if deadlineEnd.Before(now) && t.Status != "done" && t.Status != "dropped" {
			overdue = append(overdue, t)
		}
	}

	// Предупреждения: задачи, которые не успевают
	for _, t := range input.Tasks {
		if t.Status == "done" || t.Status == "dropped" {
			continue
		}
		remaining := t.EstimatedMin - t.SpentMin
		if remaining <= 0 {
			continue
		}
		deadlineEnd := time.Date(t.DueDate.Year(), t.DueDate.Month(), t.DueDate.Day(), 23, 59, 59, 0, t.DueDate.Location())

		// Считаем доступное время до дедлайна
		avail := p.calculateAvailableUntil(input, deadlineEnd)
		if avail < remaining {
			warnings = append(warnings,
				"Задача \""+t.Title+"\" не успевается: нужно "+itoa(remaining)+" мин, доступно "+itoa(avail)+" мин (не хватает "+itoa(remaining-avail)+" мин)")
		}
	}

	return todayBlocks, overdue, warnings
}

// calculateAvailableUntil считает доступные минуты до заданного времени
func (p *Planner) calculateAvailableUntil(input PlannerInput, until time.Time) int {
	windows := p.buildAvailableWindows(input)
	total := 0
	for _, w := range windows {
		if w.Start.After(until) {
			break
		}
		end := w.End
		if end.After(until) {
			end = until
		}
		if end.After(w.Start) {
			total += int(end.Sub(w.Start).Minutes())
		}
	}
	return total
}

// FindCommonFreeTime находит общее свободное время для группы
func FindCommonFreeTime(membersAvailabilities [][]TimeWindow, from, to time.Time, minMinutes int) []TimeWindow {
	if len(membersAvailabilities) == 0 {
		return nil
	}

	// Начинаем с окон первого участника
	common := membersAvailabilities[0]

	// Пересекаем с каждым следующим
	for i := 1; i < len(membersAvailabilities); i++ {
		common = intersectWindowLists(common, membersAvailabilities[i])
		if len(common) == 0 {
			return nil
		}
	}

	// Ограничиваем диапазоном from/to
	var result []TimeWindow
	for _, w := range common {
		if w.End.Before(from) || w.Start.After(to) {
			continue
		}
		start := w.Start
		if start.Before(from) {
			start = from
		}
		end := w.End
		if end.After(to) {
			end = to
		}
		if end.Sub(start) >= time.Duration(minMinutes)*time.Minute {
			result = append(result, TimeWindow{Start: start, End: end})
		}
	}

	return result
}

// intersectWindowLists пересекает два списка окон
func intersectWindowLists(a, b []TimeWindow) []TimeWindow {
	var result []TimeWindow
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		inter := a[i].Intersect(b[j])
		if inter.Start.Before(inter.End) {
			result = append(result, inter)
		}
		if a[i].End.Before(b[j].End) {
			i++
		} else {
			j++
		}
	}
	return result
}

// itoa простая конвертация int в string
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ValidatePlannerInput проверяет входные данные планировщика
func ValidatePlannerInput(input PlannerInput) error {
	if input.Now.IsZero() {
		return errors.New("now is required")
	}
	if input.MaxBlockMin <= 0 {
		return errors.New("max_block_min must be positive")
	}
	if input.MinBlockMin <= 0 {
		return errors.New("min_block_min must be positive")
	}
	if input.MinBlockMin > input.MaxBlockMin {
		return errors.New("min_block_min cannot exceed max_block_min")
	}
	if input.BreakMin < 0 {
		return errors.New("break_min cannot be negative")
	}
	for _, av := range input.Availabilities {
		if av.Start.After(av.End) || av.Start.Equal(av.End) {
			return errors.New("availability window: start must be before end")
		}
	}
	for _, b := range input.BusyBlocks {
		if b.Start.After(b.End) || b.Start.Equal(b.End) {
			return errors.New("busy block: start must be before end")
		}
	}
	for _, t := range input.Tasks {
		if t.EstimatedMin <= 0 {
			return errors.New("task estimated_min must be positive")
		}
		if t.SpentMin < 0 {
			return errors.New("task spent_min cannot be negative")
		}
		if t.Priority < 1 || t.Priority > 4 {
			return errors.New("task priority must be 1-4")
		}
	}
	return nil
}