package main

import (
	"fmt"
	"sort"
	"time"
)

// TimeSlot — временной интервал (слот)
type TimeSlot struct {
	Start time.Time
	End   time.Time
}

// Duration возвращает длительность слота
func (ts TimeSlot) Duration() time.Duration {
	return ts.End.Sub(ts.Start)
}

// Overlaps проверяет пересечение с другим слотом
func (ts TimeSlot) Overlaps(other TimeSlot) bool {
	return ts.Start.Before(other.End) && other.Start.Before(ts.End)
}

// Contains проверяет, содержит ли слот заданное время
func (ts TimeSlot) Contains(t time.Time) bool {
	return !t.Before(ts.Start) && t.Before(ts.End)
}

func (ts TimeSlot) String() string {
	return fmt.Sprintf("%s - %s", ts.Start.Format("15:04"), ts.End.Format("15:04"))
}

// Schedule — расписание (набор слотов)
type Schedule struct {
	Slots []TimeSlot
}

// AddSlot добавляет слот, объединяя пересекающиеся
func (s *Schedule) AddSlot(slot TimeSlot) {
	s.Slots = append(s.Slots, slot)
	s.normalize()
}

// normalize сортирует и объединяет пересекающиеся слоты
func (s *Schedule) normalize() {
	if len(s.Slots) == 0 {
		return
	}
	sort.Slice(s.Slots, func(i, j int) bool {
		return s.Slots[i].Start.Before(s.Slots[j].Start)
	})
	merged := []TimeSlot{s.Slots[0]}
	for _, slot := range s.Slots[1:] {
		last := &merged[len(merged)-1]
		if last.Overlaps(slot) || last.End.Equal(slot.Start) {
			if slot.End.After(last.End) {
				last.End = slot.End
			}
		} else {
			merged = append(merged, slot)
		}
	}
	s.Slots = merged
}

// FreeSlots возвращает свободные интервалы в заданном окне
func (s Schedule) FreeSlots(windowStart, windowEnd time.Time, minDuration time.Duration) []TimeSlot {
	var free []TimeSlot
	cursor := windowStart
	for _, slot := range s.Slots {
		if slot.Start.After(cursor) {
			gap := slot.Start.Sub(cursor)
			if gap >= minDuration {
				free = append(free, TimeSlot{Start: cursor, End: slot.Start})
			}
		}
		if slot.End.After(cursor) {
			cursor = slot.End
		}
	}
	if windowEnd.After(cursor) {
		gap := windowEnd.Sub(cursor)
		if gap >= minDuration {
			free = append(free, TimeSlot{Start: cursor, End: windowEnd})
		}
	}
	return free
}

// GenerateSlots создаёт равномерные слоты в окне
func GenerateSlots(windowStart, windowEnd time.Time, slotDuration, breakDuration time.Duration) []TimeSlot {
	var slots []TimeSlot
	cursor := windowStart
	for cursor.Add(slotDuration).Before(windowEnd) || cursor.Add(slotDuration).Equal(windowEnd) {
		slots = append(slots, TimeSlot{
			Start: cursor,
			End:   cursor.Add(slotDuration),
		})
		cursor = cursor.Add(slotDuration + breakDuration)
	}
	return slots
}

// Planner — простой автопланировщик
type Planner struct {
	WorkStart      time.Time     // начало рабочего дня
	WorkEnd        time.Time     // конец рабочего дня
	SlotDuration   time.Duration
	BreakDuration  time.Duration
	Schedule       Schedule
}

// NewPlanner создаёт планировщик с настройками
func NewPlanner(workStart, workEnd time.Time, slotDur, breakDur time.Duration) *Planner {
	return &Planner{
		WorkStart:     workStart,
		WorkEnd:       workEnd,
		SlotDuration:  slotDur,
		BreakDuration: breakDur,
		Schedule:      Schedule{},
	}
}

// GenerateDaySlots генерирует стандартные слоты на день
func (p *Planner) GenerateDaySlots() []TimeSlot {
	return GenerateSlots(p.WorkStart, p.WorkEnd, p.SlotDuration, p.BreakDuration)
}

// BookSlot бронирует слот (добавляет в расписание)
func (p *Planner) BookSlot(start time.Time) bool {
	end := start.Add(p.SlotDuration)
	if end.After(p.WorkEnd) {
		return false
	}
	slot := TimeSlot{Start: start, End: end}
	// проверяем конфликты
	for _, existing := range p.Schedule.Slots {
		if existing.Overlaps(slot) {
			return false
		}
	}
	p.Schedule.AddSlot(slot)
	return true
}

// FindFreeSlot ищет первый свободный слот заданной длительности
func (p *Planner) FindFreeSlot(duration time.Duration) (TimeSlot, bool) {
	free := p.Schedule.FreeSlots(p.WorkStart, p.WorkEnd, duration)
	if len(free) > 0 {
		return free[0], true
	}
	return TimeSlot{}, false
}

func (p *Planner) PrintSchedule() {
	fmt.Printf("Расписание (%s - %s):\n", p.WorkStart.Format("15:04"), p.WorkEnd.Format("15:04"))
	if len(p.Schedule.Slots) == 0 {
		fmt.Println("  (пусто)")
		return
	}
	for _, slot := range p.Schedule.Slots {
		fmt.Printf("  %s\n", slot)
	}
}

func (p *Planner) PrintFreeSlots(minDur time.Duration) {
	free := p.Schedule.FreeSlots(p.WorkStart, p.WorkEnd, minDur)
	fmt.Printf("Свободные интервалы (мин. %s):\n", minDur)
	if len(free) == 0 {
		fmt.Println("  (нет)")
		return
	}
	for _, slot := range free {
		fmt.Printf("  %s (%s)\n", slot, slot.Duration())
	}
}

func main() {
	// Настройки рабочего дня: 9:00 - 18:00
	base := time.Date(2026, 12, 4, 0, 0, 0, 0, time.Local)
	workStart := base.Add(9 * time.Hour)
	workEnd := base.Add(18 * time.Hour)

	// Планировщик: слоты по 60 мин, перерывы 15 мин
	planner := NewPlanner(workStart, workEnd, 60*time.Minute, 15*time.Minute)

	// Генерация стандартных слотов дня
	fmt.Println("=== Стандартные слоты дня ===")
	slots := planner.GenerateDaySlots()
	for _, s := range slots {
		fmt.Printf("  %s\n", s)
	}

	fmt.Println()

	// Бронируем несколько слотов
	fmt.Println("=== Бронирование ===")
	planner.BookSlot(base.Add(9 * time.Hour))        // 09:00-10:00
	planner.BookSlot(base.Add(11 * time.Hour + 15 * time.Minute)) // 11:15-12:15
	planner.BookSlot(base.Add(14 * time.Hour))       // 14:00-15:00

	planner.PrintSchedule()

	fmt.Println()
	planner.PrintFreeSlots(30 * time.Minute)

	fmt.Println()
	// Поиск свободного слота под 90 минут
	if slot, ok := planner.FindFreeSlot(90 * time.Minute); ok {
		fmt.Printf("Найден слот на 90 мин: %s\n", slot)
	} else {
		fmt.Println("Слот на 90 мин не найден")
	}
}